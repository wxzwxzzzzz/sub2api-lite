import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChannelsView from '../ChannelsView.vue'
import type { Channel } from '@/api/channels'

const api = vi.hoisted(() => ({ report: vi.fn(), list: vi.fn(), preview: vi.fn(), save: vi.fn(), copyKey: vi.fn(), reset: vi.fn(), remove: vi.fn() }))
const scheduling = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: scheduling }))
vi.mock('@/api/poolObservation', () => ({ poolObservationAPI: api }))
vi.mock('@/api/channels', () => ({ channelsAPI: api }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/api/url', () => ({ siteConsole: true }))
vi.mock('@/api/workspace', () => ({ workspaceAPI: { access: async () => ({ gateway_url: 'http://lite:8080/v1' }) } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('@/messages', () => ({ t: (key: string) => key }))

const defaults: Channel = {
  id: 1, name: 'OpenAI', is_default: true, enabled: true, all_accounts: true, account_ids: [11, 23],
  models: [], allow_image_generation: true, force_openai_fast: true, force_openai_ultrafast: false,
  masked_key: '••••1234', last_used_at: null, revision: 1
}
const accounts = [11, 23].map(id => ({ id, name: `demo-${id}`, type: 'apikey', status: 'active', schedulable: true }))
const clipboard = { writeText: vi.fn() }

async function openView() {
  const view = mount(ChannelsView, { global: { stubs: {
    BaseDialog: { template: '<section><slot /><slot name="footer" /></section>' },
    Icon: true
  } } })
  await flushPromises()
  return view
}

beforeEach(() => {
  vi.resetAllMocks()
  vi.stubGlobal('navigator', { clipboard })
  api.list.mockResolvedValue({ items: [defaults], accounts })
})
afterEach(() => vi.unstubAllGlobals())

describe('Lite channel connections', () => {
  it('opens the newly created channel and copies only its key for New API', async () => {
    const view = await openView()
    const button = (label: string) => view.findAll('button').find(b => b.text() === label)!
    await button('新增渠道').trigger('click')
    await view.get('#channel-name').setValue('  GPT B  ')
    expect(button('创建并查看接入信息').attributes('disabled')).toBeDefined()
    await view.get('input[type=checkbox][value="23"]').setValue(true)
    await view.get('#channel-models').setValue('gpt-*, demo-b')
    const added = { ...defaults, id: 2, name: 'GPT B', is_default: false, all_accounts: false,
      account_ids: [23], masked_key: '••••5678', models: ['gpt-*', 'demo-b'] }
    api.save.mockResolvedValue(2)
    api.list.mockResolvedValue({ items: [defaults, added], accounts })
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.save).toHaveBeenCalledWith(expect.objectContaining({
      name: 'GPT B', account_ids: [23], models: ['gpt-*', 'demo-b'], all_accounts: false, force_openai_fast: true
    }), undefined)
    expect(api.copyKey).not.toHaveBeenCalled()
    await button('复制地址').trigger('click')
    await flushPromises()
    expect(clipboard.writeText).toHaveBeenCalledWith('http://lite:8080')
    api.copyKey.mockResolvedValue('test-secret')
    await button('复制密钥').trigger('click')
    await flushPromises()
    expect(api.copyKey).toHaveBeenCalledWith(2)
    expect(clipboard.writeText).toHaveBeenCalledWith('test-secret')
    expect(view.html()).not.toContain('test-secret')
    view.unmount()
  })

  it('loads the scheduling policy only after opening its own channel action', async () => {
    const view = await openView()
    expect(scheduling.get).not.toHaveBeenCalled()
    scheduling.get.mockRejectedValueOnce({ status: 404 })
    await view.findAll('button').find(b => b.text() === '调度策略')!.trigger('click')
    await flushPromises()
    expect(scheduling.get).toHaveBeenCalledWith('/admin/channels/1/scheduling',
      expect.objectContaining({ headers: { 'Cache-Control': 'no-store' } }))
    expect(view.get('[role=alert]').text()).toContain('无法读取')
    expect(view.find('#pool-policy').exists()).toBe(false)
    expect(scheduling.put).not.toHaveBeenCalled()
    expect(api.report).not.toHaveBeenCalled()
    expect(api.preview).not.toHaveBeenCalled()
    view.unmount()
  })

  it('opens observations on the selected pool and displays its saved template and floor', async () => {
    api.report.mockResolvedValue({
      config: { mode: 'observe', template: 'rotation', minimum_ready: 2, generation: 9 },
      count: 0, dropped: 0, recent: [], metrics: []
    })
    const view = await openView()
    await view.findAll('button').find(b => b.text() === '调度观察')!.trigger('click')
    await flushPromises()
    expect(scheduling.get).not.toHaveBeenCalled()
    expect(api.report).toHaveBeenCalledWith(1)
    expect(view.get('article').text()).toContain('换号池 · 可用下限 2')
    expect(api.save).not.toHaveBeenCalled()
    expect(api.copyKey).not.toHaveBeenCalled()
    view.unmount()
  })

  it('previews exits and per-channel samples without saving the draft or copying a key', async () => {
    const first = {
      full_pool: true, following: [], members: [], ready_before: 2, ready_after: 2, load_known: true,
      observed: {
        since: '2026-12-20T10:00:00Z', turns: 2, bound_turns: 1, sticky_hits: 1,
        child_assignments: 0, spillovers: 0, quota_switches: 0, degraded_switches: 0, other_switches: 0,
        read: { tokens: 40, zero: 1, unknown: 0 }, write: { tokens: 0, zero: 0, unknown: 2 }
      }
    }
    api.preview.mockResolvedValueOnce(first)
    const view = await openView()
    await view.findAll('button').find(b => b.text() === '号池预览')!.trigger('click')
    await flushPromises()
    expect(scheduling.get).not.toHaveBeenCalled()
    expect(api.preview).toHaveBeenCalledWith(1, {
      revision: 1, template: 'stable', minimum_ready: 1, members: [11, 23], model: ''
    })
    expect(view.text()).toContain('共享密钥下客户归属未知')
    expect(view.text()).toContain('缓存读取 40 Token')
    expect(view.text()).toContain('缓存创建 — Token')
    expect(view.text()).toContain('明确为零 1 次')
    await view.get('[data-testid="pool-template"]').setValue('rotation')
    await view.get('input[type=checkbox][value="23"]').setValue(false)
    expect(view.text()).not.toContain('本池实测')
    api.preview.mockResolvedValueOnce({
      ...first, load_known: false, observed: null,
      members: [{ id: 23, action: 'exit', reason: 'unknown_load', exit_risk: 'unknown_load', load: null, waiting: null }]
    })
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.preview).toHaveBeenLastCalledWith(1, expect.objectContaining({ members: [11], template: 'rotation' }))
    expect(view.text()).toContain('退出影响清单')
    expect(view.text()).toContain('负载不完整')
    expect(view.text()).not.toContain('当前可用')
    expect(api.save).not.toHaveBeenCalled()
    expect(api.copyKey).not.toHaveBeenCalled()
    expect(defaults.account_ids).toEqual([11, 23])
    view.unmount()
  })

  it('keeps the original channel fixed and requires confirmation before disabling it', async () => {
    const view = await openView()
    expect(view.text()).not.toContain('common.delete')
    const toggle = view.get('article button[role=switch]')
    await toggle.trigger('click')
    expect(api.save).not.toHaveBeenCalled()
    await view.findAll('button').find(b => b.text() === '停用')!.trigger('click')
    await flushPromises()
    expect(api.save).toHaveBeenCalledWith(expect.objectContaining({ name: 'OpenAI', enabled: false, revision: 1 }), 1)
    view.unmount()
  })
})
