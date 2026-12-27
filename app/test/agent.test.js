const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const {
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
} = require('../src/agent')
const { readTaskEvents } = require('../src/events')
const store = require('../src/store')

const originalPath = process.env.PATH
let root
let taskDir

beforeEach(() => {
  root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-agent-'))
  taskDir = store.createTask(path.join(root, 'projects'), { description: 'Echo service', sourceDir: root })
})

function fakeClaude(body) {
  const bin = path.join(root, 'bin')
  fs.mkdirSync(bin, { recursive: true })
  const script = `#!${process.execPath}
const fs = require('node:fs')
const emit = (event) => console.log(JSON.stringify(event))
const input = fs.readFileSync(0, 'utf8')
const calls = ${JSON.stringify(path.join(root, 'calls.jsonl'))}
fs.appendFileSync(calls, JSON.stringify({ args: process.argv.slice(2), cwd: process.cwd(), input }) + '\\n')
emit({ type: 'system', subtype: 'init', session_id: 'session-1' })
${body}`
  fs.writeFileSync(path.join(bin, 'claude'), script, { mode: 0o755 })
  process.env.PATH = [bin, originalPath].join(path.delimiter)
}

const calls = () =>
  fs.readFileSync(path.join(root, 'calls.jsonl'), 'utf8').trim().split('\n').map((line) => JSON.parse(line))

async function until(condition) {
  const deadline = Date.now() + 10000
  while (!condition()) {
    if (Date.now() > deadline) throw new Error('Timed out')
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
}

const finished = () => until(() => !isRunning(taskDir))
const state = () => store.readState(taskDir)
const success = `emit({ type: 'result', subtype: 'success', is_error: false, result: 'ok' })`

function addAnswer(text) {
  const file = path.join(taskDir, 'sub-task-a.json')
  if (!fs.existsSync(file)) fs.writeFileSync(file, JSON.stringify({ state: 'clarify' }))
  store.addReply(taskDir, { subTaskId: 'a', kind: 'answer', text })
}

test('first run starts a session, the next one resumes it with replies', async () => {
  fakeClaude(success)
  startAgent(taskDir)
  assert.equal(state().status, 'running')
  await finished()
  assert.equal(state().status, 'idle')
  assert.equal(state().sessionId, 'session-1')

  addAnswer('Use port 8080')
  startAgent(taskDir)
  await finished()

  const [first, second] = calls()
  assert.match(first.input, /Echo service/)
  assert.equal(first.cwd, fs.realpathSync(root))
  assert.ok(!first.args.includes('--resume'))
  const prompt = first.args[first.args.indexOf('--append-system-prompt') + 1]
  assert.ok(prompt.includes(taskDir))
  assert.doesNotMatch(prompt, /{{|undefined/)
  assert.equal(second.args[second.args.indexOf('--resume') + 1], 'session-1')
  assert.match(second.input, /<reply sub-task="a" kind="answer">Use port 8080<\/reply>/)
  assert.equal(state().replies[0].status, 'handled')
})

test('only the first message lists the attachments', async () => {
  const attachments = [{ name: 'my notes.txt', data: Buffer.from('notes') }, { name: 'image.png', data: Buffer.from('pixels') }]
  taskDir = store.createTask(path.join(root, 'projects'), { description: 'With files', sourceDir: root, attachments })
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  addAnswer('Yes')
  startAgent(taskDir)
  await finished()

  const [first, second] = calls()
  const directory = path.join(taskDir, 'attachments')
  const block = `<attachments>\n${directory}/my notes.txt\n${directory}/image.png\n</attachments>`
  assert.ok(first.input.endsWith(`<task>\nWith files\n</task>\n\n${block}`))
  assert.doesNotMatch(second.input, /attachments/)
})

test('message of a task without attachments does not mention them', async () => {
  store.updateState(taskDir, { attachments: undefined })
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  assert.ok(calls()[0].input.endsWith('<task>\nEcho service\n</task>'))
})

test('reply queued during a run is delivered right after it', async () => {
  fakeClaude(`setTimeout(() => { ${success} }, 300)`)
  startAgent(taskDir)
  addAnswer('Yes')
  await until(() => state().replies[0].status === 'handled')
  await finished()
  assert.equal(calls().length, 2)
  assert.match(calls()[1].input, />Yes</)
})

test('creation time of a sub-task is recorded during the run and survives rewrites and resumed runs', async () => {
  const file = path.join(taskDir, 'sub-task-a.json')
  const write = (state) => `
    fs.writeFileSync(${JSON.stringify(`${file}.new`)}, JSON.stringify({ state: '${state}' }))
    fs.renameSync(${JSON.stringify(`${file}.new`)}, ${JSON.stringify(file)})
    emit({ type: 'user' })`
  const subTask = (id) => store.readTask(taskDir).subTasks.find((subTask) => subTask.id === id)
  fs.writeFileSync(path.join(taskDir, 'sub-task-old.json'), JSON.stringify({ state: 'done' }))

  const before = Date.now()
  fakeClaude(`${write('todo')}
    const waiting = setInterval(() => {
      if (!fs.existsSync(${JSON.stringify(path.join(root, 'continue'))})) return
      clearInterval(waiting)
      ${write('in_progress')}
      ${success}
    }, 20)`)
  startAgent(taskDir)
  await until(() => subTask('a')?.createdAt)
  assert.ok(isRunning(taskDir))
  const { createdAt, updatedAt } = subTask('a')
  assert.ok(createdAt >= before - 1000 && createdAt <= Date.now())
  fs.writeFileSync(path.join(root, 'continue'), '')
  await finished()
  assert.equal(subTask('a').state, 'in_progress')
  assert.equal(subTask('a').createdAt, createdAt)
  assert.ok(subTask('a').updatedAt > updatedAt)

  fakeClaude(`${write('done')}
    ${success}`)
  startAgent(taskDir)
  await finished()
  assert.equal(subTask('a').state, 'done')
  assert.equal(subTask('a').createdAt, createdAt)
  assert.equal(subTask('old').createdAt, null)
})

test('sub-task written after the last event is recorded when the run ends', async () => {
  fakeClaude(`${success}
    fs.writeFileSync(${JSON.stringify(path.join(taskDir, 'sub-task-a.json'))}, JSON.stringify({ state: 'todo' }))`)
  startAgent(taskDir)
  await finished()
  const [{ createdAt, updatedAt }] = store.readTask(taskDir).subTasks
  assert.equal(createdAt, updatedAt)
})

test('failure to record sub-tasks does not break the run', async (context) => {
  const log = context.mock.method(console, 'error', () => {})
  fakeClaude(`fs.symlinkSync('missing', ${JSON.stringify(path.join(taskDir, 'sub-task-a.json'))})
    ${success}`)
  startAgent(taskDir)
  await finished()
  assert.equal(state().status, 'idle')
  assert.ok(log.mock.callCount() > 0)
})

test('failed run keeps the reason and returns replies to the queue', async () => {
  fakeClaude(`console.error('boom'); process.exitCode = 3`)
  addAnswer('Yes')
  startAgent(taskDir)
  await finished()
  assert.equal(state().status, 'failed')
  assert.equal(state().error, 'boom')
  assert.equal(state().replies[0].status, 'queued')
  assert.equal(calls().length, 1)
})

test('clarify again is delivered to the resumed session, alone or with replies', async () => {
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  const run = async () => {
    startAgent(taskDir)
    await finished()
    return calls().at(-1)
  }
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'clarify' }))

  store.requestClarification(taskDir)
  const alone = await run()
  assert.equal(alone.args[alone.args.indexOf('--resume') + 1], 'session-1')
  assert.match(alone.input, /follow "Clarify again"/)
  assert.doesNotMatch(alone.input, /undefined|<reply|User replies/)
  assert.equal(state().replies[0].status, 'handled')

  store.requestClarification(taskDir)
  addAnswer('Use port 8080')
  const { input } = await run()
  assert.match(input, /follow "Clarify again"/)
  assert.equal(input.match(/<reply /g).length, 1)
  assert.match(input, /<reply sub-task="a" kind="answer">Use port 8080<\/reply>/)
  assert.doesNotMatch(input, /undefined/)

  assert.doesNotMatch((await run()).input, /Clarify again/)
})

