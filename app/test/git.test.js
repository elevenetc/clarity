const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const { readBranches, switchBranch } = require('../src/git')

Object.assign(process.env, {
  GIT_CONFIG_GLOBAL: os.devNull,
  GIT_CONFIG_NOSYSTEM: '1',
  GIT_AUTHOR_NAME: 'Test',
  GIT_AUTHOR_EMAIL: 'test@example.com',
  GIT_COMMITTER_NAME: 'Test',
  GIT_COMMITTER_EMAIL: 'test@example.com',
})

let root
let repo

beforeEach(() => {
  root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-git-'))
  repo = path.join(root, 'repo')
  fs.mkdirSync(repo)
})

const git = (...args) => execFileSync('git', args, { cwd: repo, encoding: 'utf8', stdio: 'pipe' }).trim()
const write = (name, content) => fs.writeFileSync(path.join(repo, name), content)
const read = (name) => fs.readFileSync(path.join(repo, name), 'utf8')
const currentBranch = () => git('branch', '--show-current')

function commit(name, content) {
  write(name, content)
  git('add', '--force', name)
  git('commit', '--quiet', '--message', `Change ${name}`)
}

function initRepo() {
  git('init', '--quiet', '--initial-branch', 'main')
  commit('a.txt', 'main')
  git('switch', '--quiet', '--create', 'feature/one')
  commit('a.txt', 'feature')
  git('switch', '--quiet', 'main')
}

const free = (name) => ({ name, inOtherWorktree: false })

test('lists local branches with the current one, also from a subdirectory', async () => {
  initRepo()
  git('tag', 'main')
  const expected = { current: 'main', detachedAt: null, branches: [free('feature/one'), free('main')] }
  assert.deepEqual(await readBranches(repo), expected)
  fs.mkdirSync(path.join(repo, 'nested'))
  assert.deepEqual(await readBranches(path.join(repo, 'nested')), expected)
})

test('no branches without git, a work tree or the directory', async () => {
  assert.equal(await readBranches(repo), null)
  assert.equal(await readBranches(path.join(root, 'gone')), null)
  git('init', '--quiet', '--bare')
  assert.equal(await readBranches(repo), null)
})

test('repository without commits has a current branch, but nothing to switch to', async () => {
  git('init', '--quiet', '--initial-branch', 'main')
  assert.deepEqual(await readBranches(repo), { current: 'main', detachedAt: null, branches: [] })
})

test('detached HEAD has no current branch and can be left', async () => {
  initRepo()
  git('switch', '--quiet', '--detach')
  const { current, detachedAt } = await readBranches(repo)
  assert.equal(current, null)
  assert.equal(detachedAt, git('rev-parse', '--short', 'HEAD'))
  await switchBranch(repo, 'feature/one')
  assert.equal(currentBranch(), 'feature/one')
})

test('branch of another worktree is marked and cannot be switched to', async () => {
  initRepo()
  const worktree = path.join(root, 'worktree')
  git('worktree', 'add', '--quiet', worktree, 'feature/one')
  const inOther = (name) => ({ name, inOtherWorktree: true })
  assert.deepEqual((await readBranches(repo)).branches, [inOther('feature/one'), free('main')])
  assert.deepEqual(await readBranches(worktree), {
    current: 'feature/one',
    detachedAt: null,
    branches: [free('feature/one'), inOther('main')],
  })
  await assert.rejects(switchBranch(repo, 'feature/one'), /feature\/one/)
  assert.equal(currentBranch(), 'main')
})

test('switches the branch and keeps uncommitted changes that do not conflict', async () => {
  initRepo()
  write('notes.txt', 'draft')
  await switchBranch(repo, 'feature/one')
  assert.equal(currentBranch(), 'feature/one')
  assert.equal(read('a.txt'), 'feature')
  assert.equal(read('notes.txt'), 'draft')
})

test('only existing local branches are accepted', async () => {
  initRepo()
  git('update-ref', 'refs/remotes/origin/remote-only', 'HEAD')
  git('tag', 'v1')
  for (const name of ['missing', 'remote-only', 'v1', '--detach', '-', '', undefined]) {
    await assert.rejects(switchBranch(repo, name), /Unknown branch/)
  }
  assert.equal(currentBranch(), 'main')
  assert.equal(git('for-each-ref', '--format=%(refname:short)', 'refs/heads'), 'feature/one\nmain')
})

test('branch name that looks like an option is not one', async () => {
  initRepo()
  git('update-ref', 'refs/heads/-f', 'feature/one')
  write('a.txt', 'uncommitted')
  await assert.rejects(switchBranch(repo, '-f'))
  assert.equal(read('a.txt'), 'uncommitted')
})

test('refused switch explains why and keeps the uncommitted changes', async () => {
  initRepo()
  write('a.txt', 'uncommitted')
  await assert.rejects(switchBranch(repo, 'feature/one'), /local changes.*would be overwritten[\s\S]*a\.txt/)
  assert.equal(currentBranch(), 'main')
  assert.equal(read('a.txt'), 'uncommitted')
})

test('ignored files are not overwritten either', async () => {
  initRepo()
  git('switch', '--quiet', 'feature/one')
  commit('.env', 'committed')
  git('switch', '--quiet', 'main')
  write('.git/info/exclude', '.env\n')
  write('.env', 'local')
  await assert.rejects(switchBranch(repo, 'feature/one'), /\.env/)
  assert.equal(read('.env'), 'local')
})
