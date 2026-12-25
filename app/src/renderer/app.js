const COLUMNS = [
  ['todo', 'ToDo'],
  ['clarify', 'Clarify'],
  ['in_progress', 'InProgress'],
  ['review', 'Review'],
  ['waiting', 'Waiting'],
  ['done', 'Done'],
]
const COLUMN_NAMES = Object.fromEntries(COLUMNS)
const TASK_STATE_PRIORITY = ['clarify', 'review', 'in_progress', 'waiting', 'todo', 'done']
const STOP_REASONS = {
  user: 'Stopped by you',
  'app-quit': 'Stopped: app closed',
  crash: 'Stopped: app crashed',
}
const STATUS_ICONS = {
  Failed: 'failed',
  'Ready to start': 'play',
}
const COMPLEXITY_NAMES = { easy: 'Easy', mid: 'Medium', hard: 'Hard' }
const REFRESH_INTERVAL_MS = 1000
const CONTENT_COLUMN_IDS = { board: 'board', brief: 'brief', log: 'task-log' }
const MIN_COLUMN_WIDTH_PX = 150
const REPLY_TEXTS = {
  start: (name) => `You started ${name}`,
  answer: (name) => `You answered ${name}`,
  approve: (name) => `You approved ${name}`,
  changes: (name) => `You requested changes in ${name}`,
  'clarify-again': () => 'You asked to clarify again',
}
const BRIEF_TEXTS = {
  written: 'Clarified: brief written',
  rechecked: 'Clarified again: brief updated',
  updated: 'Brief updated',
}
const EVENT_ENTRIES = {
  created: () => ({ text: 'Task created' }),
  reply: ({ reply, text }, name) => ({ text: REPLY_TEXTS[reply]?.(name), detail: text }),
  'run-started': ({ resumed }) => ({ text: resumed ? 'Agent resumed' : 'Agent started' }),
  'run-finished': () => ({ text: 'Agent finished' }),
  'run-failed': ({ error }) => ({ text: 'Agent failed', detail: error, failed: true }),
  'run-stopped': ({ reason }) => ({ text: STOP_REASONS[reason] ?? 'Stopped' }),
  brief: ({ change }) => ({ text: BRIEF_TEXTS[change] }),
  'sub-task': ({ from, to }, name) => ({ text: subTaskChangeText(from, to, name), state: to }),
  'all-done': () => ({ text: 'All sub-tasks done' }),
}
const LOG_TITLES = {
  'sub-task': 'Agent log',
  task: 'Main agent log: no subagent works on this sub-task yet',
}

const byId = (id) => document.getElementById(id)
const taskDialog = byId('task-dialog')
const subTaskDialog = byId('sub-task-dialog')
const settingsDialog = byId('settings-dialog')
const settingSwitches = settingsDialog.querySelectorAll('[role=switch]')
const branchSelect = byId('branch')
const markdown = new marked.Marked({ renderer: { html: ({ text }) => escapeHtml(text) } })

let projects = []
let settings = { hideCompleted: false, showSubTaskDetails: true, hideEmptyColumns: true }
let columnWidths = null
let selectedTaskDir = null
let selectedProjectDir = null
let brief = null
let taskEvents = null
let branches = null
let pendingSwitch = null
let switchError = null
let openTaskDir = null
let openSubTaskId = null
const rendered = {}

function element(tag, properties = {}, ...children) {
  const node = Object.assign(document.createElement(tag), properties)
  node.append(...children)
  return node
}

const escapeHtml = (text) =>
  text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char])
const projectName = (project) => project.path.split('/').at(-1)

const needsUser = (subTask) => ['clarify', 'review'].includes(subTask.state) && !subTask.replyPending
const isStartable = (subTask) => subTask.state === 'todo' && !subTask.started && !subTask.replyPending
const isDone = (task) => task.subTasks.length > 0 && task.subTasks.every(({ state }) => state === 'done')
const taskState = ({ subTasks }) =>
  TASK_STATE_PRIORITY.find((state) => subTasks.some((subTask) => subTask.state === state)) ?? 'clarify'

