import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import LiteProxySelect from '../LiteProxySelect.vue'

const list = vi.hoisted(() => vi.fn())
vi.mock('@/api/liteProxies', () => ({ liteProxiesAPI: { list } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)

const active = { id: 5, status: 'active', name: 'Node A', host: '2001:db8::5', port: 1080, protocol: 'socks5' }

beforeEach(() => {
  list.mockReset().mockResolvedValue({ items: [active, { ...active, id: 2, status: 'inactive', name: 'Node B' }] })
})

describe('Lite account proxy selector', () => {
  it('lists active nodes and emits numeric choices for fixed, direct and global mode', async () => {
    const view = mount(LiteProxySelect, { props: { modelValue: 0 } })
    await flushPromises()
    expect(view.text()).toContain('Node A')
    expect(view.text()).toContain('[2001:db8::5]:1080')
    expect(view.text()).not.toContain('Node B')
    const select = view.get('select')
    for (const id of [5, -1, 0]) {
      await select.setValue(String(id))
      await view.setProps({ modelValue: id })
    }
    expect(view.emitted('update:modelValue')).toEqual([[5], [-1], [0]])
  })

  it('preserves a fixed choice on list failures and retry', async () => {
    list.mockRejectedValueOnce(new Error('private diagnostic'))
    const view = mount(LiteProxySelect, { props: { modelValue: 5 } })
    await flushPromises()
    expect(view.text()).toContain('#5')
    expect(view.text()).not.toContain('private diagnostic')
    await view.get('button').trigger('click')
    await flushPromises()
    expect(view.get('select').element.value).toBe('5')
    expect(view.emitted('update:modelValue')).toBeUndefined()
  })
})
