const { contextBridge, ipcRenderer, webUtils } = require('electron')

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
  readCurrentBranch: (directory) => call('read-current-branch', directory),
  readBranches: (directory) => call('read-branches', directory),
  pathOfFile: (file) => webUtils.getPathForFile(file),
  createTask: (input) => call('create-task', input),
  retryMerge: (dir) => call('retry-merge', dir),
  mergeBlockers: (dir) => call('merge-blockers', dir),
  taskDiff: (dir) => call('task-diff', dir),
  approveTask: (dir, approval) => call('approve-task', dir, approval),
  requestChanges: (dir, request) => call('request-changes', dir, request),
  openInIde: (directory, file, line) => call('open-in-ide', directory, file, line),
  createPullRequest: (dir) => call('create-pull-request', dir),
  describeDraft: (taskDir, description) => call('describe-draft', taskDir, description),
  attachToDraft: (taskDir, attachments) => call('attach-to-draft', taskDir, attachments),
  detachFromDraft: (taskDir, name) => call('detach-from-draft', taskDir, name),
  implementDraft: (taskDir, description) => call('implement-draft', taskDir, description),
  createProject: (sourceDir) => call('create-project', sourceDir),
  deleteProject: (projectDir) => call('delete-project', projectDir),
  deleteTask: (taskDir) => call('delete-task', taskDir),
  deleteSubTask: (taskDir, subTaskId) => call('delete-sub-task', taskDir, subTaskId),
  copyText: (text) => call('copy-text', text),
  openDirectory: (directory) => call('open-directory', directory),
  openAttachment: (taskDir, name) => call('open-attachment', taskDir, name),
  openUnsavedAttachment: (attachment) => call('open-unsaved-attachment', attachment),
  readSpec: (directory) => call('read-spec', directory),
  readSubTaskLog: (taskDir, subTaskId) => call('read-sub-task-log', taskDir, subTaskId),
  readSubTaskDuration: (taskDir, subTaskId) => call('read-sub-task-duration', taskDir, subTaskId),
  readTaskEvents: (taskDir) => call('read-task-events', taskDir),
  readResults: (taskDir) => call('read-results', taskDir),
  readTaskResults: (taskDirs) => call('read-task-results', taskDirs),
  readTrace: (taskDir) => call('read-trace', taskDir),
  describeSubTask: (taskDir, subTaskId, description) => call('describe-sub-task', taskDir, subTaskId, description),
  reply: (taskDir, reply) => call('reply', taskDir, reply),
  startAll: (taskDir) => call('start-all', taskDir),
  clarifyTask: (taskDir) => call('clarify-task', taskDir),
  resume: (taskDir) => call('resume', taskDir),
  stop: (directory) => call('stop', directory),
  stopAll: (taskDirs) => call('stop-all', taskDirs),
  stopSubTask: (taskDir, subTaskId) => call('stop-sub-task', taskDir, subTaskId),
  collapse: (projectDir, collapsed) => call('collapse', projectDir, collapsed),
})
