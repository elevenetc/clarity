const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const { recordEvent } = require('../src/events')
const { readResults, readSubTaskDuration, readTaskResults, spentMs } = require('../src/result')
const store = require('../src/store')

const UNKNOWN_HASH = '1'.repeat(40)
let projectsDir
let sourceDir
let taskDir

beforeEach(() => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-result-'))
  sourceDir = path.join(root, 'my-service')
  fs.mkdirSync(sourceDir)
  projectsDir = path.join(root, 'projects')
  taskDir = store.createTask(projectsDir, { description: 'Echo service', sourceDir }, new Date(0))
})

const git = (...args) => execFileSync('git', args, { cwd: sourceDir, encoding: 'utf8' }).trim()

function initRepository() {
  git('init', '--quiet')
  git('config', 'user.name', 'Test')
  git('config', 'user.email', 'test@example.com')
  git('config', 'commit.gpgSign', 'false')
}

function commit(subject, files) {
  Object.entries(files).forEach(([name, content]) => fs.writeFileSync(path.join(sourceDir, name), content))
  git('add', '.')
  git('commit', '--quiet', '-m', subject)
  return git('rev-parse', 'HEAD')
}

const writeSubTask = (slug, content, dir = taskDir) =>
  fs.writeFileSync(path.join(dir, `sub-task-${slug}.json`), JSON.stringify(content))

const createOtherTask = () => store.createTask(projectsDir, { description: 'Add docs', sourceDir }, new Date(1000))

const writeCost = (dir, cost) =>
  fs.writeFileSync(path.join(dir, 'agent.log'), JSON.stringify({ type: 'result', session_id: 'session-1', total_cost_usd: cost }) + '\n')

async function commitsOf(commits) {
  writeSubTask('echo', { state: 'done', commits })
  return (await readResults(taskDir))[0].commits
}

const notFound = (hash) => ({ hash, subject: null, added: null, removed: null })

test('only done sub-tasks have results, in the order of the board', async () => {
  writeSubTask('echo', { title: 'Add echo', state: 'done', priority: 2, note: 'Echo works' })
  writeSubTask('init', { state: 'done', priority: 1, commits: 'none' })
  writeSubTask('docs', { title: 'Add docs', state: 'in_progress', priority: 3 })
  assert.deepEqual(await readResults(taskDir), [
    { id: 'init', title: null, note: null, commits: [], spentMs: null, startedAt: null, endedAt: null },
    { id: 'echo', title: 'Add echo', note: 'Echo works', commits: [], spentMs: null, startedAt: null, endedAt: null },
  ])
})

test('commits have their subject and changed lines, in the recorded order', async () => {
  initRepository()
  const first = commit('Add echo: "a | b"', { 'echo.txt': 'one\ntwo\n', 'my notes.txt': 'three\n' })
  const second = commit('Change echo', { 'echo.txt': 'one\n2\n3\n' })
  assert.deepEqual(await commitsOf([first, second]), [
    { hash: first, subject: 'Add echo: "a | b"', added: 3, removed: 0 },
    { hash: second, subject: 'Change echo', added: 2, removed: 1 },
  ])
})

test('each sub-task gets its own commits', async () => {
  initRepository()
  writeSubTask('a', { state: 'done', commits: [commit('Add a', { a: 'a\n' })] })
  writeSubTask('b', { state: 'done', commits: [commit('Add b', { b: 'b\n' })] })
  const subjects = (await readResults(taskDir)).map(({ commits }) => commits.map(({ subject }) => subject))
  assert.deepEqual(subjects, [['Add a'], ['Add b']])
})

test('binary files and empty commits count no lines', async () => {
  initRepository()
  const binary = commit('Add image', { 'image.png': Buffer.from([0, 1, 2, 0]), 'image.txt': 'image\n' })
  git('commit', '--quiet', '--allow-empty', '-m', 'Trigger build')
  const empty = git('rev-parse', 'HEAD')
  const counts = (await commitsOf([binary, empty])).map(({ added, removed }) => [added, removed])
  assert.deepEqual(counts, [[1, 0], [0, 0]])
})

test('unknown commit does not hide the known ones', async () => {
  initRepository()
  const known = commit('Add echo', { 'echo.txt': 'one\n' })
  const commits = await commitsOf([UNKNOWN_HASH, known])
  assert.deepEqual(commits, [notFound(UNKNOWN_HASH), { hash: known, subject: 'Add echo', added: 1, removed: 0 }])
  assert.deepEqual(await commitsOf([UNKNOWN_HASH]), [notFound(UNKNOWN_HASH)])
})

