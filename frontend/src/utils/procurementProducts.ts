export const products = [
  { id: 'chatgpt-plus', label: 'procurement.category', kind: 'account' },
  { id: 'chatgpt-plus-recharge', label: 'procurement.plusRecharge', kind: 'recharge' },
  { id: 'chatgpt-pro-5x', label: 'procurement.pro100Recharge', kind: 'recharge' },
  { id: 'chatgpt-pro-20x', label: 'procurement.pro200Recharge', kind: 'recharge' },
  { id: 'chatgpt-pro-5x-account', label: 'procurement.pro100Account', kind: 'account' },
  { id: 'chatgpt-pro-20x-account', label: 'procurement.pro200Account', kind: 'account' },
  { id: 'openai-phone-verification', label: 'procurement.phone', kind: 'phone' }
] as const

export type ProcurementProduct = typeof products[number]['id']

export function findProduct(value: unknown) {
  return products.find(item => item.id === value)
}

export function productUrl(id: ProcurementProduct) {
  // The collector filter belongs to the server's offers API, not the public product link.
  const url = 'https://priceai.cc/products/' + id
  return id === 'chatgpt-plus' ? url + '?tags=account_unverified' : url
}