function statusText(task) {
  if (task.status === 'running') return task.subTasks.length ? 'Running' : 'Clarifying'
  if (task.status === 'failed') return 'Failed'
  if (isDone(task)) return 'Done'
  if (canStartAll(task)) return 'Ready to start'
  if (task.status === 'idle' && task.subTasks.some(needsUser)) return 'Needs you'
  return STOP_REASONS[task.stopReason] ?? 'Stopped'
}

const isListed = (task) => !settings.hideCompleted || statusText(task) !== 'Done'

const iconImage = (icon) => byId(`${icon}-icon`).content.cloneNode(true)

function iconBadge(icon, label) {
  return element('small', { className: `badge ${icon}`, title: label, role: 'img', ariaLabel: label }, iconImage(icon))
}

const stateBadge = (state) => iconBadge(state, COLUMN_NAMES[state])
const decorativeStateIcon = (state) => element('small', { className: `badge ${state}` }, iconImage(state))

function complexityBadge(complexity) {
  const label = `Complexity: ${COMPLEXITY_NAMES[complexity]}`
  return element('small', { className: `badge complexity ${complexity}`, title: label, role: 'img', ariaLabel: label }, iconImage('complexity'))
}

const statusLabel = (text) => element('small', { className: 'muted', textContent: text })
const statusIcon = (text) =>
  ['Done', 'Running', 'Clarifying', 'Needs you'].includes(text) ? '' : iconBadge(STATUS_ICONS[text] ?? 'stopped', text)

const formatTime = (time) => new Date(time).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const timesText = ({ createdAt, updatedAt }) =>
  [createdAt && `Created ${formatTime(createdAt)}`, `Updated ${formatTime(updatedAt)}`].filter(Boolean).join(' · ')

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

const selectedDir = () => selectedTaskDir ?? selectedProjectDir

const projectInView = () =>
  projects.find(({ dir, tasks }) => dir === selectedProjectDir || tasks.some((task) => task.dir === selectedTaskDir))

const canClarifyAgain = (task) =>
  task.status !== 'running' && task.subTasks.some(({ state }) => ['todo', 'clarify'].includes(state))

const isProjectRunning = ({ briefStatus, tasks }) =>
  briefStatus === 'running' || tasks.some(({ status }) => status === 'running')

function renderTask(task) {
  const button = element(
    'button',
    { className: 'task', onclick: () => selectTask(task.dir) },
    stateBadge(taskState(task)),
    element('div', { textContent: task.title }),
    statusIcon(statusText(task)),
  )
  button.setAttribute('aria-current', task.dir === selectedTaskDir)
  return button
}

function renderProject(project) {
  const title = element('button', { className: 'project', textContent: projectName(project) })
  title.setAttribute('aria-current', project.dir === selectedProjectDir)
  title.addEventListener('click', (event) => {
    event.preventDefault()
    selectProject(project.dir)
  })
  const summary = element('summary', { title: project.path }, title)
  if (isProjectRunning(project)) summary.append(element('small', { className: 'muted', textContent: 'Running' }))
  const details = element('details', { open: !project.collapsed }, summary, ...project.tasks.filter(isListed).map(renderTask))
  details.addEventListener('toggle', () => {
    if (details.open !== project.collapsed) return
    runAction(() => window.clarity.collapse(project.dir, !details.open))
  })
  return details
}

const renderSidebar = () => byId('tasks').replaceChildren(...projects.map(renderProject))

function renderTaskState(state) {
  renderIfChanged('task-state', state, () => byId('task-state').replaceChildren(...(state ? [stateBadge(state)] : [])))
}

const EMPTY_VIEW = {
  dir: null,
  state: null,
  title: 'No tasks yet',
  path: '',
  activity: '',
  errors: [],
  canStop: false,
  canResume: false,
  clarifyButton: { hidden: true },
  tasks: [],
  showTaskNames: false,
  startAllTaskDir: null,
  isWritingBrief: false,
}

