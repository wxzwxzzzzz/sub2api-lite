import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import LoginHandoff from '../LoginHandoff.vue'

const api = vi.hoisted(() => ({ frame: vi.fn(), input: vi.fn() }))
vi.mock('@/api/loginHandoff', () => ({ loginHandoffAPI: api }))
vi.mock('@/api/purchaseBook', () => ({ names: { phone_verification_required: '需要短信验证' } }))

describe('login browser handoff', () => {
  const wrappers: ReturnType<typeof mount>[] = []
  function open() {
    const wrapper = mount(LoginHandoff, {
      props: { job: 17, name: '示例账号' },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } }
    })
    wrappers.push(wrapper)
    return wrapper
  }
  beforeEach(() => {
    vi.useFakeTimers()
    api.frame.mockReset().mockResolvedValue({ image: 'sample', reason: 'phone_verification_required', expires_at: Date.now() + 480000 })
    api.input.mockReset().mockResolvedValue(undefined)
  })
  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('keeps the login waiting when the window is closed and stops fetching frames on unmount', async () => {
    const wrapper = open()
    await flushPromises()
    const signal = api.frame.mock.calls[0][1] as AbortSignal
    await wrapper.findAll('button').find(button => button.text() === '稍后处理')!.trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(api.input).not.toHaveBeenCalled()
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(3000)
    expect(api.frame).toHaveBeenCalledTimes(1)
  })

  it('maps scaled clicks to the original viewport and clears the entered code after sending', async () => {
    const wrapper = open()
    await flushPromises()
    const image = wrapper.get('img').element as HTMLImageElement
    vi.spyOn(image, 'getBoundingClientRect').mockReturnValue({ left: 10, top: 20, width: 550, height: 360 } as DOMRect)
    await wrapper.get('img').trigger('click', { clientX: 60, clientY: 50 })
    await flushPromises()
    expect(api.input.mock.calls[0].slice(0, 2)).toEqual([17, { type: 'click', x: 100, y: 60 }])
    await wrapper.get('input').setValue('123456')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.input.mock.calls[1].slice(0, 2)).toEqual([17, { type: 'text', text: '123456' }])
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('')
  })

  it('ends a completed or replaced session without polling the old browser again', async () => {
    api.frame.mockRejectedValue({ status: 410 })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.emitted('ended')).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(3000)
    expect(api.frame).toHaveBeenCalledTimes(1)
  })

  it('returns control only after the server accepts the request', async () => {
    const wrapper = open()
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '交回自动登录')!.trigger('click')
    await flushPromises()
    expect(api.input.mock.calls[0].slice(0, 2)).toEqual([17, { type: 'continue' }])
    expect(wrapper.emitted('ended')).toHaveLength(1)
  })
})
