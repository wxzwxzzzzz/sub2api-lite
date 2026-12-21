import { chromium } from 'playwright-core'
import { createHmac } from 'node:crypto'
import { pathToFileURL } from 'node:url'
import { setTimeout as delay } from 'node:timers/promises'
import { startDesktop } from './desktop.mjs'
import { openHandoff } from './handoff.mjs'

export function totp(secret, now = Date.now()) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const char of secret.toUpperCase().replace(/[\s=]/g, '')) {
    const value = alphabet.indexOf(char)
    if (value < 0) throw new Error('invalid_totp')
    bits += value.toString(2).padStart(5, '0')
  }
  const key = Buffer.from((bits.match(/.{8}/g) || []).map(byte => parseInt(byte, 2)))
  if (!key.length) throw new Error('invalid_totp')
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(now / 30000)))
  const hash = createHmac('sha1', key).update(counter).digest()
  return ((hash.readUInt32BE(hash.at(-1) & 15) & 0x7fffffff) % 1000000).toString().padStart(6, '0')
}

function rejectedCode(path, step) {
  if (/email/i.test(path)) return 'email_code_rejected'
  if (/phone|sms/i.test(path)) return 'phone_code_rejected'
  if (/totp|authenticator/i.test(path)) return 'totp_rejected'
  if (step === 'email_verification_required') return 'email_code_rejected'
  if (step === 'phone_verification_required') return 'phone_code_rejected'
  if (step === 'totp_missing' || step === 'totp') return 'totp_rejected'
  return 'verification_code_rejected'
}

export function loginError(payload, path = '', step = '') {
  const error = payload?.error
  const code = typeof error === 'string' ? error : error?.code || payload?.code || error?.type
  if (['invalid_otp', 'wrong_otp_code', 'invalid_code', 'incorrect_otp'].includes(code)) return rejectedCode(path, step)
  return ({
    account_deleted: 'account_deleted', account_deactivated: 'account_deactivated',
    incorrect_password: 'password_rejected', invalid_password: 'password_rejected',
    wrong_email_otp_code: 'email_code_rejected', invalid_email_otp: 'email_code_rejected',
    wrong_phone_otp_code: 'phone_code_rejected', wrong_sms_otp_code: 'phone_code_rejected', invalid_sms_otp: 'phone_code_rejected',
    invalid_totp: 'totp_rejected', wrong_totp_code: 'totp_rejected',
    phone_verification_required: 'phone_verification_required',
    email_verification_required: 'email_verification_required',
    too_many_requests: 'throttled', rate_limit_exceeded: 'throttled',
    unsupported_country_region_territory: 'region_unsupported',
    security_check_required: 'security_check', challenge_required: 'security_check'
  })[code]
}

// This function runs in the login page. Return only the fields needed to choose
// the next form, without copying page contents into the job log.
function loginPage({ after }) {
  const visible = el => el && el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden'
  const input = selector => [...document.querySelectorAll(selector)].find(visible)
  const path = location.pathname
  const text = document.body?.innerText || ''
  let kind = ''
  if (/verify you are human|checking your browser|完成安全验证|验证您是真人/i.test(text) || input('iframe[src*="challenges.cloudflare.com"],iframe[src*="captcha"]')) kind = 'security_check'
  else if (/incorrect password|invalid password|密码不正确|密码错误/i.test(text)) kind = 'password_rejected'
  else if (/(invalid|incorrect|wrong) (verification |security )?(code|otp)|code (is |was )?(invalid|incorrect|wrong)|验证码(有误|错误|不正确|无效)/i.test(text)) kind = 'verification_code_rejected'
  else if (/add.phone|phone.verification|verify.phone/.test(path) || !/mfa|totp/.test(path) && input('input[type="tel"]:not([autocomplete="one-time-code"]):not([name="code"])')) kind = 'phone_verification_required'
  else if (/email.verification/.test(path)) kind = [...document.querySelectorAll('a,button')].some(el => visible(el) && /(?:use|continue|log in|sign in)\s+(?:with\s+)?(?:a\s+)?password|(?:使用|通过|改用)密码|密码登录/i.test(el.innerText)) ? 'use_password' : 'email_verification_required'
  else if (input('input[type="password"]')) kind = 'password'
  else if (input('input[autocomplete="one-time-code"],input[name="code"],input[name="totp"],input[inputmode="numeric"],input[maxlength="1"]')) kind = 'totp'
  else if (input('input[type="email"],input[name="username"],input[name="email"]')) kind = 'email'
  else if (/mfa|two.factor/.test(path) && [...document.querySelectorAll('button,a')].some(el => visible(el) && /authenticator|身份验证器|验证器应用/i.test(el.innerText))) kind = 'totp_method'
  else if (/consent|authorize/.test(path) && [...document.querySelectorAll('button')].some(el => visible(el) && /continue|allow|accept|继续|允许|同意/i.test(el.innerText))) kind = 'consent'
  else if (/workspace|select.*account/.test(path)) kind = 'workspace'
  if (!kind) return false
  // The MFA URL can appear before the submitted password form is removed.
  // Wait for a different step before treating a password prompt as new.
  const key = kind === 'password' ? kind : `${kind}:${path}`
  return key === after ? false : { kind, key }
}

