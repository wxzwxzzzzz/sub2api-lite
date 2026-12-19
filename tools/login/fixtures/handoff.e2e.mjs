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
const connected = async () => {
  await canvas.waitFor()
  await wait('live display ready', () => button('交回自动登录').isEnabled())
  await wait('desktop pixels', () => canvas.evaluate(c => c.width === 1280 && c.height === 900 &&
    c.getContext('2d').getImageData(900,650,1,1).data[1] > 40))
}
const locate = async (x, y) => {
  const b = await canvas.boundingBox()
  return [b.x + b.width * x / 1280, b.y + b.height * y / 900]
}
try {
  const { id } = await add('alpha')
  await wait('first manual pause', async () => manual(await inspect(id)), 30000)
  const alpha = await inspect(id)
  const deadline = (await status(alpha)).expires_at
  await page.goto(base + '/admin/auto-login')
  await connected()
  await page.screenshot({ path: '/tmp/handoff-fixture.png' })
  assert.ok(await page.locator('.modal-body').evaluate(el => el.scrollHeight <= el.clientHeight + 1))
  assert.equal((await status(alpha)).busy, true)
  const other = await context.newPage()
  await other.goto(base + '/admin/auto-login')
  await other.getByText(/该浏览器已在其他窗口打开/).waitFor()
  assert.equal(await other.locator('.login-desktop canvas').count(), 0)
  await other.close()
  console.log('OK second controller denied')
  await page.mouse.click(...await locate(260, 290))
  await page.keyboard.type('abc123')
  await wait('mouse click + keyboard', async () => (await read('alpha')).clicked && (await read('alpha')).value === 'abc123')
  await page.evaluate(() => navigator.clipboard.writeText('粘贴'))
  await page.keyboard.press('Control+v')
  await wait('native clipboard paste', async () => (await read('alpha')).value === 'abc123粘贴')
  await page.getByLabel('输入到登录页面').fill('中文')
  await button('输入').click()
  await wait('Unicode helper', async () => (await read('alpha')).value === 'abc123粘贴中文')
  await page.mouse.move(...await locate(150, 500))
  await page.mouse.down()
  await page.mouse.move(...await locate(400, 500), { steps: 12 })
  await page.mouse.up()
  await page.mouse.wheel(0, 250)
  await wait('wheel + drag', async () => (await read('alpha')).drag && (await read('alpha')).wheel)
  await button('全屏').click()
  await wait('fullscreen entered', () => page.evaluate(() => !!document.fullscreenElement))
  await page.evaluate(() => document.exitFullscreen())
  await page.evaluate(() => {
    window.originalSocket = window.fixtureDesktop
    window.fixtureDesktop.close()
  })
  await wait('automatic reconnect', () => page.evaluate(() =>
    window.fixtureDesktop !== window.originalSocket && window.fixtureDesktop.readyState === 1))
  await connected()
  await button('稍后处理').click()
  await wait('viewer released without cancelling', async () => !(await status(alpha)).busy)
  await button('alpha · 打开浏览器').click()
  await connected()
  assert.equal((await status(alpha)).expires_at, deadline)
  await page.mouse.click(...await locate(605, 290))
  await page.keyboard.press('End')
  await page.keyboard.press('KeyZ')
  await wait('reconnected to same input', async () => (await read('alpha')).value === 'abc123粘贴中文z')
  await button('交回自动登录').click()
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
  await page.keyboard.press('Enter')
  await delay(400)
  await button('交回自动登录').click()
  await wait('original cookie + resume + local callback', async () => (await inspect(id)).reason === 'fixture_complete')
  await Promise.all(['beta', 'gamma', 'delta'].map(add))
  await wait('three paused, isolated desktops', async () => (await jobs()).filter(manual).length === 3, 35000)
  await page.reload()
  await connected()
  const selected = (await page.locator('[role=dialog] strong').first().innerText()).trim()
  const paused = (await jobs()).filter(manual)
  const current = paused.find(j => j.proposed_name === selected)
  assert.ok(current)
  await page.keyboard.type('isolated')
  await wait('selected task receives input', async () => (await read(selected)).value === 'isolated')
  for (const peer of paused.filter(j => j.id !== current.id)) {
    assert.equal((await read(peer.proposed_name)).value, '')
    await cancel(peer)
  }
  await button('结束本次登录').click()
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
