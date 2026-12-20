import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import OpsDiagnosticRequests, { type RequestView } from '../OpsDiagnosticRequests.vue'
import { opsBounds, readOpsPeriod } from '../../utils/opsPeriod'

const { list } = vi.hoisted(() => ({ list: vi.fn() }))
vi.mock('@/api/admin/ops', () => ({ opsAPI: { listRequestDetails: list } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
enableAutoUnmount(afterEach)
afterEach(() => list.mockReset())
const scope = { platform: 'openai', start_time: '2026-11-15T11:00:00Z', end_time: '2026-11-15T12:00:00Z' }
const all: RequestView = { title: '全部', kind: 'all' }
function render(view: RequestView = all) {
  return mount(OpsDiagnosticRequests, {
    props: { scope, view, p95: 4100 }, global: { stubs: { Pagination: true, Icon: true } }
  })
}

describe('ops diagnostic requests', () => {
  it('recalculates the rolling cutoff, caps today at the current time and preserves past custom bounds', () => {
    const time = new Date(2026, 10, 15, 13, 21)
    const today = readOpsPeriod('custom', 'today', '', '')
    expect(opsBounds(today, time)).toEqual({
      start_time: new Date(2026, 10, 15).toISOString(), end_time: time.toISOString()
    })
    const rolling = readOpsPeriod('1h', '', '', '')
    expect(opsBounds(rolling, time).start_time).toBe(new Date(time.getTime() - 3600000).toISOString())
    const last = readOpsPeriod('custom', '', scope.start_time, scope.end_time)
    expect(opsBounds(last, new Date('2026-12-01')).end_time).toBe('2026-11-15T12:00:00.000Z')
  })
  it('applies the P95 threshold, and retains account and time filters when changing pages', async () => {
    list.mockResolvedValue({ items: [], total: 23 })
    const view: RequestView = { kind: 'success', title: '慢请求', slow: true, sort: 'duration_desc', account: { id: 7, name: 'sample' } }
    const wrapper = render(view)
    await flushPromises()
    expect(wrapper.text()).toContain('4.10 s')
    wrapper.getComponent({ name: 'Pagination' }).vm.$emit('update:page', 2)
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({
      ...scope, kind: 'success', min_duration_ms: 4100, sort: 'duration_desc', account_id: 7, page: 2
    }), expect.objectContaining({ signal: expect.anything() }))
    await wrapper.setProps({ view: all })
    expect(list.mock.lastCall?.[0]).toMatchObject({ ...scope, page: 1, kind: 'all', account_id: undefined })
  })
  it('ignores stale responses and opens the final failure row', async () => {
    let finish!: (value: unknown) => void
    list.mockReturnValueOnce(new Promise(done => { finish = done }))
    const wrapper = render()
    const signal = list.mock.calls[0][1].signal
    list.mockResolvedValueOnce({ total: 1, items: [{ kind: 'error', created_at: scope.start_time, request_id: 'r', account_id: 7,
      account_name: 'current', error_id: 31, status_code: 502, duration_ms: 1900 }] })
    await wrapper.setProps({ view: { title: '失败', kind: 'error' } })
    await flushPromises()
    finish({ total: 1, items: [{ account_id: 7, account_name: 'old' }] })
    await flushPromises()
    expect(signal.aborted).toBe(true)
    expect(wrapper.text()).toContain('current')
    expect(wrapper.text()).toContain('1.90 s')
    expect(wrapper.text()).not.toContain('old')
    await wrapper.get('button[title="查看错误详情"]').trigger('click')
    expect(wrapper.emitted('error')).toEqual([[31]])
  })
})
