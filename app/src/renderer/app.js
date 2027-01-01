const COLUMNS = [
  ['clarify', 'Clarify'],
  ['todo', 'To do'],
  ['in_progress', 'In progress'],
  ['review', 'Review'],
  ['done', 'Done'],
]
const COLUMN_NAMES = Object.fromEntries(COLUMNS)
const TASK_STATE_PRIORITY = ['clarify', 'review', 'in_progress', 'todo', 'done']
const RECHECKED_STATES = ['todo', 'clarify']
const PROJECT_DOTS = { attention: 'Needs you', running: 'Running' }
const MAX_PROJECT_DOTS = 3
const STOP_REASONS = {
  user: 'Stopped by you',
  'app-quit': 'Stopped: app closed',
  crash: 'Stopped: app crashed',
}
const STATUS_ICONS = {
  Failed: 'failed',
  'Ready to start': 'play',
}
const PENDING_TEXTS = { todo: 'Start requested', in_progress: 'Resume requested' }
const COMPLEXITY_NAMES = { easy: 'Easy', mid: 'Medium', hard: 'Hard' }
const WAITING_FOR_TARGET = 'Awaiting clean target branch'
const REFRESH_INTERVAL_MS = 1000
const MIN_LOG_HEIGHT_PX = 80
const MIN_CONTENT_HEIGHT_PX = 160
const REPLY_TEXTS = {
  start: (name) => ['Started ', { name }],
  answer: (name) => ['Answered ', { name }],
  approve: (name) => ['Approved ', { name }],
  changes: (name) => ['Requested changes in ', { name }],
  resume: (name) => ['Resumed ', { name }],
  'clarify-again': () => 'Asked to clarify again',
}
const SPEC_TEXTS = {
  writing: 'Writing the spec',
  written: 'Wrote the spec',
  rechecked: 'Clarified again: updated the spec',
  updated: 'Updated the spec',
}
const RUN_STOPS = {
  user: { who: 'You', text: 'Stopped the agent' },
  'app-quit': { who: 'App', text: 'Stopped the agent: app closed' },
  crash: { who: 'App', text: 'Agent stopped: app crashed' },
}
// `who` is the actor of the event. `text` is a string or a list of strings, `{ name }` of sub-tasks and `{ state }` columns.
const EVENT_ENTRIES = {
  created: () => ({ who: 'You', text: 'Created the task' }),
  reply: ({ reply, text }, name) => ({ who: 'You', text: REPLY_TEXTS[reply]?.(name), detail: text }),
  'run-started': ({ resumed }) => ({ who: 'Agent', text: resumed ? 'Resumed' : 'Started' }),
  'run-finished': () => ({ who: 'Agent', text: 'Finished' }),
  'run-failed': ({ error }) => ({ who: 'Agent', text: 'Failed', detail: error, failed: true }),
  'run-stopped': ({ reason }) => RUN_STOPS[reason] ?? { who: 'Agent', text: 'Stopped' },
  spec: ({ change }) => ({ who: 'Agent', text: SPEC_TEXTS[change] }),
  'sub-task-stopped': (_, name) => ({ who: 'You', text: ['Stopped ', { name }] }),
  'merge-triggered': () => ({ who: 'You', text: 'Merge triggered' }),
  'sub-task': subTaskChangeEntry,
  'all-done': () => ({ who: 'Agent', text: ['All sub-tasks ', { state: 'done' }] }),
  'worker-started': ({ resumed }, name) => ({ who: 'Agent', text: [resumed ? 'Resumed the worker of ' : 'Started a worker for ', { name }] }),
  'worker-finished': workerFinishedEntry,
  'planner-started': plannerStartedEntry,
  'planner-finished': ({ status }) => PLANNER_ENDS[status] && { who: 'Agent', text: PLANNER_ENDS[status] },
  'tool-failed': toolFailedEntry,
  decision: decisionEntry,
  git: gitEntry,
  'review-started': ({ round }) => ({ who: 'Agent', text: round > 1 ? 'Started to review the fix' : 'Started to review the change' }),
  'review-finished': reviewFinishedEntry,
}
const ref = (value) => ({ ref: value ?? '?' })
const shortCommit = (commit) => (commit ? ` at ${commit.slice(0, 7)}` : '')
const GIT_TEXTS = {
  'task-branch': ({ branch, from }) => ['Created the task branch ', ref(branch), ' from ', ref(from)],
  'sub-task-branch': ({ branch, from, reused }, name) => reused
    ? ['Recreated the worktree of ', ref(branch), ' for ', { name }]
    : ['Created ', ref(branch), ' from ', ref(from), ' for ', { name }],
  'sub-task-merged': ({ into, commits }, name) => ['Merged ', { name }, ` (${commits} commit${commits === 1 ? '' : 's'}) into `, ref(into)],
  'sub-task-conflict': ({ into, uncommitted }, name) => uncommitted
    ? ['Cannot merge ', { name }, ': its worktree has uncommitted changes']
    : ['Cannot merge ', { name }, ' into ', ref(into), ': conflicts'],
  'sub-task-dropped': ({ branch }, name) => ['Removed ', ref(branch), ' of ', { name }, ': nothing to merge'],
  'merge-queued': ({ branch, into }) => ['Waiting for a clean ', ref(into), ' to merge ', ref(branch)],
  merged: ({ branch, into, commit }) => ['Merged ', ref(branch), ' into ', ref(into), shortCommit(commit)],
  'feature-branch': ({ branch, commit }) => ['Kept the feature branch ', ref(branch), shortCommit(commit)],
  'no-changes': ({ branch }) => ['Removed ', ref(branch), ': no changes'],
  'branch-renamed': ({ from, to }) => ['Renamed ', ref(from), ' to ', ref(to)],
  'merge-failed': () => 'Cannot finish the task branch',
  'pull-request': () => 'Opened a pull request',
  'pull-request-failed': () => 'Cannot open a pull request',
}
function reviewFinishedEntry({ status, concerns, error }) {
  if (status === 'failed') return { who: 'Agent', text: 'Review failed', detail: error, failed: true }
  if (status === 'stopped') return { who: 'Agent', text: 'Review stopped' }
  return { who: 'Agent', text: concerns ? `Review found ${concerns} concern${concerns === 1 ? '' : 's'}` : 'Review found no concerns' }
}
const SURFACE_KINDS = {
  endpoint: 'Endpoint', 'db-query': 'DB query', migration: 'Migration', schema: 'Schema', 'public-api': 'Public API',
  message: 'Message', config: 'Config', permission: 'Permission', dependency: 'Dependency',
}
// A failed planner is shown by run-failed, with its error.
const PLANNER_ENDS = { finished: 'The planner finished', stopped: 'The planner stopped' }
const WORKER_OUTCOMES = {
  committed: 'committed its change',
  'nothing-to-build': 'found nothing to build',
  question: 'has a question',
  waiting: 'waits for other sub-tasks',
}
const DELETE_TEXTS = {
  project: 'This deletes the tasks, specs, logs and worktrees of the project, including uncommitted changes in the worktrees. Running agents are stopped first. You cannot undo this.',
  task: 'This deletes the spec, sub-tasks, logs, attached files and worktrees of the task, including uncommitted changes in the worktrees. A running agent is stopped first. You cannot undo this.',
  subTask: 'This deletes the sub-task and its worktree, including uncommitted changes in it. Its worker is stopped, the other sub-tasks continue. Merged commits and the branch stay. You cannot undo this.',
}
const LOG_TITLES = {
  'sub-task': 'Worker log',
  task: 'Planner log: no worker has started on this sub-task yet',
}

const byId = (id) => document.getElementById(id)
const taskDialog = byId('task-dialog')
const sourceDirSelect = taskDialog.querySelector('[name=sourceDir]')
const subTaskDialog = byId('sub-task-dialog')
const settingsDialog = byId('settings-dialog')
const deleteDialog = byId('delete-dialog')
const attachmentList = byId('attachments')
const settingInputs = document.querySelectorAll('[data-setting]')
const taskLog = byId('task-log')
const logList = taskLog.querySelector('ol')
const markdown = new marked.Marked({ renderer: { html: ({ text }) => escapeHtml(text) } })

// Selected like a project directory, but nothing can be read from it.
const ALL_PROJECTS = 'all-projects'

let projects = []
let settings = { hideCompleted: false, hideSubTaskDetails: false, hideEmptyColumns: true, logOpen: true, logHeight: 220 }
let logHeight = null
let selectedTaskDir = null
let selectedProjectDir = null
let manualTab = null
let spec = null
let taskEvents = null
let results = null
let trace = null
let projectRead = null
let sourceBranch = null
let openTaskDir = null
let openSubTaskId = null
let openQuestions = []
let confirmedDeletion = null
let logDir = null
let attachments = []
// `projects` can be older than the last typed text or a pressed Implement.
const draftTexts = new Map()
const implementedDrafts = new Set()
// Implement waits for the last change of the files, otherwise the agent could miss a file that is still being added.
const draftFileChanges = new Map()
const draftFileErrors = new Map()
const rendered = {}

function element(tag, properties = {}, ...children) {
  const node = Object.assign(document.createElement(tag), properties)
  node.append(...children)
  return node
}

function symbolIcon(name) {
  const namespace = 'http://www.w3.org/2000/svg'
  const svg = document.createElementNS(namespace, 'svg')
  const use = document.createElementNS(namespace, 'use')
  use.setAttribute('href', `#i-${name}`)
  svg.setAttribute('class', 'icon')
  svg.setAttribute('aria-hidden', 'true')
  svg.append(use)
  return svg
}

const escapeHtml = (text) =>
  text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char])
const projectName = (project) => project.path.split('/').at(-1)
const titleWithProject = (project, task) => `${projectName(project)}: ${task.title}`

const needsUser = (subTask) => ['clarify', 'review'].includes(subTask.state) && !subTask.replyPending
const STARTED_STATES = ['in_progress', 'review', 'done']
const isTaskStarted = (task) => task.subTasks.some(({ state }) => STARTED_STATES.includes(state))
const isAwaitingStart = (subTask) => subTask.state === 'todo' && !subTask.replyPending
const isBriefEditable = (task, subTask) => isAwaitingStart(subTask) && !isTaskStarted(task)
const isStartable = (subTask) => isAwaitingStart(subTask) && !subTask.started
const isDone = (task) => task.subTasks.length > 0 && task.subTasks.every(({ state }) => state === 'done')

// Like IsPullRequestPending of taskbranch: the branch is finished, the pull request neither created nor failed.
const pullRequestState = (task) => !task.featureBranch || !task.branchFinalized || !task.createPullRequest || !task.featureCommit
  ? null
  : task.pullRequestUrl ? 'created' : task.pullRequestError ? 'failed' : 'creating'

// A pull request is part of finishing the task: cards stay in progress while it is created and return to review when it
// fails.
function pendingBranchState(task) {
  if (task.waitingForTarget || task.awaitingReview || pullRequestState(task) === 'failed') return 'review'
  if (pullRequestState(task) === 'creating') return 'in_progress'
  if (task.taskBranch && !task.branchFinalized && isDone(task)) return 'in_progress'
  return null
}

// A task that requires review keeps its merged sub-tasks in progress until the user approves the whole task, so cards
// only move forward.
const holdsMerged = (task) => task.requireReview && task.taskBranch && !task.branchFinalized
const boardState = (task, subTask) => subTask.state === 'done' && holdsMerged(task) ? 'in_progress' : subTask.state

function taskState(task) {
  return pendingBranchState(task)
    ?? TASK_STATE_PRIORITY.find((state) => task.subTasks.some((subTask) => boardState(task, subTask) === state))
    ?? 'clarify'
}

const isDraft = (task) => task.status === 'draft'

function statusText(task) {
  if (isDraft(task)) return 'Draft'
  if (task.status === 'running' && task.reviews?.at(-1)?.status === 'running') return 'Reviewing'
  if (task.status === 'running') return task.subTasks.length ? 'Running' : 'Writing spec'
  if (task.status === 'failed') return 'Failed'
  if (task.waitingForTarget) return WAITING_FOR_TARGET
  if (task.awaitingReview || pullRequestState(task) === 'failed') return 'Needs you'
  if (pullRequestState(task) === 'creating') return 'Creating PR'
  if (isDone(task) && (!task.taskBranch || task.branchFinalized)) return 'Done'
  if (canStartAll(task)) return 'Ready to start'
  if (task.status === 'idle' && task.subTasks.some(needsUser)) return 'Needs you'
  return STOP_REASONS[task.stopReason] ?? 'Stopped'
}

const isCompleted = (task) => statusText(task) === 'Done'
const isListed = (task) => !settings.hideCompleted || !isCompleted(task)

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

