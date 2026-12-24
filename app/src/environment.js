const os = require('node:os')
const path = require('node:path')

// Apps started from Finder do not inherit the shell PATH.
const FALLBACK_PATHS = [path.join(os.homedir(), '.local/bin'), '/opt/homebrew/bin', '/usr/local/bin']

const childEnvironment = () => ({
  ...process.env,
  PATH: [process.env.PATH, ...FALLBACK_PATHS].join(path.delimiter),
})

module.exports = { childEnvironment }
