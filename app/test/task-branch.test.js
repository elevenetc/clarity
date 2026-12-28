const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const store = require('../src/store')
const { prepareTaskBranch, finishTaskBranch, taskDiff, approveTask } = require('../src/task-branch')

let source, projects, dir, tree
const git = (cwd, ...args) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
const task = () => store.readTask(dir)
const review = () => taskDiff(projects, dir)
const approve = (approval) => approveTask(projects, dir, approval)

function commit(cwd, name, text) {
  fs.writeFileSync(path.join(cwd, name), text)
  git(cwd, 'add', name)
  git(cwd, 'commit', '-qm', 'Update ' + name)
  return git(cwd, 'rev-parse', 'HEAD')
}

beforeEach((t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-merge-'))
  t.after(() => fs.rmSync(root, { recursive: true, force: true }))
  source = path.join(root, 'my-service')
  projects = path.join(root, 'projects')
  fs.mkdirSync(source)
  git(source, 'init', '-q', '-b', 'feature/PROJ-123')
  git(source, 'config', 'user.name', 'Test')
  git(source, 'config', 'user.email', 'test@example.com')
  git(source, 'config', 'commit.gpgSign', 'false')
  commit(source, 'one', 'original')
  dir = store.createTask(projects, { sourceDir: source, description: 'Change two files' })
  fs.writeFileSync(store.specOf(dir), '{}')
  prepareTaskBranch(dir)
  tree = task().taskWorktreeDir
})

function implement(name) {
  const commits = [commit(tree, name, 'updated')]
  fs.writeFileSync(path.join(dir, 'sub-task-' + name + '.json'), JSON.stringify({ state: 'done', commits }))
}

test('manual review combines sub-tasks and gates project completion until approval', () => {
  store.updateState(dir, { requireReview: true })
  implement('one')
  prepareTaskBranch(dir)
  implement('two')
  finishTaskBranch(dir)
  const fold = () => store.readProject(store.projectDirOf(dir)).tasksToFold
  assert.deepEqual(fold(), [])
  assert.equal(task().awaitingReview, true)
  assert.equal(git(source, 'show', 'HEAD:one'), 'original')
  const approval = review()
  assert.match(approval.diff, /a\/one/)
  assert.match(approval.diff, /a\/two/)
  approve(approval)
  assert.equal(task().branchFinalized, true)
  assert.equal(task().awaitingReview, false)
  assert.equal(fold().length, 1)
  assert.equal(git(source, 'show', 'HEAD:two'), 'updated')
  assert.equal(fs.existsSync(tree), false)
  assert.equal(git(source, 'branch', '--list', task().taskBranch.name), '')
  assert.throws(() => approve(approval), /not ready/)
})

test('auto-merge keeps independent changes on the original branch', () => {
  implement('one')
  commit(source, 'other', 'independent')
  finishTaskBranch(dir)
  assert.equal(task().branchFinalized, true, task().mergeError)
  assert.equal(git(source, 'show', 'HEAD:one'), 'updated')
  assert.equal(git(source, 'show', 'HEAD:other'), 'independent')
})

test('switched, dirty and changed branches cannot silently receive a merge', () => {
  implement('one')
  git(source, 'switch', '-qc', 'unrelated')
  finishTaskBranch(dir)
  assert.match(task().mergeError, /Check out feature/)
  const approval = review()
  git(source, 'switch', '-q', task().taskBranch.target)
  fs.writeFileSync(path.join(source, 'other'), 'working')
  assert.throws(() => approve(approval), /uncommitted/)
  commit(source, 'other', 'updated')
  assert.throws(() => approve(approval), /Branches changed/)
  const next = review()
  commit(tree, 'two', 'new')
  assert.throws(() => approve(next), /Branches changed/)
  approve(review())
  assert.equal(task().branchFinalized, true)
})

test('conflicts leave the source checkout clean and the task available for review', () => {
  implement('one')
  commit(source, 'one', 'conflicting')
  finishTaskBranch(dir)
  assert.equal(task().awaitingReview, true)
  assert.match(task().mergeError, /Cannot merge cleanly/)
  assert.equal(git(source, 'status', '--porcelain'), '')
  assert.equal(git(source, 'show', 'HEAD:one'), 'conflicting')
})

