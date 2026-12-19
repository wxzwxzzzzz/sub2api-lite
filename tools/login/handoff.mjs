import { createServer } from 'node:http'

// Only the owning backend can operate this loopback endpoint. Browser frames
// and user input stay in memory and never enter the login event stream.
export async function openHandoff(page, { token, origin, reason, timeout = 8 * 60 * 1000 }, report) {
  let resolve, reject, timer, closed = false
  const done = new Promise((yes, no) => { resolve = yes; reject = no })
  done.catch(() => {})
  const expires = Date.now() + timeout
  let queue = Promise.resolve()
  const keys = /^(?:Shift\+Tab|(?:Control|Meta|ControlOrMeta)\+[aA]|Backspace|Delete|Enter|Tab|Escape|Arrow(?:Up|Down|Left|Right)|Home|End|PageUp|PageDown|Space)$/
  const server = createServer(async (req, res) => {
    res.setHeader('Cache-Control', 'no-store')
    if (req.headers.authorization !== `Bearer ${token}`) {
      res.writeHead(403).end()
      return
    }
    if (closed || Date.now() >= expires) {
      res.writeHead(410).end()
      return
    }
    let action
    try {
      if (req.method === 'POST' && req.url === '/input') {
        let raw = ''
        for await (const chunk of req) {
          raw += chunk
          if (raw.length > 8192) throw new Error('input_too_large')
        }
        action = JSON.parse(raw)
        if (!action || typeof action !== 'object' || Array.isArray(action)) throw new Error('invalid_input')
      } else if (req.method !== 'GET' || req.url !== '/frame') {
        res.writeHead(404).end()
        return
      }
    } catch {
      res.writeHead(400).end()
      return
    }
    const operation = async () => {
      if (closed) return res.writeHead(410).end()
      // A login session cannot be used as a general remote browser.
      if (new URL(page.url()).origin !== origin) return res.writeHead(409).end()
      if (!action) {
        const image = await page.screenshot({ type: 'jpeg', quality: 70, timeout: 5000 })
        res.setHeader('Content-Type', 'application/json')
        return res.end(JSON.stringify({ image: image.toString('base64'), reason, expires_at: expires }))
      }
      const size = page.viewportSize()
      switch (action.type) {
        case 'click':
          if (!Number.isFinite(action.x) || !Number.isFinite(action.y) || action.x < 0 || action.y < 0 || action.x >= size.width || action.y >= size.height) return res.writeHead(400).end()
          await page.mouse.click(action.x, action.y)
          break
        case 'text':
          if (typeof action.text !== 'string' || !action.text.length || action.text.length > 4096) return res.writeHead(400).end()
          await page.keyboard.insertText(action.text)
          break
        case 'key':
          if (typeof action.key !== 'string' || !keys.test(action.key)) return res.writeHead(400).end()
          await page.keyboard.press(action.key)
          break
        case 'scroll':
          if (!Number.isFinite(action.delta) || Math.abs(action.delta) > 1600) return res.writeHead(400).end()
          await page.mouse.wheel(0, action.delta)
          break
        case 'continue':
          resolve()
          break
        case 'cancel':
          report({ step: 'login_manual_cancelled', reason })
          reject(new Error(reason))
          break
        default:
          return res.writeHead(400).end()
      }
      res.writeHead(204).end()
    }
    queue = queue.then(operation).catch(() => { if (!res.headersSent) res.writeHead(409).end() })
    await queue
  })
  await new Promise((yes, no) => { server.once('error', no); server.listen(0, '127.0.0.1', yes) })
  timer = setTimeout(() => {
    report({ step: 'login_manual_timeout', reason })
    reject(new Error(reason))
  }, timeout)
  report({ step: 'login_manual', reason, port: server.address().port })
  return {
    done,
    async close() {
      closed = true
      clearTimeout(timer)
      server.closeAllConnections()
      await new Promise(yes => server.close(yes))
    }
  }
}
