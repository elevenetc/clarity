const { spawn } = require('node:child_process')
const path = require('node:path')
const readline = require('node:readline')

const defaultBinary = () => process.env.CLARITY_BIN ?? path.join(__dirname, '../bin/clarity')

// Pasted files arrive as Uint8Array, the core reads them as base64.
const encode = (_, value) => (value instanceof Uint8Array ? Buffer.from(value).toString('base64') : value)

// Starts `clarity serve --stdio`, the core of the app. `call` sends a request and resolves with its result.
function startSidecar({ home, binary = defaultBinary(), env = process.env, log = console.error, onExit = () => {} }) {
  const child = spawn(binary, ['--home', home, 'serve', '--stdio'], { env, stdio: ['pipe', 'pipe', 'pipe'] })
  const pending = new Map()
  let nextId = 0
  let exited = false

  const failAll = (message) => {
    for (const { reject } of pending.values()) reject(new Error(message))
    pending.clear()
  }

  child.on('error', (error) => log(`Cannot start ${binary}: ${error.message}`))
  child.stdin.on('error', () => {})
  readline.createInterface({ input: child.stderr }).on('line', (line) => log(line))
  readline.createInterface({ input: child.stdout }).on('line', (line) => {
    let response
    try {
      response = JSON.parse(line)
    } catch {
      log(`Unexpected output of the core: ${line}`)
      return
    }
    const request = pending.get(response.id)
    if (!request) return
    pending.delete(response.id)
    if (response.error) request.reject(new Error(response.error))
    else request.resolve(response.result)
  })
  const closed = new Promise((resolve) => {
    child.on('close', (code, signal) => {
      exited = true
      failAll('The core of Clarity stopped')
      onExit({ code, signal })
      resolve()
    })
  })

  function call(method, ...params) {
    if (exited) return Promise.reject(new Error('The core of Clarity stopped'))
    const id = ++nextId
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject })
      child.stdin.write(JSON.stringify({ id, method, params }, encode) + '\n')
    })
  }

  // The core stops its agents like quitting the app, so that they resume at the next start.
  function close() {
    child.stdin.end()
    return closed
  }

  return { call, close, closed }
}

module.exports = { startSidecar }