const statusIcon = (text) =>
  ['Draft', 'Done', 'Running', 'Writing spec', 'Needs you', WAITING_FOR_TARGET].includes(text) ? '' : iconBadge(STATUS_ICONS[text] ?? 'stopped', text)

const formatTime = (time) => new Date(time).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

const canStartAll = (task) => task.subTasks.some(isStartable)

function unmetDependencies(task, subTask) {
  return task.subTasks.filter(({ id, state }) => subTask.dependsOn?.includes(id) && state !== 'done')
}

const canContinue = (task, subTask) =>
  subTask.started && subTask.state !== 'done' && !unmetDependencies(task, subTask).length

function canResume(task) {
  if (isDraft(task) || task.status === 'running') return false
  if (task.status !== 'idle') return true
  if (!task.subTasks.length) return true
  return !task.subTasks.some(needsUser) && task.subTasks.some((subTask) => canContinue(task, subTask))
}

const selectedDir = () => selectedTaskDir ?? selectedProjectDir

const isAllProjectsSelected = () => selectedProjectDir === ALL_PROJECTS

const projectInView = () =>
  projects.find(({ dir, tasks }) => dir === selectedProjectDir || tasks.some((task) => task.dir === selectedTaskDir))

const selectedTask = (project) => project?.tasks.find(({ dir }) => dir === selectedTaskDir) ?? null

const isSpecPhase = ({ subTasks, rechecking }) => !subTasks.length || rechecking

const canStop = (task) => task.status === 'running' && !task.stopReason

const canStopSubTask = (task, { state, stopped, replyPending }) =>
  canStop(task) && state === 'in_progress' && !stopped && !replyPending

const stoppableTaskDirs = (tasks) =>
  tasks.filter((task) => task.subTasks.length && canStop(task)).map(({ dir }) => dir)

const canClarifyAgain = (task) =>
  task.status !== 'running' && task.subTasks.some(({ state }) => RECHECKED_STATES.includes(state))

function taskIcon(task) {
  const status = statusText(task)
  if (status === 'Draft') return iconBadge('draft', status)
  if (status === 'Writing spec') return spinner(status)
  return stateBadge(taskState(task))
}

function renderTask(task) {
  const button = element(
    'button',
    { className: 'task', onclick: () => selectTask(task.dir) },
    taskIcon(task),
    element('span', { textContent: task.title }),
    statusIcon(statusText(task)),
  )
  button.setAttribute('aria-current', task.dir === selectedTaskDir)
  return button
}

function taskDot(task) {
  if (isDraft(task)) return null
  if (task.status === 'running') return task.subTasks.some(needsUser) ? 'attention' : 'running'
  return ['clarify', 'review'].includes(taskState(task)) ? 'attention' : null
}

function projectDots({ specStatus, tasks }) {
  const dots = [...tasks.map(taskDot), specStatus === 'running' ? 'running' : null]
  const attention = dots.filter((dot) => dot === 'attention')
  const running = dots.filter((dot) => dot === 'running')
  const attentionLimit = MAX_PROJECT_DOTS - Math.min(running.length, 1)
  return [...attention.slice(0, attentionLimit), ...running].slice(0, MAX_PROJECT_DOTS)
}

function renderDot(dot) {
  const label = PROJECT_DOTS[dot]
  return element('small', { className: dot, title: label, role: 'img', ariaLabel: label })
}

function renderProject(project) {
  const dots = element('span', { className: 'dots' }, ...projectDots(project).map(renderDot))
  const title = element('button', { className: 'project' }, projectName(project), dots)
  title.setAttribute('aria-current', project.dir === selectedProjectDir)
  title.addEventListener('click', (event) => {
    event.preventDefault()
    selectProject(project.dir)
  })
  const summary = element('summary', { title: project.path }, symbolIcon('chevron-right'), symbolIcon('folder'), title)
  const tasks = element('div', { className: 'tasks' }, ...project.tasks.filter(isListed).map(renderTask))
  const details = element('details', { open: !project.collapsed }, summary, tasks)
  details.addEventListener('toggle', () => {
    if (details.open !== project.collapsed) return
    runAction(() => window.clarity.collapse(project.dir, !details.open))
  })
  return details
}

function renderSidebar() {
  byId('all-projects').setAttribute('aria-current', isAllProjectsSelected())
  byId('tasks').replaceChildren(...projects.map(renderProject))
}

const EMPTY_VIEW = {
  dir: null,
  title: 'No tasks yet',
  pullRequestUrl: null,
  canCreatePullRequest: false,
  branches: [],
  directories: [],
  brief: null,
  attachments: [],
  errors: [],
  canStopSpec: false,
  canResumeSpec: false,
  canResumeBoard: false,
  clarifyLabel: null,
  tasks: [],
  hiddenTasks: 0,
  progress: { running: false, done: 0, total: 0 },
  showTaskNames: false,
  startAllTaskDir: null,
  stoppableTaskDirs: [],
  isWritingSpec: false,
  isDraft: false,
  hasSpec: true,
  hasResults: false,
}

function projectClarifyLabel({ spec, tasksToFold }) {
  if (!spec) return 'Clarify'
  return tasksToFold.length ? `Update spec (${tasksToFold.length})` : 'Re-Spec'
}

const directoriesOf = (sourceDir, clarityDir) => [['Source', sourceDir], ['Clarity', clarityDir]]

const subTaskDirectories = (project, task, { worktreeDir }) =>
  [...directoriesOf(project.path, task.dir), ...(worktreeDir ? [['Worktree', worktreeDir]] : [])]

function projectView(project) {
  const running = project.specStatus === 'running'
  const tasks = project.tasks.filter(isListed)
  return {
    ...EMPTY_VIEW,
    dir: project.dir,
    isProject: true,
    title: projectName(project),
    directories: directoriesOf(project.path, project.dir),
    errors: [project.specError],
    canStopSpec: running,
    clarifyLabel: running ? null : projectClarifyLabel(project),
    tasks,
    hiddenTasks: project.tasks.length - tasks.length,
    progress: boardProgress(project.tasks),
    showTaskNames: true,
    stoppableTaskDirs: stoppableTaskDirs(tasks),
    isWritingSpec: running,
    hasResults: project.tasks.some(isCompleted),
  }
}

function allProjectsView() {
  const allTasks = projects.flatMap((project) => project.tasks.map((task) => ({ ...task, projectName: projectName(project) })))
  const tasks = allTasks.filter(isListed)
  return {
    ...EMPTY_VIEW,
    dir: ALL_PROJECTS,
    title: 'All projects',
    tasks,
    hiddenTasks: allTasks.length - tasks.length,
    progress: boardProgress(allTasks),
    showTaskNames: true,
    hasSpec: false,
    hasResults: allTasks.some(isCompleted),
  }
}

const isWorkedOn = (task, { state, stopped }) => task.status === 'running' && state === 'in_progress' && !stopped

function boardProgress(tasks) {
  let done = 0
  let total = 0
  for (const task of tasks) {
    total += task.subTasks.length
    if (!pendingBranchState(task)) done += task.subTasks.filter((subTask) => boardState(task, subTask) === 'done').length
  }
  return {
    running: tasks.some((task) => task.subTasks.some((subTask) => isWorkedOn(task, subTask))),
    done,
    total,
  }
}

function finishedFeatureBranchLabel(task) {
  if (!task.featureCommit) return 'No changes to push'
  return `${pullRequestText(task)} · ${task.taskBranch.name}`
}

function pullRequestText(task) {
  if (!task.createPullRequest) return 'Ready to push'
  if (task.pullRequestUrl) return 'Pull request created'
  return task.pullRequestError ? 'Pull request failed' : 'Creating pull request…'
}

function subTaskApprovalLabel(task, subTask) {
  if (!task.taskBranch) return 'Approve and merge'
  const isLast = task.subTasks.every(({ id, state }) => id === subTask.id || state === 'done')
  return isLast && !task.requireReview && !task.featureBranch ? 'Approve and merge' : 'Approve and continue'
}

function taskBranchLabel(task) {
  const { name: branch, target } = task.taskBranch
  if (task.waitingForTarget) return 'Merge queued · ' + branch + ' → ' + target
  if (task.featureBranch) {
    if (task.branchFinalized) return finishedFeatureBranchLabel(task)
    return `${task.awaitingReview ? 'Review feature branch' : 'Feature branch'} · ${branch}`
  }
  if (task.branchFinalized) return task.mergedCommit ? `Merged into ${target}` : 'No changes to merge'
  const mode = task.awaitingReview ? 'Review' : task.requireReview ? 'Review before merge' : 'Automatic merge'
  return `${mode} · ${branch} → ${target}`
}

function taskView(project, task) {
  const progress = boardProgress([task])
  return {
    ...EMPTY_VIEW,
    dir: task.dir,
    title: titleWithProject(project, task),
    awaitingReview: task.awaitingReview,
    pullRequestUrl: task.pullRequestUrl?.startsWith('https://') ? task.pullRequestUrl : null,
    canCreatePullRequest: Boolean(task.pullRequestError),
    branches: [
      ...(task.taskBranch ? [taskBranchLabel(task)] : []),
      ...task.subTasks.filter(({ branch, worktreeDir }) => branch && worktreeDir).map(({ branch }) => branch),
    ],
    directories: [
      ...directoriesOf(project.path, task.dir),
      ...(task.taskWorktreeDir ? [['Task worktree', task.taskWorktreeDir]] : []),
    ],
    brief: task.description ?? null,
    attachments: task.attachments ?? [],
    errors: [task.error, task.mergeError, task.pullRequestError, draftFileErrors.get(task.dir), ...task.problems],
    canStopSpec: canStop(task) && isSpecPhase(task),
    canResumeSpec: canResume(task) && isSpecPhase(task),
    canResumeBoard: canResume(task),
    clarifyLabel: canClarifyAgain(task) ? 'Re-Spec' : null,
    tasks: [task],
    progress,
    startAllTaskDir: canStartAll(task) ? task.dir : null,
    stoppableTaskDirs: stoppableTaskDirs([task]),
    isWritingSpec: task.status === 'running' && isSpecPhase(task),
    isDraft: isDraft(task),
    hasResults: task.subTasks.some(({ state }) => state === 'done'),
  }
}

function selectedView(project) {
  if (isAllProjectsSelected()) return allProjectsView()
  if (!project) return EMPTY_VIEW
  if (selectedProjectDir) return projectView(project)
  return taskView(project, selectedTask(project))
}

function actionsMenu({ label = 'Actions', directories, directoryButton, onDelete }) {
  const closeAndDelete = () => {
    menu.hidePopover()
    onDelete()
  }
  const paths = element('h5', { textContent: 'Paths' })
  const menu = element(
    'div',
    { className: 'menu', popover: 'auto', role: 'dialog', ariaLabel: label },
    element('button', { type: 'button', className: 'danger', autofocus: true, textContent: 'Delete', onclick: closeAndDelete }),
    element('div', { role: 'group', ariaLabelledByElements: [paths] }, paths, element('dl', {}, ...directories.flatMap(([name, path]) => [
      element('dt', { textContent: name }),
      element('dd', {}, element('code', { textContent: path, title: path }), ...directoryButtons(path, directoryButton)),
    ]))),
  )
  const properties = { className: 'icon-button menu-button', popoverTargetElement: menu, ariaHasPopup: 'dialog' }
  return [iconButton('more', label, properties), menu]
}

function deleteSelected() {
  const project = projectInView()
  const task = selectedTask(project)
  openDeleteDialog(task ? taskDeletion(project, task) : projectDeletion(project))
}

function renderHeaderMenu(directories) {
  renderIfChanged('header-menu', directories, () =>
    byId('header-actions').replaceChildren(...actionsMenu({ directories, directoryButton: headerButton, onDelete: deleteSelected })),
  )
}

function renderPullRequestLink(url) {
  const link = byId('pull-request')
  Object.assign(link, { textContent: url ?? '', hidden: !url })
  if (url) link.href = url
  else link.removeAttribute('href')
}

function renderHeader(view) {
  Object.assign(byId('task-title'), { textContent: view.title, hidden: !view.title })
  const branches = sourceBranch ? [sourceBranch.name] : view.branches
  Object.assign(byId('header-branch'), { textContent: branches.join(', '), hidden: !branches.length })
  byId('header-actions').hidden = !view.directories.length
  byId('review-task').hidden = !view.awaitingReview
  byId('create-pull-request').hidden = !view.canCreatePullRequest
  renderIfChanged('pull-request', view.pullRequestUrl, () => renderPullRequestLink(view.pullRequestUrl))
  renderHeaderMenu(view.directories)
  byId('task-error').textContent = view.errors.filter(Boolean).join('\n')
}

