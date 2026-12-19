import { describe, expect, it } from 'vitest'
import type { ProcurementOffer } from '@/api/workspace'
import { groupMerchants } from '../procurement'

function offer(id: string, sourceId: string, changes: Partial<ProcurementOffer> = {}): ProcurementOffer {
  return {
    id, sourceId, sourceStoreName: '同名店', sourceName: '商家', sourceTitle: '同一件商品',
    price: 5, currency: 'CNY', stockCount: 10, status: 'in_stock', effectiveStatus: 'available',
    url: 'https://item.example/' + id, shopUrl: 'https://shop.example/' + sourceId,
    sourceUpdatedAt: '', capturedAt: '', minOrderQuantity: null, platformSalesText: '',
    ...changes
  }
}

describe('procurement merchant cards', () => {
  it('keeps identical titles and shop names separate by merchant, preserving each offer', () => {
    const shops = groupMerchants([
      offer('a1', 'a'), offer('b1', 'b', { price: 4 }),
      offer('a2', 'a', { price: 3 }), offer('c1', 'c', { price: 1, stockCount: 0 })
    ])
    expect(shops.map(s => s.id)).toEqual(['a', 'b', 'c'])
    expect(shops[0].offers.map(o => o.id)).toEqual(['a2', 'a1'])
  })

  it('finds all listings by any former name without mixing same-name shops', () => {
    const offers = [offer('a1', 'a'), offer('b1', 'b'), offer('a2', 'a')]
    const names = new Map([
      ['a', { names: ['最早店名', '凌创-ai', '中间店名', '同名店'], current: '同名店' }],
      ['b', { names: ['同名店'], current: '同名店' }]
    ])
    for (const query of ['凌创', 'lingchuang', 'lc-ai', '最早店名', '同名 凌创']) {
      const shops = groupMerchants(offers, query, names)
      expect(shops).toHaveLength(1)
      expect(shops[0]).toMatchObject({
        id: 'a', name: '最早店名', currentName: '同名店', previousNames: ['凌创-ai', '中间店名']
      })
      expect(shops[0].offers).toHaveLength(2)
      expect(shops[0].offers[0].sourceStoreName).toBe('同名店')
    }
    expect(groupMerchants(offers, '', names)[1].previousNames).toEqual([])
  })

  it('keeps the oldest title when a shop changes back or a listing is cached', () => {
    const names = new Map([['a', { names: ['改回的店名', '过去的店名'], current: '改回的店名' }]])
    const [shop] = groupMerchants([offer('a1', 'a', { sourceStoreName: '过去的店名' })], '', names)
    expect(shop.name).toBe('改回的店名')
    expect(shop.currentName).toBe(shop.name)
    expect(shop.previousNames).toEqual(['过去的店名'])
    expect(shop.offers[0].sourceStoreName).toBe(shop.name)
    // The current offer is still shown when persisting its name failed.
    const [fresh] = groupMerchants([offer('a2', 'a', { sourceStoreName: ' 新店名 ' })], '', names)
    expect(fresh.name).toBe('改回的店名')
    expect(fresh.currentName).toBe('新店名')
    expect(fresh.previousNames).toEqual(['过去的店名'])
  })

  it('matches display names only, including pinyin, initials and multiple words', () => {
    const offers = [
      offer('a1', 'a', { sourceStoreName: '', sourceName: 'Test Shop', stockCount: 0 }),
      offer('b1', 'b', { sourceStoreName: '传统AI', sourceTitle: 'Another product', url: 'javascript:alert(1)', shopUrl: 'data:text/html,unsafe' })
    ]
    expect(groupMerchants(offers, 'Test shop')[0].name).toBe('Test Shop')
    expect(groupMerchants(offers).map(s => s.id)).toEqual(['b', 'a'])
    expect(groupMerchants(offers, 'product')).toHaveLength(0)
    expect(groupMerchants(offers, 'CHUANTONG ai')).toHaveLength(1)
    const [shop] = groupMerchants(offers, ' ctai ')
    expect(shop.url).toBe('')
    expect(shop.offers[0].url).toBe('')
  })
})
