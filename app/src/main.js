const { app, BrowserWindow, clipboard, dialog, ipcMain, shell } = require('electron')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { activityOf, clarifyProject, startAgent, stopAgent, stopAllAgents, switchProjectBranch } = require('./agent')
const { readTaskEvents } = require('./events')
const { readBranches } = require('./git')
const { readSubTaskLog } = require('./log')
const {
  addReply,
  createProject,
  createTask,
  listProjects,
  readBrief,
  readSettings,
  readState,
  recoverInterrupted,
  requestClarification,
  startAll,
  updateSettings,
  updateState,
} = require('./store')

const clarityHome = process.env.CLARITY_HOME ?? path.join(os.homedir(), '.clarity')
const projectsDir = path.join(clarityHome, 'projects')

const readBoard = () =>
  listProjects(projectsDir).map((project) => ({
    ...project,
    activity: activityOf(project.dir),
    tasks: project.tasks.map((task) => ({ ...task, activity: activityOf(task.dir) })),
  }))

function handle(channel, action) {
  ipcMain.handle(channel, async (_, ...args) => {
    try {
      return { value: await action(...args) }
    } catch (error) {
      return { error: error.message }
    }
  })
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
  handle('board', readBoard)
  handle('settings', () => readSettings(clarityHome))
  handle('update-settings', (change) => updateSettings(clarityHome, change))
  handle('choose-directory', async () => {
    const { filePaths } = await dialog.showOpenDialog({ properties: ['openDirectory', 'createDirectory'] })
    return filePaths[0] ?? null
  })
  handle('create-task', (input) => {
    const taskDir = createTask(projectsDir, input)
    startAgent(taskDir)
    return taskDir
  })
  handle('create-project', (sourceDir) => {
    const projectDir = createProject(projectsDir, sourceDir)
    clarifyProject(projectDir)
    return projectDir
  })
  handle('copy-text', (text) => clipboard.writeText(String(text)))
  handle('open-directory', async (directory) => {
    if (!fs.statSync(directory, { throwIfNoEntry: false })?.isDirectory()) throw new Error(`Not a directory: ${directory}`)
    const error = await shell.openPath(directory)
    if (error) throw new Error(error)
  })
  handle('read-brief', readBrief)
  handle('read-sub-task-log', readSubTaskLog)
  handle('read-branches', (projectDir) => readBranches(readState(projectDir).path))
  handle('read-task-events', readTaskEvents)
  handle('switch-branch', switchProjectBranch)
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
  handle('resume', startAgent)
  handle('stop', (dir) => stopAgent(dir))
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
