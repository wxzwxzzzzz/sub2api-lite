import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import DegradationAnalysis from '../DegradationAnalysis.vue'
import { accountRows, automaticPause, elapsed, type Change, type History } from '../degradationHistory'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/client', () => ({ apiClient: { get } }))
vi.mock('@/components/account/AccountReview.vue', () => ({
  default: { props: ['account', 'event'], template: '<span data-test="event">{{event}}</span>' }
}))
const row = { id: 33, source: 'automatic_check', account_id: 6, name: '样本账号', shop: '甲店', merchant_id: 8,
  prior_verdict: 'healthy', observed_at: '2026-12-17T06:15:11Z', verdict: 'healthy', coverage: 'paired',
  peak: 4, starts: 5, five_rate: 1.8, seven_rate: null, interval_minutes: '2', model: 'test', age_hours: 23 }
const first = { data: { rows: [row], uncertain: 4, truncated: true } }

const base: Change = {
  id: 11, kind: 'check', result: 'degraded', previous: null, source: 'manual_check',
  observed_at: '2026-12-17T04:00:00Z', recovered_at: null, merchant_id: 8, shop: '甲店', order_id: 4
}
const recovered: Change = { ...base, id: 12, previous: 'degraded', result: 'healthy', observed_at: '2026-12-17T05:00:00Z' }
const again: Change = { ...base, id: 13, previous: 'healthy', source: 'automatic_check',
  observed_at: '2026-12-17T05:28:43Z', recovered_at: recovered.observed_at }
const pause: Change = { ...again, id: 14, kind: 'schedule', previous: 'enabled', recovered_at: null }
const history: History = {
  from: '2026-12-17T05:01:00Z', until: '2026-12-17T06:00:00Z', historical: false, checked: 4, uncertain: 1,
  accounts: [
    { id: 7, name: '再次降智账号', removed_at: null, schedulable: false, disable_reason: 'degraded',
      events: [recovered, again, pause], last_check: again },
    { id: 8, name: '仍暂停账号', removed_at: null, schedulable: false, disable_reason: 'degraded',
      events: [base, { ...recovered, observed_at: '2026-12-17T05:30:00Z' }], last_check: recovered }
  ]
}

async function showDetails() {
  const w = mount(DegradationAnalysis)
  await flushPromises()
  await w.findAll('button').find(b => b.text() === '检测明细')!.trigger('click')
  await flushPromises()
  return w
}

