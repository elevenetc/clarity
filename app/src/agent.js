const { spawn } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const readline = require('node:readline')
const { childEnvironment } = require('./environment')
const { recordChanges, recordEvent } = require('./events')
const { prepareTaskBranch, finishTaskBranch } = require('./task-branch')
const { parseEvent } = require('./log')
const {
  attachmentPaths,
  branchNameFile,
  createNewProjectTask,
  deletableProjectDir,
  deletableSubTask,
  deletableTaskDir,
  existingSpecOf,
  hasWorkLeft,
  listSubTaskIds,
  markAllStopped,
  markStopped,
  moveReplies,
  newProjectFileOf,
  projectDirOf,
  readProject,
  readState,
  readTask,
  recordFoldedTasks,
  recordNewSubTasks,
  removeProject,
  removeSubTask,
  removeTask,
  resumeAllStopped,
  sourceDirOf,
  specOf,
  startDecisions,
  stillStopped,
  taskWorktreeOf,
  updateState,
} = require('./store')

const ORCHESTRATOR_PROMPT = fs.readFileSync(path.join(__dirname, 'orchestrator.md'), 'utf8')

const runs = new Map()

const isRunning = (taskDir) => runs.has(taskDir)

function taskBranchInstructions(dir, { taskBranch, featureBranch }) {
  const { target, name: branch, base } = taskBranch
  const tree = taskWorktreeOf(dir, taskBranch)
  return [
    `The base branch for every sub-task is \`${branch}\` in the task worktree \`${tree}\`.`,
    featureBranch && `When all sub-tasks are done, write the final feature branch name to ${branchNameFile(dir)}. Use one line, feature/ followed by a short lowercase kebab-case summary of the entire change, for example feature/add-echo-endpoint. Do not rename the branch yourself.`,
    !base && `If missing, initialize Git on ${target} in the source directory and make only an empty initial commit (git commit --allow-empty --only -m "Initialize repository"). Before implementation create the task worktree at ${tree} on ${branch} from ${target}. Reuse it on resume.`,
    `Never merge to ${target} or implement in the source directory. The app handles final review and branch cleanup. Leave the task branch and its worktree intact.`,
  ].filter(Boolean).join('\n')
}

function systemPrompt(taskDir, state) {
  const values = {
    TASK_BRANCH: state.taskBranch
      ? taskBranchInstructions(taskDir, state)
      : 'Legacy task: the base branch and task worktree are the current source branch and source directory. Initialize Git there if needed.',
    SOURCE_DIR: sourceDirOf(taskDir),
    TASK_DIR: taskDir,
    TASK_ID: state.id,
    SPEC: existingSpecOf(taskDir) ?? specOf(taskDir),
  }
  return ORCHESTRATOR_PROMPT.replace(/{{(\w+)}}/g, (_, name) => values[name])
}

function describeMode({ auto, replies, deletedSubTasks = [] }) {
  const decisions = [...startDecisions(replies)].filter(([id]) => !deletedSubTasks.includes(id))
  const idsWith = (decision) => decisions.filter(([, start]) => start === decision).map(([id]) => id).join(', ')
  if (auto !== false) {
    const postponed = idsWith(false)
    if (!postponed) return 'Mode: auto. Implement all sub-tasks.'
    return `Mode: auto. Implement all sub-tasks except: ${postponed}. Leave these in todo.`
  }
  const started = idsWith(true)
  if (!started) return 'Mode: manual. No sub-task is started: do not implement anything.'
  return `Mode: manual. Implement only the started sub-tasks: ${started}.`
}

