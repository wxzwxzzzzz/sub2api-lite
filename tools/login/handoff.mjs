import { randomUUID } from 'node:crypto'
import { createServer } from 'node:http'
import { join } from 'node:path'

// Xvnc changes its screen size on RFB requests. With no window manager the
// Chromium window stays at its original size unless we fit it separately.
function followDesktop(page) {
  let session, windowId, previous, timer, stopped = false
  const fit = async () => {
    try {
      session ??= await page.context().newCDPSession(page)
      windowId ??= (await session.send('Browser.getWindowForTarget')).windowId
      const [width, height] = await page.evaluate(() => [screen.width, screen.height])
      if (!stopped && width > 0 && height > 0 &&
          (width !== previous?.width || height !== previous?.height)) {
        const bounds = { left: 0, top: 0, width, height }
        await session.send('Browser.setWindowBounds', { windowId, bounds })
        previous = bounds
      }
    } catch {
      // Navigation may destroy the current document. Retry on the next tick.
    } finally {
      if (!stopped) timer = setTimeout(fit, 250)
    }
  }
  void fit()
  return async () => {
    stopped = true
    clearTimeout(timer)
    await session?.detach().catch(() => {})
  }
}

// The worker directory is mode 0700. A fresh socket per pause prevents a late
// command from reaching the next pause, even when the browser stays alive.
export async function openHandoff(page, { dir, origin, reason, expires, checkCode }, report) {
  const id = randomUUID()
  const control = join(dir, id + '.sock')
  let resume, reject, closed = false
  const done = new Promise((yes, no) => { resume = yes; reject = no })
  done.catch(() => {})
  let operation = Promise.resolve()
  const server = createServer((req, res) => {
    const handle = async () => {
      if (req.method !== 'POST' || req.url !== '/') return res.writeHead(404).end()
      req.setEncoding('utf8')
      let raw = ''
      for await (const chunk of req) {
        raw += chunk
        if (raw.length > 65536) return res.writeHead(413).end()
      }
      const action = JSON.parse(raw)
      if (closed || Date.now() >= expires) return res.writeHead(410).end()
      if (new URL(page.url()).origin !== origin) return res.writeHead(409).end()
      if (action.type === 'check') {
        const rejected = await checkCode()
        if (rejected) return res.writeHead(422, { 'X-Verification-Error': rejected }).end()
        res.writeHead(204).end()
      } else if (action.type === 'continue') {
        closed = true
        res.writeHead(204).end(resume)
      } else if (action.type === 'text' && typeof action.text === 'string' && action.text) {
        await page.keyboard.insertText(action.text)
        res.writeHead(204).end()
      } else {
        res.writeHead(400).end()
      }
    }
    operation = operation.then(handle).catch(() => { if (!res.headersSent) res.writeHead(409).end() })
  })
  await new Promise((yes, no) => { server.once('error', no); server.listen(control, yes) })
  const stopSizing = followDesktop(page)
  const timer = setTimeout(() => {
    report({ step: 'login_manual_timeout', reason })
    reject(new Error(reason))
  }, Math.max(1, expires - Date.now()))
  report({ step: 'login_manual', reason, handoff_id: id, expires_at: expires })
  return {
    done,
    async close() {
      closed = true
      clearTimeout(timer)
      await stopSizing()
      await new Promise(resolve => { server.close(resolve); server.closeAllConnections() })
      await operation
    }
  }
}
