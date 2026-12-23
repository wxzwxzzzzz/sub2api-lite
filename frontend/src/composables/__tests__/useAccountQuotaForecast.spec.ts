import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, shallowRef, type ShallowRef } from 'vue'
import type { AccountForecast } from '@/api/poolScheduling'
import { useAccountQuotaForecast } from '../useAccountQuotaForecast'

const getQuotaForecast = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { getQuotaForecast } } }))
enableAutoUnmount(afterEach)

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(next => { resolve = next })
  return { promise, resolve }
}

const item = (id: number, used = 72): AccountForecast => ({
  account_id: id, week_used_pct: used, daily_used_pct: null, projected_week_pct: null,
  projected_month_pct: null, exhaust_at: null, reset_at: null, samples: 1
})

function setup(ids: ShallowRef<number[]>) {
  let forecasts!: ReturnType<typeof useAccountQuotaForecast>
  const view = mount(defineComponent({
    setup() {
      forecasts = useAccountQuotaForecast(() => ids.value.map(id => ({ id, identity: '' })))
      return () => h('div')
    }
  }))
  return { view, reads: () => forecasts.forecasts.value, startManual: (...ids: number[]) => forecasts.trackManualRefresh(ids) }
}

afterEach(() => {
  vi.restoreAllMocks()
  getQuotaForecast.mockReset()
})