const hasBoard = (view) => !view.hasSpec || view.hiddenTasks > 0 || view.tasks.some(({ subTasks }) => subTasks.length)

function currentTab(view) {
  if (!hasBoard(view)) return 'spec'
  const tab = manualTab?.dir === view.dir ? manualTab.tab : 'board'
  return tab === 'result' && !view.hasResults ? 'board' : tab
}

function renderTabTitle(tab, title, icon, runningLabel) {
  renderIfChanged(`${tab}-tab`, [title, runningLabel], () =>
    byId(`${tab}-tab`).replaceChildren(runningLabel ? spinner(runningLabel) : symbolIcon(icon), title),
  )
}

function renderTabs(view) {
  const tab = currentTab(view)
  const { running, done, total } = view.progress
  renderTabTitle('spec', 'Spec', 'document', view.isWritingSpec && 'Writing the spec')
  renderTabTitle('board', `Board (${done}/${total})`, 'board', running && 'Working on sub-tasks')
  byId('tabs').hidden = !view.dir
  byId('tabs').querySelectorAll('[role=tab]').forEach((button) => {
    button.ariaSelected = String(button.dataset.tab === tab)
  })
  byId('spec-tab').hidden = !view.hasSpec
  byId('board-tab').hidden = !hasBoard(view)
  byId('result-tab').hidden = !view.hasResults
  byId('board').hidden = !view.dir || tab !== 'board'
  byId('spec').hidden = !view.dir || tab !== 'spec'
  byId('result').hidden = !view.dir || tab !== 'result'
}

function renderTabActions(view) {
  const tab = currentTab(view)
  byId('start-all').hidden = tab !== 'board' || !view.startAllTaskDir
  byId('stop-all').hidden = tab !== 'board' || !view.stoppableTaskDirs.length
  byId('stop-all').onclick = () => runAction(() => window.clarity.stopAll(view.stoppableTaskDirs))
  byId('stop').hidden = tab !== 'spec' || !view.canStopSpec
  Object.assign(byId('clarify'), { textContent: view.clarifyLabel, hidden: tab !== 'spec' || !view.clarifyLabel })
  byId('resume').hidden = !(tab === 'spec' && view.canResumeSpec) && !(tab === 'board' && view.canResumeBoard)
  byId('implement').hidden = tab !== 'spec' || !view.isDraft
}

function removeButton(name, onclick, disabled = false) {
  const properties = { type: 'button', className: 'icon-button', ariaLabel: `Remove ${name}`, onclick, disabled }
  return element('button', properties, symbolIcon('close'))
}

function openFileButton(name, open, error) {
  const properties = { type: 'button', title: name, onclick: () => runShowingError(open, error) }
  return element('button', properties, element('span', { textContent: name }))
}

function attachedFiles({ dir, attachments, isDraft }) {
  if (!attachments.length) return []
  const error = element('p', { className: 'error' })
  const chips = attachments.map((name) => {
    const open = openFileButton(name, () => window.clarity.openAttachment(dir, name), error)
    return element('li', {}, open, ...(isDraft ? [draftRemoveButton(dir, name)] : []))
  })
  return [element('ul', { className: 'attachments', ariaLabel: 'Attachments' }, ...chips), error]
}

const sectionTitle = (textContent) => element('h5', { className: 'section-title', textContent })

const markdownBlock = (text) => element('div', { innerHTML: markdown.parse(text) })
const textCell = (tag, textContent) => element(tag, { textContent })

function specTable(headers, rows) {
  const head = element('thead', {}, element('tr', {}, ...headers.map((header) => textCell('th', header))))
  const body = element('tbody', {}, ...rows.map((cells) => element('tr', {}, ...cells.map((cell) => textCell('td', cell)))))
  return element('table', {}, head, body)
}

const specSection = (title, nodes) => (nodes.length ? [textCell('h2', title), ...nodes] : [])

function optionItem({ text, default: isDefault, why }) {
  const hint = isDefault ? ` (default${why ? ` — ${why}` : ''})` : ''
  return textCell('li', `${text}${hint}`)
}

function openQuestionItem({ id, text, options, status, answer }) {
  const assumed = status === 'assumed' && answer ? ` — assumed: ${answer}` : ''
  const item = element('li', {}, element('strong', { textContent: `${id}.` }), ` ${text}${assumed}`)
  if (status === 'open' && options.length) item.append(element('ul', {}, ...options.map(optionItem)))
  return item
}

function decisionItem({ id, text, status, answer, derivedFrom }) {
  const outcome = status === 'obsolete' ? `moot${derivedFrom ? ` after ${derivedFrom}` : ''}` : answer ?? ''
  const derived = status === 'answered' && derivedFrom ? ` (derived from ${derivedFrom})` : ''
  return element('li', { title: text }, element('strong', { textContent: `${id}:` }), ` ${outcome}${derived}`)
}

const itemList = (items, toItem) => (items.length ? [element('ul', {}, ...items.map(toItem))] : [])

function unclearNodes(questions) {
  const blocking = questions.filter(({ status }) => status === 'open')
  const nonBlocking = questions.filter(({ status }) => status === 'assumed')
  return [
    textCell('h3', 'Blocking'),
    ...(blocking.length ? itemList(blocking, openQuestionItem) : [textCell('p', 'No blocking questions.')]),
    textCell('h3', 'Non-blocking'),
    ...(nonBlocking.length ? itemList(nonBlocking, openQuestionItem) : [textCell('p', 'No non-blocking questions.')]),
  ]
}

function stepItem({ text, doneWhen, size }) {
  const item = textCell('li', doneWhen ? `${text} — done when ${doneWhen}` : text)
  if (size) item.append(' ', complexityBadge(size))
  return item
}

function jsonSpecNodes(content, isProject) {
  const sources = [content.sources.join(', '), content.clarified && `Clarified: ${content.clarified}`].filter(Boolean)
  const decisions = content.questions.filter(({ status }) => ['answered', 'obsolete'].includes(status))
  return [
    ...(content.title ? [textCell('h1', content.title)] : []),
    ...(sources.length ? [textCell('p', `Sources: ${sources.join(' · ')}`)] : []),
    ...specSection('Goal', content.goal ? [markdownBlock(content.goal)] : []),
    ...specSection('Actors', content.actors.length
      ? [specTable(['Actor', 'Kind', 'Role'], content.actors.map(({ name, kind, role }) => [name, kind ?? '', role]))]
      : []),
    ...specSection('Entities', content.entities.length
      ? [specTable(['Entity', 'Properties / constraints', 'Notes'], content.entities.map(({ name, properties, notes }) => [name, properties, notes]))]
      : []),
    ...specSection('Flows', content.flows.flatMap(({ id, title, body }) => [
      textCell('h3', [id && `${id}.`, title].filter(Boolean).join(' ')),
      markdownBlock(body),
    ])),
    ...specSection('Implementation steps', content.steps.length ? [element('ol', {}, ...content.steps.map(stepItem))] : []),
    ...specSection('Unclear', isProject && decisions.length === content.questions.length ? [] : unclearNodes(content.questions)),
    ...specSection('Decisions', itemList(decisions, decisionItem)),
    ...specSection('Changes', itemList(content.changes, ({ date, summary }) => textCell('li', [date, summary].filter(Boolean).join(': ')))),
  ]
}

function specDocument({ format, spec: content, text, error }, isProject) {
  if (error) return element('div', {}, element('p', { className: 'error', textContent: error }), element('pre', { className: 'text', textContent: text }))
  if (format === 'json') return element('div', { className: 'markdown' }, ...jsonSpecNodes(content, isProject))
  return element('div', { className: 'markdown', innerHTML: markdown.parse(text) })
}

function specBody({ isWritingSpec, isProject }) {
  if (spec.file) return specDocument(spec.file, isProject)
  if (isWritingSpec) return element('p', { className: 'muted writing' }, spinner('Writing'), 'Writing the spec…')
  return element('p', { className: 'muted', textContent: 'No spec yet' })
}

function specContent(view) {
  if (!view.brief) return [specBody(view)]
  return [
    sectionTitle('Brief'),
    element('blockquote', { className: 'text', textContent: view.brief }),
    ...attachedFiles(view),
    sectionTitle('Spec'),
    specBody(view),
  ]
}

function saveDraftText(taskDir, text, error) {
  if (!text.trim()) return
  draftTexts.set(taskDir, text)
  window.clarity.describeDraft(taskDir, text).then(
    () => { error.textContent = '' },
    (failure) => { error.textContent = failure.message },
  )
}

async function applyDraftFileChange(taskDir, previousChange, change) {
  await previousChange
  try {
    await change()
  } catch (error) {
    draftFileErrors.set(taskDir, error.message)
    delete rendered['draft-files']
  }
}

function changeDraftFiles(taskDir, change) {
  draftFileErrors.delete(taskDir)
  const applied = applyDraftFileChange(taskDir, draftFileChanges.get(taskDir), change)
  draftFileChanges.set(taskDir, applied)
  return runAction(() => applied)
}

const attachToDraft = (taskDir, files) =>
  changeDraftFiles(taskDir, async () => window.clarity.attachToDraft(taskDir, await Promise.all(files.map(attachmentInput))))

function draftRemoveButton(taskDir, name) {
  const remove = ({ currentTarget }) => {
    currentTarget.disabled = true
    byId('draft-text').focus({ preventScroll: true })
    changeDraftFiles(taskDir, () => window.clarity.detachFromDraft(taskDir, name))
  }
  return removeButton(name, remove, implementedDrafts.has(taskDir))
}

function draftContent({ dir, brief }) {
  const error = element('p', { className: 'error' })
  const oninput = ({ target }) => {
    saveDraftText(dir, target.value, error)
    updateDraftControls(dir)
  }
  const field = element('textarea', { id: 'draft-text', ariaLabel: 'Brief', value: draftTexts.get(dir) ?? brief, oninput })
  field.dataset.taskDir = dir
  return [
    sectionTitle('Brief'),
    field,
    error,
    element('div', { id: 'draft-files' }),
  ]
}

function updateDraftControls(taskDir) {
  const field = byId('draft-text')
  field.readOnly = implementedDrafts.has(taskDir)
  byId('implement').disabled = field.readOnly || !field.value.trim()
}

// The text field stays the same node while the user types, so its content must not be part of the snapshot.
function renderDraft(view) {
  renderIfChanged('spec', [view.dir, 'draft'], () => {
    byId('spec').replaceChildren(...draftContent(view))
    byId('implement').onclick = () => runAction(() => implementDraft(view.dir))
    delete rendered['draft-files']
  })
  renderIfChanged('draft-files', [view.attachments, implementedDrafts.has(view.dir)], () => {
    byId('draft-files').replaceChildren(...attachedFiles(view))
  })
  updateDraftControls(view.dir)
}

function renderSpec(view) {
  const article = byId('spec')
  if (view.isDraft) renderDraft(view)
  else {
    renderIfChanged('spec', [view.dir, spec, view.isWritingSpec, view.brief, view.attachments], () => {
      article.replaceChildren(...(spec ? specContent(view) : []))
    })
  }
  renderIfChanged('spec-scroll', view.dir, () => { article.scrollTop = 0 })
}

// `replies` are those the planner handles in this run.
function plannerStartedEntry({ resumed, replies = [] }, _, nameOf) {
  const text = [resumed ? 'Resumed the planner' : 'Started the planner']
  replies.forEach((reply, index) => {
    text.push(index ? ', ' : ' for ', reply.kind === 'clarify-again' ? 'clarifying again' : { name: nameOf(reply) })
  })
  return { who: 'Agent', text }
}

const columnName = (state) => COLUMN_NAMES[state] ?? state

// A stopped worker needs no entry: the stop of the user or of the app has its own.
function workerFinishedEntry({ status, outcome, error }, name) {
  if (status === 'failed') return { who: 'Agent', text: ['The worker of ', { name }, ' failed'], detail: error, failed: true }
  if (status !== 'finished') return null
  return { who: 'Agent', text: ['The worker of ', { name }, ` ${WORKER_OUTCOMES[outcome] ?? 'finished'}`] }
}

function toolFailedEntry({ tool, input, error, minor, subTaskId }, name) {
  const what = `${tool} ${minor ? 'exited with 1' : 'failed'}`
  const text = subTaskId ? [`${what} in the worker of `, { name }] : `${what} in the planner`
  return { who: 'Agent', text, detail: [input, error].filter(Boolean).join('\n'), failed: !minor }
}

function gitEntry(event, name) {
  const text = GIT_TEXTS[event.action]?.(event, name)
  return text && { who: 'Git', text, detail: event.error ?? event.url, failed: Boolean(event.error) }
}

