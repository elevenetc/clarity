const crypto = require('node:crypto')
const fs = require('node:fs')
const path = require('node:path')

const SUB_TASK_STATES = ['todo', 'clarify', 'in_progress', 'review', 'waiting', 'done']
const SUB_TASK_FILE = /^sub-task-(.+)\.json$/
const COMPLEXITIES = ['easy', 'mid', 'hard']
const REPLY_KINDS = { todo: ['start'], clarify: ['answer'], review: ['approve', 'changes'] }
const RECHECKED_STATES = ['todo', 'clarify']
const KINDS_WITHOUT_TEXT = ['start', 'approve']
const DEFAULT_SETTINGS = {
  auto: true,
  hideCompleted: false,
  showSubTaskDetails: true,
  hideEmptyColumns: true,
  columnWidths: { board: 46, brief: 33, log: 21 },
}

// Clarity home, projects and tasks are all directories with a state.json, identified by their path.
const stateFile = (directory) => path.join(directory, 'state.json')
const projectDirOf = (taskDir) => path.resolve(taskDir, '../..')
const briefOf = (directory) => path.join(directory, 'brief.md')
const titleFile = (taskDir) => path.join(taskDir, 'title.txt')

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

const readBrief = (directory) => (fs.existsSync(briefOf(directory)) ? fs.readFileSync(briefOf(directory), 'utf8') : null)

const readState = (directory) => JSON.parse(fs.readFileSync(stateFile(directory), 'utf8'))

function updateState(directory, change) {
  const current = readState(directory)
  const next = { ...current, ...(typeof change === 'function' ? change(current) : change) }
  writeJson(stateFile(directory), next)
  return next
}

function readSettings(clarityHome) {
  return fs.existsSync(stateFile(clarityHome)) ? { ...DEFAULT_SETTINGS, ...readState(clarityHome) } : DEFAULT_SETTINGS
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

function createTask(projectsDir, { description, sourceDir, auto = true }, now = new Date()) {
  const text = (description ?? '').trim()
  if (!text) throw new Error('Description is empty')
  const projectDir = createProject(projectsDir, sourceDir)

  const title = titleFrom(text)
  const id = newTaskId(title, now)
  const taskDir = path.join(projectDir, 'tasks', id)
  fs.mkdirSync(taskDir)
  writeJson(stateFile(taskDir), {
    id,
    title,
    description: text,
    auto,
    status: 'idle',
    sessionId: null,
    error: null,
    replies: [],
    createdAt: now.toISOString(),
  })
  return taskDir
}

const subTaskFiles = (directory) => fs.readdirSync(directory).filter((name) => SUB_TASK_FILE.test(name))
const subTaskIdOf = (name) => name.match(SUB_TASK_FILE)[1]
const listSubTaskIds = (taskDir) => subTaskFiles(taskDir).map(subTaskIdOf)

function parseSubTask(directory, name) {
  const file = path.join(directory, name)
  const content = JSON.parse(fs.readFileSync(file, 'utf8'))
  if (!SUB_TASK_STATES.includes(content?.state)) throw new Error(`unknown state ${JSON.stringify(content?.state)}`)
  return {
    ...content,
    complexity: COMPLEXITIES.includes(content.complexity) ? content.complexity : null,
    id: subTaskIdOf(name),
    updatedAt: fs.statSync(file).mtimeMs,
  }
}

function readSubTasks(directory) {
  const subTasks = []
  const problems = []
  for (const name of subTaskFiles(directory)) {
    try {
      subTasks.push(parseSubTask(directory, name))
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

function isReplyPending(state, subTask) {
  return state.replies.some(
    (reply) =>
      reply.subTaskId === subTask.id &&
      (reply.status === 'queued' || (reply.status === 'sent' && reply.at > subTask.updatedAt)),
  )
}

// The user's last word on each sub-task: implement it, or leave it in todo. An answer starts the sub-task once it is
// clear, older replies may still carry `start: false`.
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
  return {
    ...state,
    title: readSavedTitle(taskDir) || state.title,
    dir: taskDir,
    problems,
    subTasks: subTasks.map((subTask) => ({
      ...subTask,
      createdAt: times.get(subTask.id) ?? null,
      replyPending: isReplyPending(state, subTask),
      started: isStarted(state, subTask.id),
    })),
  }
}

function listStateDirs(parent) {
  if (!fs.existsSync(parent)) return []
  return fs
    .readdirSync(parent)
    .map((name) => path.join(parent, name))
    .filter((directory) => fs.existsSync(stateFile(directory)))
}

function readProject(projectDir) {
  const tasks = listStateDirs(path.join(projectDir, 'tasks')).sort().reverse().map(readTask)
  const brief = fs.existsSync(briefOf(projectDir)) ? briefOf(projectDir) : null
  return { ...readState(projectDir), dir: projectDir, brief, tasks }
}

function listProjects(projectsDir) {
  const lastCreatedAt = ({ tasks, createdAt }) => tasks[0]?.createdAt ?? createdAt ?? ''
  return listStateDirs(projectsDir)
    .map(readProject)
    .sort((a, b) => lastCreatedAt(b).localeCompare(lastCreatedAt(a)) || a.path.localeCompare(b.path))
}

function addReply(taskDir, { subTaskId, kind, text }, now = Date.now()) {
  const subTask = readTask(taskDir).subTasks.find(({ id }) => id === subTaskId)
  if (!subTask) throw new Error(`Unknown sub-task: ${subTaskId}`)
  if (!REPLY_KINDS[subTask.state]?.includes(kind)) throw new Error('Sub-task does not need this reply anymore')
  if (subTask.replyPending) throw new Error('Previous reply is not processed yet')
  const message = (text ?? '').trim()
  if (!KINDS_WITHOUT_TEXT.includes(kind) && !message) throw new Error('Reply is empty')
  const start = kind === 'answer' ? true : undefined
  const reply = { subTaskId, kind, text: message, start, at: now, status: 'queued' }
  return updateState(taskDir, ({ replies }) => ({ replies: [...replies, reply] }))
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

const RESUMABLE_STOP_REASONS = ['app-quit', 'crash']

const moveReplies = (replies, from, to) =>
  replies.map((reply) => (reply.status === from ? { ...reply, status: to } : reply))

function recoverInterrupted(projectsDir) {
  const projects = listProjects(projectsDir)
  for (const { dir } of projects.filter(({ briefStatus }) => briefStatus === 'running')) {
    updateState(dir, { briefStatus: 'interrupted' })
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
  briefOf,
  createProject,
  createTask,
  listProjects,
  listSubTaskIds,
  moveReplies,
  readBrief,
  readSettings,
  readState,
  readTask,
  recordNewSubTasks,
  recoverInterrupted,
  requestClarification,
  sourceDirOf,
  startDecisions,
  startAll,
  updateSettings,
  updateState,
}
