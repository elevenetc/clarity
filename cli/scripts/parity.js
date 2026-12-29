// Compares the JS core with the clarity binary. Reads: both read the same Clarity home. Writes: both run the same
// scenario in a temporary home of their own, then the JS core reads both homes. Temporary: delete it with the JS core in
// phase 4 of docs/roadmap/cli.md.
//
// Usage: node cli/scripts/parity.js [clarity-home]

const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

const app = path.join(__dirname, '../../app/src')
const store = require(path.join(app, 'store'))
const { readTaskEvents } = require(path.join(app, 'events'))
const { readSubTaskLog } = require(path.join(app, 'log'))
const { readTaskResults } = require(path.join(app, 'result'))

const home = path.resolve(process.argv[2] ?? process.env.CLARITY_HOME ?? path.join(os.homedir(), '.clarity'))
const projectsDir = path.join(home, 'projects')
const binary = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-parity-')), 'clarity')
execFileSync('go', ['build', '-o', binary, './cmd/clarity'], { cwd: path.join(__dirname, '..'), stdio: 'inherit' })

const clarity = (...args) => JSON.parse(execFileSync(binary, ['--home', home, ...args], { encoding: 'utf8', maxBuffer: Infinity }))
const clarityIn = (clarityHome, ...args) =>
  execFileSync(binary, ['--home', clarityHome, ...args], { encoding: 'utf8', input: '' }).trim()

// Messages of JSON parse errors differ between the runtimes.
const normalizeProblem = (problem) => (problem.includes(': unknown state') ? problem : problem.split(': ')[0])

function normalize(value, key) {
  if (key === 'problems' && Array.isArray(value)) return value.map(normalizeProblem)
  if (Array.isArray(value)) return value.map((item) => normalize(item))
  if (value && typeof value === 'object') {
    return Object.fromEntries(
      Object.keys(value)
        .filter((name) => value[name] !== undefined)
        .sort()
        .map((name) => [name, normalize(value[name], name)]),
    )
  }
  return value
}

const differences = []

function compare(expected, actual, where) {
  if (typeof expected === 'number' && typeof actual === 'number') {
    if (Math.abs(expected - actual) > 0.001) differences.push(`${where}: ${expected} != ${actual}`)
    return
  }
  if (Array.isArray(expected) && Array.isArray(actual)) {
    if (expected.length !== actual.length) differences.push(`${where}: length ${expected.length} != ${actual.length}`)
    expected.slice(0, actual.length).forEach((item, index) => compare(item, actual[index], `${where}[${index}]`))
    return
  }
  if (expected && actual && typeof expected === 'object' && typeof actual === 'object') {
    for (const name of new Set([...Object.keys(expected), ...Object.keys(actual)])) {
      if (!(name in actual)) differences.push(`${where}.${name}: missing in Go`)
      else if (!(name in expected)) differences.push(`${where}.${name}: only in Go`)
      else compare(expected[name], actual[name], `${where}.${name}`)
    }
    return
  }
  if (expected !== actual) differences.push(`${where}: ${JSON.stringify(expected)} != ${JSON.stringify(actual)}`)
}

const check = (name, expected, actual) => compare(normalize(expected), normalize(actual), name)

function writeSubTasks(taskDir) {
  const subTasks = {
    port: { title: 'Ask for the port', state: 'clarify', priority: 1 },
    health: { title: 'Add health', state: 'todo', priority: 2, description: 'Old' },
    metrics: { title: 'Add metrics', state: 'todo', priority: 3, dependsOn: ['health'] },
    deploy: { title: 'Deploy', state: 'todo', priority: 4 },
  }
  for (const [id, content] of Object.entries(subTasks)) {
    fs.writeFileSync(path.join(taskDir, `sub-task-${id}.json`), JSON.stringify(content))
  }
}

const spec = { goal: 'Echo', questions: [{ id: 'Q1', status: 'open' }, { id: 'Q2', status: 'answered' }] }
const description = 'Echo service\nIn Go'

function prepareHome() {
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-parity-')))
  const sourceDir = path.join(root, 'my-service')
  fs.mkdirSync(sourceDir)
  fs.writeFileSync(path.join(sourceDir, 'notes.txt'), 'notes')
  return { root, projectsDir: path.join(root, 'projects'), sourceDir, notes: path.join(sourceDir, 'notes.txt') }
}

