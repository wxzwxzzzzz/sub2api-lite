import { h, KeepAlive } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { bookAPI } from '@/api/purchaseBook'
import { workspaceAPI, type ProcurementOffer, type ProcurementProduct } from '@/api/workspace'
import { productUrl } from '@/utils/procurementProducts'
import ProcurementOffers from '../ProcurementOffers.vue'
import ProcurementView from '../ProcurementView.vue'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('../ProcurementTrend.vue', () => ({ default: { template: '<div />' } }))

const pro = 'gemini-pro-account'
const five = 'gemini-ultra-5x-account'
const twenty = 'gemini-ultra-20x-account'
const nextLabel = '继续筛选下一页'
const makePage = (ids: number[], nextOffset?: number | null) => ({
  offers: ids.map(id => ({
    id: String(id), sourceId: 'shop-' + id, sourceStoreName: 'Shop ' + id,
    sourceTitle: '成品 ' + id, url: 'https://market.invalid/item/' + id,
    price: 10 + id, currency: 'CNY', status: 'in_stock', stockCount: 3
  } as ProcurementOffer)),
  total: ids.length, nextOffset, intervalMinutes: 10,
  observedAt: new Date().toISOString(), generatedAt: '', degraded: false
})

async function open(product: ProcurementProduct, ...pages: ReturnType<typeof makePage>[]) {
  const offers = vi.spyOn(workspaceAPI, 'offers').mockRejectedValue(new Error('Unexpected extra page'))
  for (const page of pages) offers.mockResolvedValueOnce(page)
  vi.spyOn(bookAPI, 'read').mockRejectedValue(new Error('No purchases expected'))
  const view = mount({ render: () => h(KeepAlive, () => h(ProcurementOffers, { product, sourceUrl: productUrl(product) })) })
  await flushPromises()
  async function click(label: string) {
    const button = view.findAll('button').find(b => b.text().includes(label))
    expect(button).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
  }
  return { view, offers, click }
}

afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
})

