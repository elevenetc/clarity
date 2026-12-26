const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const { readTaskEvents, recordChanges, recordEvent } = require('../src/events')
const store = require('../src/store')

const CREATED_AT = Date.parse('2026-01-02T03:04:05Z')
let taskDir

beforeEach(() => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-events-'))
  const input = { description: 'Echo service', sourceDir: root }
  taskDir = store.createTask(path.join(root, 'projects'), input, new Date(CREATED_AT))
})

const eventsFile = () => path.join(taskDir, 'events.jsonl')
const subTaskFile = (slug) => path.join(taskDir, `sub-task-${slug}.json`)

function writeAt(file, text, at) {
  fs.writeFileSync(file, text)
  fs.utimesSync(file, at / 1000, at / 1000)
}

const writeSubTask = (slug, state, at = CREATED_AT + 1000) =>
  writeAt(subTaskFile(slug), JSON.stringify({ title: `Add ${slug}`, state }), at)
const writeSpec = (at) => writeAt(store.specOf(taskDir), '{"title": "Echo service"}', at)

const eventsOf = (kind) => readTaskEvents(taskDir).filter((event) => event.kind === kind)
const transitions = () => eventsOf('sub-task').map(({ subTaskId, from, to }) => [subTaskId, from, to])
const specChanges = () => eventsOf('spec').map(({ change }) => change)

test('task without recorded events has its creation and replies', () => {
  const [at, later] = [CREATED_AT + 2000, CREATED_AT + 3000]
  writeSubTask('echo', 'clarify')
  store.addReply(taskDir, { subTaskId: 'echo', kind: 'answer', text: 'Use port 8080' }, at)
  store.requestClarification(taskDir, later)
  assert.deepEqual(readTaskEvents(taskDir), [
    { at: CREATED_AT, kind: 'created' },
    { at, kind: 'reply', reply: 'answer', subTaskId: 'echo', text: 'Use port 8080' },
    { at: later, kind: 'reply', reply: 'clarify-again', subTaskId: undefined, text: undefined },
  ])
  assert.ok(!fs.existsSync(eventsFile()))
})

test('events are sorted by time, events of the same time keep their order', () => {
  recordEvent(taskDir, { at: CREATED_AT + 2000, kind: 'run-finished' })
  recordEvent(taskDir, { at: CREATED_AT + 1000, kind: 'run-started', resumed: false })
  recordEvent(taskDir, { at: CREATED_AT + 2000, kind: 'run-started', resumed: true })
  const kinds = readTaskEvents(taskDir).map(({ kind }) => kind)
  assert.deepEqual(kinds, ['created', 'run-started', 'run-finished', 'run-started'])
})

test('broken lines are skipped', () => {
  recordEvent(taskDir, { kind: 'run-started', resumed: false })
  fs.appendFileSync(eventsFile(), '{"at": 1, "ki\nnull\n{}\n\n')
  recordEvent(taskDir, { kind: 'run-finished' })
  assert.deepEqual(readTaskEvents(taskDir).map(({ kind }) => kind), ['created', 'run-started', 'run-finished'])
})

test('sub-task is recorded when added, moved and removed, with the time of its file', () => {
  writeSubTask('echo', 'todo', CREATED_AT + 1000)
  recordChanges(taskDir)
  writeSubTask('echo', 'in_progress', CREATED_AT + 2000)
  recordChanges(taskDir)
  writeSubTask('echo', 'in_progress', CREATED_AT + 3000)
  recordChanges(taskDir)
  fs.rmSync(subTaskFile('echo'))
  recordChanges(taskDir)
  recordChanges(taskDir)

  const common = { kind: 'sub-task', subTaskId: 'echo', title: 'Add echo' }
  const [added, moved, removed, ...rest] = eventsOf('sub-task')
  assert.deepEqual(added, { at: CREATED_AT + 1000, ...common, from: null, to: 'todo' })
  assert.deepEqual(moved, { at: CREATED_AT + 2000, ...common, from: 'todo', to: 'in_progress' })
  assert.deepEqual({ ...removed, at: 0 }, { at: 0, ...common, from: 'in_progress', to: null })
  assert.deepEqual(rest, [])
})

test('last known state follows the order of recording, not the time of the file', () => {
  writeSubTask('echo', 'todo', CREATED_AT + 2000)
  recordChanges(taskDir)
  writeSubTask('echo', 'done', CREATED_AT + 1000)
  recordChanges(taskDir)
  recordChanges(taskDir)
  assert.equal(eventsOf('sub-task').length, 2)
})

