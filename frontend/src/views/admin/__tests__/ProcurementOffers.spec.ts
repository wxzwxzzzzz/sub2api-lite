import { h, KeepAlive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { bookAPI, type Books } from '@/api/purchaseBook'
import { workspaceAPI, type ProcurementOffer, type ProcurementProduct } from '@/api/workspace'
import ProcurementOffers from '../ProcurementOffers.vue'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/messages', () => ({ t: (key: string) => key }))
vi.mock('../ProcurementTrend.vue', () => ({ default: { template: '<div />' } }))
afterEach(() => { vi.restoreAllMocks(); localStorage.clear() })

const shop = { platform: '16688', sourceId: '16688-s123', names: ['旧店', '新店'], current: '新店' }
const order = { id: 1, merchant_id: 7, external_id: '16688-old', platform: '16688', status: 'delivered',
  product: 'account', quantity: 3, used: 2, paid: 100, paid_at: '2026-01-01' }

async function showOffers(product: ProcurementProduct, books: Partial<Books>) {
  vi.spyOn(workspaceAPI, 'offers').mockResolvedValue({
    offers: [{ id: '1', sourceId: shop.sourceId, sourceStoreName: shop.current, url: '', price: 5 } as ProcurementOffer],
    merchantNames: { [shop.sourceId]: shop }, total: 1, intervalMinutes: 10,
    generatedAt: '', observedAt: new Date().toISOString(), degraded: false
  })
  vi.spyOn(bookAPI, 'read').mockResolvedValue({ merchants: { 7: shop }, accounts: [], jobs: [], stock: [], ...books } as Books)
  const w = mount({ render: () => h(KeepAlive, () => h(ProcurementOffers, { product, sourceUrl: '' })) })
  await flushPromises()
  return w
}

describe('市场报价商家卡片', () => {
  it('按店铺编号合并新旧订单，只显示已购、曾降智、需二验、已封禁，刷新时更新统计', async () => {
    const books = {
      orders: [order, { ...order, id: 2, merchant_id: 8, external_id: shop.sourceId, quantity: 1 },
        { ...order, id: 3, merchant_id: 9, external_id: shop.sourceId, platform: 'manual' },
        { ...order, id: 4, status: 'cancelled' }, { ...order, id: 5, paid: null }],
      stock: [1, 2, 3, 4].map(id => ({ id, order_id: id === 4 ? 2 : 1, merchant_id: id === 4 ? 8 : 7,
        product: 'account', account_id: id === 3 ? null : id })),
      source_history: { 1: { upstream_at: '2026-01-02' }, 2: { removed_at: '2026-01-02' } },
      jobs: [{ id: 1, account_id: 1, status: 'skipped', reason: 'account_deactivated' },
        { id: 2, unit_id: 3, status: 'failed', reason: 'account_deleted' },
        { id: 3, account_id: 4, status: 'checking', verification_reason: 'phone_verification_required' }]
    } as unknown as Books
    const w = await showOffers('chatgpt-plus', books)
    expect(w.get('article h3').text()).toBe('旧店（新店）')
    const summary = () => w.get('article > p:last-of-type')
    expect(summary().text()).toBe('已购 4 · 曾降智 0 · 需二验 1 · 已封禁 2')
    expect(summary().findAll('.font-bold').map(el => el.text())).toEqual(['4', '1', '2'])
    books.jobs[2].status = 'done'
    books.source_history![4] = { degraded_at: '2026-01-03' }
    await w.get('button[title="procurement.refreshHint"]').trigger('click')
    await flushPromises()
    expect(summary().text()).toBe('已购 4 · 曾降智 1 · 需二验 0 · 已封禁 2')
    w.unmount()
  })

  it('刷新后保留用户清空的账号黑名单，接码商家取消收藏后不再自动添加', async () => {
    localStorage.setItem('procurement.chatgpt-plus.blocked', '[]')
    const accounts = await showOffers('chatgpt-plus', { orders: [] })
    expect(localStorage.getItem('procurement.chatgpt-plus.blocked')).toBe('[]')
    accounts.unmount()
    const key = 'procurement.openai-phone-verification.favorites'
    const phones = await showOffers('openai-phone-verification', { orders: [] })
    expect(JSON.parse(localStorage.getItem(key)!)).toContain('ldxp-2xz9m71j')
    phones.unmount()
    localStorage.setItem(key, '[]')
    const reopened = await showOffers('openai-phone-verification', { orders: [] })
    expect(localStorage.getItem(key)).toBe('[]')
    reopened.unmount()
  })

  it.each([
    'chatgpt-plus-recharge', 'chatgpt-pro-5x', 'chatgpt-pro-20x',
    'chatgpt-pro-5x-account', 'chatgpt-pro-20x-account'
  ] as const)('keeps %s separate from legacy ledgers on load and refresh', async product => {
    const w = await showOffers(product, { orders: [order] as Books['orders'] })
    await w.get('button[title="procurement.refreshHint"]').trigger('click')
    await flushPromises()
    expect(workspaceAPI.offers).toHaveBeenLastCalledWith(product, 0, true)
    expect(bookAPI.read).not.toHaveBeenCalled()
    expect(w.find('article > p').exists()).toBe(false)
    expect(w.text().includes('procurement.register')).toBe(product.endsWith('-account'))
    await w.get('button[aria-label="procurement.favorite"]').trigger('click')
    await w.get('button[aria-label="procurement.block"]').trigger('click')
    for (const flag of ['favorites', 'blocked']) {
      expect(JSON.parse(localStorage.getItem('procurement.' + product + '.' + flag)!)).toContain(shop.sourceId)
      expect(localStorage.getItem('procurement.chatgpt-plus.' + flag)).toBeNull()
      expect(localStorage.getItem('procurement.openai-phone-verification.' + flag)).toBeNull()
    }
    w.unmount()
  })

  it('接码商品保留已购和已消耗', async () => {
    const w = await showOffers('openai-phone-verification', {
      orders: [{ ...order, product: 'phone', status: 'recorded', paid_at: null }] as Books['orders']
    })
    expect(w.get('article > p:last-of-type').text()).toBe('已购 3 · 已消耗 2')
    w.unmount()
  })
})