function decisionEntry({ what, why, alternatives }, name) {
  if (!what) return null
  const instead = alternatives?.length ? `Instead of ${alternatives.join(', ')}` : ''
  return { who: 'Agent', text: ['The worker of ', { name }, ` decided: ${what}`], detail: [why, instead].filter(Boolean).join('\n') }
}

// The agent moves sub-tasks, a removal is always a deletion by the user.
function subTaskChangeEntry({ from, to }, name) {
  if (!to) return { who: 'You', text: ['Removed ', { name }] }
  if (!from) return { who: 'Agent', text: ['Added ', { name }, ' to ', { state: to }] }
  return { who: 'Agent', text: [{ name }, ': ', { state: from }, ' → ', { state: to }] }
}

const partText = (part) => (typeof part === 'string' ? part : part.name ?? part.ref ?? columnName(part.state))
const entryText = ({ text }) => [text].flat().map(partText).join('')

function renderPart(part) {
  if (typeof part === 'string') return part
  const className = part.ref !== undefined ? 'ref' : part.name === undefined ? `state ${part.state}` : 'name'
  return element('span', { className, textContent: partText(part) })
}

function eventTime(at) {
  const date = new Date(at)
  const isToday = date.toDateString() === new Date().toDateString()
  const day = isToday ? {} : { day: 'numeric', month: 'short' }
  return element('time', {
    title: date.toLocaleString([], { dateStyle: 'full', timeStyle: 'medium' }),
    textContent: date.toLocaleString([], { ...day, hour: '2-digit', minute: '2-digit', second: '2-digit' }),
  })
}

function renderTaskEvent(event, entry) {
  const text = element('div', {}, ...[entry.text].flat().map(renderPart))
  if (entry.detail) {
    text.append(element('div', { className: `detail ${entry.failed ? 'error' : 'muted'}`, title: entry.detail, textContent: entry.detail }))
  }
  return element('li', {}, eventTime(event.at), element('b', { className: entry.who.toLowerCase(), textContent: entry.who }), text)
}

const isScrolledToBottom = (list) => list.scrollHeight - list.scrollTop - list.clientHeight < 8

function renderTaskLog(view, task) {
  taskLog.hidden = !task
  const events = taskEvents?.events ?? []
  const titles = Object.fromEntries(view.tasks.flatMap(({ subTasks }) => subTasks.map(({ id, title }) => [id, title])))
  const nameOf = ({ title, subTaskId }) => title ?? titles[subTaskId] ?? subTaskId
  renderIfChanged('task-log', [view.dir, new Date().toDateString(), events, titles], () => {
    const follow = logDir !== view.dir || isScrolledToBottom(logList)
    const entries = events
      .map((event) => [event, EVENT_ENTRIES[event.kind]?.(event, nameOf(event), nameOf)])
      .filter(([, entry]) => entry?.text)
    logList.replaceChildren(...entries.map(([event, entry]) => renderTaskEvent(event, entry)))
    const last = entries.at(-1)?.[1]
    byId('log-last').textContent = last ? `${last.who}: ${entryText(last)}` : ''
    if (follow) logList.scrollTop = logList.scrollHeight
    logDir = view.dir
  })
}

function renderLogLayout() {
  if (taskLog.open !== settings.logOpen) taskLog.open = settings.logOpen
  logList.style.height = `${logHeight}px`
}

taskLog.addEventListener('toggle', () => {
  if (taskLog.open === settings.logOpen) return
  settings = { ...settings, logOpen: taskLog.open }
  if (taskLog.open) logList.scrollTop = logList.scrollHeight
  runAction(() => window.clarity.updateSettings({ logOpen: taskLog.open }))
})

function dragLogDivider(divider, { button, pointerId, clientY: startY }) {
  if (button !== 0) return
  const startHeight = logList.getBoundingClientRect().height
  const contentHeight = document.querySelector('[role=tabpanel]:not([hidden])').getBoundingClientRect().height
  const maxHeight = Math.max(MIN_LOG_HEIGHT_PX, startHeight + contentHeight - MIN_CONTENT_HEIGHT_PX)
  divider.setPointerCapture(pointerId)
  divider.onpointermove = ({ clientY }) => {
    logHeight = Math.round(Math.min(Math.max(startHeight + startY - clientY, MIN_LOG_HEIGHT_PX), maxHeight))
    renderLogLayout()
  }
  divider.onlostpointercapture = () => {
    divider.onpointermove = null
    if (logHeight !== settings.logHeight) runAction(() => window.clarity.updateSettings({ logHeight }))
  }
}

const blockersNote = (blockers) => `After ${blockers.map(({ id, title }) => title ?? id).join(', ')}`

function cardStatus(subTask, blockers) {
  if (subTask.replyPending) return { icon: spinner('Agent is processing your reply'), text: PENDING_TEXTS[subTask.state] ?? 'Reply sent, waiting for agent' }
  if (subTask.stopped) return { icon: decorativeIcon('stopped'), text: 'Stopped', className: 'muted' }
  if (blockers.length) return { icon: decorativeIcon('clock'), text: blockersNote(blockers) }
  if (subTask.state === 'clarify') return { text: 'Answer questions', action: true }
  if (subTask.state === 'review') return { text: 'Review changes', action: true }
  return null
}

const decorativeIcon = (icon) => element('small', { className: 'badge' }, iconImage(icon))
const spinner = (label) => element('small', { className: 'spinner', title: label, role: 'img', ariaLabel: label })

function cardControl(icon, label, action) {
  const properties = { className: 'icon-button control', title: label, ariaLabel: label, onclick: () => runAction(action) }
  return element('button', properties, iconImage(icon))
}

function runControls(task, subTask, title) {
  const { id: subTaskId, stopped } = subTask
  if (canStopSubTask(task, subTask)) return [cardControl('stopped', `Stop ${title}`, () => window.clarity.stopSubTask(task.dir, subTaskId))]
  if (stopped) return [cardControl('play', `Resume ${title}`, () => window.clarity.reply(task.dir, { subTaskId, kind: 'resume' }))]
  return []
}

const parentText = (task, cardTitle) =>
  [task.projectName, task.title === cardTitle ? null : task.title].filter(Boolean).join(': ')

function compactCard(task, subTask) {
  const title = subTask.title ?? subTask.id
  const top = element('div', { className: 'top' }, element('h4', { textContent: title }))
  if (subTask.complexity) top.append(complexityBadge(subTask.complexity))
  return element('div', { className: 'card' }, element('button', { className: 'open', onclick: () => openSubTask(task, subTask) }, top))
}

function renderCard(task, subTask, showTask) {
  const blockers = subTask.state === 'todo' ? unmetDependencies(task, subTask) : []
  const status = cardStatus(subTask, blockers)
  const title = subTask.title ?? subTask.id
  const top = element('div', { className: 'top' }, element('h4', { textContent: title }))
  if (subTask.complexity) top.append(complexityBadge(subTask.complexity))
  const open = element('button', { className: 'open', onclick: () => openSubTask(task, subTask) }, top)
  const parent = showTask && parentText(task, title)
  if (parent) open.append(element('div', { className: 'parent', textContent: parent }))
  const questions = subTask.state === 'clarify' ? subTask.questions : []
  const note = subTask.note || questions.map(({ text }) => text).join('\n')
  if (!settings.hideSubTaskDetails && note) open.append(element('p', { className: 'note', textContent: note }))
  if (status) {
    const footer = element('footer', { className: status.action ? 'action' : status.className ?? '' }, ...(status.icon ? [status.icon] : []), status.text)
    if (status.action) footer.append(symbolIcon('chevron-right'))
    open.append(footer)
  }
  const card = element('div', { className: 'card' }, open, ...runControls(task, subTask, title))
  if (isStartable(subTask)) {
    const onclick = () => runAction(() => window.clarity.reply(task.dir, { subTaskId: subTask.id, kind: 'start' }))
    card.append(element('button', { className: 'start', disabled: blockers.length > 0, onclick }, iconImage('play'), 'Start'))
  }
  return card
}

const branchRoute = ({ taskBranch: { name, target }, featureBranch }) => featureBranch ? name : `${name} → ${target}`

function branchGroupStatus(task) {
  if (task.waitingForTarget) return WAITING_FOR_TARGET
  if (task.awaitingReview) return 'Awaiting task review'
  if (pullRequestState(task) === 'creating') return 'Creating pull request…'
  if (pullRequestState(task) === 'failed') return 'Pull request failed'
  return 'Finishing task branch'
}

function branchGroupAction(task) {
  if (task.waitingForTarget) {
    return { label: 'Merge', open: () => openMergeDialog(task), run: ({ currentTarget }) => runAction(() => triggerMerge(task.dir, currentTarget)) }
  }
  if (task.awaitingReview) return { label: 'Review', open: () => openTaskReview(task), run: () => openTaskReview(task) }
  if (pullRequestState(task) === 'failed') {
    const retry = () => runAction(() => window.clarity.createPullRequest(task.dir))
    return { label: 'Retry PR', open: () => selectTask(task.dir), run: retry }
  }
  return null
}

function errorShake(target) {
  target.classList.remove('error-shake')
  void target.offsetWidth
  target.classList.add('error-shake')
  target.addEventListener('animationend', () => target.classList.remove('error-shake'), { once: true })
}

async function triggerMerge(taskDir, button) {
  try {
    const { merged } = await window.clarity.retryMerge(taskDir)
    if (!merged) errorShake(button)
  } catch (error) {
    errorShake(button)
    throw error
  }
}

function renderBranchGroup(task, showTask) {
  const action = branchGroupAction(task)
  const head = element('header', { title: branchRoute(task) }, element('span', { textContent: branchGroupStatus(task) }))
  if (showTask) head.append(element('small', { className: 'parent', textContent: parentText(task, '') }))
  const cards = task.subTasks.map((subTask) => compactCard(task, subTask))
  const group = element('div', { className: 'branch-group' }, head, ...cards)
  if (action) {
    group.classList.add('actionable')
    group.onclick = (event) => { if (!event.target.closest('.card, footer button')) action.open() }
    group.append(element('footer', {}, element('button', { type: 'button', className: 'primary', onclick: action.run }, action.label)))
  }
  group.dataset.count = cards.length
  return group
}

function renderColumn(state, cards) {
  const count = cards.reduce((sum, card) => sum + Number(card.dataset.count ?? 1), 0)
  const title = element('h3', {}, decorativeStateIcon(state), COLUMN_NAMES[state], element('small', { textContent: count || '' }))
  return element('section', { className: `column ${state}` }, title, ...cards)
}

const cardsIn = (state, { tasks, showTaskNames }) =>
  tasks.flatMap((task) => {
    const branchState = pendingBranchState(task)
    if (branchState) return branchState === state ? [renderBranchGroup(task, showTaskNames)] : []
    return task.subTasks
      .filter((subTask) => boardState(task, subTask) === state)
      .map((subTask) => renderCard(task, subTask, showTaskNames))
  })

const boardColumns = (view) =>
  COLUMNS.map(([state]) => [state, cardsIn(state, view)])
    .filter(([, cards]) => cards.length || !settings.hideEmptyColumns)
    .map(([state, cards]) => renderColumn(state, cards))

const emptyBoard = () =>
  element('div', { className: 'empty' }, element('p', { className: 'muted', textContent: 'No sub-tasks yet.' }))

function renderBoard(view) {
  const tasks = view.tasks.filter(({ subTasks }) => subTasks.length)
  const cards = tasks.map((task) => [task.dir, task.projectName, task.title, task.subTasks, pendingBranchState(task), task.waitingForTarget, task.taskBranch, task.featureBranch, canStop(task)])
  const snapshot = [view.dir, settings.hideSubTaskDetails, settings.hideEmptyColumns, view.hiddenTasks > 0, cards]
  renderIfChanged('board', snapshot, () => byId('board').replaceChildren(...(tasks.length || view.hiddenTasks ? boardColumns(view) : [emptyBoard()])))
}

