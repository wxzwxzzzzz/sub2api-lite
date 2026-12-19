import { randomUUID } from 'node:crypto'
import { createServer } from 'node:http'
import { join } from 'node:path'

// The worker directory is mode 0700. A fresh socket per pause prevents a late
// command from reaching the next pause, even when the browser stays alive.
export async function openHandoff(page, { dir, origin, reason, expires }, report) {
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
      if (action.type === 'continue') {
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
      await new Promise(resolve => { server.close(resolve); server.closeAllConnections() })
      await operation
    }
  }
}