function projectView(project) {
  const running = project.briefStatus === 'running'
  return {
    dir: project.dir,
    state: null,
    title: projectName(project),
    path: project.path,
    activity: running ? `Describing project: ${project.activity ?? 'Starting'}` : '',
    errors: [project.briefError],
    canStop: running,
    canResume: false,
    clarifyButton: { hidden: running, className: 'primary', textContent: project.brief ? 'Clarify again' : 'Clarify' },
    tasks: project.tasks.filter(isListed),
    showTaskNames: true,
    startAllTaskDir: null,
    isWritingBrief: running,
  }
}

function taskView(project, task) {
  const running = task.status === 'running'
  return {
    dir: task.dir,
    state: taskState(task),
    title: task.title,
    path: project.path,
    activity: task.activity ?? statusLabel(statusText(task)),
    errors: [task.error, ...task.problems],
    canStop: running,
    canResume: canResume(task),
    clarifyButton: { hidden: !canClarifyAgain(task), className: '', textContent: 'Clarify again' },
    tasks: [task],
    showTaskNames: false,
    startAllTaskDir: canStartAll(task) ? task.dir : null,
    isWritingBrief: running && !task.subTasks.length,
  }
}

function selectedView(project) {
  if (!project) return EMPTY_VIEW
  if (selectedProjectDir) return projectView(project)
  return taskView(project, project.tasks.find(({ dir }) => dir === selectedTaskDir))
}

function renderHeader(view) {
  renderTaskState(view.state)
  byId('task-title').textContent = view.title
  byId('task-path').textContent = view.path
  byId('task-activity').replaceChildren(view.activity)
  byId('task-error').textContent = [...view.errors, switchError?.message].filter(Boolean).join('\n')
  byId('stop').hidden = !view.canStop
  byId('resume').hidden = !view.canResume
  Object.assign(byId('clarify'), view.clarifyButton)
}

function branchOptions({ current, detachedAt, branches }) {
  const options = branches.map(({ name, inOtherWorktree }) =>
    element('option', {
      value: name,
      textContent: inOtherWorktree ? `${name} (in another worktree)` : name,
      disabled: inOtherWorktree,
    }),
  )
  if (detachedAt) return [element('option', { value: '', textContent: `Detached at ${detachedAt}` }), ...options]
  if (branches.some(({ name }) => name === current)) return options
  return [element('option', { value: current, textContent: current }), ...options]
}

function renderBranchOptions(project, running, pendingName) {
  branchSelect.replaceChildren(...branchOptions(branches))
  branchSelect.value = pendingName ?? branches.current ?? ''
  branchSelect.disabled = running || Boolean(pendingName)
  branchSelect.title = running
    ? 'Cannot switch branch while an agent of this project is running'
    : branchSelect.selectedOptions[0]?.textContent ?? ''
  branchSelect.onchange = () => switchBranch(project.dir, branchSelect.value)
}

function renderBranches(project) {
  branchSelect.hidden = !branches
  if (!branches || branchSelect.matches(':open')) return
  const running = isProjectRunning(project)
  const pendingName = pendingSwitch?.projectDir === project.dir ? pendingSwitch.name : null
  renderIfChanged('branches', [branches, running, pendingName], () => renderBranchOptions(project, running, pendingName))
}

function renderBrief(view) {
  const article = byId('brief')
  article.hidden = !view.dir
  renderIfChanged('brief', [view.dir, brief, view.isWritingBrief], () => {
    if (!brief) article.replaceChildren()
    else if (brief.text !== null) article.innerHTML = markdown.parse(brief.text)
    else article.replaceChildren(element('p', { className: 'muted', textContent: view.isWritingBrief ? 'Writing the brief…' : 'No brief yet' }))
  })
  renderIfChanged('brief-scroll', view.dir, () => { article.scrollTop = 0 })
}

const columnName = (state) => COLUMN_NAMES[state] ?? state