test('a no-op task completes without approval even when the initial branch advances', () => {
  store.updateState(dir, { requireReview: true })
  fs.writeFileSync(path.join(dir, 'sub-task-one.json'), JSON.stringify({ state: 'done', commits: [] }))
  commit(source, 'other', 'independent')
  finishTaskBranch(dir)
  assert.equal(task().branchFinalized, true)
  assert.equal(task().mergedCommit, null)
  assert.equal(fs.existsSync(tree), false)
})

test('cleanup preserves a worktree that was added as a project', () => {
  implement('one')
  store.createProject(projects, tree)
  finishTaskBranch(dir)
  assert.equal(task().branchFinalized, true)
  assert.match(task().mergeError, /contains the sources/)
  assert.equal(fs.existsSync(tree), true)
})

test('a done card with a commit outside the task branch blocks auto-merge', () => {
  implement('one')
  const other = commit(source, 'other', 'independent')
  fs.writeFileSync(path.join(dir, 'sub-task-other.json'), JSON.stringify({ state: 'done', commits: [other] }))
  finishTaskBranch(dir)
  assert.equal(task().awaitingReview, true)
  assert.match(task().mergeError, /missing/)
  assert.equal(git(source, 'show', 'HEAD:one'), 'original')
})

test('existing tasks keep their original worktree through review and cleanup', () => {
  implement('one')
  const { name, target, base } = task().taskBranch
  const original = path.join(dir, 'integration')
  git(source, 'worktree', 'move', tree, original)
  store.updateState(dir, { requireReview: true, taskBranch: undefined, integration: { branch: name, target, base } })
  prepareTaskBranch(dir)
  assert.equal(task().taskWorktreeDir, original)
  assert.equal(task().taskBranch.name, name)
  approve(review())
  assert.equal(task().branchFinalized, true)
  assert.equal(fs.existsSync(original), false)
  assert.equal(git(source, 'show', 'HEAD:one'), 'updated')
})

function startFeature(options) {
  dir = store.createTask(projects, { sourceDir: source, description: 'Add echo', featureBranch: true, ...options })
  fs.writeFileSync(store.specOf(dir), '{}')
  prepareTaskBranch(dir)
  tree = task().taskWorktreeDir
}

test('a named feature branch is kept without changing the source checkout or its local edits', () => {
  const initial = git(source, 'rev-parse', 'HEAD')
  startFeature()
  fs.writeFileSync(store.branchNameFile(dir), 'feature/echo')
  implement('one')
  const tip = git(tree, 'rev-parse', 'HEAD')
  fs.writeFileSync(path.join(source, 'one'), 'local edits')
  finishTaskBranch(dir)
  assert.equal(task().branchFinalized, true, task().mergeError)
  assert.equal(task().featureCommit, tip)
  assert.equal(git(source, 'rev-parse', 'feature/echo'), tip)
  assert.equal(git(source, 'rev-parse', 'HEAD'), initial)
  assert.equal(fs.readFileSync(path.join(source, 'one'), 'utf8'), 'local edits')
  assert.equal(fs.existsSync(tree), false)
  assert.deepEqual(store.readProject(store.projectDirOf(dir)).tasksToFold, [])
})

test('feature review retains a generated branch and waits for approval of the latest diff', () => {
  startFeature({ requireReview: true })
  const branch = task().taskBranch.name
  assert.equal(branch, 'clarity-task/' + task().id)
  implement('one')
  finishTaskBranch(dir)
  assert.equal(task().awaitingReview, true)
  const approval = review()
  assert.match(approval.diff, /updated/)
  commit(tree, 'two', 'more')
  assert.throws(() => approve(approval), /Branches changed/)
  assert.equal(fs.existsSync(tree), true)
  git(source, 'switch', '-qc', 'unrelated')
  approve(review())
  assert.equal(task().branchFinalized, true)
  assert.equal(task().awaitingReview, false)
  assert.equal(git(source, 'show', branch + ':two'), 'more')
  assert.equal(git(source, 'show', 'HEAD:one'), 'original')
  assert.equal(git(source, 'show', 'feature/PROJ-123:one'), 'original')
  assert.equal(fs.existsSync(tree), false)
})

