const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const store = require('../src/store')

let projectsDir
let sourceDir

beforeEach(() => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-store-'))
  projectsDir = path.join(root, 'projects')
  sourceDir = path.join(root, 'source')
  fs.mkdirSync(sourceDir)
})

const createTask = (input) => store.createTask(projectsDir, { description: 'Echo service!\nIn Go', sourceDir, ...input })

function writeSubTask(taskDir, slug, content) {
  const text = typeof content === 'string' ? content : JSON.stringify(content)
  fs.writeFileSync(path.join(taskDir, `sub-task-${slug}.json`), text)
}

test('no projects directory means no projects', () => {
  assert.deepEqual(store.listProjects(projectsDir), [])
})

test('creates a task with readable id in the project of its path', () => {
  const taskDir = store.createTask(projectsDir, { description: 'Echo service!\nIn Go', sourceDir }, new Date('2026-01-02T03:04:05Z'))
  const [project] = store.listProjects(projectsDir)
  assert.equal(project.path, fs.realpathSync(sourceDir))
  assert.match(path.basename(project.dir), /^source-[0-9a-f]{8}$/)
  assert.equal(taskDir, path.join(project.dir, 'tasks/20260102-030405-echo-service'))
  const [task] = project.tasks
  assert.equal(task.dir, taskDir)
  assert.equal(task.title, 'Echo service!')
  assert.equal(task.description, 'Echo service!\nIn Go')
  assert.equal(task.status, 'idle')
  assert.equal(store.sourceDirOf(taskDir), project.path)
})

test('short name saved by the agent replaces the title, but not the state', () => {
  const taskDir = createTask()
  const titleWith = (content) => {
    fs.writeFileSync(path.join(taskDir, 'title.txt'), content)
    return store.readTask(taskDir).title
  }
  assert.equal(store.readTask(taskDir).title, 'Echo service!')
  assert.equal(titleWith('Add echo service\n'), 'Add echo service')
  assert.equal(store.listProjects(projectsDir)[0].tasks[0].title, 'Add echo service')
  assert.equal(titleWith(''), 'Echo service!')
  assert.equal(titleWith(' \n\n'), 'Echo service!')
  assert.equal(titleWith('\n  Add echo service \r\nMore text\n'), 'Add echo service')
  assert.equal(titleWith('x'.repeat(100)), 'x'.repeat(80))
  assert.equal(store.readState(taskDir).title, 'Echo service!')
})

test('different spellings of a path are one project', () => {
  const link = path.join(path.dirname(sourceDir), 'link')
  fs.symlinkSync(sourceDir, link)
  createTask({ description: 'a' })
  createTask({ description: 'b', sourceDir: `${sourceDir}/` })
  createTask({ description: 'c', sourceDir: link })
  const projects = store.listProjects(projectsDir)
  assert.equal(projects.length, 1)
  assert.equal(projects[0].tasks.length, 3)
})

test('same directory name in different places means different projects, last used first', () => {
  const other = path.join(path.dirname(sourceDir), 'nested/source')
  fs.mkdirSync(other, { recursive: true })
  const create = (directory, time) =>
    store.createTask(projectsDir, { description: 'x', sourceDir: directory }, new Date(time))
  const paths = () => store.listProjects(projectsDir).map((project) => project.path)
  create(sourceDir, '2026-01-01')
  create(other, '2026-01-02')
  assert.deepEqual(paths(), [other, sourceDir].map((directory) => fs.realpathSync(directory)))
  create(sourceDir, '2026-01-03')
  assert.deepEqual(paths(), [sourceDir, other].map((directory) => fs.realpathSync(directory)))
})

test('new task keeps the project state', () => {
  createTask({ description: 'a' })
  store.updateState(store.listProjects(projectsDir)[0].dir, { collapsed: true })
  createTask({ description: 'b' })
  assert.equal(store.listProjects(projectsDir)[0].collapsed, true)
})

test('settings have defaults and survive partial updates', () => {
  const clarityHome = path.join(path.dirname(sourceDir), 'home')
  assert.deepEqual(store.readSettings(clarityHome), {
    auto: true,
    hideCompleted: false,
    showSubTaskDetails: true,
    hideEmptyColumns: true,
    columnWidths: { board: 46, brief: 33, log: 21 },
  })
  store.updateSettings(clarityHome, { auto: false })
  store.updateSettings(clarityHome, { hideCompleted: true })
  store.updateSettings(clarityHome, { showSubTaskDetails: false })
  store.updateSettings(clarityHome, { hideEmptyColumns: false })
  store.updateSettings(clarityHome, { columnWidths: { board: 20, brief: 59, log: 21 } })
  assert.deepEqual(store.readSettings(clarityHome), {
    auto: false,
    hideCompleted: true,
    showSubTaskDetails: false,
    hideEmptyColumns: false,
    columnWidths: { board: 20, brief: 59, log: 21 },
  })
})

