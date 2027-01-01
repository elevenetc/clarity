const { app, BrowserWindow, clipboard, dialog, ipcMain, shell } = require('electron')
const { execFile } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { startSidecar } = require('./sidecar')

const clarityHome = process.env.CLARITY_HOME ?? path.join(os.homedir(), '.clarity')

// Channels the core answers itself, under the same names.
const CORE_CHANNELS = [
  'board', 'retry-merge', 'merge-blockers', 'settings', 'update-settings', 'read-current-branch', 'read-branches', 'create-task', 'task-diff',
  'approve-task', 'request-changes', 'create-pull-request', 'describe-draft', 'attach-to-draft', 'detach-from-draft', 'implement-draft',
  'create-project', 'delete-project', 'delete-task', 'delete-sub-task', 'read-spec', 'read-sub-task-log',
  'read-sub-task-duration', 'read-task-events', 'read-results', 'read-task-results', 'read-trace', 'describe-sub-task', 'reply',
  'start-all', 'clarify-task', 'resume', 'stop', 'stop-all', 'stop-sub-task', 'collapse',
]

let core
let quitting = false

// A core that dies restarts and resumes the tasks it ran.
function startCore() {
  core = startSidecar({
    home: clarityHome,
    onExit: ({ code, signal }) => {
      if (quitting) return
      console.error(`The core of Clarity exited with ${signal ?? `code ${code}`}, restarting`)
      setTimeout(startCore, 1000)
    },
  })
}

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

const IDE_APPLICATION = 'IntelliJ IDEA'

// The IDE opens the directory as a project, in a new window or the one it already has open, and then the file at the
// line in that window.
function openInIde(directory, file, line) {
  if (!fs.statSync(directory, { throwIfNoEntry: false })?.isDirectory()) throw new Error(`Not a directory: ${directory}`)
  const args = ['-na', IDE_APPLICATION, '--args', directory]
  if (file) {
    const target = path.resolve(directory, file)
    if (path.relative(directory, target).startsWith('..')) throw new Error(`Not in the worktree: ${file}`)
    args.push('--line', String(Number(line) || 1), target)
  }
  return new Promise((resolve, reject) =>
    execFile('open', args, (error, _, stderr) => (error ? reject(new Error(stderr.trim() || error.message)) : resolve())))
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
  for (const channel of CORE_CHANNELS) handle(channel, (...args) => core.call(channel, ...args))
  handle('choose-directory', async () => {
    const { filePaths } = await dialog.showOpenDialog({ properties: ['openDirectory', 'createDirectory'] })
    return filePaths[0] ?? null
  })
  handle('copy-text', (text) => clipboard.writeText(String(text)))
  handle('open-in-ide', openInIde)
  handle('open-directory', (directory) => {
    if (!fs.statSync(directory, { throwIfNoEntry: false })?.isDirectory()) throw new Error(`Not a directory: ${directory}`)
    return openPath(directory)
  })
  handle('open-attachment', async (taskDir, name) => openPath(await core.call('attachment-path', taskDir, name)))
  handle('open-unsaved-attachment', async (attachment) => openPath(await core.call('unsaved-attachment-path', attachment)))
}

if (app.requestSingleInstanceLock()) {
  app.whenReady().then(() => {
    startCore()
    registerHandlers()
    const window = createWindow()
    app.on('second-instance', () => window.focus())
  })
  app.on('window-all-closed', () => app.quit())
  app.on('will-quit', (event) => {
    if (quitting || !core) return
    quitting = true
    event.preventDefault()
    core.close().finally(() => app.quit())
  })
} else {
  app.quit()
}
