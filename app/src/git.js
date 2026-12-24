const { execFile } = require('node:child_process')
const { promisify } = require('node:util')
const { childEnvironment } = require('./environment')

const run = promisify(execFile)
const BRANCH_FORMAT = '%(refname:lstrip=2)%00%(HEAD)%00%(if)%(worktreepath)%(then)checked out%(end)'

async function git(sourceDir, ...args) {
  const { stdout } = await run('git', args, { cwd: sourceDir, env: childEnvironment() })
  return stdout.trim()
}

function parseBranch(line) {
  const [name, head, checkedOut] = line.split('\0')
  return { name, inOtherWorktree: Boolean(checkedOut) && head !== '*' }
}

async function readHead(sourceDir) {
  try {
    const ref = await git(sourceDir, 'symbolic-ref', '--quiet', 'HEAD')
    return { current: ref.replace(/^refs\/heads\//, ''), detachedAt: null }
  } catch {
    return { current: null, detachedAt: await git(sourceDir, 'rev-parse', '--short', 'HEAD') }
  }
}

async function readBranches(sourceDir) {
  try {
    if ((await git(sourceDir, 'rev-parse', '--is-inside-work-tree')) !== 'true') return null
    const [head, refs] = await Promise.all([
      readHead(sourceDir),
      git(sourceDir, 'for-each-ref', `--format=${BRANCH_FORMAT}`, 'refs/heads'),
    ])
    return { ...head, branches: refs.split('\n').filter(Boolean).map(parseBranch) }
  } catch {
    return null
  }
}

async function switchBranch(sourceDir, name) {
  const state = await readBranches(sourceDir)
  if (!state?.branches.some((branch) => branch.name === name)) throw new Error(`Unknown branch: ${name}`)
  try {
    await git(sourceDir, 'switch', '--quiet', '--no-guess', '--no-overwrite-ignore', '--end-of-options', name)
  } catch (error) {
    throw new Error(error.stderr?.trim() || error.message)
  }
}

module.exports = { readBranches, switchBranch }
