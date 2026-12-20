import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChannelsView from '../ChannelsView.vue'
import type { Channel } from '@/api/channels'

const api = vi.hoisted(() => ({ list: vi.fn(), save: vi.fn(), copyKey: vi.fn(), reset: vi.fn(), remove: vi.fn() }))
vi.mock('@/api/channels', () => ({ channelsAPI: api }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/api/url', () => ({ siteConsole: true }))
vi.mock('@/api/workspace', () => ({ workspaceAPI: { access: async () => ({ gateway_url: 'http://lite:8080/v1' }) } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh-CN' } }) }))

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