describe('Gemini account quotes', () => {
  it('opens a Pro deep link and keeps a late Pro page separate from 5×', async () => {
    const path = '/admin/procurement'
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path, component: ProcurementView }] })
    await router.push({ path, query: { product: pro } })
    let finishPage!: (page: ReturnType<typeof makePage>) => void
    const offers = vi.spyOn(workspaceAPI, 'offers')
      .mockResolvedValueOnce(makePage([1], 30))
      .mockImplementationOnce(() => new Promise(resolve => { finishPage = resolve }))
      .mockResolvedValueOnce(makePage([5], null))
    const books = vi.spyOn(bookAPI, 'read').mockRejectedValue(new Error('Unexpected ledger request'))
    const view = mount(ProcurementView, { global: { plugins: [router] } })
    await flushPromises()
    const select = (id: ProcurementProduct) => view.get(`[data-product="${id}"]`)
    expect(select(pro).attributes('aria-pressed')).toBe('true')
    expect(view.get('article h3').text()).toBe('Shop 1')
    await view.findAll('button').find(b => b.text() === nextLabel)!.trigger('click')
    await select(five).trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.product).toBe(five)
    finishPage(makePage([2], null))
    await flushPromises()
    expect(view.findAll('article h3').map(n => n.text())).toEqual(['Shop 5'])
    await select(pro).trigger('click')
    await flushPromises()
    expect(view.findAll('article h3').map(n => n.text())).toEqual(['Shop 1', 'Shop 2'])
    expect(offers.mock.calls).toEqual([[pro, 0, false], [pro, 30, false], [five, 0, false]])
    expect(books).not.toHaveBeenCalled()
    view.unmount()
  })

  it.each([pro, five, twenty] as const)('only exposes prices and source links for %s', async product => {
    const { view } = await open(product, makePage([1], null))
    expect(view.text()).toContain('仅成品，排除家庭组')
    expect(view.text()).toContain('PriceAI 来源页含其他品类')
    expect(view.text()).toContain('已筛到 1 条成品报价')
    expect(view.get('article a.btn').text()).toBe('查看商家原链接')
    expect(view.text()).not.toMatch(/前往商品页|登记采购|接码|已购|需二验|已消耗|封禁/)
    expect(view.text()).not.toContain(nextLabel)
    expect(bookAPI.read).not.toHaveBeenCalled()
    view.unmount()
  })

  it.each([pro, five] as const)('keeps the cursor across empty and short pages and deduplicates %s', async product => {
    const { view, offers, click } = await open(product, makePage([], 60), makePage([3], 90), makePage([3, 4], null))
    expect(view.text()).toContain('本页未筛到成品')
    expect(view.find('article').exists()).toBe(false)
    await click(nextLabel)
    expect(view.text()).toContain('已筛到 1 条成品报价')
    await click(nextLabel)
    expect(offers.mock.calls).toEqual([[product, 0, false], [product, 60, false], [product, 90, false]])
    expect(view.text()).toContain('已筛到 2 条成品报价')
    expect(view.text()).not.toContain(nextLabel)
    expect(bookAPI.read).not.toHaveBeenCalled()
    view.unmount()
  })

  it('refreshes only the new cursor chain and discards stale pages when a chain shrinks', async () => {
    const { view, offers, click } = await open(twenty, makePage([1], 30), makePage([], 60), makePage([2], 90),
      makePage([4], 60), makePage([5], 60), makePage([], null))
    await click(nextLabel)
    expect(view.text()).toContain('本页未筛到成品')
    await click(nextLabel)
    await click('刷新报价')
    expect(offers.mock.calls.slice(3)).toEqual([[twenty, 0, true], [twenty, 60, true]])
    expect(view.findAll('article h3').map(n => n.text())).toEqual(['Shop 4', 'Shop 5'])
    expect(view.text()).not.toContain(nextLabel)
    await click('刷新报价')
    expect(offers).toHaveBeenCalledTimes(6)
    expect(view.findAll('article')).toHaveLength(0)
    expect(view.text()).toContain('当前未筛到')
    view.unmount()
  })

  it('keeps the last complete snapshot on a partial refresh failure and retries from the first page', async () => {
    const { view, offers, click } = await open(five, makePage([1], 30), makePage([2], null), makePage([3], 30))
    await click(nextLabel)
    await click('刷新报价')
    expect(view.get('[role=alert]').text()).toContain('重试')
    expect(view.findAll('article h3').map(n => n.text())).toEqual(['Shop 1', 'Shop 2'])
    offers.mockResolvedValueOnce(makePage([4], null))
    await click('重试')
    expect(offers.mock.lastCall).toEqual([five, 0, false])
    expect(view.findAll('article h3').map(n => n.text())).toEqual(['Shop 4'])
    view.unmount()
  })

  it.each([undefined, null, -30, 0, 1, 31, 30.5, 90, 330])('stops on missing or invalid offset %s even with 30 results', async next => {
    const page = makePage(Array.from({ length: 30 }, (_, i) => i + 1), next)
    const { view, offers } = await open(five, { ...page, total: 999 })
    expect(view.text()).not.toContain(nextLabel)
    expect(view.text()).not.toContain('999')
    expect(offers).toHaveBeenCalledTimes(1)
    view.unmount()
  })

  it('accepts the last valid offset and stops if the server points backwards', async () => {
    const pages = Array.from({ length: 10 }, (_, i) => makePage([i], (i + 1) * 30))
    const { view, offers, click } = await open(five, ...pages, makePage([10], 30))
    for (let i = 1; i <= 10; i++) await click(nextLabel)
    expect(offers.mock.lastCall).toEqual([five, 300, false])
    expect(view.text()).not.toContain(nextLabel)
    view.unmount()
  })

  it('ignores a Gemini-style cursor for the original market pages', async () => {
    const { view } = await open('chatgpt-plus-recharge', makePage([1], 30))
    expect(view.text()).toContain('已载入 1 / 1 条报价')
    expect(view.text()).not.toContain('继续加载报价')
    view.unmount()
  })
})