function writeWithJs({ root, projectsDir, sourceDir, notes }) {
  store.updateSettings(root, { requireReview: true })
  const projectDir = store.createProject(projectsDir, sourceDir)
  fs.writeFileSync(store.specOf(projectDir), JSON.stringify(spec))
  const attachment = { name: 'notes.txt', path: notes }
  const taskDir = store.createTask(projectsDir, { description, sourceDir, requireReview: true, draft: true, attachments: [attachment] })
  store.describeDraft(taskDir, 'Ping service\nIn Go')
  store.attachToDraft(taskDir, [attachment])
  store.detachFromDraft(taskDir, 'notes.txt')
  store.implementDraft(taskDir)
  writeSubTasks(taskDir)
  store.describeSubTask(taskDir, 'health', 'New brief')
  store.addReply(taskDir, { subTaskId: 'port', kind: 'answer', text: 'Use 8080' })
  store.requestClarification(taskDir)
  store.startAll(taskDir)
  store.removeSubTask(projectsDir, taskDir, 'deploy')
  const other = store.createTask(projectsDir, { description: 'Other task', sourceDir, auto: false })
  store.removeTask(projectsDir, other)
}

function writeWithGo({ root, sourceDir, notes }) {
  clarityIn(root, 'settings', 'set', 'requireReview=true')
  const projectDir = clarityIn(root, 'project', 'create', sourceDir)
  fs.writeFileSync(path.join(projectDir, 'spec.json'), JSON.stringify(spec))
  const taskDir = clarityIn(root, 'task', 'create', '--project', sourceDir, '--draft', '--attach', notes, description)
  clarityIn(root, 'draft', 'describe', taskDir, 'Ping service\nIn Go')
  clarityIn(root, 'draft', 'attach', taskDir, notes)
  clarityIn(root, 'draft', 'detach', taskDir, 'notes.txt')
  clarityIn(root, 'draft', 'implement', taskDir)
  writeSubTasks(taskDir)
  clarityIn(root, 'sub-task', 'describe', taskDir, 'health', 'New brief')
  clarityIn(root, 'reply', taskDir, 'port', 'answer', 'Use 8080')
  clarityIn(root, 'clarify', taskDir)
  clarityIn(root, 'start-all', taskDir)
  store.removeSubTask(path.join(root, 'projects'), taskDir, 'deploy')
  const other = clarityIn(root, 'task', 'create', '--project', sourceDir, '--auto=false', 'Other task')
  clarityIn(root, 'task', 'delete', other)
}

const TIMES = new Set(['at', 'createdAt', 'updatedAt', 'subTaskCreatedAt'])

const maskTimes = (value) =>
  JSON.parse(JSON.stringify(value), (key, item) => (TIMES.has(key) ? '<time>' : item))

function snapshot({ root, projectsDir }) {
  const projects = store.listProjects(projectsDir).map((project) => ({
    ...project,
    tasks: project.tasks.map((task) => ({
      ...task,
      files: Object.fromEntries(
        (task.attachments ?? []).map((name) => [name, fs.readFileSync(store.attachmentPath(task.dir, name), 'utf8')]),
      ),
    })),
  }))
  const text = JSON.stringify({ projects, settings: store.readSettings(root) })
    .replaceAll(root, '<home>')
    .replace(/\d{8}-\d{6}/g, '<id>')
    .replace(/my-service-[0-9a-f]{8}/g, 'my-service-<hash>')
  return maskTimes(JSON.parse(text))
}

function compareWrites() {
  const [js, go] = [prepareHome(), prepareHome()]
  writeWithJs(js)
  writeWithGo(go)
  check('writes', snapshot(js), snapshot(go))
}

async function main() {
  compareWrites()
  const projects = store.listProjects(projectsDir)
  check('board', projects, clarity('board'))
  check('settings', store.readSettings(home), clarity('settings'))
  let checked = 0
  for (const project of projects) {
    if (project.spec) check(`spec ${project.dir}`, store.readSpec(project.dir), clarity('spec', project.dir))
    for (const task of project.tasks) {
      const where = path.basename(task.dir)
      check(`events ${where}`, readTaskEvents(task.dir), clarity('task', 'events', task.dir))
      check(`spec ${where}`, store.readSpec(task.dir), clarity('spec', task.dir))
      check(`results ${where}`, await readTaskResults([task.dir]), clarity('results', task.dir))
      for (const { id } of task.subTasks) {
        check(`log ${where}/${id}`, await readSubTaskLog(task.dir, id), clarity('task', 'log', task.dir, '--sub-task', id))
      }
      checked++
    }
  }
  console.log(`Compared ${projects.length} projects and ${checked} tasks in ${home}, and a write scenario`)
  if (differences.length) {
    console.log(differences.join('\n'))
    process.exitCode = 1
  } else {
    console.log('No differences')
  }
}

main()
