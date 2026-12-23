import { afterEach, describe, expect, it, vi } from 'vitest'
import { t } from '@/messages'
import { initLocale } from '@/messages/locale'
import { findProduct, productUrl, products } from '@/utils/procurementProducts'
import { displayValue, summary } from '../../user/operationLog'

vi.mock('@/api/client', () => ({ apiClient: {} }))

const productIds = [
  'chatgpt-plus', 'chatgpt-plus-recharge', 'chatgpt-pro-5x', 'chatgpt-pro-20x',
  'chatgpt-pro-5x-account', 'chatgpt-pro-20x-account',
  'gemini-pro-account', 'gemini-ultra-5x-account', 'gemini-ultra-20x-account', 'openai-phone-verification'
]

const geminiPaths = {
  'gemini-pro-account': '/products/gemini-pro-year',
  'gemini-ultra-5x-account': '/products/gemini-ultra-5x',
  'gemini-ultra-20x-account': '/products/gemini-ultra'
}

afterEach(async () => {
  localStorage.setItem('sub2api_locale', 'zh')
  await initLocale()
  localStorage.removeItem('sub2api_locale')
})

describe('Procurement product catalog', () => {
  it('keeps exact product keys, order and the single legacy tag on the public detail pages', () => {
    expect(products.map(item => item.id)).toEqual(productIds)
    expect(products.map(item => item.kind)).toEqual([
      'account', 'recharge', 'recharge', 'recharge', 'account', 'account', 'gemini', 'gemini', 'gemini', 'phone'
    ])
    for (const [i, item] of products.entries()) {
      if (item.kind === 'gemini') {
        const url = new URL(productUrl(item.id))
        expect(url.origin).toBe('https://priceai.cc')
        expect(url.pathname).toBe(geminiPaths[item.id])
        expect([...url.searchParams.entries()]).toEqual([['q', '成品']])
      } else {
        expect(productUrl(item.id)).toBe('https://priceai.cc/products/' + productIds[i] + (i === 0 ? '?tags=account_unverified' : ''))
      }
    }
    expect(findProduct('unknown')).toBeUndefined()
    expect(findProduct(['chatgpt-plus'])).toBeUndefined()
  })

  it.each(['zh', 'en'])('uses distinct %s labels in market controls and activity summaries', async lang => {
    localStorage.setItem('sub2api_locale', lang)
    await initLocale()
    const labels = products.map(item => t(item.label))
    expect(new Set(labels).size).toBe(10)
    expect(labels.slice(6, 9)).toEqual(lang === 'zh'
      ? ['Gemini Pro 成品', 'Gemini 5× 成品', 'Gemini 20× 成品']
      : ['Gemini Pro account', 'Gemini 5× account', 'Gemini 20× account'])
    expect(labels[2]).toBe(lang === 'zh' ? 'Pro 100 代充' : 'Pro 100 top-up')
    expect(labels[5]).toBe(lang === 'zh' ? 'Pro 200 成品' : 'Pro 200 account')
    for (const [i, source] of productIds.entries()) {
      const label = displayValue('source', source)
      expect(label).toContain(labels[i])
      expect(label).not.toContain('procurement.')
      expect(summary({ id: 1, occurred_at: '', trace_id: '', scope: 'market',
        step: 'market_offers', outcome: 'ok', reason: '', info: { source } })).toBe(label)
    }
    expect(displayValue('source', 'other')).toBe('其他')
  })
})