function subTaskChangeText(from, to, name) {
  if (!to) return `${name} removed`
  if (!from) return `${name} added to ${columnName(to)}`
  return `${name}: ${columnName(from)} → ${columnName(to)}`
}

function eventTime(at) {
  const date = new Date(at)
  const isToday = date.toDateString() === new Date().toDateString()
  const day = isToday ? {} : { day: 'numeric', month: 'short' }
  return element('time', {
    title: date.toLocaleString([], { dateStyle: 'full', timeStyle: 'medium' }),
    textContent: date.toLocaleString([], { ...day, hour: '2-digit', minute: '2-digit' }),
  })
}

function renderTaskEvent(event, titles) {
  const name = event.title ?? titles[event.subTaskId] ?? event.subTaskId
  const { text, detail, state, failed } = EVENT_ENTRIES[event.kind]?.(event, name) ?? {}
  if (!text) return []
  const icon = COLUMN_NAMES[state] ? [decorativeStateIcon(state)] : []
  const item = element('li', {}, eventTime(event.at), element('div', {}, ...icon, text))
  if (detail) item.append(element('div', { className: `detail ${failed ? 'error' : 'muted'}`, title: detail, textContent: detail }))
  return [item]
}

function renderTaskLog(view) {
  const section = byId('task-log')
  const list = section.querySelector('ol')
  section.hidden = !view.dir || view.dir !== selectedTaskDir
  const events = taskEvents?.events ?? []
  const titles = Object.fromEntries(view.tasks.flatMap(({ subTasks }) => subTasks.map(({ id, title }) => [id, title])))
  renderIfChanged('task-log', [view.dir, new Date().toDateString(), events, titles], () => {
    const fromBottom = list.scrollHeight - list.scrollTop
    const isScrolled = list.scrollTop > 0
    list.replaceChildren(...events.toReversed().flatMap((event) => renderTaskEvent(event, titles)))
    if (isScrolled) list.scrollTop = list.scrollHeight - fromBottom
  })
  renderIfChanged('task-log-scroll', view.dir, () => { list.scrollTop = 0 })
}

const blockersNote = (blockers) => `After: ${blockers.map(({ id, title }) => title ?? id).join(', ')}`

function cardNote(subTask, blockers) {
  if (subTask.replyPending) return subTask.state === 'todo' ? 'Start requested' : 'Reply sent, waiting for agent'
  if (blockers.length) return blockersNote(blockers)
  return subTask.note
}

const spinner = (label) => element('small', { className: 'spinner', title: label, role: 'img', ariaLabel: label })

function playButton(label, onclick, disabled = false) {
  return element('button', { className: 'start', title: label, ariaLabel: label, disabled, onclick }, iconImage('play'))
}

function renderCard(task, subTask, showTask) {
  const startable = isStartable(subTask)
  const blockers = subTask.state === 'todo' ? unmetDependencies(task, subTask) : []
  const note = settings.showSubTaskDetails && cardNote(subTask, blockers)
  const open = element('button', { className: 'open', onclick: () => openSubTask(task, subTask) }, subTask.title ?? subTask.id)
  if (showTask) open.append(element('div', { className: 'task muted', textContent: task.title }))
  if (note) open.append(element('div', { className: 'note', textContent: note }))
  const footer = element('div', { className: 'footer' })
  if (startable) {
    const onclick = () => runAction(() => window.clarity.reply(task.dir, { subTaskId: subTask.id, kind: 'start' }))
    footer.append(playButton('Start', onclick, blockers.length > 0))
  }
  if (subTask.complexity) footer.append(complexityBadge(subTask.complexity))
  if (subTask.replyPending) footer.append(spinner('Agent is processing your reply'))
  const card = element('div', { className: 'card' }, open)
  if (footer.childElementCount) card.append(footer)
  return card
}

const startAllButton = (taskDir) => playButton('Start all', () => runAction(() => window.clarity.startAll(taskDir)))

function renderColumn(state, cards, ...actions) {
  const count = element('span', { textContent: cards.length || '' })
  return element('section', {}, element('h3', {}, decorativeStateIcon(state), COLUMN_NAMES[state], ...actions, count), ...cards)
}

