const assert = require('node:assert/strict')
const { test } = require('node:test')
const { findQuestion, parseSpec } = require('../src/spec')

const SPEC = {
  title: 'Echo service',
  sources: ['PROJ-123'],
  clarified: '2026-01-02',
  goal: 'An HTTP endpoint returns the posted text.',
  actors: [{ name: 'Client', kind: 'human', role: 'Posts text' }],
  entities: [{ name: 'Message', properties: 'text: string, max 1000 chars', notes: 'new' }],
  flows: [{ id: 'F1', title: 'Echo', body: '1. Client → POST /echo → same text' }],
  steps: [{ id: 'S1', text: 'Add endpoint', doneWhen: 'a test passes', size: 'easy' }],
  questions: [
    {
      id: 'Q1',
      blocking: true,
      priority: 1,
      text: 'Which stack?',
      options: [{ text: 'Go', default: true, why: 'small' }, { text: 'Kotlin' }],
      status: 'open',
      answer: null,
      source: null,
    },
    { id: 'Q2', blocking: false, text: 'Port?', options: [], status: 'assumed', answer: '8080', source: 'default' },
    { id: 'Q3', blocking: true, text: 'Auth?', options: [], status: 'obsolete', answer: null, source: null, derivedFrom: 'Q1' },
  ],
  changes: [{ date: '2026-01-03', summary: 'Added auth' }],
}

test('parses a complete spec', () => {
  const spec = parseSpec(JSON.stringify(SPEC))
  assert.equal(spec.title, 'Echo service')
  assert.deepEqual(spec.sources, ['PROJ-123'])
  assert.deepEqual(spec.actors, [{ name: 'Client', kind: 'human', role: 'Posts text' }])
  assert.deepEqual(spec.steps, [{ id: 'S1', text: 'Add endpoint', doneWhen: 'a test passes', size: 'easy' }])
  assert.deepEqual(spec.questions[0], {
    id: 'Q1',
    blocking: true,
    priority: 1,
    text: 'Which stack?',
    options: [{ text: 'Go', default: true, why: 'small' }, { text: 'Kotlin', default: false, why: null }],
    status: 'open',
    answer: null,
    source: null,
    derivedFrom: null,
  })
  assert.equal(spec.questions[2].derivedFrom, 'Q1')
  assert.deepEqual(spec.changes, [{ date: '2026-01-03', summary: 'Added auth' }])
})

test('drops broken items and keeps the rest', () => {
  const spec = parseSpec(JSON.stringify({
    actors: [{ name: 'Client', kind: 'robot' }, { kind: 'human' }, 'Client'],
    steps: [{ text: 'Add endpoint', size: 'huge' }, { size: 'easy' }],
    questions: [{ id: 'Q1', text: 'Stack?', options: [{ text: '' }, 'Go', { text: 'Kotlin' }] }, { text: 'No id' }],
    changes: 'none',
  }))
  assert.equal(spec.title, '')
  assert.equal(spec.goal, '')
  assert.deepEqual(spec.actors, [{ name: 'Client', kind: null, role: '' }])
  assert.deepEqual(spec.steps, [{ id: null, text: 'Add endpoint', doneWhen: null, size: null }])
  assert.equal(spec.questions.length, 1)
  assert.deepEqual(spec.questions[0].options, [{ text: 'Kotlin', default: false, why: null }])
  assert.deepEqual(spec.changes, [])
})

test('a question without a known status is open when blocking and assumed otherwise', () => {
  const { questions } = parseSpec(JSON.stringify({
    questions: [{ id: 'Q1', text: 'Stack?', status: 'maybe' }, { id: 'Q2', text: 'Port?', blocking: false }],
  }))
  assert.deepEqual(questions.map(({ blocking, status }) => [blocking, status]), [[true, 'open'], [false, 'assumed']])
})

test('rejects what is not a JSON object', () => {
  assert.throws(() => parseSpec('{"title": '))
  assert.throws(() => parseSpec('[]'), /not a JSON object/)
  assert.throws(() => parseSpec('null'), /not a JSON object/)
})

test('finds a question by its ID', () => {
  const spec = parseSpec(JSON.stringify(SPEC))
  assert.equal(findQuestion(spec, 'Q2').answer, '8080')
  assert.equal(findQuestion(spec, 'Q9'), null)
  assert.equal(findQuestion(null, 'Q1'), null)
})
