const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { after, before, beforeEach, test } = require('node:test')
const { startSidecar } = require('../src/sidecar')

let fakeBin
let root
let home
let sourceDir
const cores = []

before(() => {
  fakeBin = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-fake-'))
  execFileSync('go', ['build', '-o', path.join(fakeBin, 'claude'), './internal/fakeclaude'], {
    cwd: path.join(__dirname, '../../cli'),
    stdio: 'inherit',
  })
})

after(async () => {
  await Promise.all(cores.map((core) => core.close()))
  fs.rmSync(fakeBin, { recursive: true, force: true })
})

beforeEach(() => {
  root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-sidecar-')))
  home = path.join(root, 'home')
  sourceDir = path.join(root, 'my-service')
  fs.mkdirSync(sourceDir)
})

function start(steps = []) {
  const fake = path.join(root, 'fake')
  fs.mkdirSync(fake, { recursive: true })
  fs.writeFileSync(path.join(fake, 'script.json'), JSON.stringify({ steps }))
  const env = { ...process.env, FAKE_CLAUDE_DIR: fake, PATH: [fakeBin, process.env.PATH].join(path.delimiter) }
  const core = startSidecar({ home, env, log: () => {} })
  cores.push(core)
  return core
}

const success = { emit: { type: 'result', subtype: 'success', is_error: false, result: 'ok' } }
const readState = (dir) => JSON.parse(fs.readFileSync(path.join(dir, 'state.json'), 'utf8'))

async function until(condition) {
  const deadline = Date.now() + 10000
  while (!condition()) {
    if (Date.now() > deadline) throw new Error('Timed out')
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
}

test('channels return the values and errors of the core', async () => {
  const core = start()
  assert.deepEqual(await core.call('board'), [])
  await core.call('update-settings', { hideCompleted: true })
  assert.equal((await core.call('settings')).hideCompleted, true)
  await assert.rejects(core.call('create-task', { description: ' ', sourceDir }), /Description is empty/)
  await assert.rejects(core.call('no-such-channel'), /Unknown method/)
})

test('the trace of a task has a lane for each sub-task', async () => {
  const core = start()
  const taskDir = await core.call('create-task', { description: 'Echo service', sourceDir, draft: true })
  fs.writeFileSync(path.join(taskDir, 'sub-task-echo.json'), JSON.stringify({ title: 'Add echo', state: 'todo' }))
  const trace = await core.call('read-trace', taskDir)
  assert.deepEqual(trace.spans.map(({ id }) => id), ['task', 'planner', 'worker:echo'])
  assert.equal(trace.spans.find(({ id }) => id === 'worker:echo').attrs.title, 'Add echo')
})

test('pasted files reach the core as their bytes', async () => {
  const core = start()
  const data = new Uint8Array(Buffer.from('pixels\u0000'))
  const taskDir = await core.call('create-task', {
    description: 'Echo service', sourceDir, draft: true, attachments: [{ name: 'image.png', data }],
  })
  const file = await core.call('attachment-path', taskDir, 'image.png')
  assert.deepEqual(fs.readFileSync(file), Buffer.from(data))
  const [project] = await core.call('board')
  assert.equal(project.tasks[0].status, 'draft')
})

test('a new task runs its agent, closing the core stops it until the next start', async () => {
  const core = start([{ hang: true }])
  const taskDir = await core.call('create-task', { description: 'Echo service', sourceDir })
  await until(() => readState(taskDir).sessionId)
  await core.close()
  assert.equal(readState(taskDir).status, 'interrupted')
  assert.equal(readState(taskDir).stopReason, 'app-quit')
  await assert.rejects(core.call('board'), /stopped/)

  start([success])
  await until(() => readState(taskDir).status === 'idle')
})