const cardsIn = (state, { tasks, showTaskNames }) =>
  tasks.flatMap((task) =>
    task.subTasks.filter((subTask) => subTask.state === state).map((subTask) => renderCard(task, subTask, showTaskNames)),
  )

const boardColumns = (view) =>
  COLUMNS.map(([state]) => [state, cardsIn(state, view)])
    .filter(([, cards]) => cards.length || !settings.hideEmptyColumns)
    .map(([state, cards]) => {
      const actions = state === 'todo' && view.startAllTaskDir ? [startAllButton(view.startAllTaskDir)] : []
      return renderColumn(state, cards, ...actions)
    })

function renderBoard(view) {
  const board = byId('board')
  const tasks = view.tasks.filter(({ subTasks }) => subTasks.length)
  board.hidden = !tasks.length
  const cards = tasks.map(({ dir, title, subTasks }) => [dir, title, subTasks])
  const snapshot = [view.dir, view.startAllTaskDir, settings.showSubTaskDetails, settings.hideEmptyColumns, cards]
  renderIfChanged('board', snapshot, () => board.replaceChildren(...boardColumns(view)))
}

const visibleColumns = () => Object.keys(CONTENT_COLUMN_IDS).filter((name) => !byId(CONTENT_COLUMN_IDS[name]).hidden)

function renderColumnWidths() {
  byId('content').style.gridTemplateColumns = visibleColumns()
    .map((name) => `minmax(${MIN_COLUMN_WIDTH_PX}px, ${columnWidths[name]}fr)`)
    .join(' 1px ')
}

function dragDivider(divider, { button, pointerId, clientX: startX }) {
  if (button !== 0) return
  const { left, right } = divider.dataset
  const initialWidths = columnWidths
  const widthOf = (name) => byId(CONTENT_COLUMN_IDS[name]).getBoundingClientRect().width
  const leftWidth = widthOf(left)
  const available = leftWidth + widthOf(right)
  // Columns held at the minimum width are wider than their weight, the smallest ratio belongs to the others.
  const pixelsPerWeight = Math.min(...visibleColumns().map((name) => widthOf(name) / columnWidths[name]))
  divider.setPointerCapture(pointerId)
  divider.onpointermove = ({ clientX }) => {
    const wanted = leftWidth + clientX - startX
    const width = Math.min(Math.max(wanted, MIN_COLUMN_WIDTH_PX), available - MIN_COLUMN_WIDTH_PX)
    columnWidths = {
      ...columnWidths,
      [left]: width / pixelsPerWeight,
      [right]: (available - width) / pixelsPerWeight,
    }
    renderColumnWidths()
  }
  divider.onlostpointercapture = () => {
    divider.onpointermove = null
    if (columnWidths !== initialWidths) runAction(() => window.clarity.updateSettings({ columnWidths }))
  }
}

// Untouched parts keep their DOM nodes, otherwise a click is lost when a refresh lands in the middle of it.
function renderIfChanged(part, data, renderPart) {
  const snapshot = JSON.stringify(data)
  if (rendered[part] === snapshot) return
  rendered[part] = snapshot
  renderPart()
}

function render() {
  const project = projectInView()
  if (switchError?.projectDir !== project?.dir) switchError = null
  if (branches?.projectDir !== project?.dir) branches = null
  const sidebar = projects.map(({ activity, ...project }) => ({
    ...project,
    tasks: project.tasks.map(({ activity, ...rest }) => rest),
  }))
  renderIfChanged('sidebar', [selectedTaskDir, selectedProjectDir, settings.hideCompleted, sidebar], renderSidebar)
  renderBranches(project)
  const view = selectedView(project)
  if (brief?.dir !== view.dir) brief = null
  if (taskEvents?.dir !== view.dir) taskEvents = null
  renderHeader(view)
  renderBoard(view)
  renderBrief(view)
  renderTaskLog(view)
  renderColumnWidths()
}