test('clarify again stays queued after a failed run and is delivered by the next one', async () => {
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'todo' }))
  store.requestClarification(taskDir)
  fakeClaude(`console.error('boom'); process.exitCode = 3`)
  startAgent(taskDir)
  await finished()
  assert.equal(state().status, 'failed')
  assert.deepEqual(state().replies.map(({ kind, status }) => [kind, status]), [['clarify-again', 'queued']])
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  assert.match(calls().at(-1).input, /follow "Clarify again"/)
  assert.equal(state().replies[0].status, 'handled')
})

test('error result is a failure even with a clean exit', async () => {
  fakeClaude(`emit({ type: 'result', subtype: 'success', is_error: true, result: 'Usage limit' })`)
  startAgent(taskDir)
  await finished()
  assert.equal(state().status, 'failed')
  assert.equal(state().error, 'Usage limit')
})

test('missing source directory is a failure', async () => {
  fakeClaude(success)
  store.updateState(path.resolve(taskDir, '../..'), { path: path.join(root, 'gone') })
  startAgent(taskDir)
  await finished()
  assert.equal(state().status, 'failed')
  assert.match(state().error, /Cannot start claude/)
})

test('stopped run is interrupted, not failed', async () => {
  fakeClaude('setInterval(() => {}, 1000)')
  startAgent(taskDir)
  await until(() => state().sessionId)
  stopAgent(taskDir)
  await finished()
  assert.equal(state().status, 'interrupted')
  assert.equal(state().error, null)
  assert.equal(state().stopReason, 'user')
})

test('app quit records the stop reason before the agent exits', async () => {
  fakeClaude('setInterval(() => {}, 1000)')
  startAgent(taskDir)
  await until(() => state().sessionId)
  stopAllAgents()
  assert.equal(state().stopReason, 'app-quit')
  await finished()
  assert.equal(state().status, 'interrupted')
  startAgent(taskDir)
  assert.equal(state().stopReason, null)
  stopAgent(taskDir)
  await finished()
})