test('a conflicting agent suggestion preserves both the existing branch and the generated branch', () => {
  git(source, 'branch', 'feature/echo')
  const before = git(source, 'rev-parse', 'feature/echo')
  startFeature()
  const generated = task().taskBranch.name
  implement('one')
  fs.writeFileSync(store.branchNameFile(dir), 'feature/echo')
  finishTaskBranch(dir)
  assert.equal(task().branchFinalized, true)
  assert.equal(task().taskBranch.name, generated)
  assert.equal(git(source, 'rev-parse', 'feature/echo'), before)
  assert.equal(git(source, 'show', generated + ':one'), 'updated')
})

function mergeQueue(t) {
  const { createMergeQueue } = require('../src/merge-queue')
  const queue = createMergeQueue(projects)
  t.after(() => queue.sync([]))
  queue.sync(store.listProjects(projects))
  return queue
}

async function waitForMerge() {
  const deadline = Date.now() + 10000
  while (task().waitingForTarget && Date.now() < deadline) {
    await new Promise((resolve) => setTimeout(resolve, 50))
  }
  assert.equal(task().waitingForTarget, false, task().mergeError)
}

test('dirty target queues one automatic merge for all done cards and resumes after restart', async (t) => {
  implement('one')
  implement('two')
  const other = path.join(source, 'other')
  fs.writeFileSync(other, 'local')
  finishTaskBranch(dir)
  assert.equal(task().waitingForTarget, true)
  assert.equal(task().awaitingReview, false)
  assert.equal(task().mergeError, null)
  assert.deepEqual(task().subTasks.map(card => card.state), ['done', 'done'])
  const queue = mergeQueue(t)
  queue.retry(dir)
  queue.retry(dir)
  await new Promise((resolve) => setTimeout(resolve, 800))
  assert.equal(task().waitingForTarget, true)
  assert.equal(fs.readFileSync(other, 'utf8'), 'local')
  commit(source, 'other', 'independent')
  await waitForMerge()
  assert.equal(task().branchFinalized, true, task().mergeError)
  assert.equal(git(source, 'show', 'HEAD:two'), 'updated')
  assert.equal(git(source, 'show', 'HEAD:other'), 'independent')
  assert.equal(git(source, 'rev-list', '--count', '--merges', 'HEAD'), '1')
  queue.retry(dir)
})

test('Merge retries a legacy dirty target without bypassing merge conflicts', async (t) => {
  implement('one')
  store.updateState(dir, { mergeError: 'Resolve uncommitted changes in ' + store.sourceDirOf(dir) + ' before finishing the task.' })
  assert.equal(task().waitingForTarget, true)
  commit(source, 'one', 'conflicting')
  const queue = mergeQueue(t)
  queue.retry(dir)
  await waitForMerge()
  assert.equal(task().awaitingReview, true)
  assert.match(task().mergeError, /Cannot merge cleanly/)
  assert.equal(git(source, 'show', 'HEAD:one'), 'conflicting')
})

test('a queued task with a changed tip requires review', async (t) => {
  implement('one')
  fs.writeFileSync(path.join(source, 'local'), 'local')
  finishTaskBranch(dir)
  commit(tree, 'two', 'not in the queued task')
  fs.unlinkSync(path.join(source, 'local'))
  mergeQueue(t)
  await waitForMerge()
  assert.equal(task().awaitingReview, true)
  assert.match(task().mergeError, /Task branch changed/)
  assert.equal(git(source, 'show', 'HEAD:one'), 'original')
})

test('manual review and dirty task worktrees never enter the automatic merge queue', (t) => {
  implement('one')
  store.updateState(dir, { requireReview: true })
  fs.writeFileSync(path.join(source, 'local'), 'local')
  finishTaskBranch(dir)
  assert.equal(task().waitingForTarget, false)
  assert.equal(task().awaitingReview, true)
  const queue = mergeQueue(t)
  queue.retry(dir)
  assert.throws(() => approve(review()), /uncommitted/)
  fs.unlinkSync(path.join(source, 'local'))
  store.updateState(dir, { requireReview: false })
  fs.writeFileSync(path.join(tree, 'local'), 'local')
  finishTaskBranch(dir)
  assert.equal(task().waitingForTarget, false)
  assert.match(task().mergeError, /uncommitted/)
})