function selectTask(taskDir) {
  selectedTaskDir = taskDir
  selectedProjectDir = null
  render()
  runAction(() => {})
}

function selectProject(projectDir) {
  selectedProjectDir = projectDir
  selectedTaskDir = null
  runAction(() => {})
}

async function refresh() {
  projects = await window.clarity.board()
  settings = await window.clarity.settings()
  columnWidths ??= settings.columnWidths
  if (!selectedTaskDir && !selectedProjectDir) {
    selectedTaskDir = projects[0]?.tasks.find(isListed)?.dir ?? null
    selectedProjectDir = selectedTaskDir ? null : projects[0]?.dir ?? null
  }
  const [dir, projectDir] = [selectedDir(), projectInView()?.dir]
  const [text, events, projectBranches] = await Promise.all([
    dir && window.clarity.readBrief(dir),
    selectedTaskDir && window.clarity.readTaskEvents(selectedTaskDir),
    projectDir && window.clarity.readBranches(projectDir),
  ])
  if (dir !== selectedDir()) return
  brief = { dir, text }
  taskEvents = events && { dir, events }
  branches = projectBranches && { ...projectBranches, projectDir }
  render()
  await refreshLog()
}

async function runAction(action) {
  try {
    await action()
    await refresh()
  } catch (error) {
    byId('task-error').textContent = error.message
  }
}

async function switchBranch(projectDir, name) {
  pendingSwitch = { projectDir, name }
  render()
  try {
    await window.clarity.switchBranch(projectDir, name)
    switchError = null
  } catch (error) {
    switchError = { projectDir, message: error.message }
  }
  await runAction(() => {})
  pendingSwitch = null
  render()
}

function linkButton(icon, label, title, action, error) {
  const button = element('button', { type: 'button', title }, iconImage(icon), element('span', { textContent: label }))
  button.addEventListener('click', () => {
    error.textContent = ''
    action().catch((failure) => { error.textContent = failure.message })
  })
  return button
}

const subTaskLinks = (subTask, error) => [
  subTask.branch && linkButton('branch', subTask.branch.split('/').at(-1), `Copy branch ${subTask.branch}`,
    () => window.clarity.copyText(subTask.branch), error),
  subTask.worktree && linkButton('folder', 'Worktree', `Open ${subTask.worktree}`,
    () => window.clarity.openDirectory(subTask.worktree), error),
].filter(Boolean)

function openSubTask(task, subTask) {
  openTaskDir = task.dir
  openSubTaskId = subTask.id
  const awaited = needsUser(subTask) ? subTask.state : null
  const blockers = subTask.state === 'todo' ? unmetDependencies(task, subTask) : []
  const form = subTaskDialog.querySelector('form')
  form.reset()
  form.querySelector('h2').textContent = subTask.title ?? subTask.id
  form.querySelector('.error').textContent = ''
  byId('sub-task-state').replaceChildren(decorativeStateIcon(subTask.state), COLUMN_NAMES[subTask.state])
  byId('sub-task-links').replaceChildren(...subTaskLinks(subTask, form.querySelector('.error')))
  const withLog = showsLog(subTask)
  byId('sub-task-state').append(statusLabel(timesText(subTask)))
  const descriptionDetails = byId('sub-task-description-details')
  byId('sub-task-description').textContent = withLog ? '' : subTask.description ?? ''
  descriptionDetails.hidden = !withLog || !subTask.description
  descriptionDetails.open = false
  descriptionDetails.querySelector('.text').textContent = subTask.description ?? ''
  byId('sub-task-log').hidden = !withLog
  byId('sub-task-log').querySelector('ol').replaceChildren()
  delete rendered.log
  byId('sub-task-note').textContent = blockers.length ? blockersNote(blockers) : subTask.note ?? ''
  form.elements.text.hidden = !awaited
  form.elements.text.placeholder = awaited === 'review' ? 'Comment, required to request changes' : 'Your answer'
  form.querySelector('[value=answer]').hidden = awaited !== 'clarify'
  form.querySelector('[value=start]').hidden = !isStartable(subTask)
  form.querySelector('[value=start]').disabled = blockers.length > 0
  form.querySelector('[value=approve]').hidden = awaited !== 'review'
  form.querySelector('[value=changes]').hidden = awaited !== 'review'
  subTaskDialog.showModal()
  if (withLog) form.querySelector('[data-close]').focus()
  refreshLog().catch((error) => { form.querySelector('.error').textContent = error.message })
}