test('anything but a hash is ignored', async () => {
  initRepository()
  commit('Add echo', { 'echo.txt': 'one\n' })
  const output = path.join(sourceDir, 'output')
  assert.deepEqual(await commitsOf([`--output=${output}`, 'HEAD', '', `${UNKNOWN_HASH}\n--all`, null, 7]), [])
  assert.ok(!fs.existsSync(output))
})

test('git settings of the user do not change the result', async () => {
  initRepository()
  const hash = commit('Add echo', { 'echo.txt': 'one\n' })
  const settings = { 'log.showSignature': true, 'log.showRoot': false, 'diff.external': 'false', 'color.ui': 'always' }
  Object.entries(settings).forEach(([name, value]) => git('config', name, String(value)))
  assert.deepEqual(await commitsOf([hash]), [{ hash, subject: 'Add echo', added: 1, removed: 0 }])
})

test('source directory without git or without existence keeps the hashes', async () => {
  assert.deepEqual(await commitsOf([UNKNOWN_HASH]), [notFound(UNKNOWN_HASH)])
  fs.rmSync(sourceDir, { recursive: true })
  assert.deepEqual(await commitsOf([UNKNOWN_HASH]), [notFound(UNKNOWN_HASH)])
})

const started = (at, stoppedSubTasks) => ({ at, kind: 'run-started', stoppedSubTasks })
const finished = (at) => ({ at, kind: 'run-finished' })
const stopped = (at, reason) => ({ at, kind: 'run-stopped', reason })
const moved = (at, to, subTaskId = 'echo') => ({ at, kind: 'sub-task', subTaskId, to })
const subTaskStopped = (at, subTaskId = 'echo') => ({ at, kind: 'sub-task-stopped', subTaskId })

const SPENT_TIMES = {
  'never in progress': [[started(0), moved(10, 'todo'), moved(20, 'done'), finished(30)], null],
  'one round, with events of others in between': [
    [started(0), moved(10, 'in_progress'), moved(15, 'in_progress', 'docs'), moved(20, 'done', 'docs'), moved(40, 'done'), finished(99)],
    30,
  ],
  'several rounds': [
    [started(0), moved(10, 'in_progress'), moved(20, 'review'), finished(30), started(100), moved(110, 'in_progress'), moved(115, 'done')],
    15,
  ],
  'idle time between runs': [
    [started(0), moved(10, 'in_progress'), finished(20), started(100), { at: 105, kind: 'run-failed' }, started(200), moved(201, 'done')],
    16,
  ],
  'stopped by the user or by closing the app': [
    [started(0), moved(10, 'in_progress'), stopped(20, 'user'), started(100), stopped(107, 'app-quit'), started(200), moved(201, 'done')],
    18,
  ],
  'stopped sub-task while others continue': [
    [started(0), moved(10, 'in_progress'), subTaskStopped(20), started(25, ['echo']), finished(80), started(100, []), moved(103, 'done')],
    13,
  ],
  'another sub-task stopped': [
    [started(0), moved(10, 'in_progress'), subTaskStopped(20, 'docs'), started(25, ['docs']), moved(40, 'done')],
    30,
  ],
  'crash': [
    [started(0), moved(10, 'in_progress'), moved(15, 'todo', 'docs'), stopped(1000, 'crash'), started(1000), moved(1003, 'done')],
    8,
  ],
}

for (const [name, [events, expected]] of Object.entries(SPENT_TIMES)) {
  test(`spent time: ${name}`, () => assert.equal(spentMs(events, 'echo'), expected))
}

const DURATIONS = {
  'never in progress': [[started(0), moved(10, 'todo')], null],
  running: [[started(0), moved(10, 'in_progress'), moved(15, 'in_progress', 'docs')], 990],
  'in review': [[started(0), moved(10, 'in_progress'), moved(40, 'review')], 30],
  'resumed after review': [
    [started(0), moved(10, 'in_progress'), moved(40, 'review'), finished(50), started(100), moved(200, 'in_progress')],
    830,
  ],
  'sub-task stopped': [[started(0), moved(10, 'in_progress'), subTaskStopped(20), started(25, ['echo'])], 10],
  'resumed after a stop': [
    [started(0), moved(10, 'in_progress'), subTaskStopped(20), started(25, ['echo']), finished(80), started(900, [])],
    110,
  ],
  'agent not running': [[started(0), moved(10, 'in_progress'), finished(30)], 20],
  done: [[started(0), moved(10, 'in_progress'), moved(40, 'done')], 30],
}

