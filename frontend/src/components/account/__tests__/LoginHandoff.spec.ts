import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import LoginHandoff from '../LoginHandoff.vue'
import type { Job } from '@/api/purchaseBook'

const api = vi.hoisted(() => ({ status: vi.fn(), control: vi.fn(), desktop: vi.fn(), cancel: vi.fn() }))
vi.mock('@/api/loginHandoff', () => ({ loginHandoffAPI: api }))
vi.mock('@/api/purchaseBook', () => ({ names: { phone_verification_required: '需要短信验证' }, cancelLoginJob: api.cancel }))
const clients: MockDesktop[] = []
class MockDesktop extends EventTarget {
  disconnect = vi.fn()
  focus = vi.fn()
  scaleViewport = false
  constructor() {
    super()
    clients.push(this)
    queueMicrotask(() => this.dispatchEvent(new Event('connect')))
  }
}
vi.mock('@novnc/novnc', () => ({ default: MockDesktop }))
const job = { id: 17, attempts: 2, handoff_id: 'round', phase: 'login_manual' } as Job
enableAutoUnmount(afterEach)

describe('login browser handoff', () => {
  const open = async () => {
    const wrapper = mount(LoginHandoff, {
      props: { job, name: '示例账号' },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } }
    })
    await flushPromises()
    await flushPromises()
    return wrapper
  }
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    clients.length = 0
    api.status.mockResolvedValue({ reason: 'phone_verification_required', expires_at: Date.now() + 480000, busy: false })
  })
  afterEach(() => { vi.useRealTimers() })

  it('disconnects without cancelling and never polls for screenshots', async () => {
    const wrapper = await open()
    expect(clients[0].scaleViewport).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === '稍后处理')!.trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(clients[0].disconnect).toHaveBeenCalledOnce()
    expect(api.control).not.toHaveBeenCalled()
    expect(api.cancel).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(3000)
    expect(api.status).toHaveBeenCalledTimes(1)
  })

  it('binds explicit input to the active viewer and clears it on success', async () => {
    const wrapper = await open()
    await wrapper.get('input').setValue('示例123456')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.control).toHaveBeenCalledWith(job, api.desktop.mock.calls[0][1], { type: 'text', text: '示例123456' }, expect.any(AbortSignal))
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('')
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
    const button = wrapper.findAll('button').find(b => b.text() === '交回自动登录')!
    api.control.mockRejectedValueOnce({ status: 409, message: '请稍后再交回' })
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.emitted('ended')).toBeUndefined()
    expect(wrapper.text()).toContain('请稍后再交回')
    await button.trigger('click')
    await flushPromises()
    expect(api.control.mock.calls[1][2]).toEqual({ type: 'continue' })
    expect(wrapper.emitted('ended')).toHaveLength(1)
  })

  it('uses the durable cancel action to end the job', async () => {
    const wrapper = await open()
    await wrapper.findAll('button').find(b => b.text() === '结束本次登录')!.trigger('click')
    await flushPromises()
    expect(api.cancel).toHaveBeenCalledWith(job)
    expect(api.control).not.toHaveBeenCalled()
    expect(wrapper.emitted('ended')).toHaveLength(1)
  })
})