test('every message states what may be implemented', async () => {
  fakeClaude(success)
  const run = async () => {
    startAgent(taskDir)
    await finished()
    return calls().at(-1).input
  }
  assert.match(await run(), /Mode: auto/)
  store.updateState(taskDir, { auto: undefined })
  assert.match(await run(), /Mode: auto/)
  store.updateState(taskDir, { auto: false })
  assert.match(await run(), /Mode: manual. No sub-task is started/)

  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'todo' }))
  store.addReply(taskDir, { subTaskId: 'a', kind: 'start' })
  assert.match(await run(), /only the started sub-tasks: a\./)
  assert.match(await run(), /only the started sub-tasks: a\./)
})

test('answered sub-task waits in todo for a start, in manual mode', async () => {
  fakeClaude(success)
  store.updateState(taskDir, { auto: false })
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'clarify' }))
  store.addReply(taskDir, { subTaskId: 'a', kind: 'answer', text: 'x', start: true })
  startAgent(taskDir)
  await finished()
  assert.match(calls().at(-1).input, /No sub-task is started: do not implement anything\./)
})

test('answered sub-task waits in todo for a start, in auto mode', async () => {
  fakeClaude(success)
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'clarify' }))
  store.addReply(taskDir, { subTaskId: 'a', kind: 'answer', text: 'x' })
  startAgent(taskDir)
  await finished()
  assert.match(calls().at(-1).input, /Implement all sub-tasks except: a\. Leave these in todo\./)
})

const taskEvents = () => readTaskEvents(taskDir).map(({ at, ...event }) => event)
const kinds = () => taskEvents().map(({ kind }) => kind)
const toolResult = `emit({ type: 'user', message: { content: [{ type: 'tool_result', content: 'ok' }] } })`
const writeInTask = (name, text) =>
  `fs.writeFileSync(${JSON.stringify(path.join(taskDir, name))}, ${JSON.stringify(text)})`

test('run records its start, the changes behind each tool result and its end', async () => {
  const todo = JSON.stringify({ title: 'Add echo', state: 'todo' })
  const done = JSON.stringify({ title: 'Add echo', state: 'done' })
  fakeClaude(`
${writeInTask('spec.json', '{}')}
${toolResult}
setTimeout(() => { ${writeInTask('sub-task-echo.json', todo)}; ${toolResult} }, 300)
setTimeout(() => { ${writeInTask('sub-task-echo.json', done)}; ${success} }, 1000)`)
  startAgent(taskDir)
  await until(() => kinds().includes('sub-task'))
  assert.ok(isRunning(taskDir))
  await finished()
  const subTask = { kind: 'sub-task', subTaskId: 'echo', title: 'Add echo' }
  assert.deepEqual(taskEvents(), [
    { kind: 'created' },
    { kind: 'run-started', resumed: false, stoppedSubTasks: [] },
    { kind: 'spec', change: 'written' },
    { ...subTask, from: null, to: 'todo' },
    { ...subTask, from: 'todo', to: 'done' },
    { kind: 'all-done' },
    { kind: 'run-finished' },
  ])
})

test('run that rechecks the spec on request records it', async () => {
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  const yesterday = Date.now() / 1000 - 86400
  fs.writeFileSync(store.specOf(taskDir), '{}')
  fs.utimesSync(store.specOf(taskDir), yesterday, yesterday)
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'todo' }))
  store.requestClarification(taskDir)
  fakeClaude(`${writeInTask('spec.json', '{"title": "v2"}')}\n${success}`)
  startAgent(taskDir)
  await finished()
  const specEvents = taskEvents().filter(({ kind }) => kind === 'spec')
  assert.deepEqual(specEvents.map(({ change }) => change), ['written', 'rechecked'])
})

const systemPromptOf = ({ args }) => args[args.indexOf('--append-system-prompt') + 1]

test('agent gets spec.json as the spec, or the spec.md of a task from before it', async () => {
  fakeClaude(success)
  startAgent(taskDir)
  await finished()
  fs.writeFileSync(path.join(taskDir, 'spec.md'), '# Echo service')
  startAgent(taskDir)
  await finished()
  const [first, second] = calls().map(systemPromptOf)
  assert.ok(first.includes(`Spec: \`${store.specOf(taskDir)}\``))
  assert.ok(second.includes(`Spec: \`${path.join(taskDir, 'spec.md')}\``))
  assert.ok(!second.includes('{{SPEC}}'))
})

test('changes made between runs are recorded before the next start', async () => {
  fakeClaude(success)
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'todo' }))
  startAgent(taskDir)
  assert.deepEqual(kinds(), ['created', 'sub-task', 'run-started'])
  await finished()
})