function formatDuration(ms) {
  const seconds = Math.floor(ms / 1000)
  const minutes = Math.floor(seconds / 60)
  if (seconds < 1) return '<1s'
  if (minutes < 1) return `${seconds}s`
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

const durationLabel = (ms, title) => element('span', { className: 'spent', title }, symbolIcon('clock'), formatDuration(ms))

const lineCounts = ({ added, removed }) => [
  added && element('code', { className: 'added', textContent: `+${added}` }),
  removed && element('code', { className: 'removed', textContent: `−${removed}` }),
].filter(Boolean)

const shortHash = ({ hash }) => hash.slice(0, 7)

const commitSubject = ({ subject }) => subject ?? 'Commit not found'

function renderCommits(commits) {
  if (!commits.length) return []
  const latest = commits.findLast(({ subject }) => subject !== null) ?? commits.at(-1)
  const others = commits.filter((commit) => commit !== latest).reverse()
  const commit = element(
    'span',
    { className: 'commit' },
    element('code', { textContent: shortHash(latest), title: commitSubject(latest) }),
    headerButton('copy', 'Copy commit hash', () => window.clarity.copyText(latest.hash)),
  )
  if (others.length) {
    const title = others.map((other) => `${shortHash(other)} ${commitSubject(other)}`).join('\n')
    commit.append(element('small', { textContent: `+${others.length} more`, title }))
  }
  return [commit]
}

function resultLine({ title, commits = [], lines, cost, duration, durationTitle, tokens, onOpen }) {
  const numbers = element('div', { className: 'numbers' })
  if (lines?.added || lines?.removed) numbers.append(element('span', { className: 'lines', title: 'Changed lines of all commits' }, ...lineCounts(lines)))
  if (duration != null) numbers.append(durationLabel(duration, durationTitle))
  if (tokenCount(tokens) !== null) numbers.append(element('span', { className: 'spent', title: tokensTitle(tokens) }, symbolIcon('coins'), formatTokens(tokenCount(tokens))))
  if (cost != null) numbers.append(element('span', { className: 'spent', textContent: '$' + cost.toFixed(2), title: 'Cost' }))
  const heading = onOpen
    ? element('h4', {}, element('button', { type: 'button', textContent: title, title: `Open ${title} with its log`, onclick: onOpen }))
    : element('h4', { textContent: title, title })
  return [heading, ...renderCommits(uniqueCommits(commits)), numbers]
}

function resultMenu({ title, directories, onDelete }) {
  return actionsMenu({ label: `Actions of ${title}`, directories, directoryButton: headerButton, onDelete })
}

const renderResult = (result) => element('li', { className: 'result' }, ...resultLine(result), ...resultMenu(result))

const uniqueCommits = (commits) => [...new Map(commits.map((commit) => [commit.hash, commit])).values()]

const sumOf = (values) => values.reduce((total, value) => total + value, 0)

function sumOfKnown(values) {
  const known = values.filter((value) => value !== null)
  return known.length ? sumOf(known) : null
}

function totalLines(entries) {
  const commits = uniqueCommits(entries.flatMap(({ commits }) => commits).filter(({ subject }) => subject !== null))
  if (!commits.length) return null
  return { added: sumOf(commits.map(({ added }) => added)), removed: sumOf(commits.map(({ removed }) => removed)) }
}

function totalDuration(entries) {
  const starts = entries.map(({ startedAt }) => startedAt).filter((at) => at !== null)
  const ends = entries.map(({ endedAt }) => endedAt).filter((at) => at !== null)
  return starts.length && ends.length ? Math.max(...ends) - Math.min(...starts) : null
}

const taskTotals = ({ entries, cost, spentMs }) => ({
  lines: totalLines(entries),
  cost,
  ...(spentMs != null
    ? { duration: spentMs, durationTitle: 'Time the planner and the workers ran' }
    : { duration: totalDuration(entries), durationTitle: 'Time from the first start to the last end' }),
})

function renderSummary(totals) {
  if (!totals.lines && totals.cost == null && totals.duration === null) return []
  return [element('div', { className: 'result' }, ...resultLine({ title: 'Total', ...totals }))]
}

// `results` can be older than `projects`, its tasks and sub-tasks may be deleted by now.
function taskResults(project, task) {
  const entries = results.entries.flatMap((entry) => {
    const subTask = task.subTasks.find(({ id }) => id === entry.id)
    if (!subTask) return []
    return [{
      ...entry,
      title: entry.title ?? entry.id,
      lines: totalLines([entry]),
      duration: entry.spentMs,
      durationTitle: 'Time the agent spent',
      directories: subTaskDirectories(project, task, subTask),
      onDelete: () => openSubTaskDeletion(task.dir, entry.id),
    }]
  })
  return { summary: taskTotals({ entries, cost: results.cost, spentMs: results.spentMs }), entries }
}

function completedResults(projects, titleOf) {
  const completed = projects.flatMap((project) => project.tasks.filter(isCompleted).map((task) => ({ project, task })))
  const entries = completed.flatMap(({ project, task }) => {
    const result = results.tasks.find(({ dir }) => dir === task.dir)
    if (!result) return []
    return [{
      ...taskTotals(result),
      title: titleOf(project, task),
      commits: result.entries.toSorted((a, b) => a.endedAt - b.endedAt).flatMap(({ commits }) => commits),
      directories: directoriesOf(project.path, task.dir),
      onDelete: () => openDeleteDialog(taskDeletion(project, task)),
    }]
  })
  const summary = {
    lines: totalLines(entries),
    cost: sumOfKnown(entries.map(({ cost }) => cost)),
    duration: sumOfKnown(entries.map(({ duration }) => duration)),
    durationTitle: 'Sum of the times of the tasks',
  }
  return { summary, entries }
}

function shownResults(project) {
  if (isAllProjectsSelected()) return completedResults(projects, titleWithProject)
  const task = selectedTask(project)
  return task ? taskResults(project, task) : completedResults([project], (_, { title }) => title)
}

function renderResults(view, project) {
  const shown = results && shownResults(project)
  const task = selectedTask(project)
  const shownTrace = task && trace?.value
  renderIfChanged('results', [view.dir, shown, shownTrace, task?.subTasks], () => {
    const lanes = shownTrace ? renderTrace(task, shownTrace, shown?.entries ?? []) : null
    const entries = (shown?.entries ?? []).filter(({ id }) => !lanes?.entryIds.has(id))
    byId('result').replaceChildren(
      ...(shown ? renderSummary(shown.summary) : []),
      ...(lanes?.elements ?? []),
      ...(entries.length ? [element('ol', {}, ...entries.map(renderResult))] : []),
    )
  })
}

const TRACE_LANES = ['planner', 'worker']

const formatTokens = (count) => (count >= 1e6 ? `${(count / 1e6).toFixed(1)}M` : count >= 1e3 ? `${Math.round(count / 1e3)}k` : `${count}`)

const tokenCount = (tokens) => (tokens ? tokens.input + tokens.output + tokens.cacheRead + tokens.cacheCreation : null)

const toolCallCount = (attrs) => sumOf(Object.values(attrs.toolCalls ?? {}))

function failedText({ failedToolCalls = 0, minorFailedToolCalls = 0 }) {
  const failed = failedToolCalls - minorFailedToolCalls
  return [failed && `${failed} failed`, minorFailedToolCalls && `${minorFailedToolCalls} minor`].filter(Boolean).join(', ')
}

// Why the task or a sub-task waited, by the `reason` of a wait. A wait after the planner ends with the user's reply.
const WAIT_NOTES = {
  planner: ({ reply }) => reply === 'start'
    ? 'The planner was done. The task waited until you started the sub-tasks with Implement.'
    : 'The planner was done. The task waited for your reply.',
  clarify: () => 'The sub-task waited in Clarify for your answer.',
  question: () => 'The worker asked a question and waited for your answer.',
  review: ({ subTaskId }) => subTaskId ? 'The sub-task waited for your review.' : 'All sub-tasks were done. The task waited for your review before the merge.',
  merge: () => 'All sub-tasks were done. The merge waited for a clean target branch.',
}

const waitNote = (attrs) => WAIT_NOTES[attrs.reason]?.(attrs) ?? 'The task waited for you.'

function runHint(span, lane) {
  const { attrs } = span
  const facts = [
    attrs.outcome && `Outcome: ${attrs.outcome}`,
    attrs.cost != null && `Cost: $${attrs.cost.toFixed(2)}`,
    attrs.toolCalls && `${toolCallCount(attrs)} tool calls, ${failedText(attrs) || 'none failed'}`,
  ].filter(Boolean)
  const note = lane.name === 'planner' ? 'The planner worked on the spec and the sub-tasks.' : 'The agent worked on this sub-task.'
  return { title: `${lane.name === 'planner' ? 'Planner run' : 'Worker run'} · ${formatDuration(span.end - span.start)}`, facts, note }
}

const waitHint = (span) => ({ title: `Waiting for you · ${formatDuration(span.end - span.start)}`, facts: [], note: waitNote(span.attrs) })

const gapHint = (gap) => ({
  title: `Break · ${formatDuration(gap.end - gap.start)}`,
  facts: gap.reason ? [waitNote(gap)] : [],
  note: 'No agent ran. Drawn narrow, not counted in the totals.',
})

// Gaps of the trace, the periods without any agent run, take a narrow fixed share of the track each, so that the
// waits of the user do not squeeze the work.
function traceScale(root) {
  const gaps = (root.attrs?.gaps ?? []).filter(({ start, end }) => end > start)
  const gapMs = sumOf(gaps.map(({ start, end }) => end - start))
  const activeMs = root.end - root.start - gapMs
  const share = Math.min(0.02, 0.2 / Math.max(gaps.length, 1))
  if (!gaps.length || activeMs <= 0) return { gaps: [], at: (time) => ((time - root.start) / (root.end - root.start)) * 100 }
  const breakMs = (activeMs * share) / (1 - share * gaps.length)
  const total = activeMs + breakMs * gaps.length
  const at = (time) => {
    let shown = time - root.start
    for (const { start, end } of gaps) {
      if (time >= end) shown -= end - start - breakMs
      else if (time > start) shown -= (time - start) * (1 - breakMs / (end - start))
    }
    return (Math.min(Math.max(shown, 0), total) / total) * 100
  }
  return { gaps, at }
}

function traceBar(span, scale, className, hint) {
  const left = scale.at(span.start)
  const right = scale.at(span.end)
  const style = `left: ${left}%; width: max(2px, ${right - left}%)`
  return element('span', { className, style, traceHint: hint })
}

// One popup for all bars of the timeline, in the top layer, so that the cards do not clip it.
const traceHint = element('div', { className: 'trace-hint', popover: 'manual', role: 'tooltip' })
document.body.append(traceHint)

// Bars overlap where a wait lies in a break, the popup explains each bar under the pointer.
function showTraceHint(bars, pointerX) {
  const waitShown = bars.some((bar) => bar.classList.contains('wait'))
  traceHint.replaceChildren(...bars.map(({ traceHint: { title, facts, note }, classList }) => element(
    'section',
    {},
    element('strong', { textContent: title }),
    ...(waitShown && classList.contains('gap') ? [] : facts).map((fact) => element('div', { textContent: fact })),
    element('p', { textContent: note }),
  )))
  traceHint.showPopover()
  const box = bars[0].closest('.track').getBoundingClientRect()
  const left = Math.min(Math.max(8, pointerX - traceHint.offsetWidth / 2), innerWidth - traceHint.offsetWidth - 8)
  const below = box.bottom + 6 + traceHint.offsetHeight < innerHeight
  traceHint.style.left = `${left}px`
  traceHint.style.top = `${below ? box.bottom + 6 : box.top - 6 - traceHint.offsetHeight}px`
}

document.addEventListener('mousemove', ({ clientX, clientY }) => {
  const bars = document.elementsFromPoint(clientX, clientY).filter((node) => node.traceHint)
  if (bars.length) showTraceHint(bars, clientX)
  else if (traceHint.matches(':popover-open')) traceHint.hidePopover()
})

const tokensTitle = ({ input, output, cacheRead, cacheCreation }) =>
  `Tokens: ${input} in, ${output} out, ${cacheRead} cache read, ${cacheCreation} cache write`

function laneNotes({ restarts, conflicts }) {
  const notes = [restarts && `${restarts} restarts`, conflicts && `${conflicts} conflicts`].filter(Boolean)
  return notes.length ? [element('div', { className: 'lane-notes', textContent: notes.join(' · ') })] : []
}

function renderDecisions(decisions) {
  if (!decisions?.length) return []
  const items = decisions.map(({ what, why, alternatives }) =>
    element(
      'li',
      {},
      element('strong', { textContent: what }),
      ...(why ? [element('span', { textContent: ` — ${why}` })] : []),
      ...(alternatives.length ? [element('small', { textContent: `Instead of ${alternatives.join(', ')}` })] : []),
    ),
  )
  const label = decisions.length === 1 ? '1 decision' : `${decisions.length} decisions`
  return [element('details', { className: 'decisions' }, element('summary', { textContent: label }), element('ul', {}, ...items))]
}

function renderFailedTools(failedTools) {
  if (!failedTools?.length) return []
  const sorted = [...failedTools.filter(({ minor }) => !minor), ...failedTools.filter(({ minor }) => minor)]
  const items = sorted.map(({ tool, input, error, minor }) =>
    element(
      'li',
      { className: minor ? 'minor' : '' },
      element('div', { className: 'call' }, element('strong', { textContent: tool }), element('code', { textContent: input, title: input })),
      ...(error ? [element('pre', { textContent: error })] : []),
      ...(minor ? [element('small', { textContent: 'Minor: exited with 1 without an error, such as grep finding nothing' })] : []),
    ),
  )
  const real = sorted.filter(({ minor }) => !minor).length
  const count = (n, text) => `${n} ${text}${n === 1 ? '' : 's'}`
  const label = real ? count(real, 'failed tool call') + (real < sorted.length ? `, ${sorted.length - real} minor` : '') : count(sorted.length, 'minor failed tool call')
  return [element('details', { className: `failed-tools${real ? ' has-errors' : ''}` }, element('summary', { textContent: label }), element('ul', {}, ...items))]
}

function renderLane(task, lane, spans, scale, entry) {
  const { attrs } = lane
  const subTask = task.subTasks.find(({ id }) => id === attrs.subTaskId)
  const title = lane.name === 'planner' ? 'Planner' : entry?.title ?? attrs.title ?? attrs.subTaskId
  const info = {
    title,
    onOpen: subTask && (() => openSubTask(task, subTask)),
    duration: attrs.agentMs,
    durationTitle: 'Time the agent worked',
    tokens: attrs.tokens,
    cost: attrs.cost,
    ...(entry && { commits: entry.commits, lines: entry.lines, duration: entry.duration ?? attrs.agentMs, durationTitle: entry.durationTitle }),
  }
  const head = element('div', { className: 'lane-head' }, ...resultLine(info), ...(entry ? resultMenu({ ...entry, title }) : []))
  const runs = spans.filter(({ parentId, start, end }) => parentId === lane.id && start && end)
  const waits = spans.filter(({ name, attrs: waitAttrs, start, end }) =>
    name === 'wait' && start && end && (waitAttrs.subTaskId ?? null) === (attrs.subTaskId ?? null))
  const track = element(
    'div',
    { className: 'track' },
    ...scale.gaps.map((gap) => traceBar(gap, scale, 'gap', gapHint(gap))),
    ...waits.map((wait) => traceBar(wait, scale, 'wait', waitHint(wait))),
    ...runs.map((run) => traceBar(run, scale, 'run', runHint(run, lane))),
  )
  const body = element('div', { className: 'lane-body' }, track, ...laneNotes(attrs), ...renderFailedTools(attrs.failedTools), ...renderDecisions(attrs.decisions))
  return element('li', { className: `lane ${lane.name}` }, head, body)
}

// The lane of a sub-task with a result shows the result in its head, `entryIds` lists those results.
function renderTrace(task, { spans }, entries) {
  const root = spans.find(({ id }) => id === 'task')
  if (!root?.start || !root.end || root.end <= root.start) return null
  const lanes = spans.filter((lane) =>
    lane.parentId === root.id && TRACE_LANES.includes(lane.name) && (lane.name === 'worker' || spans.some(({ parentId }) => parentId === lane.id)))
  const entryOf = (lane) => lane.name === 'worker' ? entries.find(({ id }) => id === lane.attrs.subTaskId) : undefined
  const scale = traceScale(root)
  const items = lanes.map((lane) => renderLane(task, lane, spans, scale, entryOf(lane)))
  const entryIds = new Set(lanes.map(entryOf).filter(Boolean).map(({ id }) => id))
  return { elements: [element('section', { className: 'trace' }, element('ol', {}, ...items))], entryIds }
}

// The agent logs of all completed tasks are too large to read them on every refresh.
function readProjectResults(projects) {
  const completed = projects.flatMap(({ tasks }) => tasks).filter(isCompleted)
  const snapshot = JSON.stringify(completed)
  if (projectRead?.snapshot !== snapshot) {
    projectRead = { snapshot, tasks: window.clarity.readTaskResults(completed.map(({ dir }) => dir)) }
  }
  return projectRead.tasks.then((tasks) => ({ tasks }))
}

function renderSettings() {
  settingInputs.forEach((input) => { input.checked = settings[input.name] })
  updateCreatePullRequestSwitch(settingsDialog)
}

function updateCreatePullRequestSwitch(dialog) {
  dialog.querySelector('[name=createPullRequest]').disabled = !dialog.querySelector('[name=featureBranch]').checked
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
  renderIfChanged('sidebar', [selectedTaskDir, selectedProjectDir, settings.hideCompleted, projects], renderSidebar)
  const view = selectedView(project)
  if (spec?.dir !== view.dir) spec = null
  if (taskEvents?.dir !== view.dir) taskEvents = null
  if (results?.dir !== view.dir) results = null
  if (trace?.dir !== view.dir) trace = null
  if (sourceBranch?.dir !== view.dir) sourceBranch = null
  renderHeader(view)
  renderTabs(view)
  renderTabActions(view)
  renderBoard(view)
  renderSpec(view)
  renderResults(view, project)
  renderTaskLog(view, selectedTask(project))
  renderLogLayout()
  renderSettings()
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
  logHeight ??= settings.logHeight
  if (!selectedTaskDir && !selectedProjectDir) {
    selectedTaskDir = projects[0]?.tasks.find(isListed)?.dir ?? null
    selectedProjectDir = selectedTaskDir ? null : projects[0]?.dir ?? null
  }
  const dir = selectedDir()
  const isAllProjects = isAllProjectsSelected()
  const project = projectInView()
  const showsResults = currentTab(selectedView(project)) === 'result'
  if (!showsResults) projectRead = null
  const task = selectedTask(project)
  const showsTrace = showsResults && task && isCompleted(task)
  const [specFile, events, summary, branch, taskTrace] = await Promise.all([
    dir && !isAllProjects && window.clarity.readSpec(dir),
    selectedTaskDir && window.clarity.readTaskEvents(selectedTaskDir),
    showsResults && (selectedTaskDir ? window.clarity.readResults(dir) : readProjectResults(isAllProjects ? projects : [project])),
    selectedProjectDir && !isAllProjects && window.clarity.readCurrentBranch(project?.path),
    showsTrace && window.clarity.readTrace(dir),
  ])
  if (dir !== selectedDir()) return
  spec = { dir, file: specFile }
  taskEvents = events && { dir, events }
  if (summary) results = { dir, ...summary }
  trace = taskTrace ? { dir, value: taskTrace } : null
  sourceBranch = branch && { dir, name: branch }
  render()
  await refreshMergeDialog()
  await refreshSubTask()
}

async function runAction(action) {
  try {
    await action()
    await refresh()
  } catch (error) {
    byId('task-error').textContent = error.message
  }
}

async function implementDraft(taskDir) {
  const text = byId('draft-text').value
  implementedDrafts.add(taskDir)
  draftFileErrors.delete(taskDir)
  render()
  try {
    await draftFileChanges.get(taskDir)
    if (draftFileErrors.has(taskDir)) throw new Error(draftFileErrors.get(taskDir))
    await window.clarity.implementDraft(taskDir, text)
  } catch (error) {
    implementedDrafts.delete(taskDir)
    render()
    throw error
  }
}

function runShowingError(action, error) {
  error.textContent = ''
  action().catch((failure) => { error.textContent = failure.message })
}

const iconButton = (icon, label, properties) =>
  element('button', { type: 'button', className: 'icon-button', title: label, ariaLabel: label, ...properties }, symbolIcon(icon))

const headerButton = (icon, label, action) => iconButton(icon, label, { onclick: () => runAction(action) })

const directoryButtons = (directory, createButton) => [
  createButton('copy', 'Copy directory path', () => window.clarity.copyText(directory)),
  createButton('folder', 'Open directory', () => window.clarity.openDirectory(directory)),
]

const detailRow = (label, value) => [
  element('dt', { textContent: label }),
  element('dd', { textContent: value }),
]

const subTaskDetails = ({ createdAt, updatedAt }) => [
  ...(createdAt ? detailRow('Created', formatTime(createdAt)) : []),
  ...detailRow('Updated', formatTime(updatedAt)),
  element('dt', { className: 'duration', textContent: 'Duration', hidden: true }),
  element('dd', { className: 'duration', hidden: true }),
]

function renderDuration(ms) {
  const [label, value] = byId('sub-task-details').querySelectorAll('.duration')
  label.hidden = value.hidden = ms === null
  value.textContent = ms === null ? '' : formatDuration(ms)
}

const isFieldChanged = ({ type, checked, defaultChecked, value, defaultValue }) =>
  type === 'radio' ? checked !== defaultChecked : value.trim() !== defaultValue.trim()

const hasUnsavedInput = (form) => [...form.querySelectorAll('input, textarea')].some(isFieldChanged)

function updateBriefButtons(form, isBlocked) {
  const brief = form.elements.description
  const isChanged = isFieldChanged(brief)
  const isBlanked = isChanged && !brief.value.trim()
  form.querySelector('[value=save]').disabled = !isChanged || isBlanked
  form.querySelector('[value=start]').disabled = isBlocked || isBlanked
}

const OTHER_OPTION = 'other'
const questionName = (index) => `question-${index}`

function textPlaceholder(awaited) {
  if (awaited === 'review') return 'Required changes'
  return openQuestions.length ? 'Comment, optional' : 'Your answer'
}

function questionField({ id, text, options, default: preset }, index) {
  const name = questionName(index)
  const label = id ? `${id}. ${text}` : text
  const radio = (value, checked) => element('input', { type: 'radio', name, value, defaultChecked: checked })
  const own = element('input', {
    type: 'text',
    className: 'text-input',
    name: `${name}-text`,
    placeholder: options.length ? 'Other' : 'Your answer',
    ariaLabel: `Own answer to ${label}`,
  })
  const choices = options.map((option, optionIndex) => {
    const isDefault = optionIndex === preset
    const hint = isDefault ? [element('small', { textContent: 'default' })] : []
    return element('label', {}, radio(String(optionIndex), isDefault), element('span', { textContent: option }), ...hint)
  })
  if (!options.length) return element('fieldset', {}, element('legend', { textContent: label }), own)
  const other = radio(OTHER_OPTION, false)
  own.addEventListener('input', () => { if (own.value.trim()) other.checked = true })
  return element('fieldset', {}, element('legend', { textContent: label }), ...choices, element('label', {}, other, own))
}

function questionAnswer(form, { options }, index) {
  const picked = form.elements[questionName(index)]?.value
  return picked && picked !== OTHER_OPTION ? options[picked] : form.elements[`${questionName(index)}-text`].value.trim()
}

function answerText(form) {
  const lines = openQuestions.map((question, index) =>
    `${question.id ?? question.text}: ${questionAnswer(form, question, index) || 'no answer'}`)
  return [...lines, form.elements.text.value.trim()].filter(Boolean).join('\n')
}

const hasAnswer = (form) =>
  Boolean(form.elements.text.value.trim()) || openQuestions.some((question, index) => questionAnswer(form, question, index))

function updateAnswerButton(form) {
  form.querySelector('[value=answer]').disabled = !hasAnswer(form)
}

function findSubTask(taskDir, subTaskId) {
  const project = projects.find(({ tasks }) => tasks.some(({ dir }) => dir === taskDir))
  const task = project?.tasks.find(({ dir }) => dir === taskDir)
  return { project, task, subTask: task?.subTasks.find(({ id }) => id === subTaskId) }
}

const subTaskMenu = (task, subTask, error) => actionsMenu({
  directories: subTaskDirectories(findSubTask(task.dir, subTask.id).project, task, subTask),
  directoryButton: (icon, label, action) => iconButton(icon, label, { onclick: () => runShowingError(action, error) }),
  onDelete: () => runShowingError(async () => openSubTaskDeletion(task.dir, subTask.id), error),
})

function openSubTask(task, subTask) {
  openTaskDir = task.dir
  openSubTaskId = subTask.id
  const form = subTaskDialog.querySelector('form')
  form.reset()
  form.querySelector('.error').textContent = ''
  Object.keys(rendered).filter((part) => part.startsWith('sub-task-')).forEach((part) => { delete rendered[part] })
  byId('sub-task-actions').replaceChildren()
  renderSubTask(task, subTask)
  subTaskDialog.showModal()
  // Otherwise a link in the brief or note, or the scrollable log takes the initial focus.
  const firstField = form.querySelector('textarea:not([hidden]), #sub-task-questions input')
  const initialFocus = firstField ?? form.querySelector('.actions [data-close]')
  initialFocus.focus()
  subTaskDialog.scrollTop = 0
  refreshSubTask().catch((error) => { form.querySelector('.error').textContent = error.message })
}

function renderSubTask(task, subTask) {
  const form = subTaskDialog.querySelector('form')
  const { state, createdAt, updatedAt, ...content } = subTask
  const label = pendingBranchState(task) || boardState(task, subTask) !== state ? 'Merged into task branch' : COLUMN_NAMES[state]
  renderIfChanged('sub-task-status', [state, label, createdAt, updatedAt], () => renderSubTaskStatus(subTask, state, label))
  if (hasUnsavedInput(form)) return
  form.querySelector('[value=approve]').textContent = subTaskApprovalLabel(task, subTask)
  const blockers = state === 'todo' ? unmetDependencies(task, subTask) : []
  const note = blockers.length ? blockersNote(blockers) : subTask.note ?? ''
  const isEditable = isBriefEditable(task, subTask)
  renderIfChanged('sub-task-content', [state, content, note, blockers.length, isEditable], () =>
    renderSubTaskContent(form, subTask, note, blockers.length > 0, isEditable))
  // Added after the dialog is open, otherwise it would take the initial focus.
  if (subTaskDialog.open) {
    renderIfChanged('sub-task-menu', [subTask.worktreeDir], () =>
      byId('sub-task-actions').replaceChildren(...subTaskMenu(task, subTask, form.querySelector('.error'))))
  }
}

function renderSubTaskStatus(subTask, displayState, label) {
  byId('sub-task-state').replaceChildren(decorativeStateIcon(displayState), label)
  byId('sub-task-details').replaceChildren(...subTaskDetails(subTask))
  renderDuration(JSON.parse(rendered['sub-task-duration'] ?? 'null'))
}

function renderSubTaskContent(form, subTask, note, isBlocked, isEditable) {
  const awaited = needsUser(subTask) ? subTask.state : null
  const withLog = showsLog(subTask)
  const showsDescription = !withLog && !isEditable && subTask.state !== 'review'
  const description = subTask.description ?? ''
  form.querySelector('h2').textContent = subTask.title ?? subTask.id
  byId('sub-task-description').innerHTML = showsDescription ? markdown.parse(description, { breaks: true }) : ''
  byId('sub-task-note').innerHTML = markdown.parse(note, { breaks: true })
  renderIfChanged('sub-task-brief', [isEditable, description], () => renderBrief(form.elements.description, isEditable, description))
  renderIfChanged('sub-task-log', withLog, () => {
    byId('sub-task-log').hidden = !withLog
    byId('sub-task-log').querySelector('ol').replaceChildren()
    delete rendered['sub-task-log-entries']
  })
  openQuestions = awaited === 'clarify' ? subTask.questions : []
  renderIfChanged('sub-task-questions', openQuestions, () =>
    byId('sub-task-questions').replaceChildren(...openQuestions.map(questionField)))
  form.elements.text.hidden = !awaited
  form.elements.text.placeholder = textPlaceholder(awaited)
  form.querySelector('[value=answer]').hidden = awaited !== 'clarify'
  form.querySelector('[value=save]').hidden = !isEditable
  form.querySelector('[value=start]').hidden = !isStartable(subTask)
  form.querySelector('[value=approve]').hidden = awaited !== 'review'
  form.querySelector('[value=changes]').hidden = awaited !== 'review'
  form.elements.description.oninput = () => updateBriefButtons(form, isBlocked)
  updateBriefButtons(form, isBlocked)
  updateTextButtons(form)
  updateAnswerButton(form)
}

function renderBrief(brief, isEditable, description) {
  brief.hidden = !isEditable
  brief.value = brief.defaultValue = isEditable ? description : ''
  brief.setSelectionRange(0, 0)
}

const showsLog = (subTask) => subTask.state === 'in_progress'

function renderLog({ source, entries }) {
  const section = byId('sub-task-log')
  const list = section.querySelector('ol')
  const atBottom = isScrolledToBottom(list)
  section.querySelector('h3').textContent = LOG_TITLES[source]
  const items = entries.map(({ kind, text }) => element('li', { className: kind, textContent: text }))
  list.replaceChildren(...(items.length ? items : [element('li', { className: 'tool', textContent: 'No activity yet' })]))
  if (atBottom) list.scrollTop = list.scrollHeight
}

async function refreshSubTask() {
  if (!subTaskDialog.open) return
  const [taskDir, subTaskId] = [openTaskDir, openSubTaskId]
  const { task, subTask } = findSubTask(taskDir, subTaskId)
  if (subTask) renderSubTask(task, subTask)
  const [duration, log] = await Promise.all([
    window.clarity.readSubTaskDuration(taskDir, subTaskId),
    !byId('sub-task-log').hidden && window.clarity.readSubTaskLog(taskDir, subTaskId),
  ])
  if (!subTaskDialog.open || taskDir !== openTaskDir || subTaskId !== openSubTaskId) return
  renderIfChanged('sub-task-duration', duration, () => renderDuration(duration))
  if (log) renderIfChanged('sub-task-log-entries', log, () => renderLog(log))
}

function updateTextButtons(form) {
  form.querySelectorAll('[data-needs-text]').forEach((button) => {
    button.disabled = !form.elements[button.dataset.needsText].value.trim()
  })
  form.querySelectorAll('[data-needs-no-text]').forEach((button) => {
    button.disabled = Boolean(form.elements[button.dataset.needsNoText].value.trim())
  })
}

function submitWith(dialog, action) {
  let submitting = false
  dialog.addEventListener('input', () => updateTextButtons(dialog.querySelector('form')))
  dialog.querySelector('form').addEventListener('submit', async (event) => {
    event.preventDefault()
    if (submitting) return
    submitting = true
    const form = event.target
    try {
      await action(new FormData(form), event.submitter)
      dialog.close()
      await refresh()
    } catch (error) {
      form.querySelector('.error').textContent = error.message
    } finally {
      submitting = false
    }
  })
  dialog.querySelectorAll('[data-close]').forEach((button) => button.addEventListener('click', () => dialog.close()))
}

function setAttachments(next) {
  attachments = next
  attachmentList.replaceChildren(...attachments.map(attachmentBlock))
}

function attachmentBlock(attachment) {
  const { name } = attachment.file
  const remove = () => {
    setAttachments(attachments.filter((other) => other !== attachment))
    taskDialog.querySelector('[name=description]').focus()
  }
  const open = async () => window.clarity.openUnsavedAttachment(await attachmentInput(attachment))
  return element('li', {}, openFileButton(name, open, taskDialog.querySelector('.error')), removeButton(name, remove))
}

const attachmentsFrom = ({ files }) => [...files].map((file) => ({ file, path: window.clarity.pathOfFile(file) }))

const attachmentInput = async ({ file, path }) =>
  path ? { name: file.name, path } : { name: file.name, data: new Uint8Array(await file.arrayBuffer()) }

submitWith(taskDialog, async (data, submitter) => {
  const taskDir = await window.clarity.createTask({
    ...Object.fromEntries(data),
    auto: data.has('auto'),
    requireReview: data.has('requireReview'),
    featureBranch: data.has('featureBranch'),
    createPullRequest: data.has('createPullRequest'),
    draft: submitter?.value === 'draft',
    attachments: await Promise.all(attachments.map(attachmentInput)),
  })
  selectedProjectDir = null
  selectedTaskDir = taskDir
})

const attachToDialog = (files) => setAttachments([...attachments, ...files])

function openDraftDir() {
  const field = byId('draft-text')
  const accepts = field && !field.readOnly && !byId('spec').hidden && !document.querySelector('dialog[open]')
  return accepts ? field.dataset.taskDir : null
}

function draftReceiver() {
  const taskDir = openDraftDir()
  return taskDir && ((files) => attachToDraft(taskDir, files))
}

function acceptDrops(target, overlay, findReceiver) {
  for (const type of ['dragover', 'drop']) {
    target.addEventListener(type, (event) => {
      if (!event.dataTransfer.types.includes('Files')) return
      const receive = findReceiver()
      overlay.hidden = type === 'drop' || !receive
      if (!receive) return
      event.preventDefault()
      if (type === 'drop') receive(attachmentsFrom(event.dataTransfer))
      else event.dataTransfer.dropEffect = 'copy'
    })
  }
  target.addEventListener('dragleave', ({ relatedTarget }) => {
    if (!target.contains(relatedTarget)) overlay.hidden = true
  })
}

acceptDrops(taskDialog, byId('dialog-drop-overlay'), () => attachToDialog)
acceptDrops(byId('tab-content'), byId('draft-drop-overlay'), draftReceiver)
taskDialog.addEventListener('close', () => { byId('dialog-drop-overlay').hidden = true })

// Without a focused field the event is dispatched on the body, outside the dialog.
document.addEventListener('paste', (event) => {
  const receive = taskDialog.open ? attachToDialog : draftReceiver()
  if (!receive) return
  const pasted = attachmentsFrom(event.clipboardData)
  const isText = event.clipboardData.types.includes('text/plain') && !pasted.some(({ path }) => path)
  if (!pasted.length || isText) return
  event.preventDefault()
  receive(pasted)
})

const mergeDialog = byId('merge-dialog')
let mergeTaskDir = null

const MAX_BLOCKING_PATHS = 20

function openMergeDialog(task) {
  mergeTaskDir = task.dir
  mergeDialog.querySelector('.error').textContent = ''
  delete rendered['merge-blockers']
  byId('merge-status').textContent = 'Checking the target…'
  byId('merge-paths').replaceChildren()
  renderMergeDialog(task)
  mergeDialog.showModal()
  refreshMergeDialog().catch((error) => { mergeDialog.querySelector('.error').textContent = error.message })
}

function renderMergeDialog(task) {
  const { name, target } = task.taskBranch
  byId('merge-details').replaceChildren(...detailRow('Source', name), ...detailRow('Target', target))
}

function mergeBlockerText(target, { paths, branch, busy }) {
  if (branch) return `${branch} is checked out in the project directory. Check out ${target} to merge.`
  if (busy) return 'A merge, rebase or other git operation is in progress in the project directory. Finish or abort it.'
  if (paths?.length) return `Commit, stash or remove ${paths.length === 1 ? 'this change' : 'these changes'} in ${target}:`
  return `${target} is ready. Merge to continue.`
}

function renderMergeBlockers(target, blockers) {
  byId('merge-status').textContent = mergeBlockerText(target, blockers)
  const paths = blockers.paths ?? []
  const items = paths.slice(0, MAX_BLOCKING_PATHS).map((path) => element('li', {}, element('code', { textContent: path })))
  if (paths.length > MAX_BLOCKING_PATHS) items.push(element('li', { className: 'muted', textContent: `and ${paths.length - MAX_BLOCKING_PATHS} more` }))
  byId('merge-paths').replaceChildren(...items)
}

async function refreshMergeDialog() {
  if (!mergeDialog.open) return
  const task = projects.flatMap(({ tasks }) => tasks).find(({ dir }) => dir === mergeTaskDir)
  if (!task?.waitingForTarget) return mergeDialog.close()
  renderMergeDialog(task)
  const blockers = await window.clarity.mergeBlockers(task.dir)
  if (!mergeDialog.open || mergeTaskDir !== task.dir) return
  renderIfChanged('merge-blockers', [task.dir, blockers], () => renderMergeBlockers(task.taskBranch.target, blockers))
}

mergeDialog.querySelector('form').addEventListener('submit', (event) => {
  event.preventDefault()
  runShowingError(async () => {
    await triggerMerge(mergeTaskDir, event.submitter)
    await refresh()
  }, mergeDialog.querySelector('.error'))
})
mergeDialog.querySelector('[data-close]').addEventListener('click', () => mergeDialog.close())

submitWith(subTaskDialog, async (data, submitter) => {
  const [taskDir, subTaskId] = [openTaskDir, openSubTaskId]
  const brief = byId('sub-task-brief')
  if (isFieldChanged(brief)) {
    const description = data.get('description')
    await window.clarity.describeSubTask(taskDir, subTaskId, description)
    brief.defaultValue = description
  }
  if (submitter.value === 'save') return
  const text = submitter.value === 'answer' ? answerText(subTaskDialog.querySelector('form')) : data.get('text')
  await window.clarity.reply(taskDir, { subTaskId, kind: submitter.value, text })
})
subTaskDialog.addEventListener('input', () => updateAnswerButton(subTaskDialog.querySelector('form')))

async function deleteProject(dir) {
  await window.clarity.deleteProject(dir)
  if (selectedProjectDir !== dir && !selectedTaskDir?.startsWith(`${dir}/`)) return
  selectedProjectDir = null
  selectedTaskDir = null
}

const forgetDraft = (taskDir) =>
  [draftTexts, implementedDrafts, draftFileChanges, draftFileErrors].forEach((entries) => entries.delete(taskDir))

async function deleteTask(dir, projectDir) {
  await draftFileChanges.get(dir)
  await window.clarity.deleteTask(dir)
  forgetDraft(dir)
  if (selectedTaskDir !== dir) return
  selectedTaskDir = null
  selectedProjectDir = projectDir
}

async function deleteSubTask(taskDir, subTaskId) {
  await window.clarity.deleteSubTask(taskDir, subTaskId)
  if (openTaskDir === taskDir && openSubTaskId === subTaskId) subTaskDialog.close()
}

const projectDeletion = (project) => ({
  title: `Delete ${projectName(project)}?`,
  text: DELETE_TEXTS.project,
  paths: [project.dir],
  sourceDir: project.path,
  run: () => deleteProject(project.dir),
})

const taskDeletion = (project, { dir, title }) => ({
  title: `Delete task "${title}"?`,
  text: DELETE_TEXTS.task,
  paths: [dir],
  sourceDir: project.path,
  run: () => deleteTask(dir, project.dir),
})

const subTaskDeletion = (project, task, { id, title, file, worktreeDir }) => ({
  title: `Delete sub-task "${title ?? id}"?`,
  text: DELETE_TEXTS.subTask,
  paths: [file, worktreeDir].filter(Boolean),
  sourceDir: project.path,
  run: () => deleteSubTask(task.dir, id),
})

function openSubTaskDeletion(taskDir, subTaskId) {
  const { project, task, subTask } = findSubTask(taskDir, subTaskId)
  if (!subTask) throw new Error('Sub-task does not exist anymore')
  openDeleteDialog(subTaskDeletion(project, task, subTask))
}

function openDeleteDialog(deletion) {
  confirmedDeletion = deletion.run
  byId('delete-title').textContent = deletion.title
  byId('delete-text').textContent = deletion.text
  byId('deleted-paths').replaceChildren(...deletion.paths.map((path) => element('div', { textContent: path })))
  byId('kept-directory').textContent = deletion.sourceDir
  deleteDialog.querySelector('.error').textContent = ''
  deleteDialog.showModal()
}

const setDeleting = (deleting) =>
  deleteDialog.querySelectorAll('button').forEach((button) => { button.disabled = deleting })

submitWith(deleteDialog, async () => {
  setDeleting(true)
  try {
    await confirmedDeletion()
  } finally {
    setDeleting(false)
  }
})

function renderPaths(paths) {
  const options = paths.length
    ? paths.map((path) => element('option', { value: path, textContent: path }))
    : [element('option', { value: '', textContent: 'No paths yet, choose one' })]
  sourceDirSelect.replaceChildren(...options)
  renderCurrentBranch()
}

function branchLine({ repository, branch, defaultBranch }) {
  if (!repository) return ['Not git repo']
  if (!branch) return ['Branch: detached HEAD']
  if (!defaultBranch || branch === defaultBranch) return [`Branch: ${branch}`]
  const label = `Not the default branch ${defaultBranch}`
  return [`Branch: ${branch} `, element('span', { className: 'not-default', role: 'img', ariaLabel: label }, symbolIcon('alert'))]
}

async function renderCurrentBranch() {
  const directory = sourceDirSelect.value
  const line = byId('current-branch')
  line.replaceChildren('Branch: ')
  if (!directory) return
  const branches = await window.clarity.readBranches(directory)
  if (directory !== sourceDirSelect.value) return
  line.replaceChildren(...branchLine(branches))
}

sourceDirSelect.addEventListener('change', renderCurrentBranch)

const recentPaths = () => [...new Set([projectInView()?.path, ...projects.map(({ path }) => path)].filter(Boolean))]

byId('new-task').addEventListener('click', () => runAction(async () => {
  const defaults = await window.clarity.settings()
  const form = taskDialog.querySelector('form')
  form.reset()
  updateTextButtons(form)
  form.querySelectorAll('input[role=switch]').forEach((input) => { input.checked = defaults[input.name] })
  updateCreatePullRequestSwitch(taskDialog)
  renderPaths(recentPaths())
  setAttachments([])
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

taskDialog.querySelectorAll('input[role=switch]').forEach((input) =>
  input.addEventListener('change', () => {
    updateCreatePullRequestSwitch(taskDialog)
    runAction(() => window.clarity.updateSettings({ [input.name]: input.checked }))
  }),
)

const reviewDialog = byId('review-dialog')
let approval
let reviewedWorktree = null
byId('open-in-ide').addEventListener('click', () => runAction(() => window.clarity.openInIde(reviewedWorktree)))

// Opens the file in the IDE window of the task worktree, the only checkout of the reviewed commits.
function ideLink(worktree, { file, line }) {
  const place = `${file}:${line}`
  const link = element('button', { type: 'button', className: 'place', title: 'Open in IntelliJ IDEA' }, place)
  link.addEventListener('click', () => runAction(() => window.clarity.openInIde(worktree, file, line)))
  return link
}

// Agents quote code in backticks: show it as code, the rest stays plain text.
const withCode = (text) => String(text ?? '').split(/`([^`]+)`/)
  .map((part, index) => index % 2 ? element('code', {}, part) : part)

function guideList(title, items, renderItem) {
  if (!items?.length) return []
  return [element('h3', {}, title), element('ul', {}, ...items.map((item) => element('li', {}, ...renderItem(item))))]
}

// The first round covers the whole change, later rounds only the changes the user requested. Concerns not requested yet
// get a checkbox next to their fix for the next request, checked for high severity. The UI calls them findings.
const SEVERITIES = ['high', 'medium', 'low']
const findingLabel = ({ round, index }) => `R${round}-${index + 1}`
const findingText = (item) =>
  `${findingLabel(item)}${item.severity ? ` (${item.severity})` : ''} ${item.title}\n${item.file}:${item.line}\n\n${item.problem}\n\nProposed fix: ${item.fix}\n`

function reviewGuide(task, worktree) {
  const [first] = task.reviews ?? []
  if (first?.status === 'failed') return [element('p', { className: 'error' }, `Agent review failed: ${first.error}`)]
  if (!first?.result) return []
  const { summary, surface, hotspots, skipped } = first.result
  const concerns = task.reviews.flatMap(({ round, result, requested }) =>
    (result?.concerns ?? []).map((concern, index) => ({ ...concern, round, index, requested: requested?.includes(index) })))
  const last = task.reviews.at(-1)
  const muted = (text) => element('span', { className: 'muted' }, text)
  const open = concerns.filter(({ requested }) => !requested).length
  return [
    element('p', {}, ...withCode(summary)),
    element('p', { className: 'muted' }, last.status === 'failed' ? `The last review failed: ${last.error}`
      : open ? `The review found ${open} open finding${open === 1 ? '' : 's'}.` : 'The review found nothing open.'),
    ...guideList('Findings', concerns, (item) => [
      element('span', { className: 'finding-label' }, findingLabel(item)), ' ',
      ...(SEVERITIES.includes(item.severity) ? [element('span', { className: `severity ${item.severity}` }, item.severity), ' '] : []),
      element('strong', {}, ...withCode(item.title)),
      headerButton('copy', 'Copy finding', () => window.clarity.copyText(findingText(item))), ' ', ideLink(worktree, item),
      element('div', {}, ...withCode(item.problem)),
      item.requested
        ? element('div', { className: 'muted' }, 'Fix requested: ', ...withCode(item.fix))
        : element('label', { className: 'fix' },
          element('input', { type: 'checkbox', name: 'concern', value: `${item.round}:${item.index}`, checked: item.severity === 'high' }),
          element('span', {}, 'Apply the proposed fix: ', ...withCode(item.fix))),
    ]),
    ...guideList('Surface', surface, (item) => [`${SURFACE_KINDS[item.kind] ?? item.kind}: `, ...withCode(item.what), ' ', ideLink(worktree, item)]),
    ...guideList('Read these', hotspots, (item) => [ideLink(worktree, item), ` ${item.symbol ?? ''} `, muted(`${item.category}: `), ...withCode(item.why)]),
    ...guideList('Safe to skip', skipped, (item) => [...withCode(item.what), `, ${item.files} file${item.files === 1 ? '' : 's'}: `, element('span', { className: 'muted' }, ...withCode(item.reason))]),
  ]
}

function diffStats(diff) {
  const lines = (diff ?? '').split('\n')
  const count = (sign) => lines.filter((line) => line.startsWith(sign) && !line.startsWith(sign.repeat(3) + ' ')).length
  return { added: count('+'), removed: count('-') }
}

// One button: what it does follows from the checked fixes and the text, and its label says so. Only marking the task as
// done may create a pull request, changes come back to review first.
function reviewDecision(form) {
  const fixes = form.querySelectorAll('[name=concern]:checked').length
  const text = form.changes.value.trim() !== ''
  const apply = fixes === 1 ? 'Apply proposed fix' : 'Apply proposed fixes'
  if (fixes && text) return { requestsChanges: true, label: `${apply} and request changes` }
  if (fixes) return { requestsChanges: true, label: apply }
  if (text) return { requestsChanges: true, label: 'Request changes' }
  return { requestsChanges: false, label: 'Mark as Done' }
}
const updateReviewDecision = () => {
  const { requestsChanges, label } = reviewDecision(reviewDialog.querySelector('form'))
  reviewDialog.querySelector('.primary').textContent = label
  reviewDialog.querySelector('[name=createPullRequest]').disabled = requestsChanges
}
reviewDialog.querySelector('form').addEventListener('input', updateReviewDecision)

const openTaskReview = (task) => runAction(async () => {
  const { tip, initial, diff } = await window.clarity.taskDiff(task.dir)
  approval = { dir: task.dir, tip, initial, featureBranch: Boolean(task.featureBranch) }
  reviewedWorktree = task.taskWorktreeDir
  byId('open-in-ide').hidden = !reviewedWorktree
  const guide = reviewGuide(task, reviewedWorktree)
  reviewDialog.querySelector('form').reset()
  reviewDialog.querySelector('textarea').hidden = !task.reviews?.length
  reviewDialog.querySelector('.create-pull-request').hidden = !task.featureBranch
  reviewDialog.querySelector('[name=createPullRequest]').checked = Boolean(task.createPullRequest)
  reviewDialog.querySelector('.review-guide').replaceChildren(...guide)
  reviewDialog.querySelector('details').open = guide.length === 0
  reviewDialog.querySelector('pre').textContent = diff || 'No file changes'
  const { added, removed } = diffStats(diff)
  reviewDialog.querySelector('.added').textContent = `+${added}`
  reviewDialog.querySelector('.removed').textContent = `−${removed}`
  updateReviewDecision()
  reviewDialog.querySelector('.error').textContent = ''
  reviewDialog.showModal()
})
byId('review-task').addEventListener('click', () => openTaskReview(selectedTask(projectInView())))
const concernRef = (value) => {
  const [round, index] = value.split(':').map(Number)
  return { round, index }
}
submitWith(reviewDialog, (data) => reviewDecision(reviewDialog.querySelector('form')).requestsChanges
  ? window.clarity.requestChanges(approval.dir, { concerns: data.getAll('concern').map(concernRef), text: data.get('changes') })
  : window.clarity.approveTask(approval.dir, {
    tip: approval.tip, initial: approval.initial,
    ...(approval.featureBranch ? { createPullRequest: data.has('createPullRequest') } : {}),
  }))

byId('create-pull-request').addEventListener('click', () =>
  runAction(() => window.clarity.createPullRequest(selectedTaskDir)))

byId('settings').addEventListener('click', () => settingsDialog.showModal())

settingInputs.forEach((input) =>
  input.addEventListener('change', () => {
    settings = { ...settings, [input.name]: input.checked }
    render()
    runAction(() => window.clarity.updateSettings({ [input.name]: input.checked }))
  }),
)

byId('tabs').querySelectorAll('[role=tab]').forEach((button) =>
  button.addEventListener('click', () => {
    manualTab = { dir: selectedDir(), tab: button.dataset.tab }
    render()
    projectRead = null
    if (button.dataset.tab === 'result') runAction(() => {})
  }),
)

byId('choose-directory').addEventListener('click', async () => {
  const directory = await window.clarity.chooseDirectory()
  if (directory) renderPaths([...new Set([directory, ...recentPaths()])])
})

byId('all-projects').addEventListener('click', () => selectProject(ALL_PROJECTS))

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
byId('start-all').addEventListener('click', () => runAction(() => window.clarity.startAll(selectedTaskDir)))

const logDivider = byId('log-divider')
logDivider.addEventListener('pointerdown', (event) => dragLogDivider(logDivider, event))

async function poll() {
  try {
    await refresh()
  } catch (error) {
    byId('task-error').textContent = error.message
  }
  setTimeout(poll, REFRESH_INTERVAL_MS)
}
poll()
