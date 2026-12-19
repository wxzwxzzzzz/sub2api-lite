import type { Books, Order, Product, Stock } from '@/api/purchaseBook'
import type { OverviewRows } from '@/api/admin/accountAudio'
import { inventoryJobs } from './inventory'
import { jobIssue } from '@/utils/accountOverview'
import { nameMatcher } from '@/utils/nameSearch'
import { merchantTerms } from '@/utils/merchant'

const day7 = (at: string) => Date.parse(at) + 7 * 86400000
const key = (v: Order | Stock) => v.merchant_id + '-' + v.currency
const at = (s: Stock) => Date.parse(s.used_at)
function group<T, K>(values: T[], by: (v: T) => K) {
  const map = new Map<K, T[]>()
  for (const value of values) {
    const k = by(value)
    if (!map.has(k)) map.set(k, [])
    map.get(k)!.push(value)
  }
  return map
}

function purchased(o: Order) {
  return (o.paid_at || o.status === 'recorded') && o.paid != null && o.status !== 'cancelled'
}

function sourceIndex(b: Books) {
  return { jobs: inventoryJobs(b).byUnit, owners: new Map(b.accounts.map(a => [a.id, a])) }
}

export function sourceCounts(b: Books, units: Stock[], { jobs, owners } = sourceIndex(b)) {
  const degraded = new Set<number>(), removed = new Set<number>()
  const banned = new Set<number>(), verification = new Set<number>()
  for (const s of units) {
    if (s.product !== 'account') continue
    const id = s.account_id || -s.id
    const history = b.source_history?.[s.id]
    const job = jobs.get(s.id)?.[0]
    // A login can be in progress while the account still requires verification.
    const issue = job && jobIssue(job)
    if (issue === 'banned' || history?.upstream_at) banned.add(id)
    else if (issue === 'verification' && !s.void_at && !owners.get(id)?.upstream_at) verification.add(id)
    if (history?.degraded_at) degraded.add(id)
    if (history?.removed_at) removed.add(id)
  }
  const dead = new Set([...degraded, ...verification, ...banned]).size
  return { degraded: degraded.size, removed: removed.size, banned: banned.size, verification: verification.size, dead }
}

function marketId(b: Books, order: Order) {
  const merchant = b.merchants?.[order.merchant_id]
  if (order.platform === 'manual' || merchant?.platform === 'manual') return ''
  return merchant?.sourceId || order.external_id
}

export function offerSummaries(b: Books, product: Product) {
  const shops = group(b.orders.filter(o => o.product === product && o.platform !== 'manual' && purchased(o)),
    o => marketId(b, o))
  const stock = group(b.stock, s => s.order_id)
  const index = sourceIndex(b)
  return new Map([...shops].map(([id, orders]) => {
    const units = orders.flatMap(o => stock.get(o.id) ?? [])
    return [id, {
      purchased: orders.reduce((n, o) => n + o.quantity, 0),
      consumed: orders.reduce((n, o) => n + o.used, 0),
      ...sourceCounts(b, units, index)
    }]
  }))
}

export function phoneCosts(b: Books) {
  const allocated = new Map<number, number>()
  const unassigned = new Map<string, { amount: number; units: Stock[] }>()
  for (const phone of b.stock) {
    if (phone.product !== 'phone' || !phone.used_at) continue
    const target = b.phone_attribution?.[phone.id]?.target_unit
    if (target) allocated.set(target, (allocated.get(target) ?? 0) + phone.cost)
    else {
      const row = unassigned.get(phone.currency) ?? { amount: 0, units: [] }
      row.amount += phone.cost
      row.units.push(phone)
      unassigned.set(phone.currency, row)
    }
  }
  // The priced stock view includes historical charges and live consumption.
  for (const account of b.stock) {
    if (account.product === 'account' && account.phone_cost != null) allocated.set(account.id, account.phone_cost)
  }
  return { allocated, unassigned }
}

export function merchantQuality(b: Books, search: string, live?: OverviewRows, now = Date.now(), phone = phoneCosts(b).allocated) {
  const orders = b.orders.filter(o => o.product === 'account' && purchased(o))
  const byOrder = new Map(orders.map(o => [o.id, o]))
  const accountUnits = b.stock.filter(s => s.product === 'account' && byOrder.has(s.order_id))
  const stocks = group(accountUnits, key)
  const index = sourceIndex(b)
  const match = nameMatcher(search)
  return [...group(orders, key)].filter(([, batches]) =>
    batches.some(o => match(...merchantTerms(o.shop, b.merchants?.[o.merchant_id])))
  ).map(([k, batches]) => {
    const base = batches[0]
    const units = stocks.get(k) ?? []
    const history = sourceCounts(b, units, index)
    const ids = new Set(units.flatMap(s => s.account_id ? [s.account_id] : []))
    const accounts = [...ids].flatMap(id => index.owners.get(id) ?? [])
    const paid = batches.reduce((sum, o) => sum + (o.paid ?? 0), 0)
    const accountUnits = batches.reduce((sum, o) => sum + o.quantity, 0)
    const cost = paid + units.reduce((sum, s) => sum + (phone.get(s.id) ?? 0), 0)
    const mature = units.filter(s => day7(s.paid_at) <= now)
    let activated = 0, stored = 0, undelivered = 0, inactive = 0
    for (const item of mature) {
      const cutoff = day7(item.paid_at)
      if (at(item) <= cutoff) activated++
      else if (Date.parse(item.void_at) <= cutoff || Date.parse(item.expires_at) <= cutoff) inactive++
      else if (Date.parse(item.delivered_at) <= cutoff) stored++
      else undelivered++
    }
    const enabled = units.filter(s => s.used_at && s.account_id).sort((a, b) => at(a) - at(b) || a.id - b.id)
    const week = [...group(enabled, s => s.account_id!)].filter(([, items]) => day7(items[0].used_at) <= now)
      .map(([id, items]) => {
        const s = items[0]
        const paid = items.reduce((sum, item) => sum + item.cost, 0)
        const service = items.reduce((sum, item) => sum + (phone.get(item.id) ?? 0), 0)
        return { id, owner: index.owners.get(id), unit: s, paid, service, cost: paid + service,
          verdict: b.week[s.id] ?? 'pending', evidence: b.week_details?.[s.id] }
      })
    return {
      key: k, id: base.merchant_id, currency: base.currency, shop: base.shop, cost, week, paid, accountUnits, orders: batches.length,
      sourceId: marketId(b, base),
      deadRate: accountUnits ? history.dead / accountUnits : 0,
      weekCost: week.reduce((n, s) => n + s.cost, 0),
      healthy: week.filter(s => s.verdict === 'healthy').length,
      abnormal: week.filter(s => s.verdict === 'abnormal').length,
      pending: week.filter(s => s.verdict === 'pending').length,
      mature: mature.length, activated, stored, undelivered, inactive,
      storedNow: units.filter(s => ['ready', 'reserved'].includes(s.state)).length,
      available: live ? accounts.filter(a => live[a.id]?.category === 'available' &&
        enabled.some(s => s.account_id === a.id && !s.void_at)).length : '—',
      ...history
    }
  })
}