test('run restarted for a queued reply finishes in the log before the next one starts', async () => {
  fakeClaude(`setTimeout(() => { ${success} }, 300)`)
  startAgent(taskDir)
  addAnswer('Yes')
  await until(() => state().replies[0].status === 'handled')
  await finished()
  const runEvents = taskEvents().filter(({ kind }) => kind.startsWith('run-'))
  assert.deepEqual(runEvents, [
    { kind: 'run-started', resumed: false, stoppedSubTasks: [] },
    { kind: 'run-finished' },
    { kind: 'run-started', resumed: true, stoppedSubTasks: [] },
    { kind: 'run-finished' },
  ])
})

test('failed run records the error', async () => {
  fakeClaude(`console.error('boom'); process.exitCode = 3`)
  startAgent(taskDir)
  await finished()
  assert.deepEqual(taskEvents().at(-1), { kind: 'run-failed', error: 'boom' })
})

test('stopped run records the reason once, before the agent exits', async () => {
  fakeClaude('setInterval(() => {}, 1000)')
  for (const [stop, reason] of [[() => stopAgent(taskDir), 'user'], [stopAllAgents, 'app-quit']]) {
    startAgent(taskDir)
    stop()
    assert.deepEqual(taskEvents().at(-1), { kind: 'run-stopped', reason })
    stop()
    await finished()
    assert.deepEqual(taskEvents().slice(-2).map(({ kind }) => kind), ['run-started', 'run-stopped'])
  }
})

test('crash is recorded when the task is resumed', async () => {
  fakeClaude(success)
  store.updateState(taskDir, { status: 'running', sessionId: 'session-1' })
  store.recoverInterrupted(path.join(root, 'projects'))
  startAgent(taskDir)
  await finished()
  assert.deepEqual(taskEvents().slice(1), [
    { kind: 'run-stopped', reason: 'crash' },
    { kind: 'run-started', resumed: true, stoppedSubTasks: [] },
    { kind: 'run-finished' },
  ])
})

const slowToStop = `
process.on('SIGTERM', () => setTimeout(() => process.exit(143), 400))
setInterval(() => {}, 1000)`
const writeSubTask = (id, content) =>
  fs.writeFileSync(path.join(taskDir, `sub-task-${id}.json`), JSON.stringify({ title: id.toUpperCase(), ...content }))
const callCount = () => (fs.existsSync(path.join(root, 'calls.jsonl')) ? calls().length : 0)
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

async function startRun(body) {
  const before = callCount()
  fakeClaude(body)
  startAgent(taskDir)
  await until(() => callCount() > before && state().sessionId)
}

async function stopRun() {
  stopAgent(taskDir)
  await finished()
}

test('stopping a sub-task resumes the session for the others and holds the stopped one', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'in_progress' })
  await startRun(slowToStop)
  stopSubTask(taskDir, 'a')
  assert.equal(state().stopReason, 'restart')
  assert.throws(() => stopSubTask(taskDir, 'b'), /not running/)
  await until(() => callCount() === 2)
  assert.equal(state().status, 'running')
  assert.equal(state().stopReason, null)
  assert.deepEqual(store.readTask(taskDir).subTasks.map(({ stopped }) => stopped), [true, false])
  assert.throws(() => stopSubTask(taskDir, 'a'), /not in progress/)
  const { args, input } = calls()[1]
  assert.equal(args[args.indexOf('--resume') + 1], 'session-1')
  assert.match(input, /stopped these sub-tasks: a\. Do not work on them/)
  await stopRun()
  assert.deepEqual(taskEvents().slice(-4), [
    { kind: 'run-started', resumed: false, stoppedSubTasks: [] },
    { kind: 'sub-task-stopped', subTaskId: 'a', title: 'A' },
    { kind: 'run-started', resumed: true, stoppedSubTasks: ['a'] },
    { kind: 'run-stopped', reason: 'user' },
  ])
})

test('stopping the only sub-task that can move stops the task', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'todo', dependsOn: ['a'] })
  await startRun(slowToStop)
  stopSubTask(taskDir, 'a')
  await finished()
  await pause(200)
  assert.equal(callCount(), 1)
  assert.equal(state().status, 'interrupted')
  assert.equal(state().stopReason, 'user')
  assert.deepEqual(kinds().slice(-2), ['sub-task-stopped', 'run-stopped'])
})

test('only a sub-task in progress of a running task can be stopped', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'todo' })
  assert.throws(() => stopSubTask(taskDir, 'a'), /not running/)
  await startRun(slowToStop)
  assert.throws(() => stopSubTask(taskDir, 'b'), /not in progress/)
  assert.throws(() => stopSubTask(taskDir, 'c'), /Unknown/)
  assert.equal(state().stopReason, null)
  await stopRun()
})

test('after stopping all sub-tasks a single one can be resumed, or all with the task', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'in_progress' })
  await startRun(slowToStop)
  stopTask(taskDir)
  await finished()
  assert.deepEqual(state().stoppedSubTasks, ['a', 'b'])
  assert.equal(state().stopReason, 'user')
  assert.equal(callCount(), 1)

  fakeClaude(success)
  store.addReply(taskDir, { subTaskId: 'a', kind: 'resume' })
  startAgent(taskDir)
  await finished()
  assert.match(calls()[1].input, /stopped these sub-tasks: b\./)
  assert.match(calls()[1].input, /<reply sub-task="a" kind="resume"><\/reply>/)

  resumeTask(taskDir)
  await finished()
  assert.doesNotMatch(calls()[2].input, /stopped these sub-tasks|undefined/)
})