describe('降智与正常时段对照', () => {
  beforeEach(() => {
    get.mockReset()
    get.mockResolvedValueOnce({ data: { accounts: [], orders: [{ id: 4, product: 'account', shop: '甲店', merchant_id: 8 }],
      merchants: { 8: { platform: '16688', sourceId: '16688-s123', names: ['甲店', '新店'], current: '新店' } }
    } }).mockResolvedValueOnce({ data: history }).mockResolvedValueOnce(first)
  })
  afterEach(() => window.history.replaceState({}, '', '/'))
  it('先展示账号变化，能区分复测、暂停和恢复后的再次检出', async () => {
    const w = mount(DegradationAnalysis)
    await flushPromises()
    expect(get.mock.calls[1][1].params.view).toBe('accounts')
    expect(get).toHaveBeenCalledTimes(2)
    expect(w.findAll('tbody')).toHaveLength(2)
    expect(w.text()).toContain('恢复 28 分钟后再检出')
    expect(w.text()).toContain('已恢复 30 分钟')
    expect(w.findAll('tbody')[1].text()).toContain('降智暂停')
    expect(w.text()).not.toContain('负载与分组对比')
    await w.findAll('button').find(b => b.text().startsWith('自动暂停'))!.trigger('click')
    expect(w.findAll('tbody')).toHaveLength(1)
    await w.get('tbody button[aria-expanded]').trigger('click')
    expect(w.text()).toContain('所选时段前')
    expect(w.text()).toContain('自动暂停调度')
    await w.findAll('button').find(b => b.text() === '回看此时')!.trigger('click')
    expect(w.get('[data-test=event]').text()).toBe('13')
    w.unmount()
  })

  it('再次降智后又恢复，筛选再次降智时优先显示上一次维持时长', async () => {
    get.mockReset()
    const healthy = { ...recovered, id: 15, observed_at: '2026-12-17T05:42:00Z' }
    const account = { ...history.accounts[0], events: [recovered, again, pause, healthy], last_check: healthy }
    get.mockResolvedValueOnce({ data: { orders: [] } }).mockResolvedValueOnce({ data: { ...history, accounts: [account] } })
    const w = mount(DegradationAnalysis)
    await flushPromises()
    expect(w.get('tbody').text()).toContain('已恢复 18 分钟')
    await w.findAll('button').find(b => b.text().startsWith('恢复后再降智'))!.trigger('click')
    expect(w.get('tbody').text()).toContain('已恢复')
    expect(w.get('tbody').text()).toContain('恢复 28 分钟后再检出')
    w.unmount()
  })

  it('自动暂停必须是检测引起的启用转暂停，手动暂停改分类不重复计算', () => {
    expect(automaticPause(pause)).toBe(true)
    expect(automaticPause({ ...pause, source: 'manual_check' })).toBe(true)
    expect(automaticPause({ ...pause, previous: 'manual' })).toBe(false)
    expect(automaticPause({ ...pause, source: 'local' })).toBe(false)
    const [removed] = accountRows({ ...history, accounts: [{ ...history.accounts[0], removed_at: again.observed_at }] })
    expect(removed.degraded).toBe(false)
    expect(removed.status).toBe('已移除')
    const [unsure] = accountRows({ ...history, accounts: [{ ...history.accounts[0], last_check: { ...again, result: 'inconclusive' } }] })
    expect(unsure.status).toBe('复测待确认')
    expect(unsure.recovered).toBe(false)
    expect(elapsed('2026-12-19T23:59:55Z', '2026-12-20T00:00:13Z')).toBe('18 秒')
  })

  it('商家入口带入来源，打开正常样本时使用所选检测编号', async () => {
    window.history.replaceState({}, '', '/degradation?merchant=8')
    const w = await showDetails()
    expect(get.mock.calls[1][1].params.merchant).toBe(8)
    expect(w.get('option[value="8"]').text()).toContain('甲店（新店）')
    expect(w.get('tbody a[href="https://www.16688.com.cn/shop/S123"]').text()).toBe('甲店（新店）')
    await w.get('tbody button').trigger('click')
    expect(w.get('[data-test="event"]').text()).toBe('33')
    w.unmount()
  })
  it('加载更早记录时合并分组，保留全时段无法确认数量', async () => {
    get.mockResolvedValueOnce({ data: { rows: [{ ...row, id: 31, verdict: 'degraded' }], uncertain: null, truncated: false } })
    const w = await showDetails()
    const more = w.findAll('button').find(b => b.text().includes('加载更早'))!
    await more.trigger('click')
    await flushPromises()
    expect(get.mock.calls[3][1].params.before).toBe(33)
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(w.text()).toContain('1 / 2 · 50.0%')
    expect(w.text()).toContain('1 次从正常转为降智，其中 1 次符合当前对比条件')
    expect(w.text()).toContain('无法确认 4 次')
    expect(w.text()).not.toContain('加载更早')
    w.unmount()
  })
  it('更早一页断网时保留当前明细，筛选已变化时禁止两批条件混入', async () => {
    get.mockRejectedValueOnce(new Error('断网'))
    const w = await showDetails()
    const more = w.findAll('button').find(b => b.text().includes('加载更早'))!
    await more.trigger('click')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toContain('断网')
    expect(w.findAll('tbody tr')).toHaveLength(1)
    get.mockResolvedValueOnce({ data: { rows: [], truncated: false, uncertain: 0 } })
    await w.get('select[aria-label="来源"]').setValue('-1')
    await flushPromises()
    expect(get.mock.calls.at(-1)?.[1].params.merchant).toBe(-1)
    expect(get.mock.calls.at(-1)?.[1].params.before).toBeUndefined()
    expect(w.findAll('tbody tr')).toHaveLength(0)
    w.unmount()
  })
})
