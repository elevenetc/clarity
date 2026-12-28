const crypto = require('node:crypto')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { findQuestion, parseSpec } = require('./spec')

const SUB_TASK_STATES = ['todo', 'clarify', 'in_progress', 'review', 'done']
// No leading dot: the ID is also the name of the worktree directory, `..` would be the task itself.
const SUB_TASK_FILE = /^sub-task-([^.].*)\.json$/
const COMPLEXITIES = ['easy', 'mid', 'hard']
const QUESTION_ID = /^Q\d+$/
const REPLY_KINDS = { todo: ['start'], clarify: ['answer'], in_progress: ['resume'], review: ['approve', 'changes'] }
const RECHECKED_STATES = ['todo', 'clarify']
const KINDS_WITHOUT_TEXT = ['start', 'approve', 'resume']
const DEFAULT_SETTINGS = {
  auto: true,
  requireReview: false,
  featureBranch: false,
  hideCompleted: false,
  hideSubTaskDetails: false,
  hideEmptyColumns: true,
  logOpen: true,
  logHeight: 220,
}

// Clarity home, projects and tasks are all directories with a state.json, identified by their path.
const stateFile = (directory) => path.join(directory, 'state.json')
const projectDirOf = (taskDir) => path.resolve(taskDir, '../..')
const specOf = (directory) => path.join(directory, 'spec.json')
const legacySpecOf = (directory) => path.join(directory, 'spec.md')
// Tasks from before `spec.json` keep their `spec.md`.
const existingSpecOf = (directory) => [specOf(directory), legacySpecOf(directory)].find((file) => fs.existsSync(file)) ?? null
const branchNameFile = (taskDir) => path.join(taskDir, 'branch-name.txt')

function readFeatureBranchName(taskDir) {
  const file = branchNameFile(taskDir)
  const info = fs.lstatSync(file, { throwIfNoEntry: false })
  if (!info?.isFile() || info.size > 128) return null
  const name = fs.readFileSync(file, 'utf8').trim()
  return /^feature\/[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name) ? name : null
}

const titleFile = (taskDir) => path.join(taskDir, 'title.txt')
const attachmentsDirOf = (taskDir) => path.join(taskDir, 'attachments')
const worktreeOf = (taskDir, subTaskId) => path.join(taskDir, 'worktrees', subTaskId)

function writeJson(file, value) {
  const temporary = `${file}.tmp`
  fs.writeFileSync(temporary, JSON.stringify(value, null, 2) + '\n')
  fs.renameSync(temporary, file)
}

function slugify(text) {
  const slug = text.toLowerCase().replace(/[^a-z0-9]+/g, '-').slice(0, 40).replace(/^-+|-+$/g, '')
  return slug || 'task'
}

const titleFrom = (text) => text.trim().split('\n')[0].trim().slice(0, 80)

function newTaskId(title, now) {
  const timestamp = now.toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-')
  return `${timestamp}-${slugify(title)}`
}

function readSpec(directory) {
  const file = existingSpecOf(directory)
  if (!file) return null
  const text = fs.readFileSync(file, 'utf8')
  if (file === legacySpecOf(directory)) return { format: 'md', text }
  try {
    return { format: 'json', spec: parseSpec(text) }
  } catch (error) {
    return { format: 'json', error: `Cannot read the spec: ${error.message}`, text }
  }
}

function readState(directory) {
  const state = JSON.parse(fs.readFileSync(stateFile(directory), 'utf8'))
  if ('autoMerge' in state) {
    state.requireReview ??= !state.autoMerge
    delete state.autoMerge
  }
  if ('mergeComplete' in state) {
    state.branchFinalized = state.mergeComplete
    delete state.mergeComplete
  }
  if (!state.integration) return state
  const { integration: { branch, target, base }, integrated, ...rest } = state
  return { ...rest, taskBranch: { name: branch, target, base, legacyWorktree: true }, branchFinalized: integrated }
}

// Git records the original path of an existing worktree.
const taskWorktreeOf = (dir, taskBranch) => path.join(dir, taskBranch?.legacyWorktree ? 'integration' : 'task-worktree')