test('sub-task resumed while the agent works on others is continued after that run', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'in_progress' })
  store.markStopped(taskDir, ['a'])
  await startRun(`setTimeout(() => { ${success} }, 400)`)
  store.addReply(taskDir, { subTaskId: 'a', kind: 'resume' })
  startAgent(taskDir)
  assert.equal(state().stopReason, null)
  assert.equal(store.readTask(taskDir).subTasks[0].replyPending, true)
  await until(() => callCount() === 2)
  assert.match(calls()[1].input, /<reply sub-task="a" kind="resume">/)
  await finished()
})

test('resume while the agent is being stopped starts it again after the exit', async () => {
  writeSubTask('a', { state: 'in_progress' })
  await startRun(slowToStop)
  stopTask(taskDir)
  store.addReply(taskDir, { subTaskId: 'a', kind: 'resume' })
  startAgent(taskDir)
  assert.equal(callCount(), 1)
  await until(() => callCount() === 2)
  assert.deepEqual(state().stoppedSubTasks, [])
  await stopRun()
})

test('app quit cancels a restart and lets the task resume at the next start', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'in_progress' })
  await startRun(slowToStop)
  stopSubTask(taskDir, 'a')
  stopAllAgents()
  startAgent(taskDir)
  assert.equal(state().stopReason, 'app-quit')
  await finished()
  await pause(200)
  assert.equal(callCount(), 1)
  assert.equal(state().status, 'interrupted')
  assert.deepEqual(store.recoverInterrupted(path.join(root, 'projects')), [taskDir])
  assert.deepEqual(state().stoppedSubTasks, ['a'])
})

test('app quit right after a stop by the user does not resume the task at the next start', async () => {
  writeSubTask('a', { state: 'in_progress' })
  await startRun(slowToStop)
  stopTask(taskDir)
  stopAllAgents()
  await finished()
  assert.equal(state().stopReason, 'user')
  assert.deepEqual(store.recoverInterrupted(path.join(root, 'projects')), [])
})

test('project clarify runs the skill on the source directory and writes the spec to the project', async () => {
  const projectDir = path.resolve(taskDir, '../..')
  fakeClaude(success)
  clarifyProject(projectDir)
  assert.equal(store.readState(projectDir).specStatus, 'running')
  await until(() => !isRunning(projectDir))
  assert.equal(store.readState(projectDir).specStatus, 'idle')
  assert.equal(store.readState(projectDir).specError, null)
  const [call] = calls()
  assert.equal(call.cwd, fs.realpathSync(root))
  assert.equal(call.args[call.args.indexOf('--add-dir') + 1], projectDir)
  assert.ok(!call.args.includes('--append-system-prompt'))
  assert.ok(call.input.startsWith(`/clarify ${fs.realpathSync(root)}\n`))
  assert.ok(call.input.includes(store.specOf(projectDir)))
  assert.ok(!fs.existsSync(path.join(projectDir, 'events.jsonl')))
})

const writeNewProjectFile = `
const target = input.match(/write (\\S+new-project\\.json)/)[1]
fs.writeFileSync(target, JSON.stringify({ description: 'Implement my-service' }))
`

test('project clarify of a new project starts a manual task that only plans', async () => {
  const projectDir = path.resolve(taskDir, '../..')
  fakeClaude(writeNewProjectFile + success)
  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir) && store.readState(projectDir).newProjectTask)
  const newTaskDir = path.join(projectDir, 'tasks', store.readState(projectDir).newProjectTask)
  await until(() => calls().length === 2 && !isRunning(newTaskDir))

  assert.equal(store.readState(projectDir).specError, null)
  const [clarify, plan] = calls()
  assert.ok(clarify.input.includes(store.newProjectFileOf(projectDir)))
  assert.match(plan.input, /Mode: manual\. No sub-task is started/)
  assert.match(plan.input, /Implement my-service/)

  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir))
  await pause(200)
  assert.equal(calls().length, 3)
})

test('project clarify reports an invalid new project file', async () => {
  const projectDir = path.resolve(taskDir, '../..')
  fakeClaude(`fs.writeFileSync(${JSON.stringify(store.newProjectFileOf(projectDir))}, '{')\n${success}`)
  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir))
  assert.equal(store.readState(projectDir).specStatus, 'idle')
  assert.match(store.readState(projectDir).specError, /^Cannot create the task of the new project/)
})

test('failed project clarify keeps the reason', async () => {
  const projectDir = path.resolve(taskDir, '../..')
  fakeClaude(`console.error('boom'); process.exitCode = 3`)
  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir))
  assert.equal(store.readState(projectDir).specStatus, 'failed')
  assert.equal(store.readState(projectDir).specError, 'boom')
})

