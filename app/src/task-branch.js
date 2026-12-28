const fs = require('node:fs')
const path = require('node:path')
const { execFileSync } = require('node:child_process')
const { childEnvironment } = require('./environment')
const {
  allDone, checkContainsNoSources, checkedTaskDir, projectDirOf, readFeatureBranchName, readState, readTask, sourceDirOf, taskWorktreeOf, updateState,
} = require('./store')

function git(cwd, ...args) {
  return execFileSync('git', args, {
    cwd,
    env: { ...childEnvironment(), LC_ALL: 'C' },
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
    maxBuffer: 32 * 1024 * 1024,
  }).trimEnd()
}

const branchAt = (dir) => git(dir, 'branch', '--show-current')
const head = (dir, branch) => git(dir, 'rev-parse', '--verify', 'refs/heads/' + branch)

function prepareTaskBranch(dir) {
  const state = readState(dir)
  if (state.requireReview === undefined || state.taskBranch) return
  const source = sourceDirOf(dir)
  let target
  try {
    target = branchAt(source)
  } catch (error) {
    if (!fs.existsSync(source)) return
    if (!error.message.includes('not a git repository')) throw error
    target = 'main'
  }
  if (!target) throw new Error('Check out a branch before starting this task.')
  const branch = 'clarity-task/' + state.id
  if (branch === target) throw new Error('The task branch must differ from the initial branch.')
  let base
  try {
    base = head(source, target)
  } catch (error) {
    // The orchestrator bootstraps a repository without a first commit.
    if (fs.existsSync(path.join(source, '.git')) && git(source, 'rev-list', '--all', '--max-count=1')) throw error
  }
  if (base) git(source, 'worktree', 'add', '-b', branch, taskWorktreeOf(dir), base)
  updateState(dir, { taskBranch: { target, name: branch, base } })
}

function snapshot(task) {
  const { dir, taskBranch: { name: branch, target, base } } = task
  const source = sourceDirOf(dir)
  const tree = taskWorktreeOf(dir, task.taskBranch)
  const tip = head(source, branch)
  const initial = head(source, target)
  if (branchAt(tree) !== branch || git(tree, 'rev-parse', 'HEAD') !== tip) {
    throw new Error('Restore the task worktree on ' + branch + ' before finishing the task.')
  }
  const commits = task.subTasks.flatMap(({ commits }) => commits ?? [])
  if (base) commits.push(base)
  if (commits.some((hash) => typeof hash !== 'string' || !/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(hash))) {
    throw new Error('Invalid sub-task commit')
  }
  if (commits.length && git(source, 'rev-list', '--max-count=1', ...commits, '^' + tip)) {
    throw new Error('The task branch is missing the initial commit or a completed sub-task. Check its history before finishing the task.')
  }
  return { source, tree, tip, initial }
}

function reviewTask(projectsDir, dir) {
  const task = readTask(checkedTaskDir(projectsDir, dir))
  if (!task.awaitingReview) throw new Error('Task is not ready for review.')
  return task
}

function taskDiff(projectsDir, dir) {
  const task = reviewTask(projectsDir, dir)
  const { source, tip, initial } = snapshot(task)
  const diff = git(source, 'diff', '--no-ext-diff', '--no-textconv', '--no-color', initial + '...' + tip, '--')
  return { tip, initial, diff }
}

