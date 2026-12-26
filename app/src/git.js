const { execFile } = require('node:child_process')
const { promisify } = require('node:util')
const { childEnvironment } = require('./environment')

// With an empty directory git would read the working directory of the app.
async function readCurrentBranch(directory) {
  if (!directory) return null
  try {
    const options = { cwd: directory, env: childEnvironment() }
    const { stdout } = await promisify(execFile)('git', ['branch', '--show-current'], options)
    return stdout.trim() || null
  } catch {
    return null
  }
}

module.exports = { readCurrentBranch }
