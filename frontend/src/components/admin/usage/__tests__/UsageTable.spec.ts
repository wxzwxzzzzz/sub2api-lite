import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { UsageLog } from '@/types'
import UsageTable from '../UsageTable.vue'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({}) }))
vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const usage = {
  id: 1,
  model: 'demo',
  api_key: { name: 'Demo channel', key: 'unused-key-value' },
  group: { name: 'Demo group' },
  request_type: 'stream',
  billing_mode: 'token',
  input_tokens: 40_000,
  cache_read_tokens: 278_272,
  cache_creation_tokens: 1_728,
  cache_creation_5m_tokens: 100,
  cache_creation_30m_tokens: 200,
  cache_creation_1h_tokens: 400,
  cache_creation_12h_tokens: 1_028,
  output_tokens: 279,
  cache_read_cost: 0.069568,
  cache_creation_cost: 0.00216,
  duration_ms: 10_000,
  first_token_ms: 450,
} as UsageLog

function renderTable(width = 1100) {
  vi.stubGlobal('innerWidth', width)
  const media = window.matchMedia('(min-width: 768px)')
  vi.stubGlobal('matchMedia', () => ({ ...media, matches: width >= 768 }))
  return mount(UsageTable, {
    attachTo: document.body,
    props: {
      data: [usage],
      columns: ['api_key', 'group', 'tokens', 'cost', 'latency'].map(key => ({ key, label: key })),
      showAccountBilling: false,
    },
    global: { stubs: { Icon: true } },
  })
}

describe('usage table details', () => {
  it('shows cache reads, writes, the average TPS and a per-request hit rate', async () => {
    const table = renderTable()
    expect(table.text()).toContain('Demo channel')
    expect(table.text()).not.toContain('unused-key-value')
    expect(table.text()).toContain('Demo group')
    expect(table.text()).toContain('278.3K')
    expect(table.text()).toContain('1.7K')
    expect(table.get('[data-testid="latency-tps"]').text()).toBe('27.9 t/s')
    expect(table.get('[data-testid="latency-cache-rate"]').text()).toBe('87.0%')
    await table.setProps({ data: [{ ...usage, cache_read_tokens: 0 }] })
    expect(table.get('[data-testid="latency-cache-rate"]').text()).toBe('0%')
    await table.setProps({ data: [{ ...usage, input_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0 }] })
    expect(table.get('[data-testid="latency-cache-rate"]').text()).toBe('-')
  })

  it('shows all cache lifetimes without adding them twice and switches to per-million prices', async () => {
    const table = renderTable()
    const tokens = table.get('[aria-label="usage.tokenDetails"]')
    const cost = table.get('[aria-label="usage.costDetails"]')
    await tokens.trigger('mouseenter')
    const panel = () => document.querySelector('[role="tooltip"]')
    expect(tokens.attributes('aria-expanded')).toBe('true')
    for (const label of ['5m', '30m', '1h', '12h', '87.0%', (320_279).toLocaleString()]) {
      expect(panel()?.textContent).toContain(label)
    }
    await cost.trigger('click')
    expect(tokens.attributes('aria-expanded')).toBe('false')
    expect(cost.attributes('aria-expanded')).toBe('true')
    expect(document.querySelectorAll('[role="tooltip"]')).toHaveLength(1)
    expect(panel()?.textContent).toContain('$0.2500')
    expect(panel()?.textContent).toContain('$1.2500')
    expect(panel()?.textContent).toContain('$0.06956800')
    expect(panel()?.textContent).toContain('$0.00216000')
    expect(panel()?.textContent).not.toContain('usage.accountBilled')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(panel()).toBeNull()
  })

  it('opens a phone dialog on tap, ignores mouseleave and closes on a page change', async () => {
    vi.useFakeTimers()
    const table = renderTable(375)
    const tokens = table.get('[data-field="tokens"] [aria-label="usage.tokenDetails"]')
    await tokens.trigger('mouseenter')
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    await tokens.trigger('click')
    await tokens.trigger('mouseleave')
    await vi.advanceTimersByTimeAsync(150)
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain('87.0%')
    await table.setProps({ data: [] })
    await vi.advanceTimersByTimeAsync(300)
    expect(document.querySelector('[role="dialog"]')).toBeNull()
  })
})
