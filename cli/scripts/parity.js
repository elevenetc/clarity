// Compares the read-only output of the JS core with the clarity binary on the same Clarity home. Temporary: delete it
// with the JS core in phase 4 of docs/roadmap/cli.md.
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

async function main() {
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
  console.log(`Compared ${projects.length} projects and ${checked} tasks in ${home}`)
  if (differences.length) {
    console.log(differences.join('\n'))
    process.exitCode = 1
  } else {
    console.log('No differences')
  }
}

main()
