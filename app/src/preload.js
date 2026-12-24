const { contextBridge, ipcRenderer } = require('electron')

async function call(channel, ...args) {
  const { value, error } = await ipcRenderer.invoke(channel, ...args)
  if (error) throw new Error(error)
  return value
}

contextBridge.exposeInMainWorld('clarity', {
  board: () => call('board'),
  settings: () => call('settings'),
  updateSettings: (change) => call('update-settings', change),
  chooseDirectory: () => call('choose-directory'),
  createTask: (input) => call('create-task', input),
  createProject: (sourceDir) => call('create-project', sourceDir),
  readBrief: (projectDir) => call('read-brief', projectDir),
  reply: (taskDir, reply) => call('reply', taskDir, reply),
  startAll: (taskDir) => call('start-all', taskDir),
  resume: (taskDir) => call('resume', taskDir),
  stop: (taskDir) => call('stop', taskDir),
  collapse: (projectDir, collapsed) => call('collapse', projectDir, collapsed),
})