function finishTaskWithSpec() {
  fs.writeFileSync(path.join(taskDir, 'sub-task-a.json'), JSON.stringify({ state: 'done' }))
  fs.writeFileSync(store.specOf(taskDir), '{}')
}

test('project clarify with a spec refreshes it from finished tasks and records them once', async () => {
  const projectDir = store.projectDirOf(taskDir)
  fs.writeFileSync(store.specOf(projectDir), '{}')
  finishTaskWithSpec()
  fakeClaude(success)
  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir))
  assert.deepEqual(store.readState(projectDir).specTasks, [path.basename(taskDir)])

  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir))
  const [refresh, again] = calls()
  assert.ok(refresh.input.startsWith(`/clarify refresh of the project spec ${store.specOf(projectDir)}\n`))
  assert.ok(refresh.input.includes(`- task:${path.basename(taskDir)} ${store.specOf(taskDir)}`))
  assert.ok(refresh.input.includes(`Write the spec to ${store.specOf(projectDir)}`))
  assert.ok(!refresh.input.includes('new-project.json'))
  assert.match(again.input, /No finished tasks to fold in/)
})

test('failed project refresh folds in no task', async () => {
  const projectDir = store.projectDirOf(taskDir)
  fs.writeFileSync(path.join(projectDir, 'spec.md'), '# my-service')
  finishTaskWithSpec()
  fakeClaude(`console.error('boom'); process.exitCode = 3`)
  clarifyProject(projectDir)
  await until(() => !isRunning(projectDir))
  assert.ok(calls()[0].input.startsWith(`/clarify refresh of the project spec ${path.join(projectDir, 'spec.md')}\n`))
  assert.equal(store.readState(projectDir).specTasks, undefined)
  assert.equal(store.readProject(projectDir).tasksToFold.length, 1)
})

const projectsDir = () => path.join(root, 'projects')

test('deleting a project stops the agents of its task and its spec first', async () => {
  const projectDir = store.projectDirOf(taskDir)
  const otherSource = path.join(root, 'other')
  fs.mkdirSync(otherSource)
  const otherTaskDir = store.createTask(projectsDir(), { description: 'Other', sourceDir: otherSource })
  await startRun(slowToStop)
  clarifyProject(projectDir)
  startAgent(otherTaskDir)
  await until(() => callCount() === 3)

  const deletion = deleteProject(projectsDir(), projectDir)
  assert.ok(isRunning(taskDir) && isRunning(projectDir) && fs.existsSync(projectDir))
  await deletion
  assert.ok(!isRunning(taskDir) && !isRunning(projectDir) && !fs.existsSync(projectDir))
  assert.ok(isRunning(otherTaskDir) && fs.existsSync(otherSource))
  await pause(200)
  assert.ok(!fs.existsSync(projectDir))
  stopAgent(otherTaskDir)
  await until(() => !isRunning(otherTaskDir))
})

test('deleting a project cancels a pending restart of its agent', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'in_progress' })
  await startRun(slowToStop)
  stopSubTask(taskDir, 'a')
  assert.equal(state().stopReason, 'restart')
  await deleteProject(projectsDir(), store.projectDirOf(taskDir))
  await pause(200)
  assert.equal(callCount(), 1)
  assert.ok(!isRunning(taskDir) && !fs.existsSync(taskDir))
})

test('agent restarted while its project is being deleted is stopped too', async () => {
  await startRun(slowToStop)
  const deletion = deleteProject(projectsDir(), store.projectDirOf(taskDir))
  startAgent(taskDir)
  assert.equal(state().stopReason, 'restart')
  await deletion
  await pause(200)
  assert.ok(!isRunning(taskDir) && !fs.existsSync(taskDir))
})

test('refused deletion of a project does not stop its agent', async () => {
  const worktree = path.join(taskDir, 'worktrees/a')
  fs.mkdirSync(worktree, { recursive: true })
  store.createProject(projectsDir(), worktree)
  await startRun(slowToStop)
  await assert.rejects(deleteProject(projectsDir(), store.projectDirOf(taskDir)), /contains the sources/)
  await assert.rejects(deleteProject(projectsDir(), taskDir), /Not a project directory/)
  await pause(600)
  assert.ok(isRunning(taskDir) && fs.existsSync(worktree))
  assert.equal(state().stopReason, null)
  await stopRun()
})

test('deleting a task stops only its agent first', async () => {
  const projectDir = store.projectDirOf(taskDir)
  const siblingDir = store.createTask(projectsDir(), { description: 'Sibling', sourceDir: root })
  await startRun(slowToStop)
  clarifyProject(projectDir)
  startAgent(siblingDir)
  await until(() => callCount() === 3)

  const deletion = deleteTask(projectsDir(), taskDir)
  assert.ok(isRunning(taskDir) && fs.existsSync(taskDir))
  await deletion
  assert.ok(!isRunning(taskDir) && !fs.existsSync(taskDir))
  await pause(600)
  assert.ok(!fs.existsSync(taskDir))
  assert.ok(isRunning(siblingDir) && isRunning(projectDir) && fs.existsSync(siblingDir))
  assert.equal(store.readState(siblingDir).stopReason, null)
  stopAgent(siblingDir)
  stopAgent(projectDir)
  await until(() => !isRunning(siblingDir) && !isRunning(projectDir))
})

