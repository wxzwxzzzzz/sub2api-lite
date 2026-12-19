import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { accountAudio, type OverviewRows } from '@/api/admin/accountAudio'
import type { Books } from '@/api/purchaseBook'
import MerchantQuality from '../MerchantQuality.vue'

vi.mock('@/api/client', () => ({ apiClient: {} }))
afterEach(() => vi.restoreAllMocks())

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
    expect(link.text()).toMatch(/初名.*现名 新店/)
    expect(link.attributes('title')).toContain('中间店名')
    expect(link.attributes('href')).toBe('https://www.16688.com.cn/shop/S123')
    expect(link.attributes('target')).toBe('_blank')
    await link.trigger('click')
    expect(w.emitted('filter')).toBeUndefined()
    expect(w.get('details').attributes('open')).toBeUndefined()
    const cells = w.findAll('summary.merchant-line > span').slice(0, 8)
    expect(cells.map(c => c.text())).toEqual(['1', '1', '¥2.80', '1', '0', '0', '0', '0'])
    expect(cells.map(c => c.classes().includes('font-bold'))).toEqual([true, true, true, true, false, false, false, false])
    expect(w.get('tbody td:last-child .font-bold').text()).toBe('¥2.80')
    await w.setProps({ search: '另一家' })
    expect(w.find('details').exists()).toBe(false)
  })

  it('零元、无数据保持常规字重，手填商家没有虚构的主页', async () => {
    vi.spyOn(accountAudio, 'overview').mockRejectedValue(new Error('offline'))
    const manual = { ...books, merchants: {}, stock: [], orders: [{ ...books.orders[0], paid: 0 }] }
    const w = mount(MerchantQuality, { props: { books: manual, search: '' }, global: { stubs: { RouterLink: true } } })
    await flushPromises()
    const summary = w.get('summary')
    expect(summary.find('a, button').exists()).toBe(false)
    expect(summary.text()).toContain('¥0.00')
    expect(summary.text()).toContain('—')
    expect(summary.findAll('.font-bold').map(c => c.text())).toEqual(['1', '1'])
    expect(w.findAll('.font-bold')).toHaveLength(2)
  })
})
