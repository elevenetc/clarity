// Reads `spec.json` written by the `clarify` skill, see `skill/spec.schema.json`. Lenient: a broken item is dropped, so
// one mistake of the agent does not hide the rest of the spec.

const ACTOR_KINDS = ['human', 'service', 'external', 'scheduler']
const STEP_SIZES = ['easy', 'mid', 'hard']
const QUESTION_STATUSES = ['open', 'assumed', 'answered', 'obsolete']

const isText = (value) => typeof value === 'string' && value.trim() !== ''
const textOr = (value, fallback = null) => (isText(value) ? value : fallback)
const listOf = (value) => (Array.isArray(value) ? value.filter((item) => item && typeof item === 'object') : [])

const parseOption = ({ text, default: isDefault, why }) => ({ text, default: isDefault === true, why: textOr(why) })

function parseQuestion({ id, blocking, priority, text, options, status, answer, source, derivedFrom }) {
  const choices = listOf(options).filter((option) => isText(option.text)).map(parseOption)
  const isBlocking = blocking !== false
  return {
    id,
    blocking: isBlocking,
    priority: Number.isInteger(priority) && priority > 0 ? priority : null,
    text,
    options: choices,
    status: QUESTION_STATUSES.includes(status) ? status : isBlocking ? 'open' : 'assumed',
    answer: textOr(answer),
    source: textOr(source),
    derivedFrom: textOr(derivedFrom),
  }
}

function parseSpec(text) {
  const content = JSON.parse(text)
  if (!content || typeof content !== 'object' || Array.isArray(content)) throw new Error('Spec is not a JSON object')
  return {
    title: textOr(content.title, ''),
    sources: Array.isArray(content.sources) ? content.sources.filter(isText) : [],
    clarified: textOr(content.clarified),
    goal: textOr(content.goal, ''),
    actors: listOf(content.actors)
      .filter(({ name }) => isText(name))
      .map(({ name, kind, role }) => ({ name, kind: ACTOR_KINDS.includes(kind) ? kind : null, role: textOr(role, '') })),
    entities: listOf(content.entities)
      .filter(({ name }) => isText(name))
      .map(({ name, properties, notes }) => ({ name, properties: textOr(properties, ''), notes: textOr(notes, '') })),
    flows: listOf(content.flows)
      .filter(({ body }) => isText(body))
      .map(({ id, title, body }) => ({ id: textOr(id), title: textOr(title, ''), body })),
    steps: listOf(content.steps)
      .filter(({ text: step }) => isText(step))
      .map(({ id, text: step, doneWhen, size }) => ({
        id: textOr(id),
        text: step,
        doneWhen: textOr(doneWhen),
        size: STEP_SIZES.includes(size) ? size : null,
      })),
    questions: listOf(content.questions).filter(({ id, text: question }) => isText(id) && isText(question)).map(parseQuestion),
    changes: listOf(content.changes)
      .filter(({ summary }) => isText(summary))
      .map(({ date, summary }) => ({ date: textOr(date), summary })),
  }
}

const findQuestion = (spec, id) => spec?.questions.find((question) => question.id === id) ?? null

module.exports = { findQuestion, parseSpec }
