export const products = [
  { id: 'chatgpt-plus', label: 'procurement.category', kind: 'account' },
  { id: 'chatgpt-plus-recharge', label: 'procurement.plusRecharge', kind: 'recharge' },
  { id: 'chatgpt-pro-5x', label: 'procurement.pro100Recharge', kind: 'recharge' },
  { id: 'chatgpt-pro-20x', label: 'procurement.pro200Recharge', kind: 'recharge' },
  { id: 'chatgpt-pro-5x-account', label: 'procurement.pro100Account', kind: 'account' },
  { id: 'chatgpt-pro-20x-account', label: 'procurement.pro200Account', kind: 'account' },
  { id: 'gemini-pro-account', label: 'procurement.geminiPro', kind: 'gemini', slug: 'gemini-pro-year' },
  { id: 'gemini-ultra-5x-account', label: 'procurement.gemini5', kind: 'gemini', slug: 'gemini-ultra-5x' },
  { id: 'gemini-ultra-20x-account', label: 'procurement.gemini20', kind: 'gemini', slug: 'gemini-ultra' },
  { id: 'openai-phone-verification', label: 'procurement.phone', kind: 'phone' }
] as const

export type ProcurementProduct = typeof products[number]['id']

export function findProduct(value: unknown) {
  return products.find(item => item.id === value)
}

export function productUrl(id: ProcurementProduct) {
  // The collector filter belongs to the server's offers API, not the public product link.
  const product = findProduct(id)
  if (product?.kind === 'gemini') {
    const page = new URL('https://priceai.cc/products/' + product.slug)
    page.searchParams.set('q', '成品')
    return page.toString()
  }
  const url = 'https://priceai.cc/products/' + id
  return id === 'chatgpt-plus' ? url + '?tags=account_unverified' : url
}