function buildMessage(taskDir, state) {
  const mode = describeMode(state)
  if (!state.sessionId) {
    const attachments = attachmentPaths(taskDir)
    return [
      'Work on this task from phase 1.',
      mode,
      `<task>\n${state.description}\n</task>`,
      ...(attachments.length ? [`<attachments>\n${attachments.join('\n')}\n</attachments>`] : []),
    ].join('\n\n')
  }
  const sent = state.replies.filter(({ status }) => status === 'sent')
  const replies = sent.filter(({ kind }) => kind !== 'clarify-again')
  const continuation =
    'Continue the task. The previous run may have been interrupted: compare the sub-task files with the actual git state first.'
  const clarifyAgain =
    'The user asked to clarify the task again: follow "Clarify again" of your instructions before implementing anything.'
  const stopped =
    `The user stopped these sub-tasks: ${state.stoppedSubTasks?.join(', ')}. Do not work on them and do not wait for them. ` +
    'Leave their sub-task files, branches and worktrees as they are until the user resumes them. Continue with the others.'
  const deleted =
    `The user deleted these sub-tasks: ${state.deletedSubTasks?.join(', ')}. Their files and worktrees are gone. ` +
    'Do not create them again, do not implement them and leave their branches alone.'
  const resumed =
    'Continue the sub-tasks with a "resume" reply in their existing worktrees. The user had stopped them before.'
  const lines = replies.map(({ subTaskId, kind, text }) => `<reply sub-task="${subTaskId}" kind="${kind}">${text}</reply>`)
  return [
    continuation,
    mode,
    ...(state.stoppedSubTasks?.length ? [stopped] : []),
    ...(state.deletedSubTasks?.length ? [deleted] : []),
    ...(replies.length < sent.length ? [clarifyAgain] : []),
    ...(replies.some(({ kind }) => kind === 'resume') ? [resumed] : []),
    ...(replies.length ? [`User replies:\n${lines.join('\n')}`] : []),
  ].join('\n\n')
}

const baseArguments = (dir) => [
  '--print',
  '--output-format', 'stream-json',
  '--verbose',
  '--permission-mode', 'auto',
  '--permission-prompts', 'none',
  '--add-dir', dir,
]

const buildArguments = (taskDir, state) => [
  ...baseArguments(taskDir),
  '--append-system-prompt', systemPrompt(taskDir, state),
  ...(state.sessionId ? ['--resume', state.sessionId] : []),
]

function failureReason({ code, signal, spawnError, result, stderr }) {
  if (spawnError) return `Cannot start claude: ${spawnError.message}`
  if (result?.is_error) return result.result || result.errors?.join('\n') || result.subtype
  if (code !== 0) return stderr.trim() || `claude exited with ${signal ?? `code ${code}`}`
  if (!result) return 'claude exited without a result'
  return null
}

function runClaude(dir, { args, cwd, message, onSession, onToolResult, onStop, onClose }) {
  const log = fs.createWriteStream(path.join(dir, 'agent.log'), { flags: 'a' })
  const child = spawn('claude', args, { cwd, env: childEnvironment() })
  const run = { child, stopped: false, onStop }
  runs.set(dir, run)

  let result = null
  let stderr = ''
  let spawnError = null

  child.on('error', (error) => { spawnError = error })
  child.stdin.on('error', () => {})
  child.stdin.end(message)
  child.stderr.on('data', (chunk) => {
    stderr = (stderr + chunk).slice(-2000)
    log.write(chunk)
  })
  readline.createInterface({ input: child.stdout }).on('line', (line) => {
    log.write(line + '\n')
    const event = parseEvent(line)
    if (!event) return
    if (event.type === 'system' && event.subtype === 'init') onSession?.(event.session_id)
    if (event.type === 'user') onToolResult?.()
    if (event.type === 'result') result = event
  })

  child.on('close', (code, signal) => {
    runs.delete(dir)
    log.end()
    const error = run.stopped ? null : failureReason({ code, signal, spawnError, result, stderr })
    onClose({ stopped: run.stopped, error })
  })
}

function tryRecordNewSubTasks(taskDir, knownIds) {
  try {
    recordNewSubTasks(taskDir, knownIds)
  } catch (error) {
    console.error(`Cannot record new sub-tasks of ${taskDir}: ${error.message}`)
  }
}

// The stop reason `restart` starts the agent again as soon as the stopped process has exited, `sub-task-deletion` once the
// files of the sub-task are removed after that.
function restartIfStopping(taskDir) {
  if (readState(taskDir).stopReason === 'user') updateState(taskDir, { stopReason: 'restart' })
}