function finalizeTask(task, { source, tree, tip, initial }, approval) {
  const { dir, taskBranch: { target, name: branch } } = task
  if (approval && (approval.tip !== tip || approval.initial !== initial)) {
    throw new Error('Branches changed. Reopen the review before approving.')
  }
  const pending = !task.featureBranch && git(source, 'rev-list', '--count', initial + '..' + tip) !== '0'
  if (pending && branchAt(source) !== target) {
    if (task.waitingForTarget) return
    throw new Error('Check out ' + target + ' in the source directory to merge.')
  }
  for (const directory of pending ? [source, tree] : [tree]) {
    if (git(directory, '--no-optional-locks', 'status', '--porcelain', '--untracked-files=normal')) {
      if (directory === source && !approval && task.requireReview === false) {
        if (task.queuedMergeTip !== tip) updateState(dir, { queuedMergeTip: tip, mergeError: null })
        return
      }
      throw new Error('Resolve uncommitted changes in ' + directory + ' before finishing the task.')
    }
  }
  if (pending) {
    if (task.waitingForTarget) {
      const gitDir = git(source, 'rev-parse', '--absolute-git-dir')
      const busy = ['index.lock', 'MERGE_HEAD', 'CHERRY_PICK_HEAD', 'REVERT_HEAD', 'rebase-merge', 'rebase-apply', 'sequencer']
      if (busy.some((file) => fs.existsSync(path.join(gitDir, file)))) return
    }
    try {
      git(source, 'merge-tree', '--write-tree', initial, tip)
    } catch {
      throw new Error('Cannot merge cleanly. Merge ' + target + ' into ' + branch + ' in the task worktree and review again.')
    }
    if (branchAt(source) !== target || head(source, target) !== initial || head(source, branch) !== tip) {
      throw new Error('Branches changed. Review the task again.')
    }
    git(source, 'merge', '--no-edit', '--no-autostash', '--no-overwrite-ignore', '-m', 'Merge ' + branch, tip)
  }
  if (task.featureBranch) {
    if (head(source, branch) !== tip) throw new Error('Feature branch changed. Review the task again.')
  } else {
    git(source, 'merge-base', '--is-ancestor', tip, 'refs/heads/' + target)
  }
  updateState(dir, {
    branchFinalized: true,
    queuedMergeTip: null,
    [task.featureBranch ? 'featureCommit' : 'mergedCommit']: tip === task.taskBranch.base ? null : tip,
    mergeError: null,
  })
  try {
    checkContainsNoSources(path.dirname(projectDirOf(dir)), tree, 'task worktree')
    git(source, 'worktree', 'remove', tree)
    if (!task.featureBranch) git(source, 'branch', '-d', branch)
  } catch (error) {
    updateState(dir, { mergeError: 'Task finished, but cleanup failed. ' + error.message })
  }
}

function approveTask(projectsDir, dir, approval) {
  const task = reviewTask(projectsDir, dir)
  if (!approval) throw new Error('Review the task before approving.')
  finalizeTask(task, snapshot(task), approval)
}

function nameFeatureBranch(task, tree) {
  const name = readFeatureBranchName(task.dir)
  if (!name || name === task.taskBranch.name) return
  try {
    git(tree, 'branch', '-m', task.taskBranch.name, name)
  } catch {
    // A conflicting name leaves the original task branch available for pushing.
    return
  }
  task.taskBranch = { ...task.taskBranch, name }
  updateState(task.dir, { taskBranch: task.taskBranch })
}

function finishTaskBranch(dir) {
  const task = readTask(dir)
  if (!task.taskBranch || task.branchFinalized || !allDone(task)) return
  if (!task.taskBranch.base && !fs.existsSync(taskWorktreeOf(dir, task.taskBranch)) && task.subTasks.every(({ commits }) => !commits?.length)) {
    updateState(dir, { branchFinalized: true })
    return
  }
  try {
    const current = snapshot(task)
    if (task.queuedMergeTip && current.tip !== task.queuedMergeTip) {
      throw new Error('Task branch changed while waiting to merge. Review the task again.')
    }
    if (task.featureBranch) nameFeatureBranch(task, current.tree)
    if (!task.requireReview || current.tip === task.taskBranch.base || current.initial === current.tip) {
      finalizeTask(task, current)
    }
  } catch (error) {
    updateState(dir, { queuedMergeTip: null, mergeError: error.message })
  }
}

module.exports = { prepareTaskBranch, finishTaskBranch, taskDiff, approveTask }
