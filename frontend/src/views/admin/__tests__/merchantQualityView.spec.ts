import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { accountAudio, type OverviewRows } from '@/api/admin/accountAudio'
import type { Books } from '@/api/purchaseBook'
import MerchantQuality from '../MerchantQuality.vue'

vi.mock('@/api/client', () => ({ apiClient: {} }))
afterEach(() => { vi.restoreAllMocks(); localStorage.clear() })

const books = {
  merchants: { 7: { platform: '16688', sourceId: '16688-s123', names: ['初名', '中间店名', '新店'], current: '新店' } },
  orders: [{ id: 1, merchant_id: 7, shop: '中间店名', status: 'recorded', product: 'account', currency: 'CNY', quantity: 1, paid: 280 }],
  stock: [{ id: 9, order_id: 1, merchant_id: 7, account_id: 3, product: 'account', currency: 'CNY', cost: 280,
    paid_at: '2025-01-01', used_at: '2025-01-02', state: 'used' }],
  week: { 9: 'healthy' }, accounts: [{ id: 3, name: '测试' }], jobs: [], holds: []
} as unknown as Books

describe('商家表现', () => {
  it('按店名、曾用名和拼音查找，点击打开主页，非零的统计值和金额加粗', async () => {
    vi.spyOn(accountAudio, 'overview').mockResolvedValue({ 3: { category: 'available' } } as OverviewRows)
    const w = mount(MerchantQuality, { props: { books, search: 'zjdm xd' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.get('div.merchant-line').text()).toContain('当前可用')
    const link = w.get('summary a')
    expect(link.text()).toBe('初名（新店）')
    expect(link.attributes('title')).toContain('中间店名')
    expect(link.attributes('href')).toBe('https://www.16688.com.cn/shop/S123')
    expect(link.attributes('target')).toBe('_blank')
    await link.trigger('click')
    expect(w.emitted('filter')).toBeUndefined()
    expect(w.get('details').attributes('open')).toBeUndefined()
    const cells = w.findAll('summary.merchant-line > span').slice(0, 8)
    expect(cells.map(c => c.text())).toEqual(['1', '1', '¥2.80', '1', '-', '-', '-', '0%'])
    expect(cells[7].attributes('title')).toContain('去重后 0 个 / 共购入 1 个')
    expect(w.get('div.merchant-line').text()).toContain('死号率')
    expect(w.get('div.merchant-line').text()).not.toContain('本地移除')
    expect(w.find('.risk-value').exists()).toBe(false)
    expect(cells.map(c => c.classes().includes('font-bold'))).toEqual([true, true, true, true, false, false, false, false])
    expect(w.get('tbody td:last-child .font-bold').text()).toBe('¥2.80')
    await w.setProps({ search: '另一家' })
    expect(w.find('details').exists()).toBe(false)
  })

  it('只有降智时保留曾降智数量，死号率显示 0%', async () => {
    vi.spyOn(accountAudio, 'overview').mockResolvedValue({})
    const data = { ...books, source_history: { 9: { degraded_at: '2025-01-03' } } }
    const w = mount(MerchantQuality, { props: { books: data, search: '' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.get('div.merchant-line [title]').attributes('title')).toContain('仅降智不计入')
    expect(w.findAll('summary.merchant-line > span').slice(4, 8).map(c => c.text())).toEqual(['1', '-', '-', '0%'])
    expect(w.get('summary [title*="去重"]').attributes('title')).toContain('去重后 0 个 / 共购入 1 个')
    w.unmount()
  })

  it('没有购号总数时无法计算死号率，与已购账号零死号区分', async () => {
    vi.spyOn(accountAudio, 'overview').mockResolvedValue({})
    const empty = { ...books, orders: [{ ...books.orders[0], quantity: 0 }], stock: [] }
    const w = mount(MerchantQuality, { props: { books: empty, search: '' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    expect(w.get('summary [title="暂无购号记录"]').text()).toBe('-')
    expect(w.find('.risk-value').exists()).toBe(false)
    w.unmount()
  })

  it('按去重后的死号率为整行的非零风险数字着色，保留一位小数', async () => {
    vi.spyOn(accountAudio, 'overview').mockResolvedValue({})
    const data = { ...books, orders: [{ ...books.orders[0], quantity: 10 }],
      source_history: { 9: { degraded_at: '2025-01-03', upstream_at: '2025-01-04' } } }
    const w = mount(MerchantQuality, { props: { books: data, search: '' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    const values = () => w.findAll('summary .risk-value').map(c => c.text())
    expect(values()).toEqual(['1', '1', '10.0%'])
    expect(w.findAll('summary.merchant-line > span').slice(3, 8).map(c => c.text())).toEqual(['-', '1', '-', '1', '10.0%'])
    expect(w.get('summary [title*="去重"]').attributes('title')).toContain('1 个 / 共购入 10 个')
    const color = () => w.get('summary').element.style.getPropertyValue('--risk-color')
    const low = color()
    expect(low).toContain('var(--low)')
    await w.setProps({ books: { ...data, orders: [{ ...books.orders[0], quantity: 3 }] } })
    expect(values()).toEqual(['1', '1', '33.3%'])
    expect(color()).not.toBe(low)
    await w.setProps({ books: { ...data, orders: books.orders } })
    expect(values()).toEqual(['1', '1', '100.0%'])
    expect(color()).toContain('var(--high)')
  })

  it('沿用账号市场的收藏和拉黑，按店铺编号区分同名店、手填店和接码收藏', async () => {
    vi.spyOn(accountAudio, 'overview').mockResolvedValue({})
    localStorage.setItem('procurement.chatgpt-plus.favorites', '["16688-s123"]')
    localStorage.setItem('procurement.chatgpt-plus.blocked', '["16688-s123"]')
    localStorage.setItem('procurement.openai-phone-verification.favorites', '["16688-s999"]')
    const order = books.orders[0]
    const data = { ...books, orders: [
      { ...order, external_id: '16688-old' },
      { ...order, id: 2, merchant_id: 8, external_id: '16688-s999' },
      { ...order, id: 3, merchant_id: 9, platform: 'manual', external_id: '16688-s123' }
    ] }
    const w = mount(MerchantQuality, { props: { books: data, search: '' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    const flags = w.findAll('summary.merchant-line').map(row => row.findAll('.shop-flag').map(tag => tag.text()))
    expect(flags).toEqual([['已收藏', '已拉黑'], [], []])
    w.unmount()
  })

  it('零元、无数据保持常规字重，手填商家没有虚构的主页', async () => {
    vi.spyOn(accountAudio, 'overview').mockRejectedValue(new Error('offline'))
    const manual = { ...books, merchants: {}, stock: [], orders: [{ ...books.orders[0], paid: 0 }] }
    const w = mount(MerchantQuality, { props: { books: manual, search: '' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    const summary = w.get('summary')
    expect(summary.find('a, button').exists()).toBe(false)
    expect(summary.text()).toContain('¥0.00')
    expect(summary.get('[title="暂时无法读取"]').text()).toBe('—')
    expect(summary.findAll('.font-bold').map(c => c.text())).toEqual(['1', '1'])
    expect(w.findAll('.font-bold')).toHaveLength(2)
  })
})
