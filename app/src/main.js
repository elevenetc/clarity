const { app, BrowserWindow, dialog, ipcMain, shell } = require('electron')
const os = require('node:os')
const path = require('node:path')
const { activityOf, clarifyProject, startAgent, stopAgent, stopAllAgents } = require('./agent')
const {
  addReply,
  briefOf,
  createProject,
  createTask,
  listProjects,
  readSettings,
  recoverInterrupted,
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
    webPreferences: { preload: path.join(__dirname, 'preload.js') },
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
  handle('open-brief', async (projectDir) => {
    const error = await shell.openPath(briefOf(projectDir))
    if (error) throw new Error(error)
  })
  handle('reply', (taskDir, reply) => {
    addReply(taskDir, reply)
    startAgent(taskDir)
  })
  handle('start-all', (taskDir) => {
    startAll(taskDir)
    startAgent(taskDir)
  })
  handle('resume', startAgent)
  handle('stop', stopAgent)
  handle('collapse', (projectDir, collapsed) => { updateState(projectDir, { collapsed }) })
}

if (app.requestSingleInstanceLock()) {
  app.whenReady().then(() => {
    recoverInterrupted(projectsDir)
    registerHandlers()
    const window = createWindow()
    app.on('second-instance', () => window.focus())
  })
  app.on('window-all-closed', () => app.quit())
  app.on('will-quit', stopAllAgents)
} else {
  app.quit()
}