for (const [name, [events, expected]] of Object.entries(DURATIONS)) {
  test(`duration up to now: ${name}`, () => assert.equal(spentMs(events, 'echo', 1000), expected))
}

test('duration of a sub-task ticks until it is done, then equals its spent time', async () => {
  const record = (...events) => events.forEach((event) => recordEvent(taskDir, event))
  assert.equal(readSubTaskDuration(taskDir, 'echo', 1000), null)
  record(started(1000, []), moved(2000, 'in_progress'))
  assert.equal(readSubTaskDuration(taskDir, 'echo', 3000), 1000)
  assert.equal(readSubTaskDuration(taskDir, 'echo', 4000), 2000)
  record(moved(6500, 'done'))
  writeSubTask('echo', { state: 'done' })
  assert.equal(readSubTaskDuration(taskDir, 'echo', 9000), 4500)
  assert.equal((await readResults(taskDir))[0].spentMs, 4500)
})

test('spent time comes from the recorded events', async () => {
  writeSubTask('echo', { state: 'done' })
  ;[started(1000, []), moved(2000, 'in_progress'), moved(6500, 'done')].forEach((event) => recordEvent(taskDir, event))
  assert.equal((await readResults(taskDir))[0].spentMs, 4500)
})

const PERIODS = {
  'never in progress': [[moved(10, 'todo'), moved(20, 'done')], [null, null]],
  'end not recorded': [[moved(10, 'in_progress')], [10, null]],
  'one round, with events of others around': [
    [moved(5, 'in_progress', 'docs'), moved(10, 'in_progress'), moved(40, 'done'), moved(50, 'done', 'docs')],
    [10, 40],
  ],
  'done twice, with idle time in between': [
    [moved(10, 'in_progress'), moved(20, 'done'), finished(30), started(100), moved(110, 'in_progress'), moved(115, 'done')],
    [10, 115],
  ],
}

for (const [name, [events, expected]] of Object.entries(PERIODS)) {
  test(`start and end: ${name}`, async () => {
    writeSubTask('echo', { state: 'done' })
    events.forEach((event) => recordEvent(taskDir, event))
    const [{ startedAt, endedAt }] = await readResults(taskDir)
    assert.deepEqual([startedAt, endedAt], expected)
  })
}

test('results of several tasks have the entries and the cost of each, in the given order', async () => {
  initRepository()
  const otherDir = createOtherTask()
  const shared = commit('Add echo', { 'echo.txt': 'one\n' })
  writeSubTask('echo', { title: 'Add echo', state: 'done', commits: [shared] })
  writeSubTask('docs', { title: 'Add docs', state: 'done', commits: [shared, commit('Add docs', { docs: 'docs\n' })] }, otherDir)
  ;[started(1000, []), moved(2000, 'in_progress'), moved(6500, 'done')].forEach((event) => recordEvent(taskDir, event))
  writeCost(taskDir, 1.5)
  writeCost(otherDir, 0.25)
  assert.deepEqual(await readTaskResults([otherDir, taskDir]), [
    { dir: otherDir, entries: await readResults(otherDir), cost: 0.25 },
    { dir: taskDir, entries: await readResults(taskDir), cost: 1.5 },
  ])
  assert.deepEqual(await readTaskResults([]), [])
})

test('what cannot be read does not hide the results of other tasks', async () => {
  initRepository()
  const otherDir = createOtherTask()
  const missingDir = path.join(path.dirname(taskDir), 'missing')
  const hash = commit('Add echo', { 'echo.txt': 'one\n' })
  writeSubTask('echo', { state: 'done', commits: [hash] })
  writeSubTask('docs', { state: 'done', commits: [hash] }, otherDir)
  fs.mkdirSync(path.join(taskDir, 'agent.log'))
  writeCost(otherDir, 0.25)
  const results = await readTaskResults([missingDir, taskDir, otherDir])
  const known = results.map(({ dir, entries, cost }) => [dir, entries.flatMap(({ commits }) => commits.map(({ added }) => added)), cost])
  assert.deepEqual(known, [[missingDir, [], null], [taskDir, [1], null], [otherDir, [1], 0.25]])
})
