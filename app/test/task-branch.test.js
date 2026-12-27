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
  store.updateState(dir, { autoMerge: false })
  implement('one')
  prepareTaskBranch(dir)
  implement('two')
  finishTaskBranch(dir)
  const fold = () => store.readProject(store.projectDirOf(dir)).tasksToFold
  assert.deepEqual(fold(), [])
  assert.equal(task().awaitingMerge, true)
  assert.equal(git(source, 'show', 'HEAD:one'), 'original')
  const approval = review()
  assert.match(approval.diff, /a\/one/)
  assert.match(approval.diff, /a\/two/)
  approve(approval)
  assert.equal(task().mergeComplete, true)
  assert.equal(task().awaitingMerge, false)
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
  assert.equal(task().mergeComplete, true, task().mergeError)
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
  assert.equal(task().mergeComplete, true)
})

test('conflicts leave the source checkout clean and the task available for review', () => {
  implement('one')
  commit(source, 'one', 'conflicting')
  finishTaskBranch(dir)
  assert.equal(task().awaitingMerge, true)
  assert.match(task().mergeError, /Cannot merge cleanly/)
  assert.equal(git(source, 'status', '--porcelain'), '')
  assert.equal(git(source, 'show', 'HEAD:one'), 'conflicting')
})

test('a no-op task completes without approval even when the initial branch advances', () => {
  store.updateState(dir, { autoMerge: false })
  fs.writeFileSync(path.join(dir, 'sub-task-one.json'), JSON.stringify({ state: 'done', commits: [] }))
  commit(source, 'other', 'independent')
  finishTaskBranch(dir)
  assert.equal(task().mergeComplete, true)
  assert.equal(task().mergedCommit, null)
  assert.equal(fs.existsSync(tree), false)
})

test('cleanup preserves a worktree that was added as a project', () => {
  implement('one')
  store.createProject(projects, tree)
  finishTaskBranch(dir)
  assert.equal(task().mergeComplete, true)
  assert.match(task().mergeError, /contains the sources/)
  assert.equal(fs.existsSync(tree), true)
})

test('a done card with a commit outside the task branch blocks auto-merge', () => {
  implement('one')
  const other = commit(source, 'other', 'independent')
  fs.writeFileSync(path.join(dir, 'sub-task-other.json'), JSON.stringify({ state: 'done', commits: [other] }))
  finishTaskBranch(dir)
  assert.equal(task().awaitingMerge, true)
  assert.match(task().mergeError, /missing/)
  assert.equal(git(source, 'show', 'HEAD:one'), 'original')
})

test('existing tasks keep their original worktree through review and cleanup', () => {
  implement('one')
  const { name, target, base } = task().taskBranch
  const original = path.join(dir, 'integration')
  git(source, 'worktree', 'move', tree, original)
  store.updateState(dir, { autoMerge: false, taskBranch: undefined, integration: { branch: name, target, base } })
  prepareTaskBranch(dir)
  assert.equal(task().taskWorktreeDir, original)
  assert.equal(task().taskBranch.name, name)
  approve(review())
  assert.equal(task().mergeComplete, true)
  assert.equal(fs.existsSync(original), false)
  assert.equal(git(source, 'show', 'HEAD:one'), 'updated')
})
