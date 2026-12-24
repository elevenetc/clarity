const { spawn } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const readline = require('node:readline')
const { moveReplies, readState, sourceDirOf, startDecisions, updateState } = require('./store')

const ORCHESTRATOR_PROMPT = fs.readFileSync(path.join(__dirname, 'orchestrator.md'), 'utf8')

// Apps started from Finder do not inherit the shell PATH.
const FALLBACK_PATHS = [path.join(os.homedir(), '.local/bin'), '/opt/homebrew/bin', '/usr/local/bin']

const runs = new Map()

const isRunning = (taskDir) => runs.has(taskDir)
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

function buildMessage(state) {
  const mode = describeMode(state)
  if (!state.sessionId) return `Work on this task from phase 1.\n\n${mode}\n\n<task>\n${state.description}\n</task>`
  const replies = state.replies.filter(({ status }) => status === 'sent')
  const continuation =
    'Continue the task. The previous run may have been interrupted: compare the sub-task files with the actual git state first.'
  if (!replies.length) return `${continuation}\n\n${mode}`
  const lines = replies.map(({ subTaskId, kind, text }) => `<reply sub-task="${subTaskId}" kind="${kind}">${text}</reply>`)
  return `${continuation}\n\n${mode}\n\nUser replies:\n${lines.join('\n')}`
}

function buildArguments(taskDir, state) {
  return [
    '--print',
    '--output-format', 'stream-json',
    '--verbose',
    '--permission-mode', 'auto',
    '--permission-prompts', 'none',
    '--add-dir', taskDir,
    '--append-system-prompt', systemPrompt(taskDir, state),
    ...(state.sessionId ? ['--resume', state.sessionId] : []),
  ]
}

function describeActivity(event) {
  if (event.type !== 'assistant') return null
  const block = event.message?.content?.findLast(({ type }) => type === 'text' || type === 'tool_use')
  if (!block) return null
  if (block.type === 'text') return block.text.trim().split('\n')[0]
  return [block.name, block.input?.description ?? block.input?.file_path].filter(Boolean).join(': ')
}

function parseEvent(line) {
  try {
    return JSON.parse(line)
  } catch {
    return null
  }
}

function failureReason({ code, signal, spawnError, result, stderr }) {
  if (spawnError) return `Cannot start claude: ${spawnError.message}`
  if (result?.is_error) return result.result || result.errors?.join('\n') || result.subtype
  if (code !== 0) return stderr.trim() || `claude exited with ${signal ?? `code ${code}`}`
  if (!result) return 'claude exited without a result'
  return null
}

function startAgent(taskDir) {
  if (isRunning(taskDir)) return

  const state = updateState(taskDir, ({ replies }) => ({
    status: 'running',
    error: null,
    replies: moveReplies(replies, 'queued', 'sent'),
  }))

  const log = fs.createWriteStream(path.join(taskDir, 'agent.log'), { flags: 'a' })
  const child = spawn('claude', buildArguments(taskDir, state), {
    cwd: sourceDirOf(taskDir),
    env: { ...process.env, PATH: [process.env.PATH, ...FALLBACK_PATHS].join(path.delimiter) },
  })
  const run = { child, activity: 'Starting', stopped: false }
  runs.set(taskDir, run)

  let result = null
  let stderr = ''
  let spawnError = null

  child.on('error', (error) => { spawnError = error })
  child.stdin.on('error', () => {})
  child.stdin.end(buildMessage(state))
  child.stderr.on('data', (chunk) => {
    stderr = (stderr + chunk).slice(-2000)
    log.write(chunk)
  })
  readline.createInterface({ input: child.stdout }).on('line', (line) => {
    log.write(line + '\n')
    const event = parseEvent(line)
    if (!event) return
    if (event.type === 'system' && event.subtype === 'init') {
      updateState(taskDir, { sessionId: event.session_id })
    }
    if (event.type === 'result') result = event
    run.activity = describeActivity(event) || run.activity
  })

  child.on('close', (code, signal) => {
    runs.delete(taskDir)
    log.end()
    const error = run.stopped ? null : failureReason({ code, signal, spawnError, result, stderr })
    const clean = !run.stopped && !error
    updateState(taskDir, ({ replies }) => ({
      status: run.stopped ? 'interrupted' : error ? 'failed' : 'idle',
      error,
      replies: moveReplies(replies, 'sent', clean ? 'handled' : 'queued'),
    }))
    const hasNewReplies = readState(taskDir).replies.some(({ status }) => status === 'queued')
    if (clean && hasNewReplies) startAgent(taskDir)
  })
}

function stopAgent(taskDir) {
  const run = runs.get(taskDir)
  if (!run) return
  run.stopped = true
  run.child.kill('SIGTERM')
}

const stopAllAgents = () => [...runs.keys()].forEach(stopAgent)

module.exports = { activityOf, isRunning, startAgent, stopAgent, stopAllAgents }