describe('visible-account quota forecast', () => {
  it('serializes bounded unique batches and only accepts the requested IDs', async () => {
    const first = deferred<{ items: AccountForecast[] }>()
    getQuotaForecast.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ items: [item(101, 4), null, item(500)] })
    const ids = shallowRef([...Array.from({ length: 102 }, (_, i) => i + 1), 5, 102, 1.5, -1, 0, NaN])
    const { reads } = setup(ids)

    expect(getQuotaForecast).toHaveBeenCalledTimes(1)
    expect(getQuotaForecast.mock.calls[0][0]).toEqual(Array.from({ length: 100 }, (_, i) => i + 1))
    expect(reads().size).toBe(102)
    first.resolve({ items: [item(101, 99), item(1), item(1, 8)] })
    await flushPromises()
    expect(getQuotaForecast.mock.calls[1][0]).toEqual([101, 102])
    expect(reads().get(1)).toMatchObject({ kind: 'ready', item: { week_used_pct: 72 } })
    expect(reads().get(101)).toMatchObject({ kind: 'ready', item: { week_used_pct: 4 } })
    expect(reads().get(102)).toEqual({ kind: 'missing' })
    expect(reads().has(500)).toBe(false)

    ids.value = ids.value.slice().reverse()
    await flushPromises()
    expect(getQuotaForecast).toHaveBeenCalledTimes(2)
  })

  it('aborts obsolete pages and same-ID reloads even if a response still arrives', async () => {
    const old = deferred<{ items: AccountForecast[] }>()
    const pending = deferred<{ items: AccountForecast[] }>()
    getQuotaForecast.mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(pending.promise)
      .mockResolvedValueOnce({ items: [item(2, 12)] })
    const ids = shallowRef([1])
    const { reads } = setup(ids)
    ids.value = [2]
    ids.value = []
    expect(reads().size).toBe(0)
    ids.value = [2]
    await flushPromises()
    const [one, two, three] = getQuotaForecast.mock.calls.map(([, signal]) => signal)
    expect([one.aborted, two.aborted, three.aborted]).toEqual([true, true, false])
    pending.resolve({ items: [item(2, 99)] })
    old.resolve({ items: [item(1, 99)] })
    await flushPromises()
    expect([...reads().keys()]).toEqual([2])
    expect(reads().get(2)).toMatchObject({ kind: 'ready', item: { week_used_pct: 12 } })
  })

  it('stops while hidden, reloads once on return, and cancels on unmount', async () => {
    let hidden = false
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden)
    const pending = deferred<{ items: AccountForecast[] }>()
    const last = deferred<{ items: AccountForecast[] }>()
    getQuotaForecast.mockReturnValueOnce(pending.promise).mockReturnValueOnce(last.promise)
    const ids = shallowRef([1])
    const { reads, view } = setup(ids)
    await flushPromises()
    hidden = true
    document.dispatchEvent(new Event('visibilitychange'))
    expect(getQuotaForecast.mock.calls[0][1].aborted).toBe(true)
    expect(reads().size).toBe(0)
    ids.value = [3]
    pending.resolve({ items: [item(1)] })
    await flushPromises()
    expect(getQuotaForecast).toHaveBeenCalledTimes(1)
    hidden = false
    document.dispatchEvent(new Event('visibilitychange'))
    expect(getQuotaForecast.mock.calls[1][0]).toEqual([3])
    view.unmount()
    expect(getQuotaForecast.mock.calls[1][1].aborted).toBe(true)
    last.resolve({ items: [item(3)] })
    await flushPromises()
    expect(reads().size).toBe(0)
  })

  it('marks malformed or failed batches without exposing data from them', async () => {
    getQuotaForecast.mockResolvedValueOnce({ bad: { items: [item(1)] } })
      .mockRejectedValueOnce({ status: 503 })
      .mockResolvedValueOnce({ items: null })
    const ids = shallowRef(Array.from({ length: 201 }, (_, i) => i + 1))
    const { reads } = setup(ids)
    await flushPromises()
    expect(reads().get(1)).toEqual({ kind: 'unavailable' })
    expect(reads().get(101)).toEqual({ kind: 'unavailable' })
    expect(reads().get(201)).toEqual({ kind: 'missing' })
  })

  it('merges late page results for other cards without overwriting a manual result', async () => {
    const initial = deferred<{ items: AccountForecast[] }>()
    getQuotaForecast.mockReturnValueOnce(initial.promise).mockResolvedValueOnce({ items: [item(1, 83)] })
    const { reads, startManual } = setup(shallowRef([1, 2]))
    startManual(1).settle(new Map([[1, true]]))
    expect(reads().get(1)).toEqual({ kind: 'loading' })
    await flushPromises()
    initial.resolve({ items: [item(1, 31), item(2, 52)] })
    await flushPromises()
    expect(getQuotaForecast.mock.calls.map(([ids]) => ids)).toEqual([[1, 2], [1]])
    expect(reads().get(1)).toMatchObject({ kind: 'ready', item: { week_used_pct: 83 } })
    expect(reads().get(2)).toMatchObject({ kind: 'ready', item: { week_used_pct: 52 } })
  })

  it('ignores a replaced identity and cancels an old manual read for the same card', async () => {
    const replacementRead = deferred<{ items: AccountForecast[] }>()
    const stale = deferred<{ items: AccountForecast[] }>()
    getQuotaForecast.mockResolvedValueOnce({ items: [item(1, 32)] }).mockReturnValueOnce(replacementRead.promise)
      .mockReturnValueOnce(stale.promise).mockRejectedValueOnce({ status: 503 })
    let lifecycle!: ReturnType<typeof useAccountQuotaForecast>
    const identity = shallowRef('fixture-one')
    mount(defineComponent({
      setup() {
        lifecycle = useAccountQuotaForecast(() => [{ id: 1, identity: identity.value }])
        return () => h('div')
      }
    }))
    await flushPromises()
    const old = lifecycle.trackManualRefresh([1])
    identity.value = 'fixture-two'
    expect(lifecycle.forecasts.value.get(1)).toEqual({ kind: 'loading' })
    old.settle(new Map([[1, true]]))
    expect(getQuotaForecast).toHaveBeenCalledTimes(2)
    replacementRead.resolve({ items: [item(1, 23)] })
    await flushPromises()

    lifecycle.trackManualRefresh([1]).settle(new Map([[1, true]]))
    lifecycle.trackManualRefresh([1]).settle(new Map([[1, true]]))
    expect(getQuotaForecast.mock.calls[2][1].aborted).toBe(true)
    await flushPromises()
    stale.resolve({ items: [item(1, 98)] })
    await flushPromises()
    expect(lifecycle.forecasts.value.get(1)).toEqual({ kind: 'unavailable' })
  })

  it('clears earlier batches and stops on access denial', async () => {
    getQuotaForecast.mockResolvedValueOnce({ items: [item(1)] }).mockRejectedValueOnce({ status: 403 })
    const { reads } = setup(shallowRef(Array.from({ length: 201 }, (_, i) => i + 1)))
    await flushPromises()
    expect(getQuotaForecast).toHaveBeenCalledTimes(2)
    expect([...reads().values()].every(value => value.kind === 'unavailable')).toBe(true)
  })
})
