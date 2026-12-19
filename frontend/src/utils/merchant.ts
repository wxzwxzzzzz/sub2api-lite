import type { MerchantNameHistory, ProcurementMerchant } from '@/api/workspace'
import { sanitizeUrl } from './url'

export type ShopProfile = MerchantNameHistory & Partial<Pick<ProcurementMerchant, 'platform' | 'sourceId'>>

export function merchantNames(history?: MerchantNameHistory | null, currentName = history?.current ?? '') {
  const name = history?.names[0] || currentName
  const previousNames = history?.names.filter(n => n !== name && n !== currentName) ?? []
  return { name, currentName, previousNames }
}

export function merchantLabel(shop: string, history?: MerchantNameHistory | null) {
  const current = history?.current || shop
  const first = history?.names[0] || current
  return !current || first === current ? first : first + '（' + current + '）'
}

export function merchantTerms(shop: string, history?: MerchantNameHistory | null) {
  return history ? [shop, history.current, ...history.names] : [shop]
}

// The catalog's actual storefront can differ from the source ID. Use the
// historical platform path only for identifiers with a known shop format.
export function merchantHomepage(profile?: Pick<ShopProfile, 'shopUrl' | 'platform' | 'sourceId'> | null, productUrl = '') {
  if (!profile || profile.platform === 'manual' || profile.sourceId?.startsWith('unconfirmed-')) return ''
  const url = profile.shopUrl?.includes('\\') ? '' : sanitizeUrl(profile.shopUrl || '')
  if (url && url.split(/[?#]/)[0] !== sanitizeUrl(productUrl).split(/[?#]/)[0]) {
    const parsed = new URL(url)
    if (parsed.protocol === 'https:' && !parsed.username && !parsed.password &&
      !/^\/(?:goods|item)(?:\/|$)/i.test(parsed.pathname)) return url
  }
  const id = profile.sourceId || ''
  const shop = /^16688-([a-z0-9_-]+)$/.exec(id)?.[1]
  if (shop && (!profile.platform || profile.platform === '16688')) {
    return 'https://www.16688.com.cn/shop/' + (/^s\d+$/.test(shop) ? shop.toUpperCase() : shop)
  }
  const code = /^ldxp-([a-z0-9]{8})$/.exec(id)?.[1]
  return code && (!profile.platform || profile.platform === 'wzyp') ? 'https://wzyp.cn/shop/' + code.toUpperCase() : ''
}