test('deleting a task cancels a pending restart of its agent', async () => {
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'in_progress' })
  await startRun(slowToStop)
  stopSubTask(taskDir, 'a')
  assert.equal(state().stopReason, 'restart')
  await deleteTask(projectsDir(), taskDir)
  await pause(200)
  assert.equal(callCount(), 1)
  assert.ok(!isRunning(taskDir) && !fs.existsSync(taskDir))
})

test('agent restarted while its task is being deleted is stopped too', async () => {
  await startRun(slowToStop)
  const deletion = deleteTask(projectsDir(), taskDir)
  startAgent(taskDir)
  assert.equal(state().stopReason, 'restart')
  await deletion
  await pause(200)
  assert.ok(!isRunning(taskDir) && !fs.existsSync(taskDir))
})

test('refused deletion of a task does not stop its agent', async () => {
  const worktree = path.join(taskDir, 'worktrees/a')
  fs.mkdirSync(worktree, { recursive: true })
  store.createProject(projectsDir(), worktree)
  await startRun(slowToStop)
  await assert.rejects(deleteTask(projectsDir(), taskDir), /contains the sources/)
  await assert.rejects(deleteTask(projectsDir(), store.projectDirOf(taskDir)), /Not a task directory/)
  await pause(600)
  assert.ok(isRunning(taskDir) && fs.existsSync(worktree))
  assert.equal(state().stopReason, null)
  await stopRun()
})

test('deleting a sub-task interrupts the agent, removes the files after its exit and continues with the others', async () => {
  const file = path.join(taskDir, 'sub-task-a.json')
  const worktree = path.join(taskDir, 'worktrees/a')
  fs.mkdirSync(worktree, { recursive: true })
  writeSubTask('a', { state: 'in_progress' })
  writeSubTask('b', { state: 'todo', dependsOn: ['a'] })
  await startRun(`
process.on('SIGTERM', () => setTimeout(() => {
  fs.writeFileSync(${JSON.stringify(file)}, JSON.stringify({ title: 'A', state: 'in_progress' }))
  process.exit(143)
}, 400))
setInterval(() => {}, 1000)`)
  const deletion = deleteSubTask(projectsDir(), taskDir, 'a')
  assert.equal(state().stopReason, 'sub-task-deletion')
  assert.ok(isRunning(taskDir) && fs.existsSync(file) && fs.existsSync(worktree))
  await deletion
  assert.ok(isRunning(taskDir) && !fs.existsSync(file) && !fs.existsSync(worktree))
  assert.equal(state().status, 'running')
  assert.equal(state().stopReason, null)
  await until(() => callCount() === 2)
  const { args, input } = calls()[1]
  assert.equal(args[args.indexOf('--resume') + 1], 'session-1')
  assert.match(input, /deleted these sub-tasks: a\. .* Do not create them again/)
  assert.deepEqual(store.readTask(taskDir).subTasks.map(({ id, dependsOn }) => [id, dependsOn]), [['b', []]])
  assert.deepEqual(taskEvents().slice(-2), [
    { kind: 'sub-task', subTaskId: 'a', title: 'A', from: 'in_progress', to: null },
    { kind: 'run-started', resumed: true, stoppedSubTasks: [] },
  ])
  await stopRun()
})

test('deleting a sub-task of a task that does not run only records it', async () => {
  fakeClaude(success)
  store.updateState(taskDir, { auto: false })
  for (const id of ['a', 'b']) {
    writeSubTask(id, { state: 'todo' })
    store.addReply(taskDir, { subTaskId: id, kind: 'start' })
  }
  startAgent(taskDir)
  await finished()
  await deleteSubTask(projectsDir(), taskDir, 'a')
  assert.ok(!isRunning(taskDir))
  assert.equal(callCount(), 1)
  assert.deepEqual(taskEvents().at(-1), { kind: 'sub-task', subTaskId: 'a', title: 'A', from: 'todo', to: null })

  for (const run of [1, 2]) {
    startAgent(taskDir)
    await finished()
    assert.match(calls()[run].input, /only the started sub-tasks: b\./)
    assert.match(calls()[run].input, /deleted these sub-tasks: a\./)
    assert.doesNotMatch(calls()[run].input, /<reply|undefined/)
  }
})

test('deleted sub-task that was not in the log yet is recorded with its removal', async () => {
  for (const id of ['a', 'b']) writeSubTask(id, { state: 'todo' })
  await deleteSubTask(projectsDir(), taskDir, 'a')
  const changes = taskEvents().filter(({ subTaskId }) => subTaskId === 'a')
  assert.deepEqual(changes.map(({ from, to }) => [from, to]), [[null, 'todo'], ['todo', null]])
})

