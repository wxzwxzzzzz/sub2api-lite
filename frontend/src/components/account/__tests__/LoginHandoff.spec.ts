import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import LoginHandoff from '../LoginHandoff.vue'
import type { PendingLogin } from '@/api/loginHandoff'

const api = vi.hoisted(() => ({ status: vi.fn(), control: vi.fn(), desktop: vi.fn(), cancel: vi.fn() }))
vi.mock('@/api/loginHandoff', () => ({ loginHandoffAPI: api }))
const copy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: false, copyToClipboard: copy }) }))
vi.mock('@/api/purchaseBook', () => ({ names: { phone_verification_required: '需要短信验证' }, cancelLoginJob: api.cancel }))
const clients: MockDesktop[] = []
class MockDesktop extends EventTarget {
  disconnect = vi.fn()
  focus = vi.fn()
  sendKey = vi.fn()
  scaleViewport = false
  resizeSession = false
  constructor() {
    super()
    clients.push(this)
    queueMicrotask(() => this.dispatchEvent(new Event('connect')))
  }
}
vi.mock('@novnc/novnc', () => ({ default: MockDesktop }))
const job: PendingLogin = { id: 17, attempts: 2, handoff_id: 'round', name: '示例账号', account_id: 89,
  updated_at: '2026-12-19T08:30:22.123456Z',
  email: 'example@example.invalid', reason: 'phone_verification_required', busy: false, expires_at: Date.now() + 480000 }
enableAutoUnmount(afterEach)

describe('login browser handoff', () => {
  const open = async () => {
    const wrapper = mount(LoginHandoff, {
      props: { job },
      global: { stubs: { BaseDialog: { template: '<div><slot name="title" /><slot /><slot name="footer" /></div>' } } }
    })
    await flushPromises()
    await flushPromises()
    return wrapper
  }
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    clients.length = 0
    localStorage.clear()
    api.status.mockResolvedValue({ reason: 'phone_verification_required', expires_at: Date.now() + 480000, busy: false })
  })
  afterEach(() => { vi.useRealTimers() })

  it('disconnects without cancelling and never polls for screenshots', async () => {
    const wrapper = await open()
    expect(clients[0].scaleViewport).toBe(true)
    expect(clients[0].resizeSession).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === '稍后处理')!.trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(clients[0].disconnect).toHaveBeenCalledOnce()
    expect(api.control).not.toHaveBeenCalled()
    expect(api.cancel).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(3000)
    expect(api.status).toHaveBeenCalledTimes(1)
  })

  it('shows the account identity and supports paste without the auxiliary form', async () => {
    const wrapper = await open()
    expect(wrapper.text()).toContain('示例账号')
    expect(wrapper.text()).toContain('#89')
    expect(wrapper.text()).toContain(job.email)
    expect(wrapper.text()).not.toMatch(/采购|交回自动登录/)
    expect(wrapper.find('input,form').exists()).toBe(false)
    await wrapper.get('[aria-label="复制账号邮箱"]').trigger('click')
    expect(copy).toHaveBeenCalledWith(job.email, '已复制账号邮箱')
    await wrapper.get('[role=application]').trigger('paste', { clipboardData: { getData: () => '示例123456' } })
    await flushPromises()
    expect(api.control).toHaveBeenCalledWith(job, api.desktop.mock.calls[0][1], { type: 'text', text: '示例123456' }, expect.any(AbortSignal))
  })

  it('defaults to 150% and resets native zoom before restoring the saved setting', async () => {
    const wrapper = await open()
    expect(wrapper.get('[aria-pressed=true]').text()).toBe('150%')
    const expected = (client: MockDesktop, count: number) => {
      expect(client.sendKey.mock.calls).toEqual([[0xffe3, 'ControlLeft', true], [0x30, 'Digit0'],
        ...Array.from({ length: count }, () => [0x3d, 'Equal']), [0xffe3, 'ControlLeft', false]])
    }
    expected(clients[0], 3)
    for (const [zoom, count] of [[100, 0], [300, 7], [200, 5]]) {
      clients[0].sendKey.mockClear()
      await wrapper.findAll('button').find(b => b.text() === zoom + '%')!.trigger('click')
      expected(clients[0], count)
    }
    wrapper.unmount()
    const reopened = await open()
    expect(reopened.get('[aria-pressed=true]').text()).toBe('200%')
    expected(clients[1], 5)
  })

  it('rechecks status and replaces the viewer on disconnect without adopting another round', async () => {
    const wrapper = await open()
    clients[0].dispatchEvent(new Event('disconnect'))
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()
    expect(clients).toHaveLength(2)
    expect(api.desktop.mock.calls[1][1]).not.toBe(api.desktop.mock.calls[0][1])
    api.status.mockRejectedValueOnce({ status: 410 })
    clients[1].dispatchEvent(new Event('disconnect'))
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.emitted('ended')).toHaveLength(1)
    expect(clients).toHaveLength(2)
  })

  it('leaves the active window in control until it disconnects', async () => {
    api.status.mockResolvedValueOnce({ busy: true, expires_at: Date.now() + 10000 })
    const wrapper = await open()
    expect(clients).toHaveLength(0)
    expect(wrapper.text()).toContain('已在其他窗口打开')
    await wrapper.findAll('button').find(b => b.text() === '重新连接')!.trigger('click')
    await flushPromises()
    expect(clients).toHaveLength(1)
  })

  it('returns control only after the server accepts the request', async () => {
    const wrapper = await open()
    const button = wrapper.findAll('button').find(b => b.text() === '继续')!
    api.control.mockRejectedValueOnce({ status: 422, message: '邮箱验证码错误，请重新输入' })
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.emitted('ended')).toBeUndefined()
    expect(wrapper.text()).toContain('邮箱验证码错误，请重新输入')
    expect(clients[0].disconnect).not.toHaveBeenCalled()
    await button.trigger('click')
    await flushPromises()
    expect(api.control.mock.calls[1][2]).toEqual({ type: 'continue' })
    expect(wrapper.emitted('ended')).toHaveLength(1)
  })

  it('uses the durable cancel action to end the job', async () => {
    const wrapper = await open()
    await wrapper.findAll('button').find(b => b.text() === '结束本次登录')!.trigger('click')
    await flushPromises()
    expect(api.cancel).toHaveBeenCalledWith({ ...job, phase: 'login_manual' })
    expect(api.control).not.toHaveBeenCalled()
    expect(wrapper.emitted('ended')).toHaveLength(1)
  })
})