function recordStop(taskDir, reason) {
  if (['user', 'app-quit'].includes(readState(taskDir).stopReason)) return
  if (!['restart', 'sub-task-deletion'].includes(reason)) recordEvent(taskDir, { kind: 'run-stopped', reason })
  updateState(taskDir, { stopReason: reason })
}

function startAgent(taskDir) {
  if (isRunning(taskDir)) {
    restartIfStopping(taskDir)
    return
  }

  if (readState(taskDir).branchFinalized) return
  try {
    prepareTaskBranch(taskDir)
  } catch (error) {
    updateState(taskDir, { status: 'failed', error: error.message })
    return
  }
  const knownIds = listSubTaskIds(taskDir)
  const { sessionId, stopReason } = readState(taskDir)
  if (stopReason === 'crash') recordEvent(taskDir, { kind: 'run-stopped', reason: 'crash' })
  recordChanges(taskDir)
  const stoppedSubTasks = stillStopped(taskDir)
  recordEvent(taskDir, { kind: 'run-started', resumed: Boolean(sessionId), stoppedSubTasks })

  const state = updateState(taskDir, ({ replies }) => ({
    status: 'running',
    error: null,
    stopReason: null,
    replies: moveReplies(replies, 'queued', 'sent'),
    stoppedSubTasks,
  }))

  runClaude(taskDir, {
    args: buildArguments(taskDir, state),
    cwd: sourceDirOf(taskDir),
    message: buildMessage(taskDir, state),
    onSession: (sessionId) => updateState(taskDir, { sessionId }),
    onToolResult: () => {
      tryRecordNewSubTasks(taskDir, knownIds)
      recordChanges(taskDir)
    },
    onStop: (reason) => recordStop(taskDir, reason),
    onClose: ({ stopped, error }) => {
      tryRecordNewSubTasks(taskDir, knownIds)
      recordChanges(taskDir)
      if (!stopped) recordEvent(taskDir, error ? { kind: 'run-failed', error } : { kind: 'run-finished' })
      const clean = !stopped && !error
      updateState(taskDir, ({ replies }) => ({
        status: stopped ? 'interrupted' : error ? 'failed' : 'idle',
        error,
        replies: moveReplies(replies, 'sent', clean ? 'handled' : 'queued'),
      }))
      const { replies, stopReason } = readState(taskDir)
      const hasNewReplies = replies.some(({ status }) => status === 'queued')
      if ((clean && hasNewReplies) || stopReason === 'restart') startAgent(taskDir)
      else if (clean) finishTaskBranch(taskDir)
    },
  })
}

const clarifyProjectMessage = (projectDir, sourceDir) =>
  [
    `/clarify ${sourceDir}`,
    `Write the spec to ${specOf(projectDir)}`,
    'If the directory has no implementation yet, only a brief of what to build, such as a README, notes or a PDF, also ' +
      `write ${newProjectFileOf(projectDir)} as {"description": "...", "files": ["..."]}. ` +
      '`description`: first line "Implement <project name>", then what to build in a few sentences. ' +
      '`files`: paths of the brief files relative to the directory. Otherwise do not write this file.',
  ].join('\n\n')

const refreshProjectMessage = (projectDir, sourceDir, spec, tasks) =>
  [
    `/clarify refresh of the project spec ${spec}`,
    `Project directory: ${sourceDir}`,
    tasks.length
      ? `Finished task specs to fold in, oldest first:\n${tasks.map(({ id, spec: taskSpec }) => `- task:${id} ${taskSpec}`).join('\n')}`
      : 'No finished tasks to fold in: only check the spec against the current code.',
    `Write the spec to ${specOf(projectDir)}`,
  ].join('\n\n')

function startNewProject(projectDir) {
  const taskDir = createNewProjectTask(path.dirname(projectDir), projectDir)
  if (taskDir) startAgent(taskDir)
}

