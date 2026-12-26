const fs = require('node:fs')
const path = require('node:path')
const { parseEvent } = require('./log')
const { existingSpecOf, readState, readTask } = require('./store')

const eventsFile = (taskDir) => path.join(taskDir, 'events.jsonl')

function readRecordedEvents(taskDir) {
  if (!fs.existsSync(eventsFile(taskDir))) return []
  return fs
    .readFileSync(eventsFile(taskDir), 'utf8')
    .split('\n')
    .map(parseEvent)
    .filter((event) => event?.kind && Number.isFinite(event.at))
}

const recordEvent = (taskDir, event) =>
  fs.appendFileSync(eventsFile(taskDir), JSON.stringify({ at: Date.now(), ...event }) + '\n')

// Date.now() has no fractions: an unrounded mtime would sort after an event recorded later in the same millisecond.
const modifiedAt = (mtimeMs) => Math.floor(mtimeMs)

function subTaskChanges(taskDir, events, subTasks) {
  const known = new Map(events.filter(({ kind }) => kind === 'sub-task').map((event) => [event.subTaskId, event]))
  const lastState = (id) => known.get(id)?.to ?? null
  const changed = subTasks
    .filter(({ id, state }) => state !== lastState(id))
    .map(({ id, title, state, updatedAt }) => ({
      at: modifiedAt(updatedAt), kind: 'sub-task', subTaskId: id, title, from: lastState(id), to: state,
    }))
  const removed = [...known.values()]
    .filter(({ subTaskId, to }) => to && !fs.existsSync(path.join(taskDir, `sub-task-${subTaskId}.json`)))
    .map(({ subTaskId, title, to }) => ({ at: Date.now(), kind: 'sub-task', subTaskId, title, from: to, to: null }))
  return [...changed, ...removed]
}

function allDoneEvents(events, changes, { subTasks, problems }) {
  const allDone = subTasks.length > 0 && !problems.length && subTasks.every(({ state }) => state === 'done')
  if (!changes.length || !allDone) return []
  const lastAllDone = events.findLastIndex(({ kind }) => kind === 'all-done')
  const reopened = [...events.slice(lastAllDone + 1), ...changes].some(({ to }) => to && to !== 'done')
  if (lastAllDone >= 0 && !reopened) return []
  return [{ at: Math.max(...changes.map(({ at }) => at)), kind: 'all-done' }]
}

function specEvents(taskDir, events, { replies }) {
  const file = existingSpecOf(taskDir)
  const stats = file && fs.statSync(file, { throwIfNoEntry: false })
  if (!stats) return []
  const isSpec = ({ kind }) => kind === 'spec'
  const at = modifiedAt(stats.mtimeMs)
  if (!events.some(isSpec)) return [{ at, kind: 'spec', change: 'written' }]
  const lastStart = events.findLastIndex(({ kind }) => kind === 'run-started')
  if (lastStart < 0 || at < events[lastStart].at || events.slice(lastStart).some(isSpec)) return []
  const rechecked = replies.some(({ kind, status }) => kind === 'clarify-again' && status === 'sent')
  return [{ at, kind: 'spec', change: rechecked ? 'rechecked' : 'updated' }]
}

function recordChanges(taskDir) {
  const events = readRecordedEvents(taskDir)
  const task = readTask(taskDir)
  const changes = subTaskChanges(taskDir, events, task.subTasks)
  const recorded = [...specEvents(taskDir, events, task), ...changes, ...allDoneEvents(events, changes, task)]
  recorded.forEach((event) => recordEvent(taskDir, event))
}

function readTaskEvents(taskDir) {
  const { createdAt, replies } = readState(taskDir)
  return [
    { at: Date.parse(createdAt), kind: 'created' },
    ...replies.map(({ at, kind, subTaskId, text }) => ({ at, kind: 'reply', reply: kind, subTaskId, text })),
    ...readRecordedEvents(taskDir),
  ].sort((a, b) => a.at - b.at)
}

module.exports = { readTaskEvents, recordChanges, recordEvent }