function updateState(directory, change) {
  const current = readState(directory)
  const next = { ...current, ...(typeof change === 'function' ? change(current) : change) }
  writeJson(stateFile(directory), next)
  return next
}

function readSettings(clarityHome) {
  if (!fs.existsSync(stateFile(clarityHome))) return DEFAULT_SETTINGS
  const { showSubTaskDetails = true, ...saved } = readState(clarityHome)
  return { ...DEFAULT_SETTINGS, hideSubTaskDetails: !showSubTaskDetails, ...saved }
}

function updateSettings(clarityHome, change) {
  fs.mkdirSync(clarityHome, { recursive: true })
  writeJson(stateFile(clarityHome), { ...readSettings(clarityHome), ...change })
}

function resolveSourceDir(sourceDir) {
  const source = (sourceDir ?? '').trim()
  if (!path.isAbsolute(source)) throw new Error('Path must be absolute')
  if (!fs.statSync(source, { throwIfNoEntry: false })?.isDirectory()) throw new Error(`Not a directory: ${source}`)
  return fs.realpathSync.native(source)
}

function ensureProject(projectsDir, sourceDir) {
  const hash = crypto.createHash('sha256').update(sourceDir).digest('hex').slice(0, 8)
  const directory = path.join(projectsDir, `${slugify(path.basename(sourceDir))}-${hash}`)
  if (!fs.existsSync(stateFile(directory))) {
    fs.mkdirSync(path.join(directory, 'tasks'), { recursive: true })
    writeJson(stateFile(directory), { path: sourceDir, collapsed: false, createdAt: new Date().toISOString() })
  }
  return directory
}

const createProject = (projectsDir, sourceDir) => ensureProject(projectsDir, resolveSourceDir(sourceDir))

function checkAttachmentSource(source) {
  const stats = fs.statSync(source, { throwIfNoEntry: false })
  if (!stats) throw new Error(`File not found: ${source}`)
  if (!stats.isFile()) throw new Error(`Only files can be attached: ${source}`)
}

const checkAttachmentSources = (attachments) =>
  attachments.filter((attachment) => attachment.path).forEach((attachment) => checkAttachmentSource(attachment.path))

function safeFileName(name) {
  const fileName = path.basename(name).replace(/\p{Cc}/gu, '-')
  return ['', '.', '..'].includes(fileName) ? 'attachment' : fileName
}

// Asks the file system instead of comparing names, because only it knows whether they are case-sensitive.
function unusedFileName(directory, fileName) {
  const { name, ext } = path.parse(fileName)
  let unused = fileName
  for (let number = 2; fs.existsSync(path.join(directory, unused)); number++) unused = `${name}-${number}${ext}`
  return unused
}

const deleteAttachments = (taskDir, names) =>
  names.forEach((name) => fs.rmSync(path.join(attachmentsDirOf(taskDir), name), { force: true }))

function saveAttachments(taskDir, attachments) {
  const directory = attachmentsDirOf(taskDir)
  const saved = []
  if (attachments.length) fs.mkdirSync(directory, { recursive: true })
  try {
    for (const { name, path: source, data } of attachments) {
      const fileName = unusedFileName(directory, safeFileName(name))
      const target = path.join(directory, fileName)
      saved.push(fileName)
      if (source) fs.copyFileSync(source, target)
      else fs.writeFileSync(target, data)
    }
  } catch (error) {
    deleteAttachments(taskDir, saved)
    throw error
  }
  return saved
}

const attachmentNames = (taskDir) => readState(taskDir).attachments ?? []

const attachmentPaths = (taskDir) => attachmentNames(taskDir).map((name) => path.join(attachmentsDirOf(taskDir), name))

function attachmentPath(taskDir, name) {
  if (!attachmentNames(taskDir).includes(name)) throw new Error(`Unknown attachment: ${name}`)
  const file = path.join(attachmentsDirOf(taskDir), name)
  if (!fs.existsSync(file)) throw new Error(`File not found: ${file}`)
  return file
}