// With a spec the run refreshes it from the tasks finished since the last run. Tasks that finish meanwhile wait for the next.
function clarifyProject(projectDir) {
  if (isRunning(projectDir)) return
  const { spec, tasksToFold } = readProject(projectDir)
  const { path: sourceDir } = updateState(projectDir, { specStatus: 'running', specError: null })
  runClaude(projectDir, {
    args: baseArguments(projectDir),
    cwd: sourceDir,
    message: spec ? refreshProjectMessage(projectDir, sourceDir, spec, tasksToFold) : clarifyProjectMessage(projectDir, sourceDir),
    onClose: ({ stopped, error }) => {
      updateState(projectDir, { specStatus: stopped ? 'interrupted' : error ? 'failed' : 'idle', specError: error })
      if (stopped || error) return
      recordFoldedTasks(projectDir, tasksToFold.map(({ id }) => id))
      try {
        startNewProject(projectDir)
      } catch (newProjectError) {
        updateState(projectDir, { specError: `Cannot create the task of the new project: ${newProjectError.message}` })
      }
    },
  })
}

function stopAgent(taskDir, reason = 'user') {
  const run = runs.get(taskDir)
  if (!run) return
  run.stopped = true
  run.onStop?.(reason)
  run.child.kill('SIGTERM')
}

function stopTask(taskDir) {
  if (!isRunning(taskDir)) return
  markAllStopped(taskDir)
  stopAgent(taskDir)
}

function stopSubTask(taskDir, subTaskId) {
  const { status, stopReason, subTasks } = readTask(taskDir)
  if (!isRunning(taskDir) || status !== 'running' || stopReason) throw new Error('Task is not running')
  const subTask = subTasks.find(({ id }) => id === subTaskId)
  if (!subTask) throw new Error(`Unknown sub-task: ${subTaskId}`)
  if (subTask.state !== 'in_progress' || subTask.stopped) throw new Error('Sub-task is not in progress')
  markStopped(taskDir, [subTaskId])
  recordEvent(taskDir, { kind: 'sub-task-stopped', subTaskId, title: subTask.title })
  stopAgent(taskDir, hasWorkLeft(taskDir) ? 'restart' : 'user')
}

function resumeTask(taskDir) {
  resumeAllStopped(taskDir)
  startAgent(taskDir)
}

const stopAllAgents = () => [...runs.keys()].forEach((dir) => stopAgent(dir, 'app-quit'))

const stopAndWait = (dir, reason) =>
  new Promise((resolve) => {
    runs.get(dir).child.once('close', resolve)
    stopAgent(dir, reason)
  })

// An agent writes state files when it exits and may be started again right then.
async function stopAgentsAndWait(isAffected, reason) {
  const runningDirs = () => [...runs.keys()].filter(isAffected)
  while (runningDirs().length) await Promise.all(runningDirs().map((dir) => stopAndWait(dir, reason)))
}

async function deleteProject(projectsDir, projectDir) {
  const directory = deletableProjectDir(projectsDir, projectDir)
  await stopAgentsAndWait((dir) => path.resolve(dir) === directory || projectDirOf(dir) === directory)
  removeProject(projectsDir, directory)
}

async function deleteTask(projectsDir, taskDir) {
  const directory = deletableTaskDir(projectsDir, taskDir)
  await stopAgentsAndWait((dir) => path.resolve(dir) === directory)
  removeTask(projectsDir, directory)
}

// The stop reason changes if the user stops the task or closes the app meanwhile, then the agent must not continue.
async function deleteSubTask(projectsDir, taskDir, subTaskId) {
  deletableSubTask(projectsDir, taskDir, subTaskId)
  await stopAgentsAndWait((dir) => path.resolve(dir) === path.resolve(taskDir), 'sub-task-deletion')
  try {
    recordChanges(taskDir)
    removeSubTask(projectsDir, taskDir, subTaskId)
    recordChanges(taskDir)
    if (readState(taskDir).status === 'idle') finishTaskBranch(taskDir)
  } finally {
    if (readState(taskDir).stopReason === 'sub-task-deletion') startAgent(taskDir)
  }
}

module.exports = {
  clarifyProject,
  deleteProject,
  deleteSubTask,
  deleteTask,
  isRunning,
  resumeTask,
  startAgent,
  stopAgent,
  stopAllAgents,
  stopSubTask,
  stopTask,
}
