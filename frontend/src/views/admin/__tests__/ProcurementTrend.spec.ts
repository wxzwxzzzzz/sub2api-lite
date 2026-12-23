import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { dateRange, rangeBounds } from '@/utils/dateRange'
import ProcurementTrend from '../ProcurementTrend.vue'

const api = vi.hoisted(() => ({ priceHistory: vi.fn(), market: vi.fn() }))
vi.mock('@/api/workspace', () => ({ workspaceAPI: api }))
vi.mock('vue-chartjs', () => ({ Line: { name: 'TrendLine', props: ['data', 'options'], template: '<div />' } }))

describe('inventory history', () => {
  beforeEach(() => localStorage.clear())
  const at = (i: number) => new Date(1700000000000 + i * 300000).toISOString()
  const props = { product: 'chatgpt-plus' as const, observedAt: at(2), intervalMinutes: 10 }
  it.each([
    ['chatgpt-pro-5x', 'chatgpt-pro-5x-account'],
    ['gemini-ultra-5x-account', 'gemini-pro-account'],
    ['gemini-pro-account', 'gemini-ultra-20x-account']
  ] as const)('ignores late history for %s when the same URL is open for %s', async (previous, current) => {
    let resolveOld!: (points: unknown[]) => void
    api.priceHistory.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const link = 'https://market.invalid/item/shared'
    const wrapper = mount(ProcurementTrend, { props: { ...props, link, product: previous } })
    expect(api.priceHistory).toHaveBeenLastCalledWith(previous, expect.anything(), link)
    api.priceHistory.mockResolvedValueOnce([{ at: at(1), price: 42, currency: 'CNY', stock: 3 }])
    await wrapper.setProps({ product: current })
    await flushPromises()
    resolveOld([{ at: at(1), price: 19, currency: 'CNY', stock: 1 }])
    await flushPromises()
    expect(api.priceHistory).toHaveBeenLastCalledWith(current, expect.anything(), link)
    expect(wrapper.text()).toContain('¥42.00')
    expect(wrapper.text()).not.toContain('¥19.00')
    wrapper.unmount()
  })

  it('connects stock across missing values while preserving zero', async () => {
    api.priceHistory.mockResolvedValue([9, null, 0].map((stock, i) => ({
      at: at(i), interval_minutes: 10, price: 3.5, currency: 'CNY', stock, available: stock !== 0
    })))
    const wrapper = mount(ProcurementTrend, { props: { ...props, link: 'https://example.org/1' } })
    await flushPromises()
    const datasets = wrapper.getComponent({ name: 'TrendLine' }).props('data').datasets
    expect(datasets.map((d: { yAxisID: string }) => d.yAxisID)).toEqual(['y', 'stock'])
    expect(datasets[1].data.map((p: { y: number | null }) => p.y)).toEqual([9, null, 0])
    expect(datasets[1].spanGaps).toBe(true)
    expect(wrapper.text()).toContain('库存 0')
    wrapper.unmount()
  })
  it('shows reported totals in the market overview and table', async () => {
    api.market.mockResolvedValue([null, 52].map((stock, i) => ({
      at: at(i), interval_minutes: 10, low: 3, median: 5, stock, stock_samples: i, shops: 2, samples: 3, up: 0, down: 0, flat: 0
    })))
    const wrapper = mount(ProcurementTrend, { props, global: { stubs: { Icon: true } } })
    await flushPromises()
    const chart = wrapper.getComponent({ name: 'TrendLine' })
    const datasets = chart.props('data').datasets
    const label = chart.props('options').plugins.tooltip.callbacks.label
    expect(label({ dataset: datasets[2], dataIndex: 1 })).toBe('已知库存  52')
    expect(wrapper.findAll('.space-y-1').find(item => item.text().includes('已知库存'))!.attributes('title')).toBeUndefined()
    expect(datasets[2].data[1].y).toBe(52)
    for (const dataset of datasets) expect(dataset.spanGaps).toBe(true)
    await wrapper.findAll('button').find(b => b.text() === '行情表')!.trigger('click')
    const stockCells = wrapper.findAll('tbody tr').map(row => row.findAll('td')[4])
    expect(stockCells.map(cell => cell.text())).toEqual(['52', '—'])
    expect(stockCells[0].attributes('title')).toBeUndefined()
    wrapper.unmount()
  })
  it('connects observations across missed intervals at their original times and remembers the range', async () => {
    api.priceHistory.mockResolvedValue([0, 2, 6].map(i => ({
      at: at(i), interval_minutes: 10, price: 3.5, stock: 1, currency: 'CNY', available: true
    })))
    const item = { ...props, intervalMinutes: 1, link: 'https://example.org/other' }
    const wrapper = mount(ProcurementTrend, { props: item })
    await flushPromises()
    expect(api.priceHistory).toHaveBeenLastCalledWith(props.product, rangeBounds(dateRange('7days')), item.link)
    const chart = wrapper.getComponent({ name: 'TrendLine' })
    const tick = chart.props('options').scales.x.ticks.callback
    const ticks = [0, 20_000].map(value => ({ value }))
    expect(tick(0, 0, ticks)).not.toBe(tick(20_000, 1, ticks))
    for (const dataset of chart.props('data').datasets) {
      expect(dataset.data.map((p: { x: number }) => p.x)).toEqual([0, 2, 6].map(i => Date.parse(at(i))))
      expect(dataset.spanGaps).toBe(true)
      expect(dataset.segment).toBeUndefined()
    }
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(b => b.text() === '近 6 小时')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    wrapper.unmount()
    const again = mount(ProcurementTrend, { props: item })
    await flushPromises()
    const { from, to } = api.priceHistory.mock.lastCall![1]
    expect(Date.parse(to) - Date.parse(from)).toBe(6 * 3600_000)
    expect(again.get('.date-picker-trigger').text()).toContain('近 6 小时')
    again.unmount()
  })
})
