const fs = require('node:fs')
const { execFile } = require('node:child_process')
const { promisify } = require('node:util')
const { childEnvironment } = require('./environment')
const { checkedTaskDir, readTask, sourceDirOf } = require('./store')
const { finishTaskBranch } = require('./task-branch')

const run = promisify(execFile)

function watchTarget(source) {
  let watcher, timer, checking = false, closed = false
  const tasks = new Set()

  function schedule(delay = 500) {
    clearTimeout(timer)
    timer = setTimeout(check, delay)
  }

  async function check() {
    if (checking || closed) return
    checking = true
    try {
      const { stdout } = await run('git', ['--no-optional-locks', 'status', '--porcelain', '--untracked-files=normal'], {
        cwd: source, env: childEnvironment(), maxBuffer: 32 * 1024 * 1024,
      })
      if (closed || stdout) return
      // Finalization rechecks the checkout synchronously before each merge.
      for (const dir of tasks) {
        if (!fs.existsSync(dir) || !readTask(dir).waitingForTarget) {
          tasks.delete(dir)
          continue
        }
        finishTaskBranch(dir)
      }
    } catch (error) {
      console.warn('Cannot check queued merges for', source, error.message)
    } finally {
      checking = false
    }
  }

  try {
    watcher = fs.watch(source, { recursive: true }, () => schedule())
    watcher.on('error', () => watcher.close())
  } catch {
    // Network filesystems and some platforms lack recursive watches.
  }
  const fallback = setInterval(check, 5000)

  function close() {
    closed = true
    clearTimeout(timer)
    clearInterval(fallback)
    watcher?.close()
  }

  return { tasks, schedule, close }
}

function createMergeQueue(projectsDir) {
  const targets = new Map()

  function enqueue(source, dir, immediate = false) {
    if (!targets.has(source)) targets.set(source, watchTarget(source))
    const target = targets.get(source)
    if (immediate || !target.tasks.has(dir)) target.schedule(immediate ? 0 : 500)
    target.tasks.add(dir)
  }

  function sync(projects) {
    const waiting = new Set()
    for (const project of projects) {
      for (const task of project.tasks.slice().reverse()) {
        if (!task.waitingForTarget) continue
        waiting.add(task.dir)
        enqueue(project.path, task.dir)
      }
    }
    for (const [source, target] of targets) {
      for (const dir of target.tasks) if (!waiting.has(dir)) target.tasks.delete(dir)
      if (!target.tasks.size) {
        target.close()
        targets.delete(source)
      }
    }
  }

  function retry(dir) {
    const task = readTask(checkedTaskDir(projectsDir, dir))
    if (task.waitingForTarget) enqueue(sourceDirOf(task.dir), task.dir, true)
  }

  return { sync, retry }
}

module.exports = { createMergeQueue }