test('rejects invalid input', () => {
  assert.throws(() => createTask({ description: ' ' }), /Description is empty/)
  assert.throws(() => createTask({ sourceDir: 'relative' }), /absolute/)
  assert.throws(() => createTask({ sourceDir: '/no/such/dir' }), /Not a directory/)
  assert.deepEqual(store.listProjects(projectsDir), [])
})

test('sorts sub-tasks by priority and reports broken files', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'second', { state: 'todo', priority: 2 })
  writeSubTask(taskDir, 'first', { state: 'done', priority: 1 })
  writeSubTask(taskDir, 'broken', '{')
  writeSubTask(taskDir, 'odd', { state: 'paused' })
  const task = store.readTask(taskDir)
  assert.deepEqual(task.subTasks.map((subTask) => subTask.id), ['first', 'second'])
  assert.equal(task.problems.length, 2)
  assert.match(task.problems.join(), /sub-task-odd.json: unknown state "paused"/)
})

test('keeps only known complexity levels', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo', priority: 1, complexity: 'hard' })
  writeSubTask(taskDir, 'b', { state: 'todo', priority: 2, complexity: 'extreme' })
  writeSubTask(taskDir, 'c', { state: 'todo', priority: 3 })
  const task = store.readTask(taskDir)
  assert.deepEqual(task.subTasks.map(({ complexity }) => complexity), ['hard', null, null])
  assert.deepEqual(task.problems, [])
})

test('accepts only the reply that the sub-task waits for', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'clarify' })
  const reply = (kind, text) => store.addReply(taskDir, { subTaskId: 'a', kind, text })
  assert.throws(() => reply('approve'), /does not need/)
  assert.throws(() => reply('answer', ' '), /empty/)
  assert.throws(() => store.addReply(taskDir, { subTaskId: 'b', kind: 'answer', text: 'x' }), /Unknown/)
  reply('answer', 'yes')
  assert.equal(store.readTask(taskDir).subTasks[0].replyPending, true)
  assert.equal(store.readState(taskDir).replies[0].start, true)
  assert.throws(() => reply('answer', 'again'), /not processed/)
})

test('start is accepted only in todo and needs no text', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo' })
  writeSubTask(taskDir, 'b', { state: 'done' })
  const start = (subTaskId) => store.addReply(taskDir, { subTaskId, kind: 'start' })
  start('a')
  assert.throws(() => start('b'), /does not need/)
  assert.deepEqual(store.readState(taskDir).replies.map(({ subTaskId }) => subTaskId), ['a'])
})

test('start all requests every todo once and switches to auto', () => {
  const taskDir = createTask({ auto: false })
  assert.equal(store.readState(taskDir).auto, false)
  writeSubTask(taskDir, 'a', { state: 'todo' })
  writeSubTask(taskDir, 'b', { state: 'todo' })
  writeSubTask(taskDir, 'c', { state: 'clarify' })
  store.addReply(taskDir, { subTaskId: 'a', kind: 'start' })
  store.startAll(taskDir)
  const { auto, replies } = store.readState(taskDir)
  assert.equal(auto, true)
  assert.deepEqual(replies.map(({ subTaskId, kind }) => [subTaskId, kind]), [['a', 'start'], ['b', 'start']])
})

test('clarify again is queued once and only for a task with todo or clarify', () => {
  const taskDir = createTask({ auto: false })
  const queue = () => store.readState(taskDir).replies.map(({ kind, status }) => [kind, status])
  assert.throws(() => store.requestClarification(taskDir), /No sub-task to clarify again/)
  for (const state of ['in_progress', 'review', 'waiting', 'done']) writeSubTask(taskDir, state, { state })
  assert.throws(() => store.requestClarification(taskDir), /No sub-task to clarify again/)
  assert.deepEqual(queue(), [])

  for (const state of ['todo', 'clarify']) {
    store.updateState(taskDir, { replies: [] })
    writeSubTask(taskDir, 'a', { state })
    store.requestClarification(taskDir)
    store.requestClarification(taskDir)
    assert.deepEqual(queue(), [['clarify-again', 'queued']])
  }

  const { replyPending, started } = store.readTask(taskDir).subTasks.find(({ id }) => id === 'a')
  assert.deepEqual({ replyPending, started }, { replyPending: false, started: false })
  assert.equal(store.startDecisions(store.readState(taskDir).replies).size, 0)

  store.updateState(taskDir, ({ replies }) => ({ replies: store.moveReplies(replies, 'queued', 'handled') }))
  store.requestClarification(taskDir)
  assert.deepEqual(queue(), [['clarify-again', 'handled'], ['clarify-again', 'queued']])
})

