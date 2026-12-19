import { spawn } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { lstat, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

// X11 binary authority record. The display number is selected atomically by
// -displayfd, so the record matches any display but its cookie is per worker.
function authority() {
  const field = value => {
    const length = Buffer.alloc(2)
    length.writeUInt16BE(value.length)
    return Buffer.concat([length, value])
  }
  return Buffer.concat([Buffer.from([0xff, 0xff, 0, 0, 0, 0]),
    field(Buffer.from('MIT-MAGIC-COOKIE-1')), field(randomBytes(16))])
}

export async function startDesktop(dir, signal) {
  signal?.throwIfAborted()
  const parent = await lstat(dir)
  if (!parent.isDirectory() || parent.uid !== process.getuid() || (parent.mode & 0o077)) throw new Error('login_runtime')
  const socket = join(dir, 'desktop.sock')
  const auth = join(dir, 'Xauthority')
  await writeFile(auth, authority(), { flag: 'wx', mode: 0o600 })
  signal?.throwIfAborted()
  const env = {
    PATH: process.env.PATH, TZ: process.env.TZ || 'UTC', LANG: 'C.UTF-8',
    HOME: dir, TMPDIR: dir, XAUTHORITY: auth, XDG_RUNTIME_DIR: dir
  }
  const child = spawn('Xvnc', [
    '-displayfd', '3', '-auth', auth, '-nolisten', 'tcp', '-noreset',
    '-geometry', '1280x900', '-depth', '24', '-FrameRate', '30',
    '-rfbport', '-1', '-rfbunixpath', socket, '-rfbunixmode', '384',
    '-SecurityTypes', 'None', '-NeverShared', '-DisconnectClients=0',
    '-AcceptSetDesktopSize=1', '-SendCutText=0', '-AcceptCutText=0', '-SendPrimary=0',
    '-desktop', 'Login'
  ], { env, stdio: ['ignore', 'ignore', 'ignore', 'pipe'] })
  const exited = new Promise(resolve => child.once('close', resolve))
  const close = async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM')
    const force = setTimeout(() => child.kill('SIGKILL'), 1500)
    await exited
    clearTimeout(force)
  }
  const ready = new AbortController()
  const startup = AbortSignal.any([ready.signal, AbortSignal.timeout(8000), ...(signal ? [signal] : [])])
  child.once('error', () => ready.abort())
  child.once('exit', () => ready.abort())
  try {
    const display = await new Promise((resolve, reject) => {
      startup.throwIfAborted()
      let data = ''
      startup.addEventListener('abort', () => reject(new Error('login_runtime')), { once: true })
      child.stdio[3].on('data', chunk => {
        data += chunk
        if (/^\d+\n$/.test(data)) resolve(':' + data.trim())
      })
    })
    // Xorg can announce the display before TigerVNC has bound the RFB socket.
    while (!startup.aborted) {
      const stat = await lstat(socket).catch(() => null)
      if (stat?.isSocket() && (stat.mode & 0o777) === 0o600) {
        return { env: { ...env, DISPLAY: display }, socket, exited, close }
      }
      await delay(20, undefined, { signal: startup })
    }
    throw new Error('login_runtime')
  } catch (error) {
    await close()
    throw error
  }
}
