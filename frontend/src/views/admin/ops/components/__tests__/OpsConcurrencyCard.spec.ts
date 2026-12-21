import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import OpsConcurrencyCard from '../OpsConcurrencyCard.vue'

const opsAPI = vi.hoisted(() => ({
  getConcurrencyStats: vi.fn(),
  getAccountAvailabilityStats: vi.fn()
}))
vi.mock('@/api/admin/ops', () => ({ opsAPI }))

async function render(account: object, health: object, routing?: object) {
  opsAPI.getConcurrencyStats.mockResolvedValue({ enabled: true, account, routing })
  opsAPI.getAccountAvailabilityStats.mockResolvedValue({ enabled: true, account: health })
  const wrapper = mount(OpsConcurrencyCard, { props: { platformFilter: 'openai', refreshToken: 1 } })
  await flushPromises()
  return wrapper
}

describe('OpsConcurrencyCard', () => {
  it('shows automatic load and fixed capacity separately and identifies exhausted accounts', async () => {
    const wrapper = await render({
      1: { current_in_use: 2, max_capacity: 0, automatic: true },
      2: { current_in_use: 0, max_capacity: 3, automatic: false }
    }, {
      1: { is_available: true },
      2: { is_available: false, is_rate_limited: true, category: 'exhausted_5h' }
    }, {
      bound_turns: 10, sticky_hits: 7, child_assignments: 3, spillovers: 1,
      quota_switches: 1, degraded_switches: 1, other_switches: 0, switch_miss_tokens: 123456
    })
    const text = wrapper.text()
    expect(text).toContain('可用 1/2')
    expect(text).toContain('自动 1 个')
    expect(text).toContain('固定上限合计 3')
    expect(text).toContain('2 · 自动')
    expect(text).not.toContain('2/0')
    expect(text).toContain('5h 用尽')
    expect(text).toContain('绑定命中 70.0%')
    expect(text).toContain('换号请求未命中 123,456 Token')
    expect(text).toContain('降智换号 1')
    await wrapper.get('tbody button').trigger('click')
    expect(wrapper.emitted('inspect')).toEqual([[1, '#1']])
  })

  it('keeps the rate-limit and overload countdowns for restricted accounts', async () => {
    const wrapper = await render({}, {
      1: { category: 'restricted', is_rate_limited: true, rate_limit_remaining_sec: 61 },
      2: { category: 'restricted', is_overloaded: true, overload_remaining_sec: 180 },
      3: { category: 'restricted' }
    })
    expect(wrapper.text()).toContain('限流')
    expect(wrapper.text()).toContain('2 分钟')
    expect(wrapper.text()).toContain('过载')
    expect(wrapper.text()).toContain('3 分钟')
    expect(wrapper.text()).toContain('受限')
  })

  it('handles an empty denominator and responses without process counters', async () => {
    const idle = await render({ 1: { automatic: true } }, { 1: { is_available: true } }, {
      bound_turns: 0, sticky_hits: 0, switch_miss_tokens: 0
    })
    expect(idle.text()).toContain('绑定命中 —')
    const fixed = await render({ 1: { current_in_use: 1, max_capacity: 4 } }, { 1: { is_available: true } })
    expect(fixed.text()).toContain('并发 1/4')
    expect(fixed.find('details').exists()).toBe(false)
  })
})
