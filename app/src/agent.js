const { spawn } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const readline = require('node:readline')
const { childEnvironment } = require('./environment')
const { recordChanges, recordEvent } = require('./events')
const { switchBranch } = require('./git')
const { parseEvent } = require('./log')
const {
  attachmentPaths,
  listSubTaskIds,
  moveReplies,
  readState,
  recordNewSubTasks,
  sourceDirOf,
  specOf,
  startDecisions,
  updateState,
} = require('./store')

const ORCHESTRATOR_PROMPT = fs.readFileSync(path.join(__dirname, 'orchestrator.md'), 'utf8')

const runs = new Map()

const isRunning = (taskDir) => runs.has(taskDir)
const isProjectRunning = (projectDir) =>
  [...runs.keys()].some((dir) => dir === projectDir || dir.startsWith(projectDir + path.sep))
const activityOf = (taskDir) => runs.get(taskDir)?.activity ?? null

function systemPrompt(taskDir, state) {
  const values = { SOURCE_DIR: sourceDirOf(taskDir), TASK_DIR: taskDir, TASK_ID: state.id }
  return ORCHESTRATOR_PROMPT.replace(/{{(\w+)}}/g, (_, name) => values[name])
}

function describeMode({ auto, replies }) {
  const decisions = [...startDecisions(replies)]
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
  const lines = replies.map(({ subTaskId, kind, text }) => `<reply sub-task="${subTaskId}" kind="${kind}">${text}</reply>`)
  return [
    continuation,
    mode,
    ...(replies.length < sent.length ? [clarifyAgain] : []),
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

function describeActivity(event) {
  if (event.type !== 'assistant') return null
  const block = event.message?.content?.findLast(({ type }) => type === 'text' || type === 'tool_use')
  if (!block) return null
  if (block.type === 'text') return block.text.trim().split('\n')[0]
  return [block.name, block.input?.description ?? block.input?.file_path].filter(Boolean).join(': ')
}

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
  const run = { child, activity: 'Starting', stopped: false, onStop }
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
    run.activity = describeActivity(event) || run.activity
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

function startAgent(taskDir) {
  if (isRunning(taskDir)) return

  const knownIds = listSubTaskIds(taskDir)
  const { sessionId, stopReason } = readState(taskDir)
  if (stopReason === 'crash') recordEvent(taskDir, { kind: 'run-stopped', reason: 'crash' })
  recordChanges(taskDir)
  recordEvent(taskDir, { kind: 'run-started', resumed: Boolean(sessionId) })

  const state = updateState(taskDir, ({ replies }) => ({
    status: 'running',
    error: null,
    stopReason: null,
    replies: moveReplies(replies, 'queued', 'sent'),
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
    onStop: (stopReason) => {
      if (!readState(taskDir).stopReason) recordEvent(taskDir, { kind: 'run-stopped', reason: stopReason })
      updateState(taskDir, { stopReason })
    },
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
      const hasNewReplies = readState(taskDir).replies.some(({ status }) => status === 'queued')
      if (clean && hasNewReplies) startAgent(taskDir)
    },
  })
}

function clarifyProject(projectDir) {
  if (isRunning(projectDir)) return
  const { path: sourceDir } = updateState(projectDir, { specStatus: 'running', specError: null })
  runClaude(projectDir, {
    args: baseArguments(projectDir),
    cwd: sourceDir,
    message: `/clarify ${sourceDir}\n\nWrite the spec to ${specOf(projectDir)}`,
    onClose: ({ stopped, error }) =>
      updateState(projectDir, { specStatus: stopped ? 'interrupted' : error ? 'failed' : 'idle', specError: error }),
  })
}

async function switchProjectBranch(projectDir, name) {
  if (isProjectRunning(projectDir)) throw new Error('Cannot switch branch while an agent of this project is running')
  await switchBranch(readState(projectDir).path, name)
}

function stopAgent(taskDir, reason = 'user') {
  const run = runs.get(taskDir)
  if (!run) return
  run.stopped = true
  run.onStop?.(reason)
  run.child.kill('SIGTERM')
}

const stopAllAgents = () => [...runs.keys()].forEach((dir) => stopAgent(dir, 'app-quit'))

module.exports = { activityOf, clarifyProject, isRunning, startAgent, stopAgent, stopAllAgents, switchProjectBranch }