test('deleted sub-task is not named as postponed', async () => {
  fakeClaude(success)
  for (const id of ['a', 'b']) writeSubTask(id, { state: 'clarify' })
  store.addReply(taskDir, { subTaskId: 'a', kind: 'answer', text: 'x' })
  startAgent(taskDir)
  await finished()
  await deleteSubTask(projectsDir(), taskDir, 'a')
  startAgent(taskDir)
  await finished()
  assert.match(calls()[1].input, /Mode: auto\. Implement all sub-tasks\.\n/)
})

test('deleting a sub-task while another one is being stopped starts the agent once', async () => {
  for (const id of ['a', 'b', 'c']) writeSubTask(id, { state: 'in_progress' })
  await startRun(slowToStop)
  stopSubTask(taskDir, 'a')
  assert.equal(state().stopReason, 'restart')
  await deleteSubTask(projectsDir(), taskDir, 'b')
  await until(() => callCount() === 2)
  assert.match(calls()[1].input, /stopped these sub-tasks: a\./)
  assert.match(calls()[1].input, /deleted these sub-tasks: b\./)
  await stopRun()
  assert.equal(callCount(), 2)
})

test('deleting a sub-task does not continue a task that is being stopped by the user or the app', async () => {
  for (const id of ['a', 'b', 'c']) writeSubTask(id, { state: 'in_progress' })
  await startRun(slowToStop)
  stopTask(taskDir)
  await deleteSubTask(projectsDir(), taskDir, 'a')
  assert.ok(!isRunning(taskDir))
  assert.equal(state().stopReason, 'user')
  assert.deepEqual(state().stoppedSubTasks, ['b', 'c'])

  await startRun(slowToStop)
  const deletion = deleteSubTask(projectsDir(), taskDir, 'b')
  stopAllAgents()
  await deletion
  assert.ok(!isRunning(taskDir))
  assert.equal(state().stopReason, 'app-quit')
  assert.equal(callCount(), 2)
})

test('refused deletion of a sub-task does not stop the agent, a failed one continues it', async () => {
  writeSubTask('a', { state: 'in_progress' })
  await startRun(slowToStop)
  await assert.rejects(deleteSubTask(projectsDir(), taskDir, 'a'), /only sub-task/)
  await assert.rejects(deleteSubTask(projectsDir(), taskDir, 'b'), /Unknown sub-task/)
  assert.equal(state().stopReason, null)

  writeSubTask('b', { state: 'todo' })
  const deletion = deleteSubTask(projectsDir(), taskDir, 'b')
  fs.rmSync(path.join(taskDir, 'sub-task-b.json'))
  await assert.rejects(deletion, /Unknown sub-task/)
  await until(() => callCount() === 2)
  assert.ok(isRunning(taskDir))
  assert.equal(state().stopReason, null)
  await stopRun()
})

test('the agent merges sub-tasks in the task worktree and leaves the final merge to the app', async () => {
  const { execFileSync } = require('node:child_process')
  const source = path.join(root, 'my-service')
  fs.mkdirSync(source)
  const git = (...args) => execFileSync('git', args, { cwd: source, encoding: 'utf8' }).trim()
  git('init', '-q', '-b', 'trunk')
  git('config', 'user.name', 'Test')
  git('config', 'user.email', 'test@example.com')
  git('config', 'commit.gpgSign', 'false')
  git('commit', '-qm', 'Initial', '--allow-empty')
  const initial = git('rev-parse', 'HEAD')
  taskDir = store.createTask(path.join(root, 'projects'), { description: 'Add echo', sourceDir: source, requireReview: true, featureBranch: true })
  fakeClaude(`
    fs.writeFileSync(${JSON.stringify(store.branchNameFile(taskDir))}, 'feature/add-echo')
    const tree = ${JSON.stringify(path.join(taskDir, 'task-worktree'))}
    const git = (...args) => require('node:child_process').execFileSync('git', args, { cwd: tree, encoding: 'utf8' }).trim()
    git('commit', '-qm', 'Add echo', '--allow-empty')
    fs.writeFileSync(${JSON.stringify(path.join(taskDir, 'sub-task-echo.json'))},
      JSON.stringify({ state: 'done', commits: [git('rev-parse', 'HEAD')] }))
    ${success}
  `)
  startAgent(taskDir)
  await finished()
  const task = store.readTask(taskDir)
  assert.equal(task.awaitingReview, true, task.error)
  assert.equal(task.taskBranch.target, 'trunk')
  assert.equal(git('rev-parse', 'HEAD'), initial)
  const [call] = calls()
  const prompt = call.args[call.args.indexOf('--append-system-prompt') + 1]
  assert.ok(prompt.includes(task.taskWorktreeDir))
  assert.ok(prompt.includes('clarity-task/' + task.id))
  assert.ok(prompt.includes(store.branchNameFile(taskDir)))
  assert.equal(task.taskBranch.name, 'feature/add-echo')
  assert.equal(git('-C', task.taskWorktreeDir, 'branch', '--show-current'), 'feature/add-echo')
  assert.match(prompt, /Never merge to trunk/)
})
