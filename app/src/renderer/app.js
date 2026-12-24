const COLUMNS = [
  ['todo', 'ToDo'],
  ['clarify', 'Clarify'],
  ['in_progress', 'InProgress'],
  ['review', 'Review'],
  ['waiting', 'Waiting'],
  ['done', 'Done'],
]
const REFRESH_INTERVAL_MS = 1000

const byId = (id) => document.getElementById(id)
const taskDialog = byId('task-dialog')
const subTaskDialog = byId('sub-task-dialog')

let projects = []
let selectedTaskDir = null
let openSubTaskId = null
const rendered = {}

function element(tag, properties = {}, ...children) {
  const node = Object.assign(document.createElement(tag), properties)
  node.append(...children)
  return node
}

const needsUser = (subTask) => ['clarify', 'review'].includes(subTask.state) && !subTask.replyPending
const isStartable = (subTask) => subTask.state === 'todo' && !subTask.started && !subTask.replyPending
const isDone = (task) => task.subTasks.length > 0 && task.subTasks.every(({ state }) => state === 'done')

function statusText(task) {
  if (task.status === 'running') return task.subTasks.length ? 'Running' : 'Clarifying'
  if (task.status === 'failed') return 'Failed'
  if (isDone(task)) return 'Done'
  if (canStartAll(task)) return 'Ready to start'
  return 'Stopped'
}

function attentionBadge(count) {
  const label = `Needs you: ${count}`
  const badge = element('small', { className: 'attention', title: label, role: 'img', ariaLabel: label })
  badge.append(byId('eye-icon').content.cloneNode(true), count)
  return badge
}

function statusBadge(task) {
  const attention = task.subTasks.filter(needsUser).length
  return attention ? attentionBadge(attention) : element('small', { className: 'muted', textContent: statusText(task) })
}

const canStartAll = (task) => task.subTasks.some(isStartable)

function unmetDependencies(task, subTask) {
  return task.subTasks.filter(({ id, state }) => subTask.dependsOn?.includes(id) && state !== 'done')
}

const canContinue = (task, subTask) =>
  subTask.started && subTask.state !== 'done' && !unmetDependencies(task, subTask).length

function canResume(task) {
  if (task.status === 'running') return false
  if (task.status !== 'idle') return true
  if (!task.subTasks.length) return true
  return !task.subTasks.some(needsUser) && task.subTasks.some((subTask) => canContinue(task, subTask))
}

function renderTask(task) {
  const button = element(
    'button',
    { onclick: () => selectTask(task.dir) },
    element('div', { textContent: task.title }),
    statusBadge(task),
  )
  button.setAttribute('aria-current', task.dir === selectedTaskDir)
  return button
}

function renderBrief(project) {
  if (project.briefStatus === 'running') {
    return element('small', { className: 'muted', textContent: `Describing project: ${project.activity ?? 'Starting'}` })
  }
  if (['failed', 'interrupted'].includes(project.briefStatus)) {
    const onclick = () => runAction(() => window.clarity.createProject(project.path))
    const reason = element('small', { className: 'error', textContent: project.briefError ?? 'Interrupted' })
    return element('button', { onclick }, 'Retry project brief', reason)
  }
  if (project.brief) return element('button', { onclick: () => runAction(() => window.clarity.openBrief(project.dir)) }, 'Project brief')
  return null
}

function renderProject(project) {
  const attention = project.tasks.flatMap(({ subTasks }) => subTasks).filter(needsUser).length
  const running = project.briefStatus === 'running' || project.tasks.some(({ status }) => status === 'running')
  const summary = element('summary', { title: project.path }, element('span', { textContent: project.path.split('/').at(-1) }))
  if (attention) summary.append(attentionBadge(attention))
  else if (running) summary.append(element('small', { className: 'muted', textContent: 'Running' }))
  const brief = renderBrief(project)
  const details = element('details', { open: !project.collapsed }, summary, ...(brief ? [brief] : []), ...project.tasks.map(renderTask))
  details.addEventListener('toggle', () => {
    if (details.open !== project.collapsed) return
    runAction(() => window.clarity.collapse(project.dir, !details.open))
  })
  return details
}

const renderSidebar = () => byId('tasks').replaceChildren(...projects.map(renderProject))

function renderHeader(project, task) {
  byId('task-title').textContent = task?.title ?? 'No tasks yet'
  byId('task-path').textContent = project?.path ?? ''
  byId('task-activity').replaceChildren(...(task ? [task.activity ?? statusBadge(task)] : []))
  byId('task-error').textContent = task ? [task.error, ...task.problems].filter(Boolean).join('\n') : ''
  byId('stop').hidden = task?.status !== 'running'
  byId('start-all').hidden = !task || !canStartAll(task)
  byId('resume').hidden = !task || !canResume(task)
}

const blockersNote = (blockers) => `After: ${blockers.map(({ id, title }) => title ?? id).join(', ')}`

function cardNote(subTask, blockers) {
  if (subTask.replyPending) return subTask.state === 'todo' ? 'Start requested' : 'Reply sent, waiting for agent'
  if (blockers.length) return blockersNote(blockers)
  return subTask.note
}

function renderCard(task, subTask) {
  const startable = isStartable(subTask)
  const blockers = subTask.state === 'todo' ? unmetDependencies(task, subTask) : []
  const note = cardNote(subTask, blockers)
  const open = element('button', { className: 'open', onclick: () => openSubTask(task, subTask) }, subTask.title ?? subTask.id)
  if (note) open.append(element('div', { className: 'note', textContent: note }))
  const card = element('div', { className: 'card' }, open)
  if (startable) {
    const onclick = () => runAction(() => window.clarity.reply(task.dir, { subTaskId: subTask.id, kind: 'start' }))
    card.append(element('button', { className: 'start', textContent: 'Start', disabled: blockers.length > 0, onclick }))
  }
  return card
}