test('invalid sub-task file is ignored until it is valid', () => {
  writeSubTask('echo', 'todo', CREATED_AT + 1000)
  recordChanges(taskDir)
  fs.writeFileSync(subTaskFile('echo'), '{"state": "do')
  recordChanges(taskDir)
  assert.deepEqual(transitions(), [['echo', null, 'todo']])
  writeSubTask('echo', 'done', CREATED_AT + 2000)
  recordChanges(taskDir)
  assert.deepEqual(transitions(), [['echo', null, 'todo'], ['echo', 'todo', 'done']])
})

test('all done is recorded once, after the last sub-task, and again after new work', () => {
  recordChanges(taskDir)
  writeSubTask('echo', 'done', CREATED_AT + 1000)
  writeSubTask('health', 'todo', CREATED_AT + 1000)
  recordChanges(taskDir)
  assert.equal(eventsOf('all-done').length, 0)

  writeSubTask('health', 'done', CREATED_AT + 2000)
  recordChanges(taskDir)
  recordChanges(taskDir)
  assert.deepEqual(readTaskEvents(taskDir).at(-1), { at: CREATED_AT + 2000, kind: 'all-done' })
  assert.equal(eventsOf('all-done').length, 1)

  fs.rmSync(subTaskFile('health'))
  recordChanges(taskDir)
  assert.equal(eventsOf('all-done').length, 1)

  writeSubTask('metrics', 'todo', CREATED_AT + 3000)
  recordChanges(taskDir)
  writeSubTask('metrics', 'done', CREATED_AT + 4000)
  recordChanges(taskDir)
  assert.equal(eventsOf('all-done').length, 2)
})

test('all done waits for invalid sub-task files', () => {
  writeSubTask('echo', 'done')
  fs.writeFileSync(subTaskFile('health'), '{')
  recordChanges(taskDir)
  assert.equal(eventsOf('all-done').length, 0)
  writeSubTask('health', 'done')
  recordChanges(taskDir)
  assert.equal(eventsOf('all-done').length, 1)
})

test('removing the last unfinished sub-task makes all done', () => {
  writeSubTask('echo', 'done')
  writeSubTask('health', 'todo')
  recordChanges(taskDir)
  fs.rmSync(subTaskFile('health'))
  recordChanges(taskDir)
  assert.equal(readTaskEvents(taskDir).at(-1).kind, 'all-done')
})

test('spec is recorded at first sight, then at most once per run', () => {
  const start = (at) => recordEvent(taskDir, { at, kind: 'run-started', resumed: true })
  writeSpec(CREATED_AT + 1000)
  recordChanges(taskDir)
  assert.deepEqual(eventsOf('spec'), [{ at: CREATED_AT + 1000, kind: 'spec', change: 'written' }])

  start(CREATED_AT + 2000)
  recordChanges(taskDir)
  assert.deepEqual(specChanges(), ['written'])
  for (const at of [CREATED_AT + 3000, CREATED_AT + 4000]) {
    writeSpec(at)
    recordChanges(taskDir)
  }
  assert.deepEqual(eventsOf('spec').slice(1), [{ at: CREATED_AT + 3000, kind: 'spec', change: 'updated' }])

  start(CREATED_AT + 5000)
  recordChanges(taskDir)
  writeSpec(CREATED_AT + 6000)
  recordChanges(taskDir)
  assert.deepEqual(specChanges(), ['written', 'updated', 'updated'])
})

test('spec written in the current run is not reported as updated in it', () => {
  recordEvent(taskDir, { at: CREATED_AT + 1000, kind: 'run-started', resumed: false })
  for (const at of [CREATED_AT + 2000, CREATED_AT + 3000]) {
    writeSpec(at)
    recordChanges(taskDir)
  }
  assert.deepEqual(specChanges(), ['written'])
})

test('spec is rechecked only while a request to clarify again is being processed', () => {
  const runWith = (status, at) => {
    store.updateState(taskDir, { replies: [{ kind: 'clarify-again', at, status }] })
    recordEvent(taskDir, { at, kind: 'run-started', resumed: true })
    writeSpec(at + 1000)
    recordChanges(taskDir)
  }
  writeSpec(CREATED_AT + 1000)
  recordChanges(taskDir)
  runWith('sent', CREATED_AT + 2000)
  runWith('handled', CREATED_AT + 4000)
  runWith('queued', CREATED_AT + 6000)
  assert.deepEqual(specChanges(), ['written', 'rechecked', 'updated', 'updated'])
})

test('Markdown spec of a task from before spec.json is recorded too', () => {
  writeAt(path.join(taskDir, 'spec.md'), '# Echo service', CREATED_AT + 1000)
  recordChanges(taskDir)
  assert.deepEqual(specChanges(), ['written'])
})