function unsavedAttachmentPath({ name, path: source, data }) {
  if (source) {
    checkAttachmentSource(source)
    return source
  }
  const copy = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-')), safeFileName(name))
  fs.writeFileSync(copy, data)
  return copy
}

function parseDescription(description) {
  const text = (description ?? '').trim()
  if (!text) throw new Error('Description is empty')
  return text
}

function projectSpecAttachments(projectDir, initialImplementation) {
  const file = existingSpecOf(projectDir)
  if (!file) return []
  const name = `project-spec${path.extname(file)}`
  if (initialImplementation) return [{ name, path: file }]

  const text = fs.readFileSync(file, 'utf8')
  if (file === legacySpecOf(projectDir)) {
    const data = text
      .split(/(?=^## )/m)
      .filter((section) => !/^## Unclear[ \t]*$/im.test(section))
      .join('')
    return [{ name, data }]
  }

  let spec
  try {
    spec = JSON.parse(text)
  } catch {
    return []
  }
  if (!Array.isArray(spec?.questions)) return [{ name, data: text }]
  const decisions = spec.questions.filter((question) => ['answered', 'obsolete'].includes(question?.status))
  if (decisions.length === spec.questions.length) return [{ name, data: text }]
  return [{ name, data: JSON.stringify({ ...spec, questions: decisions }, null, 2) }]
}

function createTask(
  projectsDir,
  {
    description, sourceDir, auto = true, requireReview = false, featureBranch = false,
    draft = false, attachments = [], initialImplementation = false,
  },
  now = new Date(),
) {
  const text = parseDescription(description)
  checkAttachmentSources(attachments)
  const projectDir = createProject(projectsDir, sourceDir)

  const title = titleFrom(text)
  const id = newTaskId(title, now)
  const taskDir = path.join(projectDir, 'tasks', id)
  fs.mkdirSync(taskDir)
  try {
    writeJson(stateFile(taskDir), {
      id,
      title,
      description: text,
      attachments: saveAttachments(taskDir, [...projectSpecAttachments(projectDir, initialImplementation), ...attachments]),
      auto,
      requireReview: requireReview === true,
      featureBranch: featureBranch === true,
      status: draft ? 'draft' : 'idle',
      sessionId: null,
      error: null,
      replies: [],
      createdAt: now.toISOString(),
    })
  } catch (error) {
    fs.rmSync(taskDir, { recursive: true, force: true })
    throw error
  }
  return taskDir
}

const newProjectFileOf = (projectDir) => path.join(projectDir, 'new-project.json')

function briefAttachment(sourceDir, file) {
  const source = path.resolve(sourceDir, String(file))
  if (!isInside(sourceDir, source)) throw new Error(`Brief file is outside the project: ${file}`)
  return { name: path.basename(source), path: source }
}

function createNewProjectTask(projectsDir, projectDir, now = new Date()) {
  const file = newProjectFileOf(projectDir)
  const { path: sourceDir, newProjectTask } = readState(projectDir)
  if (newProjectTask || !fs.existsSync(file)) return null
  const { description, files = [] } = JSON.parse(fs.readFileSync(file, 'utf8'))
  const attachments = files.map((brief) => briefAttachment(sourceDir, brief))
  const { requireReview, featureBranch } = readSettings(path.dirname(projectsDir))
  const taskDir = createTask(projectsDir, {
    description, sourceDir, auto: false, requireReview, featureBranch, attachments, initialImplementation: true,
  }, now)
  updateState(projectDir, { newProjectTask: path.basename(taskDir) })
  return taskDir
}

function checkDraft(taskDir) {
  if (readState(taskDir).status !== 'draft') throw new Error('Task is not a draft')
}

function updateDraft(taskDir, change) {
  checkDraft(taskDir)
  return updateState(taskDir, change)
}

function describeDraft(taskDir, description) {
  const text = parseDescription(description)
  return updateDraft(taskDir, { title: titleFrom(text), description: text })
}

function attachToDraft(taskDir, attachments) {
  checkDraft(taskDir)
  checkAttachmentSources(attachments)
  const saved = saveAttachments(taskDir, attachments)
  try {
    return updateDraft(taskDir, { attachments: [...new Set([...attachmentNames(taskDir), ...saved])] })
  } catch (error) {
    deleteAttachments(taskDir, saved)
    throw error
  }
}

function detachFromDraft(taskDir, name) {
  const names = attachmentNames(taskDir)
  checkDraft(taskDir)
  if (!names.includes(name)) throw new Error(`Unknown attachment: ${name}`)
  const state = updateDraft(taskDir, { attachments: names.filter((other) => other !== name) })
  try {
    deleteAttachments(taskDir, [name])
  } catch (error) {
    updateDraft(taskDir, { attachments: names })
    throw error
  }
  return state
}

const implementDraft = (taskDir) => updateDraft(taskDir, { status: 'idle' })

const subTaskFiles = (directory) => fs.readdirSync(directory).filter((name) => SUB_TASK_FILE.test(name))
const subTaskIdOf = (name) => name.match(SUB_TASK_FILE)[1]
const listSubTaskIds = (taskDir) => subTaskFiles(taskDir).map(subTaskIdOf)

const isText = (value) => typeof value === 'string' && value.trim() !== ''

// A broken question must not hide the sub-task: the agent may still have put the questions into `note`.
function parseQuestion({ id, text, options, default: preset }) {
  const choices = Array.isArray(options) ? options.filter(isText) : []
  return {
    id: isText(id) ? id : null,
    text,
    options: choices,
    default: Number.isInteger(preset) && preset >= 0 && preset < choices.length ? preset : null,
  }
}

function specQuestion(id, spec) {
  const question = findQuestion(spec, id)
  if (!question) return { id, text: 'Not in the spec', options: [], default: null }
  const preset = question.options.findIndex((option) => option.default)
  return { id, text: question.text, options: question.options.map(({ text }) => text), default: preset < 0 ? null : preset }
}

// Questions are IDs of spec questions. Objects with the text are from before that.
function parseQuestions(questions, readSpecContent) {
  if (!Array.isArray(questions)) return []
  return questions
    .filter((question) => QUESTION_ID.test(question) || isText(question?.text))
    .map((question) => (typeof question === 'string' ? specQuestion(question, readSpecContent()) : parseQuestion(question)))
}

function parseSubTask(directory, name, readSpecContent) {
  const file = path.join(directory, name)
  const id = subTaskIdOf(name)
  const worktreeDir = worktreeOf(directory, id)
  const content = JSON.parse(fs.readFileSync(file, 'utf8'))
  const state = content?.state === 'waiting' ? 'todo' : content?.state
  if (!SUB_TASK_STATES.includes(state)) throw new Error(`unknown state ${JSON.stringify(content?.state)}`)
  return {
    ...content,
    state,
    complexity: COMPLEXITIES.includes(content.complexity) ? content.complexity : null,
    questions: parseQuestions(content.questions, readSpecContent),
    id,
    file,
    worktreeDir: fs.existsSync(worktreeDir) ? worktreeDir : null,
    updatedAt: fs.statSync(file).mtimeMs,
  }
}

function lazySpecContent(directory) {
  let spec
  return () => {
    if (spec === undefined) spec = readSpec(directory)?.spec ?? null
    return spec
  }
}

function readSubTasks(directory) {
  const subTasks = []
  const problems = []
  const readSpecContent = lazySpecContent(directory)
  for (const name of subTaskFiles(directory)) {
    try {
      subTasks.push(parseSubTask(directory, name, readSpecContent))
    } catch (error) {
      problems.push(`${name}: ${error.message}`)
    }
  }
  subTasks.sort((a, b) => (a.priority ?? Infinity) - (b.priority ?? Infinity) || a.id.localeCompare(b.id))
  return { subTasks, problems }
}

const creationTimes = ({ subTaskCreatedAt }) => new Map(Object.entries(subTaskCreatedAt ?? {}))

// The birth time of the file is useless, agents replace files. Its first seen modification time is never later than
// `updatedAt`, unlike the current time.
function recordNewSubTasks(taskDir, knownIds) {
  const times = creationTimes(readState(taskDir))
  const added = subTaskFiles(taskDir)
    .map((name) => [subTaskIdOf(name), path.join(taskDir, name)])
    .filter(([id]) => !knownIds.includes(id) && !times.has(id))
    .map(([id, file]) => [id, fs.statSync(file).mtimeMs])
  if (added.length) updateState(taskDir, { subTaskCreatedAt: Object.fromEntries([...times, ...added]) })
}

// A reply of a kind that the current state does not accept is already processed, even if an interrupted run put it back
// into the queue. The agent does not have to change the file of a resumed sub-task. `at` has no fractions: an unrounded
// modification time would sort after a reply sent later in the same millisecond.
function isReplyPending(state, subTask) {
  return state.replies.some(({ subTaskId, kind, status, at }) => {
    if (subTaskId !== subTask.id || !REPLY_KINDS[subTask.state]?.includes(kind)) return false
    if (kind === 'resume') return status === 'queued' && state.status === 'running'
    return status === 'queued' || (status === 'sent' && at >= Math.floor(subTask.updatedAt))
  })
}

const isStopped = ({ status, stoppedSubTasks = [] }, { id, state }) =>
  state === 'in_progress' && (status !== 'running' || stoppedSubTasks.includes(id))

// A recheck ends with the first change of a sub-task that it does not touch itself.
function isRechecking({ replies }, subTasks) {
  const recheck = replies.findLast(({ kind, status }) => kind === 'clarify-again' && status !== 'handled')
  return Boolean(recheck) && !subTasks.some(({ state, updatedAt }) => !RECHECKED_STATES.includes(state) && updatedAt > recheck.at)
}

// The user's last word on each sub-task: implement it, or leave it in todo. An answer leaves it in todo, because it may
// change other sub-tasks: the user starts it after checking the board.
function startDecisions(replies) {
  return new Map(
    replies
      .map(({ subTaskId, kind, start }) => [subTaskId, kind === 'start' ? true : start])
      .filter(([, start]) => start !== undefined),
  )
}

const isStarted = ({ auto, replies }, subTaskId) => startDecisions(replies).get(subTaskId) ?? auto !== false

const sourceDirOf = (taskDir) => readState(projectDirOf(taskDir)).path

const readSavedTitle = (taskDir) =>
  fs.existsSync(titleFile(taskDir)) ? titleFrom(fs.readFileSync(titleFile(taskDir), 'utf8')) : ''

function readTask(taskDir) {
  const state = readState(taskDir)
  const { subTasks, problems } = readSubTasks(taskDir)
  const times = creationTimes(state)
  const taskWorktreeDir = taskWorktreeOf(taskDir, state.taskBranch)
  const ready = Boolean(state.taskBranch && !state.branchFinalized && state.status === 'idle' && allDone({ subTasks, problems }))
  // Older versions recorded a dirty target only as a merge error.
  const waitingForTarget = ready && !state.featureBranch && state.requireReview === false && Boolean(
    state.queuedMergeTip || (state.mergeError && state.mergeError === 'Resolve uncommitted changes in ' + sourceDirOf(taskDir) + ' before finishing the task.'),
  )
  return {
    ...state,
    taskWorktreeDir: state.taskBranch && fs.existsSync(taskWorktreeDir) ? taskWorktreeDir : null,
    waitingForTarget,
    awaitingReview: ready && !waitingForTarget,
    mergeError: waitingForTarget ? null : state.mergeError,
    title: readSavedTitle(taskDir) || state.title,
    dir: taskDir,
    problems,
    rechecking: isRechecking(state, subTasks),
    subTasks: subTasks.map((subTask) => {
      const replyPending = isReplyPending(state, subTask)
      return {
        ...subTask,
        createdAt: times.get(subTask.id) ?? null,
        replyPending,
        started: isStarted(state, subTask.id),
        stopped: !replyPending && isStopped(state, subTask),
      }
    }),
  }
}

function listStateDirs(parent) {
  if (!fs.existsSync(parent)) return []
  return fs
    .readdirSync(parent)
    .map((name) => path.join(parent, name))
    .filter((directory) => fs.existsSync(stateFile(directory)))
}

const allDone = ({ subTasks, problems }) =>
  subTasks.length > 0 && !problems.length && subTasks.every(({ state }) => state === 'done')

// Finished tasks whose specs are not folded into the project spec yet, oldest first.
const tasksToFold = ({ tasks, specTasks = [] }) =>
  tasks
    .filter((task) => !task.featureBranch && allDone(task) && (!task.taskBranch || task.branchFinalized) && !specTasks.includes(task.id) && existingSpecOf(task.dir))
    .map(({ id, dir }) => ({ id, spec: existingSpecOf(dir) }))
    .reverse()

function readProject(projectDir) {
  const state = readState(projectDir)
  const tasks = listStateDirs(path.join(projectDir, 'tasks')).sort().reverse().map(readTask)
  const project = { ...state, dir: projectDir, spec: existingSpecOf(projectDir), tasks }
  return { ...project, tasksToFold: tasksToFold(project) }
}

const recordFoldedTasks = (projectDir, ids) =>
  updateState(projectDir, ({ specTasks = [] }) => ({ specTasks: [...new Set([...specTasks, ...ids])] }))

function listProjects(projectsDir) {
  const lastCreatedAt = ({ tasks, createdAt }) => tasks[0]?.createdAt ?? createdAt ?? ''
  return listStateDirs(projectsDir)
    .map(readProject)
    .sort((a, b) => lastCreatedAt(b).localeCompare(lastCreatedAt(a)) || a.path.localeCompare(b.path))
}

function isInside(directory, target) {
  const relative = path.relative(directory, target)
  return relative !== '..' && !relative.startsWith(`..${path.sep}`)
}

function checkContainsNoSources(projectsDir, directory, kind) {
  const realDirectory = fs.realpathSync.native(directory)
  const source = listStateDirs(projectsDir).map((other) => readState(other).path).find((other) => isInside(realDirectory, other))
  if (source) throw new Error(`Cannot delete the ${kind}, its directory contains the sources of a project: ${source}`)
}

function deletableProjectDir(projectsDir, projectDir) {
  const directory = path.resolve(projectDir)
  if (path.dirname(directory) !== path.resolve(projectsDir) || !fs.existsSync(stateFile(directory))) {
    throw new Error(`Not a project directory: ${directory}`)
  }
  checkContainsNoSources(projectsDir, directory, 'project')
  return directory
}

function checkedTaskDir(projectsDir, taskDir) {
  const directory = path.resolve(taskDir)
  const projectDir = projectDirOf(directory)
  const isTask =
    path.dirname(projectDir) === path.resolve(projectsDir) &&
    path.dirname(directory) === path.join(projectDir, 'tasks') &&
    [projectDir, directory].every((parent) => fs.existsSync(stateFile(parent)))
  if (!isTask) throw new Error(`Not a task directory: ${directory}`)
  return directory
}

function deletableTaskDir(projectsDir, taskDir) {
  const directory = checkedTaskDir(projectsDir, taskDir)
  checkContainsNoSources(projectsDir, directory, 'task')
  return directory
}

// Processes started by a stopped agent may still write to its worktrees, hence the retries.
const removeDirectory = (directory) => fs.rmSync(directory, { recursive: true, maxRetries: 3 })

const removeProject = (projectsDir, projectDir) => removeDirectory(deletableProjectDir(projectsDir, projectDir))

const removeTask = (projectsDir, taskDir) => removeDirectory(deletableTaskDir(projectsDir, taskDir))

function findSubTask(taskDir, subTaskId) {
  const subTask = readTask(taskDir).subTasks.find(({ id }) => id === subTaskId)
  if (!subTask) throw new Error(`Unknown sub-task: ${subTaskId}`)
  return subTask
}

function deletableSubTask(projectsDir, taskDir, subTaskId) {
  const directory = checkedTaskDir(projectsDir, taskDir)
  const subTask = findSubTask(directory, subTaskId)
  if (readTask(directory).subTasks.length === 1) {
    throw new Error('Cannot delete the only sub-task of a task, delete the task instead')
  }
  if (subTask.worktreeDir) checkContainsNoSources(projectsDir, subTask.worktreeDir, 'sub-task')
  return subTask
}

const readJson = (file) => JSON.parse(fs.readFileSync(file, 'utf8'))

// The modification time stays: a newer one would mean that the agent processed the pending reply of the sub-task.
function dropDependency({ file, updatedAt }, subTaskId) {
  const content = readJson(file)
  writeJson(file, { ...content, dependsOn: content.dependsOn.filter((id) => id !== subTaskId) })
  fs.utimesSync(file, updatedAt / 1000, updatedAt / 1000)
}

function removeSubTask(projectsDir, taskDir, subTaskId) {
  const { file, worktreeDir } = deletableSubTask(projectsDir, taskDir, subTaskId)
  if (worktreeDir) removeDirectory(worktreeDir)
  readTask(taskDir)
    .subTasks.filter(({ dependsOn }) => Array.isArray(dependsOn) && dependsOn.includes(subTaskId))
    .forEach((dependent) => dropDependency(dependent, subTaskId))
  updateState(taskDir, ({ replies, stoppedSubTasks = [], deletedSubTasks = [] }) => ({
    replies: withHandledReplies(replies, [subTaskId]),
    stoppedSubTasks: stoppedSubTasks.filter((id) => id !== subTaskId),
    deletedSubTasks: [...new Set([...deletedSubTasks, subTaskId])],
  }))
  fs.rmSync(file)
}

function describeSubTask(taskDir, subTaskId, description) {
  const text = parseDescription(description)
  const { state, replyPending, file } = findSubTask(taskDir, subTaskId)
  if (state !== 'todo') throw new Error('Sub-task is not in To do anymore')
  if (replyPending) throw new Error('Previous reply is not processed yet')
  writeJson(file, { ...readJson(file), description: text })
}

function addReply(taskDir, { subTaskId, kind, text }, now = Date.now()) {
  const subTask = findSubTask(taskDir, subTaskId)
  if (!REPLY_KINDS[subTask.state]?.includes(kind)) throw new Error('Sub-task does not need this reply anymore')
  if (subTask.replyPending) throw new Error('Previous reply is not processed yet')
  if (kind === 'resume' && !subTask.stopped) throw new Error('Sub-task is not stopped')
  const message = (text ?? '').trim()
  if (!KINDS_WITHOUT_TEXT.includes(kind) && !message) throw new Error('Reply is empty')
  const start = kind === 'answer' ? false : undefined
  const reply = { subTaskId, kind, text: message, start, at: now, status: 'queued' }
  return updateState(taskDir, ({ replies, stoppedSubTasks = [] }) => ({
    replies: [...replies, reply],
    stoppedSubTasks: kind === 'resume' ? stoppedSubTasks.filter((id) => id !== subTaskId) : stoppedSubTasks,
  }))
}

const withHandledReplies = (replies, ids) =>
  replies.map((reply) => (ids.includes(reply.subTaskId) ? { ...reply, status: 'handled' } : reply))

// A sub-task in progress has its replies already processed. Delivering them again would contradict the stop.
const markStopped = (taskDir, ids) =>
  updateState(taskDir, ({ replies, stoppedSubTasks = [] }) => ({
    stoppedSubTasks: [...new Set([...stoppedSubTasks, ...ids])],
    replies: withHandledReplies(replies, ids),
  }))

const markAllStopped = (taskDir) =>
  markStopped(taskDir, readTask(taskDir).subTasks.filter(({ state }) => state === 'in_progress').map(({ id }) => id))

const resumeAllStopped = (taskDir) => updateState(taskDir, { stoppedSubTasks: [] })

function stillStopped(taskDir) {
  const { stoppedSubTasks = [], subTasks } = readTask(taskDir)
  const moved = subTasks.filter(({ state }) => state !== 'in_progress').map(({ id }) => id)
  return stoppedSubTasks.filter((id) => !moved.includes(id))
}

function withDependents(subTasks, ids) {
  const dependents = subTasks.filter(({ id, dependsOn }) => !ids.includes(id) && ids.some((other) => dependsOn?.includes(other)))
  return dependents.length ? withDependents(subTasks, [...ids, ...dependents.map(({ id }) => id)]) : ids
}

function hasWorkLeft(taskDir) {
  const { subTasks, rechecking } = readTask(taskDir)
  if (rechecking || subTasks.some(({ replyPending }) => replyPending)) return true
  const held = subTasks.filter(({ state, stopped }) => stopped || ['clarify', 'review'].includes(state)).map(({ id }) => id)
  const blocked = withDependents(subTasks, held)
  return subTasks.some(
    ({ id, state, started }) => !blocked.includes(id) && (state === 'in_progress' || (state === 'todo' && started)),
  )
}

function startAll(taskDir) {
  const startable = readTask(taskDir).subTasks.filter(({ state, replyPending }) => state === 'todo' && !replyPending)
  startable.forEach(({ id }) => addReply(taskDir, { subTaskId: id, kind: 'start' }))
  return updateState(taskDir, { auto: true })
}

function requestClarification(taskDir, now = Date.now()) {
  if (!readTask(taskDir).subTasks.some(({ state }) => RECHECKED_STATES.includes(state))) {
    throw new Error('No sub-task to clarify again')
  }
  return updateState(taskDir, ({ replies }) => {
    const queued = replies.some(({ kind, status }) => kind === 'clarify-again' && status === 'queued')
    return queued ? {} : { replies: [...replies, { kind: 'clarify-again', at: now, status: 'queued' }] }
  })
}

const RESUMABLE_STOP_REASONS = ['app-quit', 'crash', 'restart', 'sub-task-deletion']

const moveReplies = (replies, from, to) =>
  replies.map((reply) => (reply.status === from ? { ...reply, status: to } : reply))

function recoverInterrupted(projectsDir) {
  const projects = listProjects(projectsDir)
  for (const { dir } of projects.filter(({ specStatus }) => specStatus === 'running')) {
    updateState(dir, { specStatus: 'interrupted' })
  }
  const tasks = projects.flatMap((project) => project.tasks)
  for (const { dir } of tasks.filter(({ status }) => status === 'running')) {
    updateState(dir, ({ replies, stopReason }) => ({
      status: 'interrupted',
      stopReason: stopReason ?? 'crash',
      replies: moveReplies(replies, 'sent', 'queued'),
    }))
  }
  return tasks
    .map(({ dir }) => ({ dir, ...readState(dir) }))
    .filter(({ status, stopReason }) => status === 'interrupted' && RESUMABLE_STOP_REASONS.includes(stopReason))
    .map(({ dir }) => dir)
}

module.exports = {
  addReply,
  allDone,
  attachToDraft,
  attachmentPath,
  attachmentPaths,
  branchNameFile,
  checkContainsNoSources,
  checkedTaskDir,
  createNewProjectTask,
  createProject,
  createTask,
  deletableProjectDir,
  deletableSubTask,
  deletableTaskDir,
  describeDraft,
  describeSubTask,
  detachFromDraft,
  existingSpecOf,
  hasWorkLeft,
  implementDraft,
  listProjects,
  listSubTaskIds,
  markAllStopped,
  markStopped,
  moveReplies,
  newProjectFileOf,
  projectDirOf,
  readFeatureBranchName,
  readSettings,
  readSpec,
  readState,
  readProject,
  readTask,
  recordFoldedTasks,
  recordNewSubTasks,
  recoverInterrupted,
  removeProject,
  removeSubTask,
  removeTask,
  requestClarification,
  resumeAllStopped,
  sourceDirOf,
  specOf,
  startDecisions,
  startAll,
  stillStopped,
  taskWorktreeOf,
  unsavedAttachmentPath,
  updateSettings,
  updateState,
}
