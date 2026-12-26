const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const { readSubTaskLog, readTaskCost } = require('../src/log')

let taskDir

beforeEach(() => {
  taskDir = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-log-'))
})

const writeLog = (...lines) =>
  fs.writeFileSync(
    path.join(taskDir, 'agent.log'),
    lines.map((line) => (typeof line === 'string' ? line : JSON.stringify(line))).join('\n') + '\n',
  )

const assistant = (parent, ...content) => ({ type: 'assistant', parent_tool_use_id: parent, message: { content } })
const user = (parent, ...content) => ({ type: 'user', parent_tool_use_id: parent, message: { content } })
const text = (value) => ({ type: 'text', text: value })
const tool = (id, name, input) => ({ type: 'tool_use', id, name, input })
const spawnAgent = (id, slug) =>
  tool(id, 'Agent', { description: `Implement ${slug}`, prompt: `Work only in ${taskDir}/worktrees/${slug} and commit.` })

test('no log yet is empty', async () => {
  assert.deepEqual(await readSubTaskLog(taskDir, 'echo'), { source: 'task', entries: [] })
})

test('shows only the subagents working in the worktree of the sub-task', async () => {
  writeLog(
    { type: 'system', subtype: 'init', session_id: 'session-1' },
    assistant(null, text('Starting both'), spawnAgent('agent-1', 'echo'), spawnAgent('agent-2', 'echo-tests')),
    assistant('agent-1', text('Reading code'), tool('t1', 'Read', { file_path: '/src/a.js' })),
    assistant('agent-2', tool('t2', 'Bash', { command: 'npm test', description: 'Run tests' })),
    'stderr noise',
    user('agent-1', { type: 'tool_result', tool_use_id: 't1', is_error: true, content: [text('File missing')] }),
    user('agent-1', { type: 'tool_result', tool_use_id: 't3', content: 'fine' }),
    assistant(null, text('Echo merged')),
    assistant(null, spawnAgent('agent-3', 'echo')),
    assistant('agent-3', tool('t4', 'Bash', { command: 'git commit' })),
    { type: 'result', subtype: 'success', is_error: false },
  )
  assert.deepEqual(await readSubTaskLog(taskDir, 'echo'), {
    source: 'sub-task',
    entries: [
      { kind: 'text', text: 'Reading code' },
      { kind: 'tool', text: 'Read: /src/a.js' },
      { kind: 'error', text: 'File missing' },
      { kind: 'tool', text: 'Bash: git commit' },
    ],
  })
  assert.deepEqual((await readSubTaskLog(taskDir, 'echo-tests')).entries, [{ kind: 'tool', text: 'Bash: Run tests' }])
})

test('falls back to the main agent before a subagent starts', async () => {
  writeLog(
    assistant(null, text('  Clarifying  '), tool('t1', 'Skill', {})),
    assistant('other', text('Subagent of another sub-task')),
    { type: 'result', subtype: 'error_max_turns', is_error: true },
  )
  assert.deepEqual(await readSubTaskLog(taskDir, 'echo'), {
    source: 'task',
    entries: [
      { kind: 'text', text: 'Clarifying' },
      { kind: 'tool', text: 'Skill' },
      { kind: 'error', text: 'error_max_turns' },
    ],
  })
})

test('falls back to the main agent when no subagent worked on the sub-task since the last resume', async () => {
  writeLog(
    { type: 'system', subtype: 'init', session_id: 'session-1' },
    assistant(null, spawnAgent('agent-1', 'echo')),
    assistant('agent-1', text('Interrupted work')),
    { type: 'system', subtype: 'init', session_id: 'session-1' },
    assistant(null, text('Finishing echo myself')),
  )
  assert.deepEqual(await readSubTaskLog(taskDir, 'echo'), {
    source: 'task',
    entries: [{ kind: 'tool', text: 'Agent: Implement echo' }, { kind: 'text', text: 'Finishing echo myself' }],
  })
  writeLog(
    { type: 'system', subtype: 'init', session_id: 'session-1' },
    assistant(null, spawnAgent('agent-1', 'echo')),
    assistant('agent-1', text('Interrupted work')),
    { type: 'system', subtype: 'init', session_id: 'session-1' },
    assistant(null, spawnAgent('agent-2', 'echo')),
    assistant('agent-2', text('Continuing work')),
  )
  assert.deepEqual(await readSubTaskLog(taskDir, 'echo'), {
    source: 'sub-task',
    entries: [{ kind: 'text', text: 'Continuing work' }],
  })
})

test('keeps the latest entries of a long log', async () => {
  writeLog(...Array.from({ length: 600 }, (_, index) => assistant(null, text(`step ${index}`))))
  const { entries } = await readSubTaskLog(taskDir, 'echo')
  assert.equal(entries.length, 500)
  assert.deepEqual(entries.at(-1), { kind: 'text', text: 'step 599' })
})

test('task cost counts only the last reported total per session', async () => {
  const result = (session_id, total_cost_usd) => ({ type: 'result', session_id, total_cost_usd })
  writeLog(
    result('first', 1),
    result('first', 2.25),
    result('second', 0.5),
    { ...result('child', 1), parent_tool_use_id: 'agent' },
    result('second', 'invalid'),
    '{"total_cost_usd":',
  )
  assert.equal(await readTaskCost(taskDir), 2.75)
})

test('task cost distinguishes missing reports from zero cost', async () => {
  assert.equal(await readTaskCost(taskDir), null)
  writeLog({ type: 'result' })
  assert.equal(await readTaskCost(taskDir), null)
  writeLog({ type: 'result', total_cost_usd: 0 })
  assert.equal(await readTaskCost(taskDir), 0)
})