function renderColumns(task) {
  byId('board').replaceChildren(
    ...COLUMNS.map(([state, title]) => {
      const subTasks = task?.subTasks.filter((subTask) => subTask.state === state) ?? []
      const heading = element('h3', {}, title, element('span', { textContent: subTasks.length || '' }))
      return element('section', {}, heading, ...subTasks.map((subTask) => renderCard(task, subTask)))
    }),
  )
}

// Untouched parts keep their DOM nodes, otherwise a click is lost when a refresh lands in the middle of it.
function renderIfChanged(part, data, renderPart) {
  const snapshot = JSON.stringify(data)
  if (rendered[part] === snapshot) return
  rendered[part] = snapshot
  renderPart()
}

function render() {
  const project = projects.find(({ tasks }) => tasks.some(({ dir }) => dir === selectedTaskDir))
  const task = project?.tasks.find(({ dir }) => dir === selectedTaskDir)
  const sidebar = projects.map((project) => ({ ...project, tasks: project.tasks.map(({ activity, ...rest }) => rest) }))
  renderIfChanged('sidebar', [selectedTaskDir, sidebar], renderSidebar)
  renderIfChanged('columns', [selectedTaskDir, task?.auto, task?.subTasks], () => renderColumns(task))
  renderHeader(project, task)
}

function selectTask(taskDir) {
  selectedTaskDir = taskDir
  render()
}

async function refresh() {
  projects = await window.clarity.board()
  selectedTaskDir ??= projects[0]?.tasks[0]?.dir ?? null
  render()
}

async function runAction(action) {
  try {
    await action()
    await refresh()
  } catch (error) {
    byId('task-error').textContent = error.message
  }
}

function openSubTask(task, subTask) {
  openSubTaskId = subTask.id
  const awaited = needsUser(subTask) ? subTask.state : null
  const blockers = subTask.state === 'todo' ? unmetDependencies(task, subTask) : []
  const form = subTaskDialog.querySelector('form')
  form.reset()
  form.querySelector('h2').textContent = subTask.title ?? subTask.id
  form.querySelector('.error').textContent = ''
  byId('sub-task-meta').textContent = [subTask.id, subTask.branch, subTask.worktree].filter(Boolean).join(' · ')
  byId('sub-task-description').textContent = subTask.description ?? ''
  byId('sub-task-note').textContent = blockers.length ? blockersNote(blockers) : subTask.note ?? ''
  form.elements.text.hidden = !awaited
  form.elements.text.placeholder = awaited === 'review' ? 'Comment, required to request changes' : 'Your answer'
  form.querySelectorAll('[value=answer]').forEach((button) => { button.hidden = awaited !== 'clarify' })
  form.querySelector('[value=start]').hidden = !isStartable(subTask)
  form.querySelector('[value=start]').disabled = blockers.length > 0
  form.querySelector('[value=approve]').hidden = awaited !== 'review'
  form.querySelector('[value=changes]').hidden = awaited !== 'review'
  subTaskDialog.showModal()
}

function submitWith(dialog, action) {
  dialog.querySelector('form').addEventListener('submit', async (event) => {
    event.preventDefault()
    const form = event.target
    try {
      await action(new FormData(form), event.submitter)
      dialog.close()
      await refresh()
    } catch (error) {
      form.querySelector('.error').textContent = error.message
    }
  })
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
}

submitWith(taskDialog, async (data) => {
  selectedTaskDir = await window.clarity.createTask({ ...Object.fromEntries(data), auto: data.has('auto') })
})

submitWith(subTaskDialog, (data, submitter) =>
  window.clarity.reply(selectedTaskDir, {
    subTaskId: openSubTaskId,
    kind: submitter.value,
    text: data.get('text'),
    start: submitter.value === 'answer' ? submitter.dataset.start === 'true' : undefined,
  }),
)

function renderPaths(paths) {
  const options = paths.length
    ? paths.map((path) => element('option', { value: path, textContent: path }))
    : [element('option', { value: '', textContent: 'No paths yet, choose one' })]
  taskDialog.querySelector('[name=sourceDir]').replaceChildren(...options)
}

const recentPaths = () => projects.map(({ path }) => path)

byId('new-task').addEventListener('click', () => runAction(async () => {
  const { auto } = await window.clarity.settings()
  const form = taskDialog.querySelector('form')
  form.reset()
  form.elements.auto.checked = auto
  renderPaths(recentPaths())
  form.querySelector('.error').textContent = ''
  taskDialog.showModal()
}))

taskDialog.querySelector('[name=auto]').addEventListener('change', ({ target }) =>
  runAction(() => window.clarity.updateSettings({ auto: target.checked })),
)

byId('choose-directory').addEventListener('click', async () => {
  const directory = await window.clarity.chooseDirectory()
  if (directory) renderPaths([...new Set([directory, ...recentPaths()])])
})

byId('new-project').addEventListener('click', () => runAction(async () => {
  const directory = await window.clarity.chooseDirectory()
  if (directory) await window.clarity.createProject(directory)
}))

byId('stop').addEventListener('click', () => runAction(() => window.clarity.stop(selectedTaskDir)))
byId('start-all').addEventListener('click', () => runAction(() => window.clarity.startAll(selectedTaskDir)))
byId('resume').addEventListener('click', () => runAction(() => window.clarity.resume(selectedTaskDir)))

async function poll() {
  try {
    await refresh()
  } catch (error) {
    byId('task-error').textContent = error.message
  }
  setTimeout(poll, REFRESH_INTERVAL_MS)
}
poll()
