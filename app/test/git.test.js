const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const { readCurrentBranch } = require('../src/git')

let directory

beforeEach(() => {
  directory = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-git-'))
})

const git = (...args) => execFileSync('git', args, { cwd: directory, encoding: 'utf8' })

function initRepository(branch) {
  git('init', '--quiet')
  git('symbolic-ref', 'HEAD', `refs/heads/${branch}`)
}

const commit = () => git(
  '-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgSign=false',
  'commit', '--quiet', '--allow-empty', '-m', 'Add echo',
)

test('the current branch is the checked out one', async () => {
  initRepository('trunk')
  commit()
  git('checkout', '--quiet', '-b', 'feature/PROJ-123')
  assert.equal(await readCurrentBranch(directory), 'feature/PROJ-123')
})

test('a repository without commits has a current branch', async () => {
  initRepository('trunk')
  assert.equal(await readCurrentBranch(directory), 'trunk')
})

test('a detached HEAD has no current branch', async () => {
  initRepository('trunk')
  commit()
  git('checkout', '--quiet', '--detach')
  assert.equal(await readCurrentBranch(directory), null)
})

test('a directory without a repository has no current branch', async () => {
  assert.equal(await readCurrentBranch(directory), null)
})

test('a missing directory has no current branch', async () => {
  assert.equal(await readCurrentBranch(path.join(directory, 'missing')), null)
})

test('no path has no current branch', async () => {
  assert.equal(await readCurrentBranch(''), null)
})
