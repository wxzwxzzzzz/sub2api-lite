import type { MerchantNameHistory, ProcurementOffer } from '@/api/workspace'
import { nameMatcher } from '@/utils/nameSearch'
import { sanitizeUrl } from '@/utils/url'
import { merchantHomepage, merchantNames, type ShopProfile } from '@/utils/merchant'

export function availability(offer: ProcurementOffer) {
  if (offer.stockCount === 0 || offer.status === 'out_of_stock' || offer.effectiveStatus === 'sold_out' ||
    (offer.stockCount != null && offer.stockCount > 0 && offer.stockCount < (offer.minOrderQuantity ?? 1))) {
    return 'outOfStock'
  }
  if (offer.effectiveStatus ? offer.effectiveStatus === 'available' : ['in_stock', 'low_stock'].includes(offer.status)) {
    return 'inStock'
  }
  return 'unknown'
}

function compareOffers(a: ProcurementOffer, b: ProcurementOffer) {
  const priority = { inStock: 0, unknown: 1, outOfStock: 2 }
  return priority[availability(a)] - priority[availability(b)]
    || (a.price ?? Infinity) - (b.price ?? Infinity)
}

export type ShopOffer = ProcurementOffer & { merchant?: ShopProfile }

interface Merchant {
  id: string
  name: string
  currentName: string
  previousNames: string[]
  url: string
  profile: ShopProfile
  offers: ShopOffer[]
}

export function groupMerchants(offers: ProcurementOffer[], search = '', names?: ReadonlyMap<string, MerchantNameHistory>) {
  const matches = nameMatcher(search)
  const groups = new Map<string, Merchant>()
  for (const offer of offers) {
    // Titles and display names can be identical across independent shops.
    const id = offer.sourceId || 'offer:' + offer.id
    let merchant = groups.get(id)
    if (!merchant) {
      const history = names?.get(offer.sourceId)
      const displayed = offer.sourceStoreName.trim()
      // A cached listing can predate the most recent observation on another page.
      const currentName = displayed && !history?.names.includes(displayed)
        ? displayed
        : history?.current || offer.sourceName.trim() || offer.sourceId
      const profile = { sourceId: offer.sourceId, names: history?.names ?? [currentName], current: currentName,
        shopUrl: merchantHomepage({ shopUrl: history?.shopUrl }, offer.url) }
      merchant = { id, ...merchantNames(profile), profile, url: '', offers: [] }
      groups.set(id, merchant)
    }
    merchant.profile.shopUrl ||= merchantHomepage({ shopUrl: offer.shopUrl }, offer.url)
    merchant.offers.push({ ...offer, merchant: merchant.profile, sourceStoreName: merchant.currentName, url: sanitizeUrl(offer.url) })
  }
  const visible = [...groups.values()].filter(shop => matches(shop.name, shop.currentName, ...shop.previousNames))
  for (const merchant of visible) {
    merchant.url = merchantHomepage(merchant.profile)
    merchant.offers.sort(compareOffers)
  }
  return visible.sort((a, b) => compareOffers(a.offers[0], b.offers[0]))
}

const quoteFormat = new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 3 })
export function formatQuote(price: number | null | undefined, currency = 'CNY') {
  if (price == null) return '—'
  return (currency === 'CNY' ? '¥' : currency + ' ') + quoteFormat.format(price)
}
