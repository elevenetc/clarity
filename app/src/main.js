const { app, BrowserWindow, clipboard, dialog, ipcMain, shell } = require('electron')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const {
  clarifyProject,
  deleteProject,
  deleteSubTask,
  deleteTask,
  resumeTask,
  startAgent,
  stopAgent,
  stopAllAgents,
  stopSubTask,
  stopTask,
} = require('./agent')
const { readTaskEvents } = require('./events')
const { createMergeQueue } = require('./merge-queue')
const { taskDiff, approveTask } = require('./task-branch')
const { readCurrentBranch } = require('./git')
const { readSubTaskLog, readTaskCost } = require('./log')
const { readResults, readSubTaskDuration, readTaskResults } = require('./result')
const {
  addReply,
  attachToDraft,
  attachmentPath,
  createProject,
  createTask,
  describeDraft,
  describeSubTask,
  detachFromDraft,
  implementDraft,
  listProjects,
  readSettings,
  readSpec,
  recoverInterrupted,
  requestClarification,
  startAll,
  unsavedAttachmentPath,
  updateSettings,
  updateState,
} = require('./store')

const clarityHome = process.env.CLARITY_HOME ?? path.join(os.homedir(), '.clarity')
const projectsDir = path.join(clarityHome, 'projects')

function handle(channel, action) {
  ipcMain.handle(channel, async (_, ...args) => {
    try {
      return { value: await action(...args) }
    } catch (error) {
      return { error: error.message }
    }
  })
}

async function openPath(target) {
  const error = await shell.openPath(target)
  if (error) throw new Error(error)
}

function createWindow() {
  const window = new BrowserWindow({
    width: 1440,
    height: 860,
    title: 'Clarity',
    titleBarStyle: 'hiddenInset',
    trafficLightPosition: { x: 14, y: 13 },
    webPreferences: { preload: path.join(__dirname, 'preload.js') },
  })
  window.webContents.on('will-navigate', (event, url) => {
    event.preventDefault()
    if (/^https?:/.test(url)) shell.openExternal(url)
  })
  window.webContents.setWindowOpenHandler(({ url }) => {
    if (/^https?:/.test(url)) shell.openExternal(url)
    return { action: 'deny' }
  })
  window.loadFile(path.join(__dirname, 'renderer/index.html'))
  return window
}

function registerHandlers() {
  const merges = createMergeQueue(projectsDir)
  app.on('will-quit', () => merges.sync([]))
  handle('board', () => {
    const projects = listProjects(projectsDir)
    merges.sync(projects)
    return projects
  })
  handle('retry-merge', merges.retry)
  handle('settings', () => readSettings(clarityHome))
  handle('update-settings', (change) => updateSettings(clarityHome, change))
  handle('choose-directory', async () => {
    const { filePaths } = await dialog.showOpenDialog({ properties: ['openDirectory', 'createDirectory'] })
    return filePaths[0] ?? null
  })
  handle('read-current-branch', readCurrentBranch)
  handle('create-task', (input) => {
    const taskDir = createTask(projectsDir, input)
    if (!input.draft) startAgent(taskDir)
    return taskDir
  })
  handle('task-diff', (dir) => taskDiff(projectsDir, dir))
  handle('approve-task', (dir, approval) => approveTask(projectsDir, dir, approval))
  handle('describe-draft', (taskDir, description) => { describeDraft(taskDir, description) })
  handle('attach-to-draft', (taskDir, attachments) => { attachToDraft(taskDir, attachments) })
  handle('detach-from-draft', (taskDir, name) => { detachFromDraft(taskDir, name) })
  handle('implement-draft', (taskDir, description) => {
    describeDraft(taskDir, description)
    implementDraft(taskDir)
    startAgent(taskDir)
  })
  handle('create-project', (sourceDir) => {
    const projectDir = createProject(projectsDir, sourceDir)
    clarifyProject(projectDir)
    return projectDir
  })
  handle('delete-project', (projectDir) => deleteProject(projectsDir, projectDir))
  handle('delete-task', (taskDir) => deleteTask(projectsDir, taskDir))
  handle('delete-sub-task', (taskDir, subTaskId) => deleteSubTask(projectsDir, taskDir, subTaskId))
  handle('copy-text', (text) => clipboard.writeText(String(text)))
  handle('open-directory', (directory) => {
    if (!fs.statSync(directory, { throwIfNoEntry: false })?.isDirectory()) throw new Error(`Not a directory: ${directory}`)
    return openPath(directory)
  })
  handle('open-attachment', (taskDir, name) => openPath(attachmentPath(taskDir, name)))
  handle('open-unsaved-attachment', (attachment) => openPath(unsavedAttachmentPath(attachment)))
  handle('read-spec', readSpec)
  handle('read-sub-task-log', readSubTaskLog)
  handle('read-sub-task-duration', readSubTaskDuration)
  handle('read-task-events', readTaskEvents)
  handle('read-results', async (taskDir) => {
    const [entries, cost] = await Promise.all([readResults(taskDir), readTaskCost(taskDir)])
    return { entries, cost }
  })
  handle('read-task-results', readTaskResults)
  handle('describe-sub-task', describeSubTask)
  handle('reply', (taskDir, reply) => {
    addReply(taskDir, reply)
    startAgent(taskDir)
  })
  handle('start-all', (taskDir) => {
    startAll(taskDir)
    startAgent(taskDir)
  })
  handle('clarify-task', (taskDir) => {
    requestClarification(taskDir)
    startAgent(taskDir)
  })
  handle('resume', resumeTask)
  handle('stop', (dir) => stopAgent(dir))
  handle('stop-all', (taskDirs) => taskDirs.forEach(stopTask))
  handle('stop-sub-task', stopSubTask)
  handle('collapse', (projectDir, collapsed) => { updateState(projectDir, { collapsed }) })
}

if (app.requestSingleInstanceLock()) {
  app.whenReady().then(() => {
    const interrupted = recoverInterrupted(projectsDir)
    registerHandlers()
    const window = createWindow()
    app.on('second-instance', () => window.focus())
    interrupted.forEach(startAgent)
  })
  app.on('window-all-closed', () => app.quit())
  app.on('will-quit', stopAllAgents)
} else {
  app.quit()
}
