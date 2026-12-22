import { afterEach, describe, expect, it, vi } from 'vitest'
import { t } from '@/messages'
import { initLocale } from '@/messages/locale'
import { findProduct, productUrl, products } from '@/utils/procurementProducts'
import { displayValue, summary } from '../../user/operationLog'

vi.mock('@/api/client', () => ({ apiClient: {} }))

const slugs = [
  'chatgpt-plus', 'chatgpt-plus-recharge', 'chatgpt-pro-5x', 'chatgpt-pro-20x',
  'chatgpt-pro-5x-account', 'chatgpt-pro-20x-account',
  'gemini-ultra-5x-account', 'gemini-ultra-20x-account', 'openai-phone-verification'
]

afterEach(async () => {
  localStorage.setItem('sub2api_locale', 'zh')
  await initLocale()
  localStorage.removeItem('sub2api_locale')
})

describe('Procurement product catalog', () => {
  it('keeps exact product keys, order and the single legacy tag on the public detail pages', () => {
    expect(products.map(item => item.id)).toEqual(slugs)
    expect(products.map(item => item.kind)).toEqual([
      'account', 'recharge', 'recharge', 'recharge', 'account', 'account', 'gemini', 'gemini', 'phone'
    ])
    for (const [i, item] of products.entries()) {
      if (item.kind === 'gemini') {
        const url = new URL(productUrl(item.id))
        expect(url.origin).toBe('https://priceai.cc')
        expect(url.pathname).toBe(i === 6 ? '/products/gemini-ultra-5x' : '/products/gemini-ultra')
        expect([...url.searchParams.entries()]).toEqual([['q', '成品']])
      } else {
        expect(productUrl(item.id)).toBe('https://priceai.cc/products/' + slugs[i] + (i === 0 ? '?tags=account_unverified' : ''))
      }
    }
    expect(findProduct('unknown')).toBeUndefined()
    expect(findProduct(['chatgpt-plus'])).toBeUndefined()
  })

  it.each(['zh', 'en'])('uses distinct %s labels in market controls and activity summaries', async lang => {
    localStorage.setItem('sub2api_locale', lang)
    await initLocale()
    const labels = products.map(item => t(item.label))
    expect(new Set(labels).size).toBe(9)
    expect(labels.slice(6, 8)).toEqual(lang === 'zh'
      ? ['Gemini 5× 成品', 'Gemini 20× 成品']
      : ['Gemini 5× account', 'Gemini 20× account'])
    expect(labels[2]).toBe(lang === 'zh' ? 'Pro 100 代充' : 'Pro 100 top-up')
    expect(labels[5]).toBe(lang === 'zh' ? 'Pro 200 成品' : 'Pro 200 account')
    for (const [i, source] of slugs.entries()) {
      const label = displayValue('source', source)
      expect(label).toContain(labels[i])
      expect(label).not.toContain('procurement.')
      expect(summary({ id: 1, occurred_at: '', trace_id: '', scope: 'market',
        step: 'market_offers', outcome: 'ok', reason: '', info: { source } })).toBe(label)
    }
    expect(displayValue('source', 'other')).toBe('其他')
  })
})
