const { execFile } = require('node:child_process')
const { promisify } = require('node:util')
const { childEnvironment } = require('./environment')
const { readTaskEvents } = require('./events')
const { readTaskCost } = require('./log')
const { readTask, sourceDirOf } = require('./store')

const COMMIT_HASH = /^[0-9a-f]{7,64}$/
const RUN_ENDS = ['run-finished', 'run-failed', 'run-stopped']
// The options undo user settings that would change the output or the counts.
const LOG_ARGUMENTS = [
  'log', '--no-walk=unsorted', '--ignore-missing', '--numstat', '--format=%x00%H %s',
  '--root', '--no-relative', '--no-ext-diff', '--no-show-signature',
]

const commitHashes = ({ commits }) =>
  Array.isArray(commits) ? commits.filter((hash) => typeof hash === 'string' && COMMIT_HASH.test(hash)) : []

function parseCommit(record) {
  const [header, ...lines] = record.split('\n')
  const separator = header.indexOf(' ')
  const counts = lines.filter(Boolean).map((line) => line.split('\t').slice(0, 2).map((count) => Number(count) || 0))
  return {
    hash: header.slice(0, separator),
    subject: header.slice(separator + 1),
    added: counts.reduce((sum, [added]) => sum + added, 0),
    removed: counts.reduce((sum, [, removed]) => sum + removed, 0),
  }
}

// Without hashes git would describe HEAD.
async function readCommits(sourceDir, hashes) {
  if (!hashes.length) return []
  try {
    const options = { cwd: sourceDir, env: childEnvironment(), maxBuffer: Infinity }
    const { stdout } = await promisify(execFile)('git', [...LOG_ARGUMENTS, ...hashes], options)
    return stdout.split('\0').slice(1).map(parseCommit)
  } catch {
    return []
  }
}

// A crash is recorded at the next start of the app, so nobody knows how long the agent worked before it.
const endsUnknownInterval = ({ kind, reason }) => kind === 'run-stopped' && reason === 'crash'

// An open period counts up to `now`, by default the last event.
function spentMs(events, subTaskId, now = events.at(-1)?.at) {
  let spent = null
  let running = false
  let inProgress = false
  let stopped = false
  let previousAt = 0
  for (const event of [...events, { at: now }]) {
    if (running && inProgress && !stopped && !endsUnknownInterval(event)) spent += event.at - previousAt
    previousAt = event.at
    if (event.kind === 'run-started') {
      running = true
      stopped = event.stoppedSubTasks?.includes(subTaskId) ?? false
    }
    if (RUN_ENDS.includes(event.kind)) running = false
    if (event.subTaskId !== subTaskId) continue
    if (event.kind === 'sub-task-stopped') stopped = true
    if (event.kind === 'sub-task') inProgress = event.to === 'in_progress'
    if (inProgress) spent ??= 0
  }
  return spent
}

const readSubTaskDuration = (taskDir, subTaskId, now = Date.now()) => spentMs(readTaskEvents(taskDir), subTaskId, now)

function periodOf(events, subTaskId) {
  const moves = events.filter((event) => event.kind === 'sub-task' && event.subTaskId === subTaskId)
  const startedAt = moves.find(({ to }) => to === 'in_progress')?.at ?? null
  const endedAt = moves.findLast(({ to }) => to === 'done')?.at ?? null
  return { startedAt, endedAt: startedAt === null ? null : endedAt }
}

async function readResults(taskDir) {
  const done = readTask(taskDir).subTasks.filter(({ state }) => state === 'done')
  const events = readTaskEvents(taskDir)
  const known = await readCommits(sourceDirOf(taskDir), done.flatMap(commitHashes))
  const findCommit = (hash) =>
    known.find((commit) => commit.hash.startsWith(hash)) ?? { hash, subject: null, added: null, removed: null }
  return done.map((subTask) => ({
    id: subTask.id,
    title: subTask.title ?? null,
    note: subTask.note ?? null,
    commits: commitHashes(subTask).map(findCommit),
    spentMs: spentMs(events, subTask.id),
    ...periodOf(events, subTask.id),
  }))
}

// One task at a time: the logs are large. Whatever cannot be read is unknown and does not hide the rest.
async function readTaskResults(taskDirs) {
  const results = []
  for (const dir of taskDirs) {
    const [entries, cost] = await Promise.allSettled([readResults(dir), readTaskCost(dir)])
    results.push({ dir, entries: entries.value ?? [], cost: cost.value ?? null })
  }
  return results
}

module.exports = { readResults, readSubTaskDuration, readTaskResults, spentMs }