test('last decision of the user overrides the task mode', () => {
  const started = (auto, replies) => {
    const taskDir = createTask({ description: `x${Math.random()}`, auto })
    writeSubTask(taskDir, 'a', { state: 'todo' })
    store.updateState(taskDir, { replies: replies.map((reply) => ({ subTaskId: 'a', status: 'handled', ...reply })) })
    return store.readTask(taskDir).subTasks[0].started
  }
  const doIt = { kind: 'answer', start: true }
  const later = { kind: 'answer', start: false }
  assert.equal(started(true, []), true)
  assert.equal(started(false, []), false)
  assert.equal(started(false, [{ kind: 'answer' }]), false)
  assert.equal(started(false, [doIt]), true)
  assert.equal(started(true, [later]), false)
  assert.equal(started(true, [later, { kind: 'start' }]), true)
  assert.equal(started(false, [{ kind: 'start' }, later]), false)
  assert.equal(started(false, [{ kind: 'start' }, { kind: 'changes' }]), true)
})

test('sent reply is pending until the agent updates the sub-task', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'clarify' })
  const setReply = (status, at) =>
    store.updateState(taskDir, { replies: [{ subTaskId: 'a', kind: 'answer', text: 'x', at, status }] })
  const pending = () => store.readTask(taskDir).subTasks[0].replyPending
  setReply('sent', Date.now() + 1000)
  assert.equal(pending(), true)
  setReply('sent', Date.now() - 60000)
  assert.equal(pending(), false)
  setReply('handled', Date.now() + 1000)
  assert.equal(pending(), false)
})

test('records the creation time of new sub-tasks once, also of a file that is not valid yet', () => {
  const taskDir = createTask()
  const setModified = (slug, time) => fs.utimesSync(path.join(taskDir, `sub-task-${slug}.json`), time, time)
  const times = () =>
    Object.fromEntries(store.readTask(taskDir).subTasks.map(({ id, createdAt, updatedAt }) => [id, [createdAt, updatedAt]]))
  const [first, second] = [new Date('2026-01-02T03:04:05Z'), new Date('2026-01-03T03:04:05Z')]

  writeSubTask(taskDir, 'old', { state: 'todo', createdAt: 1 })
  setModified('old', first)
  const knownIds = store.listSubTaskIds(taskDir)
  writeSubTask(taskDir, 'constructor', '{')
  setModified('constructor', first)
  store.recordNewSubTasks(taskDir, knownIds)
  writeSubTask(taskDir, 'constructor', { state: 'todo', createdAt: 1 })
  setModified('constructor', second)
  const recorded = fs.statSync(path.join(taskDir, 'state.json')).ino
  store.recordNewSubTasks(taskDir, knownIds)

  assert.deepEqual(times(), { old: [null, +first], constructor: [+first, +second] })
  assert.equal(fs.statSync(path.join(taskDir, 'state.json')).ino, recorded)
})

test('sub-task without a recorded creation time has none', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'constructor', { state: 'todo', createdAt: 1 })
  assert.equal(store.readTask(taskDir).subTasks[0].createdAt, null)
})

test('recovers tasks that were running when the app died', () => {
  const taskDir = createTask()
  store.updateState(taskDir, { status: 'running', replies: [{ subTaskId: 'a', status: 'sent' }] })
  store.recoverInterrupted(projectsDir)
  const { status, replies, stopReason } = store.readState(taskDir)
  assert.equal(status, 'interrupted')
  assert.equal(stopReason, 'crash')
  assert.equal(replies[0].status, 'queued')
})

test('returns tasks to resume: stopped by app quit or crash, not by the user', () => {
  const quit = createTask({ description: 'quit' })
  const crashed = createTask({ description: 'crashed' })
  const stoppedByUser = createTask({ description: 'stoppedByUser' })
  const legacy = createTask({ description: 'legacy' })
  store.updateState(quit, { status: 'running', stopReason: 'app-quit' })
  store.updateState(crashed, { status: 'running' })
  store.updateState(stoppedByUser, { status: 'interrupted', stopReason: 'user' })
  store.updateState(legacy, { status: 'interrupted' })
  const resumed = store.recoverInterrupted(projectsDir)
  assert.deepEqual(resumed.sort(), [quit, crashed].sort())
  assert.equal(store.readState(quit).stopReason, 'app-quit')
})

test('creates a project without tasks and finds its brief', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  assert.equal(store.createProject(projectsDir, `${sourceDir}/`), projectDir)
  const project = () => store.listProjects(projectsDir)[0]
  assert.equal(project().path, fs.realpathSync(sourceDir))
  assert.deepEqual(project().tasks, [])
  assert.equal(project().brief, null)
  assert.equal(store.readBrief(projectDir), null)
  fs.writeFileSync(store.briefOf(projectDir), '# Brief')
  assert.equal(project().brief, store.briefOf(projectDir))
  assert.equal(store.readBrief(projectDir), '# Brief')
  assert.throws(() => store.createProject(projectsDir, 'relative'), /absolute/)
})

test('recovers project briefs that were running when the app died', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  store.updateState(projectDir, { briefStatus: 'running' })
  store.recoverInterrupted(projectsDir)
  assert.equal(store.readState(projectDir).briefStatus, 'interrupted')
})
