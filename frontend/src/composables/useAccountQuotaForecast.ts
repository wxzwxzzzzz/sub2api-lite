import { useEventListener } from '@vueuse/core'
import { computed, onScopeDispose, shallowRef, watch } from 'vue'
import { adminAPI } from '@/api/admin'
import type { AccountForecast } from '@/api/poolScheduling'
import type { AccountForecastRead } from '@/utils/accountQuotaForecast'

const batchSize = 100

type Targets = ReadonlyMap<number, string>
type Selections = ReadonlyMap<number, symbol>
interface VisibleAccount {
  identity: string
  manual?: symbol
}
interface ForecastPage {
  key: string
  targets: Map<number, VisibleAccount>
  latest: Map<number, symbol>
  requests: Map<AbortController, Selections>
  denied: boolean
}

// An initial page load can be in flight when a manual quota check succeeds.
// Each requested ID has a generation so a late page batch can still populate
// its other cards without overwriting the newly refreshed one.
export function useAccountQuotaForecast(visibleAccounts: () => { id: number; identity: string }[]) {
  const visible = shallowRef(!document.hidden)
  useEventListener(document, 'visibilitychange', () => { visible.value = !document.hidden })

  const forecasts = shallowRef<ReadonlyMap<number, AccountForecastRead>>(new Map())
  let page: ForecastPage | undefined
  const active = (target: ForecastPage) => page === target && !document.hidden && !target.denied
  const isLatest = (target: ForecastPage, id: number, stamp: symbol) => target.latest.get(id) === stamp
  const selected = (target: ForecastPage, selections: Selections) =>
    [...selections.keys()].filter(id => isLatest(target, id, selections.get(id)!))

  function stopRequests(target: ForecastPage) {
    for (const request of target.requests.keys()) request.abort()
    target.requests.clear()
  }

  function publish(target: ForecastPage, selections: Selections, read: (id: number) => AccountForecastRead) {
    if (!active(target)) return
    const next = new Map(forecasts.value)
    for (const id of selected(target, selections)) next.set(id, read(id))
    forecasts.value = next
  }

  async function readBatches(target: ForecastPage, selections: Selections, request: AbortController) {
    const ids = [...selections.keys()]
    const current = () => active(target) && !request.signal.aborted
    for (let start = 0; start < ids.length && current(); start += batchSize) {
      const stamps = new Map(ids.slice(start, start + batchSize).map(id => [id, selections.get(id)!]))
      const batch = selected(target, stamps)
      if (!batch.length) continue
      try {
        const data = await adminAPI.accounts.getQuotaForecast(batch, request.signal)
        if (!current()) return
        if (data?.items !== null && !Array.isArray(data?.items)) throw new Error('Invalid quota forecast response')
        const allowed = new Set(batch)
        const byId = new Map<number, AccountForecast>()
        for (const item of data.items ?? []) {
          if (item && allowed.has(item.account_id) && !byId.has(item.account_id)) byId.set(item.account_id, item)
        }
        const receivedAt = Date.now()
        publish(target, stamps, id => {
          const item = byId.get(id)
          return item ? { kind: 'ready', item, receivedAt } : { kind: 'missing' }
        })
      } catch (error) {
        if (!current()) return
        if (!selected(target, stamps).length) continue
        const status = typeof error === 'object' && error && 'status' in error ? error.status : null
        if (status === 401 || status === 403) {
          target.denied = true
          stopRequests(target)
          forecasts.value = new Map([...target.targets.keys()].map(id => [id, { kind: 'unavailable' }]))
          return
        }
        if (status === 404 || status === 429) {
          const remaining = new Map(ids.slice(start).map(id => [id, selections.get(id)!]))
          publish(target, remaining, () => ({ kind: 'unavailable' }))
          return
        }
        publish(target, stamps, () => ({ kind: 'unavailable' }))
      }
    }
  }

  function update(target: ForecastPage, ids: number[], read: 'loading' | 'unavailable') {
    if (!active(target) || !ids.length) return
    const selections = new Map(ids.map(id => [id, Symbol()]))
    for (const [id, stamp] of selections) target.latest.set(id, stamp)
    for (const [request, pending] of target.requests) {
      if (!selected(target, pending).length) request.abort()
    }
    publish(target, selections, () => ({ kind: read }))
    if (read !== 'loading') return
    const request = new AbortController()
    target.requests.set(request, selections)
    void readBatches(target, selections, request).finally(() => target.requests.delete(request))
  }

  const targets = computed<Targets>(() => {
    if (!visible.value) return new Map()
    return new Map(visibleAccounts().filter(({ id }) => Number.isSafeInteger(id) && id > 0)
      .sort((a, b) => a.id - b.id).map(({ id, identity }) => [id, identity]))
  })

  watch(targets, next => {
    const key = [...next.keys()].join(',')
    if (page?.key === key) {
      const changed = []
      for (const [id, identity] of next) {
        if (page.targets.get(id)?.identity === identity) continue
        page.targets.set(id, { identity })
        changed.push(id)
      }
      update(page, changed, 'loading')
      return
    }

    if (page) stopRequests(page)
    page = undefined
    forecasts.value = new Map()
    if (!key) return
    page = { key, targets: new Map([...next].map(([id, identity]) => [id, { identity }])),
      latest: new Map(), requests: new Map(), denied: false }
    update(page, [...next.keys()], 'loading')
  }, { immediate: true, flush: 'sync' })

  onScopeDispose(() => {
    if (page) stopRequests(page)
    page = undefined
    forecasts.value = new Map()
  })

  // Call when starting the existing user-initiated quota check. Its eventual
  // completion only belongs to this page visit and these account identities.
  function trackManualRefresh(ids: readonly number[]) {
    const target = page
    const mark = Symbol()
    const tracked = new Map<number, VisibleAccount>()
    for (const id of ids) {
      const account = target?.targets.get(id)
      if (!account) continue
      account.manual = mark
      tracked.set(id, account)
    }
    const isCurrent = (id: number) => {
      const account = tracked.get(id)
      return !!target && !!account && active(target) && target.targets.get(id) === account && account.manual === mark
    }
    const settle = (results: ReadonlyMap<number, boolean>) => {
      if (!target || !active(target)) return
      const succeeded: number[] = []
      const failed: number[] = []
      for (const [id, success] of results) {
        if (!isCurrent(id)) continue
        delete tracked.get(id)!.manual
        const updates = success ? succeeded : failed
        updates.push(id)
      }
      update(target, failed, 'unavailable')
      update(target, succeeded, 'loading')
    }
    return { settle, acceptsUsage: (id: number) => !tracked.has(id) || isCurrent(id) }
  }

  return { forecasts: computed(() => forecasts.value), trackManualRefresh }
}
