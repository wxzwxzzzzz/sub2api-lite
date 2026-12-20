import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer, request } from 'node:http'
import { mkdtemp, rm, stat, readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { once } from 'node:events'
import { connect } from 'node:net'
import { startDesktop } from './desktop.mjs'
import { completeLogin, totp, loginError } from './login.mjs'

let server, base
const received = []
const form = (action, input) => `<form method="post" action="${action}">${input}<button type="submit">Continue</button></form>`
before(async () => {
  server = createServer(async (req, res) => {
    const url = new URL(req.url, 'http://localhost')
    let body = ''
    for await (const chunk of req) body += chunk
    const query = url.search
    const mode = url.searchParams.get('mode') || 'normal'
    res.setHeader('Content-Type', 'text/html; charset=utf-8')
    if (req.method === 'POST') received.push({ path: url.pathname, mode, body: new URLSearchParams(body) })
    if (url.pathname === '/authorize' || url.pathname === '/log-in') {
      if (mode.startsWith('handoff_')) res.setHeader('Set-Cookie', 'login_session=kept; HttpOnly; SameSite=Lax; Path=/')
      if (mode === 'handoff_wrong_email') return res.writeHead(302, { Location: '/email-verification' + query }).end()
      if (mode === 'handoff_wrong_sms') return res.writeHead(302, { Location: '/verify-phone' + query }).end()
      if (mode === 'region' || mode === 'forbidden') {
        res.writeHead(403, { 'Content-Type': 'application/json' })
        return res.end(JSON.stringify({ error: { code: mode === 'region' ? 'unsupported_country_region_territory' : 'request_forbidden', type: 'request_forbidden' } }))
      }
      if (mode === 'handoff_pending') return res.end(`
        <form method="post" action="/api/accounts/identify${query}">
        <input type="email" oninput="fetch('/api/accounts/pause')">
        <button type="submit" disabled>Continue</button>
        <script>setTimeout(() => document.querySelector('button').disabled = false, 600)</script></form>`)
      if (mode === 'challenge_header') {
        res.setHeader('cf-mitigated', 'challenge')
        return res.end('<p>Please wait</p>')
      }
      return res.end(form('/api/accounts/identify' + query, '<input type="email" name="email">'))
    }
    if (url.pathname === '/api/accounts/pause') {
      res.setHeader('cf-mitigated', 'challenge')
      return res.end('Waiting')
    }
    if (url.pathname === '/api/accounts/identify') {
      // Exercise a delayed server response without any fixed sleep in the client.
      if (mode === 'slow') await new Promise(resolve => setTimeout(resolve, 220))
      res.writeHead(303, { Location: (['methods', 'use_password'].includes(mode) ? '/email-verification' : '/log-in/password') + query })
      return res.end()
    }
    if (url.pathname === '/log-in/password') {
      const passwordForm = form('/api/accounts/password' + query, '<input type="password" name="password">')
      if (mode !== 'mfa_transition') return res.end(passwordForm)
      const mfaForm = form('/api/accounts/mfa/verify' + query, '<input autocomplete="one-time-code" name="code">')
      // The URL changes before the outgoing password form is unmounted.
      return res.end(`${passwordForm}<script>
        const passwordForm = document.querySelector('form')
        passwordForm.onsubmit = async event => {
          event.preventDefault()
          await fetch(passwordForm.action, { method: 'POST', body: new URLSearchParams(new FormData(passwordForm)) })
          history.replaceState(null, '', '/mfa-challenge/demo')
          setTimeout(() => { passwordForm.outerHTML = ${JSON.stringify(mfaForm)} }, 400)
        }
      </script>`)
    }
    if (url.pathname === '/api/accounts/password') {
      if (mode === 'mfa_transition') return res.end()
      if (['deleted', 'deactivated', 'email_code', 'phone_code', 'bad_password'].includes(mode)) {
        res.writeHead(400, { 'Content-Type': 'application/json' })
        const code = { deleted: 'account_deleted', deactivated: 'account_deactivated', email_code: 'email_verification_required', phone_code: 'phone_verification_required', bad_password: 'incorrect_password' }[mode]
        return res.end(JSON.stringify({ error: { code } }))
      }
      const next = mode === 'phone' || mode === 'handoff_phone' ? '/add-phone' : mode === 'captcha' ? '/challenge' : mode === 'email' || mode === 'handoff_email' ? '/email-verification' : mode === 'methods' ? '/mfa-select' : mode === 'password_only' ? '/oauth/consent' : '/mfa'
      res.writeHead(303, { Location: next + query })
      return res.end()
    }
    if (url.pathname === '/mfa') return res.end(form('/api/accounts/mfa/verify' + query, mode === 'segmented' ?
      Array.from({ length: 6 }, (_, i) => `<input maxlength="1" name="digit${i}" required>`).join('') : '<input autocomplete="one-time-code" name="code">'))
    if (url.pathname === '/mfa-select') return res.end(`<a href="/mfa${query}">Authenticator app</a>`)
    if (url.pathname === '/api/accounts/mfa/verify') {
      res.writeHead(303, { Location: (mode === 'methods' ? '/workspace' : '/oauth/consent') + query })
      return res.end()
    }
    if (url.pathname === '/workspace') return res.end(`<a href="/oauth/consent${query}">Personal</a>`)
    if (url.pathname === '/oauth/consent') return res.end(form('/finish' + query, '<p>Allow access</p>'))
    if (url.pathname === '/finish') {
      res.writeHead(303, { Location: `http://localhost:1455/auth/callback?code=sample-code&state=${mode === 'bad_state' ? 'different' : 'sample-state'}` })
      return res.end()
    }
    if (url.pathname === '/manual-verified') {
      if (!req.headers.cookie?.includes('login_session=kept')) return res.writeHead(403).end('Session lost')
      res.writeHead(303, { Location: '/oauth/consent' + query })
      return res.end()
    }
    if (url.pathname === '/api/accounts/verify-email' || url.pathname === '/api/accounts/verify-phone') {
      res.writeHead(401, { 'Content-Type': 'application/json' })
      return res.end(JSON.stringify({ error: { code: mode === 'handoff_wrong_email' ? 'wrong_email_otp_code' : 'invalid_otp' } }))
    }
    if (url.pathname === '/email-verification' && mode === 'handoff_wrong_email' ||
        url.pathname === '/verify-phone' && mode === 'handoff_wrong_sms') {
      const endpoint = mode === 'handoff_wrong_email' ? 'verify-email' : 'verify-phone'
      // The test sends text as soon as the page is ready, before Chromium may apply autofocus.
      return res.end(`<input name="code" autocomplete="one-time-code"><p></p><script>
        const codeInput = document.querySelector('input')
        codeInput.oninput = async ({target}) => {
          if (target.value.endsWith('correct')) location.assign('/manual-verified${query}')
          else {
            await fetch('/api/accounts/${endpoint}${query}', {method: 'POST'})
            document.querySelector('p').textContent = 'Incorrect code'
          }
        }
        codeInput.focus()
      </script>`)
    }
    if (url.pathname === '/add-phone') return res.end(mode === 'handoff_phone' ?
      form('/manual-verified' + query, '<input type="tel" name="phone" autofocus oninput="this.form.submit()">') : '<input type="tel"><p>Verify phone</p>')
    if (url.pathname === '/challenge') return res.end('<p>Verify you are human</p>')
    if (url.pathname === '/email-verification') return res.end(['methods', 'use_password'].includes(mode) ?
      `<a href="/log-in/password${query}">${mode === 'methods' ? 'Continue with password' : 'Use password'}</a>` : mode === 'handoff_email' ?
        form('/manual-verified' + query, '<input autocomplete="one-time-code" name="code" autofocus oninput="this.form.submit()">') : '<input autocomplete="one-time-code"><p>Email verification</p>')
    res.end('<p>Loading</p>')
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  base = `http://127.0.0.1:${server.address().port}`
})
after(async () => { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) })

const input = mode => ({
  email: 'demo@example.invalid', password: 'sample-password', totp_secret: 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ',
  authorize_url: `${base}/authorize?state=sample-state&mode=${mode}`, redirect_uri: 'http://localhost:1455/auth/callback'
})
const options = { launch: process.platform === 'win32' ? { channel: 'msedge' } : { headless: true }, timeout: 10000 }

test('TOTP follows the RFC 6238 SHA-1 vectors with six digits', () => {
  const secret = 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ'
  for (const [seconds, code] of [[59, '287082'], [1111111109, '081804'], [1111111111, '050471'], [1234567890, '005924'], [2000000000, '279037'], [20000000000, '353130']]) {
    assert.equal(totp(secret, seconds * 1000), code)
  }
  assert.throws(() => totp('bad!secret'), /invalid_totp/)
})
test('only an explicit provider code identifies a deleted account', () => {
  assert.equal(loginError({ error: { code: 'account_deleted' } }), 'account_deleted')
  assert.equal(loginError({ error: { message: 'account deleted or deactivated' } }), undefined)
  assert.equal(loginError({ error: { code: 'account_deactivated' } }), 'account_deactivated')
  assert.equal(loginError({ error: { code: 'email_verification_required' } }), 'email_verification_required')
  assert.equal(loginError({ error: { code: 'phone_verification_required' } }), 'phone_verification_required')
})
test('distinguishes email, phone, authenticator and unknown verification codes', () => {
  assert.equal(loginError({ error: { code: 'wrong_email_otp_code' } }, '/mfa', 'totp'), 'email_code_rejected')
  assert.equal(loginError({ error: 'wrong_sms_otp_code' }), 'phone_code_rejected')
  assert.equal(loginError({ code: 'invalid_otp' }, '/api/accounts/verify-email', 'totp'), 'email_code_rejected')
  assert.equal(loginError({ code: 'invalid_otp' }, '/api/accounts/mfa/verify', 'phone_verification_required'), 'phone_code_rejected')
  assert.equal(loginError({ code: 'invalid_otp' }, '/api/accounts/mfa/verify', 'totp'), 'totp_rejected')
  assert.equal(loginError({ code: 'invalid_totp' }), 'totp_rejected')
  assert.equal(loginError({ code: 'invalid_otp' }), 'verification_code_rejected')
})
test('email, password, fresh TOTP and consent finish in the background', async () => {
  const steps = []
  const result = await completeLogin(input('slow'), e => steps.push(e), options)
  assert.deepEqual(result, { code: 'sample-code', state: 'sample-state' })
  assert.ok(steps.some(e => e.step === 'login_totp'))
  assert.equal(received.find(e => e.mode === 'slow' && e.path === '/api/accounts/password').body.get('password'), 'sample-password')
  assert.match(received.find(e => e.mode === 'slow' && e.path === '/api/accounts/mfa/verify').body.get('code'), /^\d{6}$/)
  assert.ok(!JSON.stringify(steps).includes('sample-password'))
})
test('a route change before the MFA form renders does not resubmit the password', async () => {
  const steps = []
  const result = await completeLogin(input('mfa_transition'), e => steps.push(e.step), options)
  assert.deepEqual(result, { code: 'sample-code', state: 'sample-state' })
  const posts = received.filter(e => e.mode === 'mfa_transition')
  assert.equal(posts.filter(e => e.path === '/api/accounts/password').length, 1)
  assert.equal(posts.filter(e => e.path === '/api/accounts/mfa/verify').length, 1)
  assert.deepEqual(steps.filter(step => step === 'login_password' || step === 'login_totp'), ['login_password', 'login_totp'])
})
test('chooses password login and an authenticator when alternatives are offered', async () => {
  const steps = []
  assert.deepEqual(await completeLogin(input('methods'), e => steps.push(e.step), options), { code: 'sample-code', state: 'sample-state' })
  assert.ok(steps.includes('login_use_password'))
  assert.ok(steps.includes('login_totp_method'))
  assert.ok(steps.includes('login_workspace'))
})
test('password-only accounts finish without requesting a TOTP secret', async () => {
  const params = { ...input('password_only'), totp_secret: '' }
  const steps = []
  assert.deepEqual(await completeLogin(params, e => steps.push(e.step), options), { code: 'sample-code', state: 'sample-state' })
  assert.ok(!steps.includes('login_totp'))
})
test('also recognizes the short Use password link', async () => {
  assert.deepEqual(await completeLogin(input('use_password'), () => {}, options), { code: 'sample-code', state: 'sample-state' })
})
test('fills all six visible TOTP boxes', async () => {
  assert.deepEqual(await completeLogin(input('segmented'), () => {}, options), { code: 'sample-code', state: 'sample-state' })
  const values = received.find(e => e.mode === 'segmented' && e.path === '/api/accounts/mfa/verify').body
  for (let i = 0; i < 6; i++) assert.match(values.get('digit' + i), /^\d$/)
})
test('an explicit challenge response stops before submitting credentials', async () => {
  await assert.rejects(completeLogin(input('challenge_header'), () => {}, options), /^Error: security_check$/)
  assert.equal(received.filter(e => e.mode === 'challenge_header').length, 0)
})
test('an unsupported login region is reported with the provider code before submitting credentials', async () => {
  const steps = []
  await assert.rejects(completeLogin(input('region'), event => steps.push(event), options), /^Error: region_unsupported$/)
  assert.ok(steps.some(event => event.step === 'login_response' && event.status === 403 &&
    event.error_code === 'unsupported_country_region_territory' && event.error_type === 'request_forbidden'))
  assert.equal(received.filter(event => event.mode === 'region').length, 0)
})
test('a plain 403 is distinguished from a security verification page', async () => {
  await assert.rejects(completeLogin(input('forbidden'), () => {}, options), /^Error: login_forbidden$/)
  assert.equal(received.filter(event => event.mode === 'forbidden').length, 0)
})
test('an unreachable proxy is identified without submitting credentials', async () => {
  await assert.rejects(completeLogin({ ...input('proxy'), proxy_url: 'http://127.0.0.1:1' }, () => {}, options), /^Error: proxy_unreachable$/)
  assert.equal(received.filter(event => event.mode === 'proxy').length, 0)
})
for (const [mode, reason] of [['phone', 'phone_verification_required'], ['captcha', 'security_check'], ['email', 'email_verification_required'], ['email_code', 'email_verification_required'], ['phone_code', 'phone_verification_required'], ['bad_password', 'password_rejected'], ['deleted', 'account_deleted'], ['deactivated', 'account_deactivated'], ['bad_state', 'callback_invalid']]) {
  test(`stops once for ${mode}`, async () => {
    await assert.rejects(completeLogin(input(mode), () => {}, options), new RegExp(`^Error: ${reason}$`))
    assert.equal(received.filter(e => e.mode === mode && e.path === '/api/accounts/password').length, 1)
  })
}
test('an unknown page times out and releases its browser', async () => {
  const params = input('unknown')
  params.authorize_url = `${base}/unknown?state=sample-state`
  await assert.rejects(completeLogin(params, () => {}, { ...options, timeout: 500 }), /^Error: timeout$/)
})

// Desktop tests run inside the Linux runtime image.
const desktopTest = process.platform === 'linux' ? test : test.skip
async function manualLogin(t, mode, extra = {}) {
  const dir = await mkdtemp('/tmp/lite-login-')
  const stop = new AbortController()
  const events = []
  const result = completeLogin({ ...input(mode), desktop_dir: dir }, e => events.push(e),
    { ...options, manualTimeout: 12000, signal: stop.signal, ...extra })
  result.catch(() => {})
  t.after(async () => {
    stop.abort()
    await result.catch(() => {})
    await rm(dir, { recursive: true, force: true })
  })
  const pause = async index => {
    for (;;) {
      const event = events.filter(e => e.step === 'login_manual')[index]
      if (event) return event
      await Promise.race([result.then(() => { throw new Error('missing manual pause') }), new Promise(resolve => setTimeout(resolve, 30))])
    }
  }
  const first = await pause(0)
  const send = (action, event = first) => new Promise((resolve, reject) => {
    const req = request({ socketPath: join(dir, event.handoff_id + '.sock'), path: '/', method: 'POST', agent: false }, res => {
      res.resume()
      resolve(res.statusCode)
    })
    req.on('error', reject)
    req.end(JSON.stringify(action))
  })
  return { result, events, stop, send, first, pause, socket: join(dir, 'desktop.sock') }
}

desktopTest('two displays use separate X cookies and private RFB sockets', async t => {
  const create = async () => {
    const dir = await mkdtemp('/tmp/lite-login-')
    const d = await startDesktop(dir)
    t.after(async () => { await d.close(); await rm(dir, { recursive: true, force: true }) })
    return d
  }
  const [a, b] = await Promise.all([create(), create()])
  assert.notEqual(a.env.DISPLAY, b.env.DISPLAY)
  assert.notEqual(a.env.XAUTHORITY, b.env.XAUTHORITY)
  assert.notDeepEqual(await readFile(a.env.XAUTHORITY), await readFile(b.env.XAUTHORITY))
  for (const d of [a, b]) {
    assert.equal((await stat(d.socket)).mode & 0o777, 0o600)
    assert.equal((await stat(d.env.XAUTHORITY)).mode & 0o777, 0o600)
    assert.equal(d.env.DATABASE_PASSWORD, undefined)
    const client = connect(d.socket)
    try { assert.match(String((await once(client, 'data'))[0]), /^RFB /) } finally { client.destroy() }
    const display = Number(d.env.DISPLAY.slice(1))
    const x11 = connect('/tmp/.X11-unix/X' + display)
    try {
      // X11 protocol 11.0 connection setup without credentials must fail.
      x11.write(Buffer.from([0x6c, 0, 11, 0, 0, 0, 0, 0, 0, 0, 0, 0]))
      assert.equal((await once(x11, 'data'))[0][0], 0)
    } finally { x11.destroy() }
    for (const port of [5900 + display, 6000 + display]) {
      const tcp = connect(port, '127.0.0.1')
      try { await assert.rejects(once(tcp, 'connect'), { code: 'ECONNREFUSED' }) } finally { tcp.destroy() }
    }
  }
})

for (const [mode, value, field] of [['handoff_phone', '+12025550123', 'phone'], ['handoff_email', '示例123456', 'code']]) {
  desktopTest(`user completes ${mode} in the original browser session`, async t => {
    const session = await manualLogin(t, mode)
    assert.ok(session.first.expires_at > Date.now())
    assert.equal((await session.send({ type: 'click' })), 400)
    assert.equal((await session.send({ type: 'text', text: value })), 204)
    for (let i = 0; i < 100 && !received.some(e => e.mode === mode && e.path === '/manual-verified'); i++) {
      await new Promise(resolve => setTimeout(resolve, 20))
    }
    assert.equal(received.find(e => e.mode === mode && e.path === '/manual-verified')?.body.get(field), value)
    assert.equal(await session.send({ type: 'continue' }), 204)
    assert.deepEqual(await session.result, { code: 'sample-code', state: 'sample-state' })
    assert.equal(received.filter(e => e.mode === mode && e.path === '/api/accounts/password').length, 1)
    assert.ok(!JSON.stringify(session.events).includes(value))
    await assert.rejects(session.send({ type: 'continue' }))
  })
}

for (const [mode, reason] of [['handoff_wrong_email', 'email_code_rejected'], ['handoff_wrong_sms', 'phone_code_rejected']]) {
  desktopTest(`${mode} stays on the same round for correction`, async t => {
    const session = await manualLogin(t, mode)
    assert.equal(await session.send({ type: 'text', text: 'bad-code' }), 204)
    for (let i = 0; i < 100 && !session.events.some(e => e.step === 'login_manual_error'); i++) {
      await new Promise(resolve => setTimeout(resolve, 20))
    }
    assert.equal(session.events.find(e => e.step === 'login_manual_error')?.reason, reason)
    assert.equal(await session.send({ type: 'check' }), 422)
    assert.equal(await session.send({ type: 'text', text: 'correct' }), 204)
    for (let i = 0; i < 100 && !session.events.some(e => e.step === 'login_manual_resume'); i++) {
      if (await session.send({ type: 'check' }).catch(() => 409) === 204) break
      await new Promise(resolve => setTimeout(resolve, 20))
    }
    assert.equal(await session.send({ type: 'continue' }), 204)
    assert.deepEqual(await session.result, { code: 'sample-code', state: 'sample-state' })
    assert.equal(session.events.filter(e => e.step === 'login_manual').length, 1)
    assert.ok(!JSON.stringify(session.events).includes('bad-code'))
  })
}

desktopTest('manual pause aborts a pending automatic click before the button becomes enabled', async t => {
  const session = await manualLogin(t, 'handoff_pending')
  await new Promise(resolve => setTimeout(resolve, 950))
  assert.equal(received.filter(e => e.mode === 'handoff_pending').length, 0)
  session.stop.abort()
  await assert.rejects(session.result, /^Error: login_cancelled$/)
})

desktopTest('a challenge during navigation leaves a presentable page and no automated input', async t => {
  const session = await manualLogin(t, 'challenge_header')
  assert.equal(session.first.reason, 'security_check')
  assert.equal(received.filter(e => e.mode === 'challenge_header').length, 0)
  assert.equal(await session.send({ type: 'text', text: 'fixture' }), 204)
  session.stop.abort()
  await assert.rejects(session.result, /^Error: login_cancelled$/)
})

desktopTest('same-page recheck gets a new control socket and the original deadline', async t => {
  const session = await manualLogin(t, 'handoff_phone')
  assert.equal(await session.send({ type: 'continue' }), 204)
  const next = await session.pause(1)
  assert.notEqual(next.handoff_id, session.first.handoff_id)
  assert.equal(next.expires_at, session.first.expires_at)
  await assert.rejects(session.send({ type: 'continue' }))
  session.stop.abort()
  await assert.rejects(session.result, /^Error: login_cancelled$/)
  await assert.rejects(once(connect(session.socket), 'connect'))
})

desktopTest('manual timeout preserves the verification reason without an automatic retry', async t => {
  const session = await manualLogin(t, 'handoff_email', { manualTimeout: 200 })
  await assert.rejects(session.result, /^Error: email_verification_required$/)
  assert.ok(session.events.some(e => e.step === 'login_manual_timeout'))
  await assert.rejects(session.send({ type: 'continue' }))
})