const showsLog = (subTask) => subTask.state === 'in_progress'

function renderLog({ source, entries }) {
  const section = byId('sub-task-log')
  const list = section.querySelector('ol')
  const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 8
  section.querySelector('h3').textContent = LOG_TITLES[source]
  const items = entries.map(({ kind, text }) => element('li', { className: kind, textContent: text }))
  list.replaceChildren(...(items.length ? items : [element('li', { className: 'tool', textContent: 'No activity yet' })]))
  if (atBottom) list.scrollTop = list.scrollHeight
}

async function refreshLog() {
  if (!subTaskDialog.open || byId('sub-task-log').hidden) return
  const [taskDir, subTaskId] = [openTaskDir, openSubTaskId]
  const log = await window.clarity.readSubTaskLog(taskDir, subTaskId)
  if (!subTaskDialog.open || taskDir !== openTaskDir || subTaskId !== openSubTaskId) return
  renderIfChanged('log', log, () => renderLog(log))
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
  selectedProjectDir = null
  selectedTaskDir = await window.clarity.createTask({ ...Object.fromEntries(data), auto: data.has('auto') })
})

submitWith(subTaskDialog, (data, submitter) =>
  window.clarity.reply(openTaskDir, {
    subTaskId: openSubTaskId,
    kind: submitter.value,
    text: data.get('text'),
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

const isCmdWith = (key, event) =>
  event.key === key && event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey

document.addEventListener('keydown', (event) => {
  if (!isCmdWith('n', event) || document.querySelector('dialog[open]')) return
  event.preventDefault()
  byId('new-task').click()
})

taskDialog.addEventListener('keydown', (event) => {
  if (!isCmdWith('Enter', event)) return
  event.preventDefault()
  if (!event.repeat) taskDialog.querySelector('form').requestSubmit()
})

taskDialog.querySelector('[name=auto]').addEventListener('change', ({ target }) =>
  runAction(() => window.clarity.updateSettings({ auto: target.checked })),
)

byId('settings').addEventListener('click', () => {
  settingSwitches.forEach((input) => { input.checked = settings[input.name] })
  settingsDialog.showModal()
})

settingSwitches.forEach((input) =>
  input.addEventListener('change', () =>
    runAction(() => window.clarity.updateSettings({ [input.name]: input.checked })),
  ),
)

byId('choose-directory').addEventListener('click', async () => {
  const directory = await window.clarity.chooseDirectory()
  if (directory) renderPaths([...new Set([directory, ...recentPaths()])])
})

byId('new-project').addEventListener('click', () => runAction(async () => {
  const directory = await window.clarity.chooseDirectory()
  if (!directory) return
  selectedProjectDir = await window.clarity.createProject(directory)
  selectedTaskDir = null
}))

byId('clarify').addEventListener('click', () => runAction(() => {
  if (selectedTaskDir) return window.clarity.clarifyTask(selectedTaskDir)
  const project = projects.find(({ dir }) => dir === selectedProjectDir)
  return window.clarity.createProject(project.path)
}))

byId('stop').addEventListener('click', () => runAction(() => window.clarity.stop(selectedDir())))
byId('resume').addEventListener('click', () => runAction(() => window.clarity.resume(selectedTaskDir)))

document.querySelectorAll('.divider').forEach((divider) =>
  divider.addEventListener('pointerdown', (event) => dragDivider(divider, event)),
)

async function poll() {
  try {
    await refresh()
  } catch (error) {
    byId('task-error').textContent = error.message
  }
  setTimeout(poll, REFRESH_INTERVAL_MS)
}
poll()