export async function completeLogin(input, report = () => {}, options = {}) {
  const launch = { headless: process.env.LITE_LOGIN_HEADLESS !== '0', ...options.launch }
  if (process.env.LITE_LOGIN_BROWSER) launch.executablePath = process.env.LITE_LOGIN_BROWSER
  if (input.proxy_url) {
    const proxy = new URL(input.proxy_url)
    const protocol = proxy.protocol === 'socks5h:' ? 'socks5:' : proxy.protocol
    if (protocol === 'socks5:' && proxy.username) throw new Error('proxy')
    launch.proxy = { server: `${protocol}//${proxy.host}` }
    if (proxy.username) launch.proxy.username = decodeURIComponent(proxy.username)
    if (proxy.password) launch.proxy.password = decodeURIComponent(proxy.password)
  }
  let browser, page, desktop
  const origin = new URL(input.authorize_url).origin
  const redirect = new URL(input.redirect_uri)
  const signal = options.signal
  try {
    if (input.desktop_dir) {
      desktop = await startDesktop(input.desktop_dir, signal)
      Object.assign(launch, {
        headless: false, env: desktop.env,
        handleSIGINT: false, handleSIGTERM: false,
        args: ['--window-position=0,0', '--window-size=1280,900', '--kiosk']
      })
    }
    signal?.throwIfAborted()
    browser = await chromium.launch(launch)
  } catch (error) {
    await desktop?.close()
    report({ step: 'login_diagnostic', error_type: error.name })
    throw new Error(signal?.aborted ? 'login_cancelled' : 'login_runtime')
  }
  let interrupt
  try {
    const context = await browser.newContext({ viewport: null, acceptDownloads: false })
    page = await context.newPage()
    page.setDefaultTimeout(options.timeout || 90000)
    let finished = false, failure, complete
    const callback = new Promise(resolve => { complete = resolve })
    let manualActive = false, manualReason = '', manualDeadline = 0
    let lastStep = '', rejected
    const recordRejection = (reason, path) => {
      rejected = { reason, path }
      report({ step: 'login_manual_error', reason })
    }
    const checkCode = async () => {
      const current = await page.evaluate(loginPage, { after: '' })
      const path = new URL(page.url()).pathname
      if (rejected?.path === path && (!current || ['verification_code_rejected', 'email_verification_required',
        'phone_verification_required', 'totp'].includes(current.kind))) return rejected.reason
      if (current?.kind === 'verification_code_rejected') {
        recordRejection(rejectedCode(path, manualReason), path)
        return rejected.reason
      }
    }
    let actions = new AbortController()
    let rejectFailure
    const failed = new Promise((_, reject) => { rejectFailure = reject })
    failed.catch(() => {})
    const fail = error => {
      if (finished || failure) return
      failure = error
      actions.abort()
      rejectFailure(error)
    }
    interrupt = () => fail(new Error('login_cancelled'))
    signal?.addEventListener('abort', interrupt, { once: true })
    if (signal?.aborted) interrupt()
    desktop?.exited.then(() => fail(new Error('login_runtime')))
    page.on('close', () => fail(new Error('login_cancelled')))
    page.on('framenavigated', frame => {
      if (frame === page.mainFrame()) rejected = undefined
    })
    const needsManual = reason => {
      if (manualActive || manualReason || finished || failure) return
      if (!desktop) return fail(new Error(reason))
      manualReason = reason
      actions.abort()
    }
    // Wait for Playwright to acknowledge cancellation before granting input.
    // A race with a notification alone would leave retries in the background.
    const check = () => {
      if (failure) throw failure
      if (finished) throw new Error('login_callback')
      if (manualReason) throw new Error('manual_required')
    }
    const act = async run => {
      check()
      try { return await run(actions.signal) } finally { check() }
    }
    const nextPage = async (after, signal) => {
      for (;;) {
        signal.throwIfAborted()
        try {
          const handle = await page.waitForFunction(loginPage, { after }, { polling: 100, signal })
          try { return await handle.jsonValue() } finally { await handle.dispose().catch(() => {}) }
        } catch (error) {
          if (!/Execution context was destroyed|Cannot find context with specified id|JSHandle is disposed/i.test(error?.message)) throw error
        }
      }
    }
    if (desktop) {
      // Keep the login tab on its provider. Embedded verification frames and
      // assets can still come from other origins.
      await context.route('**/*', route => {
        const request = route.request()
        if (request.isNavigationRequest()) {
          let frame
          try { frame = request.frame() } catch { return route.abort('aborted') }
          if (frame.parentFrame()) return route.continue()
          const url = new URL(request.url())
          if (url.origin === redirect.origin && url.pathname === redirect.pathname) return route.abort('aborted')
          if (url.origin !== origin) return route.abort('aborted')
        }
        return route.continue()
      })
      context.on('page', popup => { if (popup !== page) void popup.close().catch(() => {}) })
    }
    // Observe navigation requests because HTTP redirects can reach the callback
    // without passing through Playwright's route handler.
    page.on('request', request => {
      if (!request.isNavigationRequest()) return
      const url = new URL(request.url())
      if (url.origin !== redirect.origin || url.pathname !== redirect.pathname) return
      if (request.frame() !== page.mainFrame()) return
      const state = new URL(input.authorize_url).searchParams.get('state')
      if (url.searchParams.get('state') !== state || !url.searchParams.get('code')) {
        fail(new Error('callback_invalid'))
      } else {
        finished = true
        actions.abort()
        complete({ code: url.searchParams.get('code'), state })
      }
    })
    page.on('requestfailed', request => {
      if (finished || !request.isNavigationRequest() || request.frame() !== page.mainFrame()) return
      const error = request.failure()?.errorText || ''
      if (error === 'net::ERR_ABORTED') return
      report({ step: 'login_diagnostic', path: new URL(request.url()).pathname,
        error_code: error.match(/ERR_[A-Z_]+/)?.[0] })
      fail(new Error(/ERR_PROXY_CONNECTION_FAILED|ERR_TUNNEL_CONNECTION_FAILED|ERR_NO_SUPPORTED_PROXIES/.test(error) ? 'proxy_unreachable' : 'network'))
    })
    page.on('response', async response => {
      const url = new URL(response.url())
      if (url.origin !== origin) return
      const observed = actions
      const pagePath = new URL(page.url()).pathname
      const status = response.status()
      if (response.headers()['cf-mitigated'] === 'challenge') {
        report({ step: 'login_response', path: url.pathname, status })
        needsManual('security_check')
        return
      }
      if (!url.pathname.startsWith('/api/accounts/') && url.pathname !== new URL(input.authorize_url).pathname) return
      let reason, error_code, error_type
      if (response.headers()['content-type']?.includes('json')) {
        try {
          const payload = await response.json()
          reason = loginError(payload, url.pathname, manualReason || lastStep)
          const error = payload?.error
          const code = typeof error === 'string' ? error : error?.code || payload?.code
          if (typeof code === 'string' && /^[a-zA-Z][a-zA-Z0-9_.-]{0,95}$/.test(code)) error_code = code
          if (typeof error?.type === 'string' && /^[a-zA-Z][a-zA-Z0-9_.-]{0,95}$/.test(error.type)) error_type = error.type
        } catch {}
      }
      report({ step: 'login_response', path: url.pathname, status, error_code, error_type })
      if (finished || observed !== actions) return
      if (status < 400 && !reason) {
        if (manualActive && rejected?.path === pagePath && /otp|verify|verification/i.test(url.pathname)) rejected = undefined
        return
      }
      reason ||= status === 429 ? 'throttled' : status >= 500 ? 'upstream' : status === 403 ? 'login_forbidden' : 'login_rejected'
      if (manualActive && ['email_code_rejected', 'phone_code_rejected', 'totp_rejected', 'verification_code_rejected'].includes(reason)) {
        recordRejection(reason, pagePath)
        return
      }
      if (manualActive && !['account_deleted', 'account_deactivated'].includes(reason)) return
      if (['phone_verification_required', 'email_verification_required', 'security_check'].includes(reason)) return needsManual(reason)
      fail(new Error(reason))
    })
    report({ step: 'login_start' })
    let after = '', navigate = true, steps = 0
    while (!finished) {
      try {
        if (navigate) {
          navigate = false
          await act(signal => page.goto(input.authorize_url, { waitUntil: 'domcontentloaded', signal }))
          if (finished) break
        }
        if (++steps > 8) throw new Error('login_page_changed')
        const result = await act(signal => nextPage(after, signal))
        if (new URL(page.url()).origin !== origin) throw new Error('login_page_changed')
        if (result.kind === 'verification_code_rejected') {
          result.kind = rejectedCode(new URL(page.url()).pathname, lastStep)
        }
        lastStep = result.kind
        after = result.key
        report({ step: `login_${result.kind}` })
        const field = selector => page.locator(selector).filter({ visible: true }).first()
        if (result.kind === 'use_password' || result.kind === 'totp_method' || result.kind === 'workspace') {
          const pattern = result.kind === 'use_password' ? /(?:use|continue|log in|sign in)\s+(?:with\s+)?(?:a\s+)?password|(?:使用|通过|改用)密码|密码登录/i : result.kind === 'totp_method' ? /authenticator|身份验证器|验证器应用/i : /personal|个人/i
          const choice = page.locator('a,button').filter({ hasText: pattern, visible: true }).first()
          if (!await choice.count()) throw new Error('workspace_required')
          await act(signal => choice.click({ signal }))
          continue
        }
        if (result.kind === 'email') {
          await act(signal => field('input[type="email"],input[name="username"],input[name="email"]').fill(input.email, { signal }))
        } else if (result.kind === 'password') {
          await act(signal => field('input[type="password"]').fill(input.password, { signal }))
        } else if (result.kind === 'totp') {
          if (!input.totp_secret) {
            if (!desktop) throw new Error('totp_missing')
            needsManual('totp_missing')
            throw new Error('manual_required')
          }
          const remaining = 30000 - Date.now() % 30000
          if (remaining < 4000) await act(signal => delay(remaining + 50, undefined, { signal }))
          const code = totp(input.totp_secret)
          const digits = page.locator('input[maxlength="1"]').filter({ visible: true })
          if (await digits.count() === code.length) {
            for (let i = 0; i < code.length; i++) await act(signal => digits.nth(i).fill(code[i], { signal }))
          } else {
            await act(signal => field('input[autocomplete="one-time-code"],input[name="code"],input[name="totp"],input[inputmode="numeric"]').fill(code, { signal }))
          }
          // Some segmented inputs submit themselves when the last digit arrives.
          if (finished) return await callback
        } else if (result.kind !== 'consent') {
          if (desktop && ['phone_verification_required', 'email_verification_required', 'security_check'].includes(result.kind)) {
            needsManual(result.kind)
            throw new Error('manual_required')
          }
          throw new Error(result.kind)
        }
        const submit = page.locator('button[type="submit"],input[type="submit"]').filter({ visible: true }).first()
        const button = await submit.count() ? submit : page.getByRole('button', { name: /^(continue|allow|accept|log in|sign in|verify|继续|允许|同意|登录|验证)$/i }).first()
        await act(signal => button.click({ signal }))
      } catch (error) {
        if (failure) throw failure
        if (finished) return await callback
        if (!manualReason) throw error
        manualActive = true
        manualDeadline ||= Math.min(input.deadline || Infinity, Date.now() + (options.manualTimeout ?? 8 * 60 * 1000))
        if (Date.now() >= manualDeadline) throw new Error(manualReason)
        const handoff = await openHandoff(page, {
          dir: input.desktop_dir, origin, reason: manualReason, expires: manualDeadline, checkCode
        }, report)
        let resumed = false
        try {
          await Promise.race([handoff.done, callback, failed])
          resumed = !finished
        } finally {
          await handoff.close()
          report({ step: resumed ? 'login_manual_resume' : 'login_manual_end' })
        }
        manualActive = false
        lastStep = manualReason
        manualReason = ''
        rejected = undefined
        after = ''
        steps = 0
        actions = new AbortController()
      }
    }
    if (finished) return await callback
    throw new Error('login_page_changed')
  } catch (error) {
    report({ step: 'login_diagnostic', path: page ? new URL(page.url()).pathname : '', error_type: error?.name,
      error_code: error?.message?.match(/(?:net::)?ERR_[A-Z_]+|ECONN[A-Z]+/)?.[0] })
    if (error?.name === 'TimeoutError') throw new Error('timeout')
    const known = /^(account_deleted|account_deactivated|password_rejected|totp_rejected|email_code_rejected|phone_code_rejected|verification_code_rejected|invalid_totp|totp_missing|phone_verification_required|email_verification_required|security_check|region_unsupported|proxy_unreachable|throttled|upstream|login_forbidden|login_rejected|login_runtime|login_cancelled|callback_invalid|workspace_required|login_page_changed)$/
    if (known.test(error?.message)) throw error
    throw new Error('network')
  } finally {
    if (interrupt) signal?.removeEventListener('abort', interrupt)
    try { await browser.close() } finally { await desktop?.close() }
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  let raw = ''
  for await (const chunk of process.stdin) raw += chunk
  const emit = data => process.stdout.write(`${JSON.stringify(data)}\n`)
  try {
    const controller = new AbortController()
    for (const name of ['SIGINT', 'SIGTERM']) process.once(name, () => controller.abort())
    const result = await completeLogin(JSON.parse(raw), emit, { signal: controller.signal })
    emit({ step: 'login_callback', ...result })
  } catch (error) {
    emit({ step: 'login_failed', reason: error.message })
    process.exitCode = 1
  }
}
