// Run with a fresh fixtures/compose.yaml project. Only synthetic accounts are used.
import { chromium } from 'playwright-core'
import { randomUUID } from 'node:crypto'
import { readFile, readdir } from 'node:fs/promises'
import { setTimeout as delay } from 'node:timers/promises'
import assert from 'node:assert/strict'

assert.equal(process.env.LITE_LOGIN_SCRIPT, '/app/tools/login/fixtures/mock-worker.mjs')
const base = 'http://127.0.0.1:8080'
const api = async (path, body) => {
  const res = await fetch(base + '/api/v1/procurement/' + path, {
    method: body ? 'POST' : 'GET',
    headers: { 'Content-Type': 'application/json', Origin: base },
    body: body ? JSON.stringify(body) : undefined
  })
  const value = await res.json()
  if (!res.ok) throw new Error(path + ' ' + res.status + ' ' + value.message)
  return value.data
}
const jobs = async () => (await api('books')).jobs
const add = name => api('actions/add_login', {
  request: randomUUID(), data: { name, content: name + '@example.invalid----fixture-only----' }
})
const read = name => readFile('/tmp/fixture-' + name + '.json', 'utf8').then(JSON.parse).catch(() => ({}))
const wait = async (description, test, timeout = 10000) => {
  const until = Date.now() + timeout
  while (!await test()) {
    if (Date.now() > until) throw new Error('timeout: ' + description)
    await delay(100)
  }
  console.log('OK', description)
}
const manual = j => j.status === 'checking' && j.phase === 'login_manual' && j.handoff_id
const inspect = id => jobs().then(all => all.find(j => j.id === id))
const status = job => api('login/' + job.id + '?attempt=' + job.attempts + '&handoff_id=' + job.handoff_id)
const cancel = j => api('actions/cancel_login', {
  request: randomUUID(), data: { job_id: j.id, attempt: j.attempts, handoff_id: j.handoff_id, updated_at: j.updated_at }
})
assert.equal((await jobs()).length, 0, 'use a fresh isolated fixture database')
const browser = await chromium.launch({ executablePath: '/usr/bin/chromium', headless: true })
const context = await browser.newContext({ viewport: { width: 1480, height: 1000 }, permissions: ['clipboard-read','clipboard-write'] })
const page = await context.newPage()
await page.addInitScript(() => {
  window.WebSocket = new Proxy(WebSocket, {
    construct(Target, args) {
      const socket = new Target(...args)
      if (socket.url.includes('/desktop?')) window.fixtureDesktop = socket
      return socket
    }
  })
})
page.setDefaultTimeout(10000)
page.on('pageerror', err => console.error(err.message))
page.on('console', msg => { if (msg.type() === 'error') console.error(msg.text().slice(0, 200)) })
const canvas = page.locator('.login-desktop canvas')
const button = name => page.getByRole('button', { name, exact: true })
const fit = async (name, zoom) => {
  await wait('remote webpage fits desktop at ' + zoom + '%', async () => {
    const data = await read(name)
    const view = await canvas.evaluate(c => ({
      width: c.width, height: c.height, w: c.closest('.login-desktop').clientWidth, h: c.closest('.login-desktop').clientHeight
    }))
    return Math.abs(view.width - view.w) <= 1 && Math.abs(view.height - view.h) <= 1 &&
      Math.abs(data.outerWidth - view.width) <= 2 && Math.abs(data.outerHeight - view.height) <= 2 &&
      Math.abs(data.zoom * 100 - zoom) < 0.1 && Math.abs(data.width * data.zoom - view.width) <= 5
  })
  assert.equal(await page.evaluate(() => window.devicePixelRatio), 1)
  assert.equal(await button(zoom + '%').getAttribute('aria-pressed'), 'true')
}
const connected = async () => {
  await canvas.waitFor()
  await wait('live display ready', () => button('继续').isEnabled())
  await wait('desktop pixels', () => canvas.evaluate(c => c.width > 400 && c.height > 240 &&
    c.getContext('2d').getImageData(c.width - 60, c.height - 50, 1, 1).data[1] > 40))
}
const locate = async (x, y) => {
  const b = await canvas.boundingBox()
  const data = await read('alpha')
  return [b.x + x * data.zoom, b.y + data.outerHeight - data.height * data.zoom + y * data.zoom]
}
try {
  await page.goto(base + '/')
  await page.locator('nav a[href="/admin/auto-login"]').waitFor()
  const { id } = await add('alpha')
  await wait('first manual pause', async () => manual(await inspect(id)), 30000)
  const alpha = await inspect(id)
  const deadline = (await status(alpha)).expires_at
  await connected()
  assert.equal(new URL(page.url()).pathname, '/')
  await fit('alpha', 150)
  assert.equal(await page.locator('[role="dialog"] strong').innerText(), 'alpha')
  assert.equal(await page.locator('[role=dialog] input').count(), 0)
  await page.getByText('alpha@example.invalid', { exact: true }).waitFor()
  await button('复制账号邮箱').click()
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), 'alpha@example.invalid')
  assert.equal(await page.locator('[role=dialog]').getByText(/采购/).count(), 0)
  await page.evaluate(() => {
    window.initialSocket = window.fixtureDesktop
    history.pushState({}, '', '/usage')
    window.dispatchEvent(new PopStateEvent('popstate'))
  })
  await page.waitForFunction(() => document.querySelector('nav a[href="/usage"]')?.classList.contains('sidebar-link-active'))
  assert.ok(await page.evaluate(() => window.initialSocket === window.fixtureDesktop))
  console.log('OK global dialog survives route changes')
  await page.screenshot({ path: '/tmp/handoff-fixture.png' })
  assert.ok(await page.locator('.modal-body').evaluate(el => el.scrollHeight <= el.clientHeight + 1))
  assert.equal((await status(alpha)).busy, true)
  const other = await context.newPage()
  await other.goto(base + '/admin/auto-login')
  await other.getByRole('button', { name: 'alpha · 打开浏览器' }).click()
  await other.getByText(/该浏览器已在其他窗口打开/).waitFor()
  assert.equal(await other.locator('.login-desktop canvas').count(), 0)
  await other.close()
  console.log('OK second controller denied')
  for (const percent of [200, 300, 100, 150]) {
    await button(percent + '%').click()
    await fit('alpha', percent)
  }
  await page.setViewportSize({ width: 1280, height: 890 })
  await fit('alpha', 150)
  await page.mouse.click(...await locate(190, 144))
  await page.keyboard.type('abc123')
  await wait('mouse click + keyboard', async () => (await read('alpha')).clicked && (await read('alpha')).value === 'abc123')
  await page.evaluate(() => navigator.clipboard.writeText('粘贴'))
  await page.keyboard.press('Control+v')
  await wait('native clipboard paste', async () => (await read('alpha')).value === 'abc123粘贴')
  await button('100%').click()
  await fit('alpha', 100)
  await page.mouse.move(...await locate(90, 280))
  await page.mouse.down()
  await page.mouse.move(...await locate(380, 280), { steps: 12 })
  await page.mouse.up()
  await page.mouse.wheel(0, 250)
  await wait('wheel + drag', async () => (await read('alpha')).drag && (await read('alpha')).wheel)
  await button('全屏').click()
  await wait('fullscreen entered', () => page.evaluate(() => !!document.fullscreenElement))
  await fit('alpha', 100)
  await button('退出全屏').click()
  await wait('fullscreen exited', () => page.evaluate(() => !document.fullscreenElement))
  await button('200%').click()
  await fit('alpha', 200)
  await page.evaluate(() => {
    window.originalSocket = window.fixtureDesktop
    window.fixtureDesktop.close()
  })
  await wait('automatic reconnect', () => page.evaluate(() =>
    window.fixtureDesktop !== window.originalSocket && window.fixtureDesktop.readyState === 1))
  await connected()
  await fit('alpha', 200)
  await button('稍后处理').click()
  await wait('viewer released without cancelling', async () => !(await status(alpha)).busy)
  await page.goto(base + '/admin/auto-login')
  await button('alpha · 打开浏览器').waitFor()
  await delay(3300)
  assert.equal(await canvas.count(), 0)
  assert.ok((await page.locator('nav a[href="/admin/auto-login"]').innerText()).includes('1'))
  await button('alpha · 打开浏览器').click()
  await connected()
  assert.equal((await status(alpha)).expires_at, deadline)
  await fit('alpha', 200)
  await page.mouse.click(...await locate(280, 144))
  await page.keyboard.press('End')
  await page.keyboard.press('KeyZ')
  await wait('reconnected to same input', async () => (await read('alpha')).value === 'abc123粘贴z')
  await button('继续').click()
  await wait('new pause on same verification page', async () => {
    const current = await inspect(id)
    return manual(current) && current.handoff_id !== alpha.handoff_id
  })
  await connected()
  const next = await inspect(id)
  assert.equal((await status(next)).expires_at, deadline)
  await assert.rejects(status(alpha), /410/)
  await assert.rejects(cancel(alpha), /任务已变化/)
  console.log('OK stale round and stale cancellation rejected')
  await fit('alpha', 200)
  await page.mouse.click(...await locate(180, 145))
  await page.keyboard.press('Control+a')
  await page.keyboard.type('wrong')
  await page.keyboard.press('Enter')
  await wait('deliberately wrong email code', async () => (await read('alpha')).rejected)
  await page.evaluate(() => { window.beforeError = window.fixtureDesktop })
  await button('继续').click()
  await page.getByText('邮箱验证码错误，请重新输入', { exact: true }).waitFor()
  assert.ok(await page.evaluate(() => window.beforeError === window.fixtureDesktop && window.fixtureDesktop.readyState === 1))
  assert.equal((await inspect(id)).handoff_id, next.handoff_id)
  assert.equal((await status(next)).expires_at, deadline)
  assert.equal(await page.getByText(/2FA 验证失败/).count(), 0)
  await page.keyboard.press('Control+a')
  await page.keyboard.type('fixed')
  await page.keyboard.press('Enter')
  await delay(500)
  await button('继续').click()
  await wait('original cookie + resume + local callback', async () => (await inspect(id)).reason === 'fixture_complete')
  await Promise.all(['beta', 'gamma', 'delta'].map(add))
  await wait('three paused, isolated desktops', async () => (await jobs()).filter(manual).length === 3, 35000)
  await connected()
  const selected = (await page.locator('[role=dialog] strong').first().innerText()).trim()
  const paused = (await jobs()).filter(manual)
  const current = paused.find(j => j.proposed_name === selected)
  assert.ok(current)
  await fit(selected, 200)
  assert.equal(await canvas.count(), 1)
  await page.keyboard.type('isolated')
  await wait('selected task receives input', async () => (await read(selected)).value === 'isolated')
  for (const peer of paused.filter(j => j.id !== current.id)) {
    assert.equal((await read(peer.proposed_name)).value, '')
  }
  await button('结束本次登录').click()
  for (const peer of paused.filter(j => j.id !== current.id)) {
    await wait('next queued dialog', async () => {
      const shown = await page.locator('[role=dialog] strong').allTextContents()
      return shown.length === 1 && shown[0] !== selected
    })
    await connected()
    const shown = await page.locator('[role=dialog] strong').innerText()
    await fit(shown, 200)
    await button('结束本次登录').click()
    await wait('closed previous dialog', async () => !(await page.locator('[role=dialog] strong').allTextContents()).includes(shown))
  }
  await wait('all three durably cancelled', async () => (await jobs()).filter(j => j.reason === 'login_cancelled').length === 3)
  await wait('worker directories removed', async () => !(await readdir('/tmp')).some(name => name.startsWith('lite-login-')))
  console.log('PASS real Vue / Go / WebSocket / TigerVNC / Chromium fixture')
} catch (e) {
  console.log('jobs', (await jobs()).map(j => [j.proposed_name, j.status, j.phase, j.reason]))
  console.log('event', await read('alpha'))
  console.log('dialog', (await page.locator('[role=dialog]').allTextContents()).join(' ').slice(-400))
  await page.screenshot({ path: '/tmp/handoff-failed.png' }).catch(() => {})
  throw e
} finally {
  await browser.close()
}
