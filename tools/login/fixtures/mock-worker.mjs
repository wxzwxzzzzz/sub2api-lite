// Used only by fixtures/compose.yaml. Never contact an identity provider.
import { createServer } from 'node:http'
import { writeFile } from 'node:fs/promises'
import { completeLogin } from '../login.mjs'

let raw = ''
for await (const chunk of process.stdin) raw += chunk
const input = JSON.parse(raw)
if (!/^(alpha|beta|gamma|delta)@example\.invalid$/.test(input.email) || input.proxy_url) throw new Error('fixture only')
const name = input.email.split('@')[0]
const emit = event => process.stdout.write(JSON.stringify(event) + '\n')
const server = createServer(async (req, res) => {
  res.setHeader('Content-Type', 'text/html; charset=utf-8')
  if (req.url.startsWith('/authorize')) {
    res.setHeader('Set-Cookie', 'session=' + name + '; HttpOnly; Path=/')
    return res.writeHead(302, { Location: '/email-verification' }).end()
  }
  if (req.url === '/email-verification') {
    return res.end(`<!doctype html><meta charset="utf-8"><style>
      body{margin:0;background:${name === 'alpha' ? '#166534' : '#1e40af'};color:white;font:30px sans-serif;height:2400px}
      main{position:fixed;inset:0;padding:40px}input,button{font-size:32px;padding:12px}
      input{position:absolute;left:60px;top:115px;width:min(600px,65vw);height:45px}
      div{position:absolute;top:230px;left:60px;width:360px;height:100px;background:#d97706}
      h2{font:26px sans-serif;margin:0}
      </style><main><h2>${name} · 本地模拟验证</h2>
      <form action="/verified" method="post"><input name="code" autofocus autocomplete="one-time-code">
      <div>拖动测试</div><p></p></form></main>
      <script>
        const input = document.querySelector('input')
        const state = { name: '${name}' }
        const send = () => fetch('/events', { method: 'POST', body: JSON.stringify({ ...state, value: input.value,
          width:innerWidth, height:innerHeight, screenWidth:screen.width, screenHeight:screen.height,
          outerWidth, outerHeight, zoom:devicePixelRatio }) })
        addEventListener('resize', send)
        document.querySelector('form').onsubmit = async event => {
          if (input.value !== 'wrong') return
          event.preventDefault()
          await fetch('/api/accounts/email-otp/validate', { method: 'POST' })
          document.querySelector('p').textContent = 'Incorrect code'
          state.rejected = true
          send()
        }
        input.oninput = send
        input.onclick = () => { state.clicked = true; send() }
        document.onwheel = () => { state.wheel = true; send() }
        document.querySelector('div').onpointerdown = e => { state.start = e.clientX }
        document.onpointermove = e => {
          if (e.buttons && state.start && e.clientX > state.start + 100 && !state.drag) { state.drag = true; send() }
        }
        send()
      </script>`)
  }
  if (req.url === '/api/accounts/email-otp/validate') {
    return res.writeHead(401, { 'Content-Type': 'application/json' }).end(JSON.stringify({ error: { code: 'wrong_email_otp_code' } }))
  }
  if (req.url === '/events') {
    let body = ''
    for await (const part of req) body += part
    await writeFile('/tmp/fixture-' + name + '.json', body)
    return res.writeHead(204).end()
  }
  if (req.url === '/verified' && req.headers.cookie === 'session=' + name) {
    return res.writeHead(303, { Location: '/oauth/consent' }).end()
  }
  if (req.url === '/oauth/consent') return res.end('<form action="/finish"><button type="submit">Allow</button></form>')
  if (req.url.startsWith('/finish')) {
    return res.writeHead(302, { Location: input.redirect_uri + '?code=local-only&state=fixture' }).end()
  }
  res.writeHead(404).end()
})
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
input.authorize_url = 'http://127.0.0.1:' + server.address().port + '/authorize?state=fixture'
const controller = new AbortController()
for (const signal of ['SIGINT', 'SIGTERM']) process.once(signal, () => controller.abort())
try {
  const callback = await completeLogin(input, emit, { signal: controller.signal })
  // Intentionally stop before token exchange.
  if (callback.code !== 'local-only' || callback.state !== 'fixture') throw new Error('callback_invalid')
  emit({ step: 'login_failed', reason: 'fixture_complete' })
} catch (e) {
  emit({ step: 'login_failed', reason: e.message })
} finally {
  server.close()
  server.closeAllConnections()
}
