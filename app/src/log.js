const fs = require('node:fs/promises')
const path = require('node:path')

const MAX_ENTRIES = 500
const AGENT_TOOLS = ['Agent', 'Task']

function parseEvent(line) {
  try {
    return JSON.parse(line)
  } catch {
    return null
  }
}

async function readEvents(taskDir, contains = '') {
  try {
    const text = await fs.readFile(path.join(taskDir, 'agent.log'), 'utf8')
    return text.split('\n').filter((line) => line.includes(contains)).map(parseEvent).filter((event) => event?.type)
  } catch (error) {
    if (error.code === 'ENOENT') return []
    throw error
  }
}

const toolSummary = ({ name, input = {} }) =>
  [name, input.description ?? input.command ?? input.file_path ?? input.pattern].filter(Boolean).join(': ')

const resultText = ({ content }) =>
  typeof content === 'string' ? content : (content ?? []).map(({ text }) => text ?? '').join('\n')

function assistantEntries(content) {
  return content.flatMap((block) => {
    if (block.type === 'text' && block.text.trim()) return [{ kind: 'text', text: block.text.trim() }]
    if (block.type === 'tool_use') return [{ kind: 'tool', text: toolSummary(block) }]
    return []
  })
}

const errorEntries = (content) =>
  content
    .filter((block) => block.type === 'tool_result' && block.is_error)
    .map((block) => ({ kind: 'error', text: resultText(block).trim() }))

function entriesOf(event) {
  const content = Array.isArray(event.message?.content) ? event.message.content : []
  if (event.type === 'assistant') return assistantEntries(content)
  if (event.type === 'user') return errorEntries(content)
  if (event.type !== 'result') return []
  if (event.is_error) return [{ kind: 'error', text: event.result || event.subtype || 'Failed' }]
  return [{ kind: 'result', text: 'Finished' }]
}

const escapeRegExp = (text) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

function subAgentIds(events, subTaskId) {
  const worktree = new RegExp(`[/\\\\]worktrees[/\\\\]${escapeRegExp(subTaskId)}(?![\\w.-])`)
  return new Set(
    events
      .filter((event) => event.type === 'assistant' && !event.parent_tool_use_id)
      .flatMap((event) => event.message?.content ?? [])
      .filter((block) => block.type === 'tool_use' && AGENT_TOOLS.includes(block.name))
      .filter((block) => worktree.test(block.input?.prompt ?? ''))
      .map(({ id }) => id),
  )
}

const isRunStart = (event) => event.type === 'system' && event.subtype === 'init' && !event.parent_tool_use_id

const currentRun = (events) => events.slice(Math.max(0, events.findLastIndex(isRunStart)))

async function readSubTaskLog(taskDir, subTaskId) {
  const events = await readEvents(taskDir)
  const ids = subAgentIds(currentRun(events), subTaskId)
  const source = ids.size ? 'sub-task' : 'task'
  const entries = events
    .filter((event) => (ids.size ? ids.has(event.parent_tool_use_id) : !event.parent_tool_use_id))
    .flatMap(entriesOf)
  return { source, entries: entries.slice(-MAX_ENTRIES) }
}

async function readTaskCost(taskDir) {
  const sessions = new Map()
  // Each result includes earlier runs of the same session.
  for (const event of await readEvents(taskDir, '"total_cost_usd"')) {
    if (event.type !== 'result' || event.parent_tool_use_id) continue
    const cost = event.total_cost_usd
    if (Number.isFinite(cost) && cost >= 0) sessions.set(event.session_id, cost)
  }
  return sessions.size ? [...sessions.values()].reduce((sum, cost) => sum + cost, 0) : null
}

module.exports = { parseEvent, readSubTaskLog, readTaskCost }
