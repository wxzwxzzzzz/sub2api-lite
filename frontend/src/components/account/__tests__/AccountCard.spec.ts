import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import AccountCard from '../AccountCard.vue'
import type { AccountForecast } from '@/api/poolScheduling'
import type { AccountListItem, AccountUsageInfo } from '@/types'
import type { AccountForecastRead } from '@/utils/accountQuotaForecast'

vi.mock('@/api/admin/accounts', () => ({ update: vi.fn(), refreshOpenAIQuota: vi.fn(), resetOpenAIQuota: vi.fn() }))
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value, formatCompactNumber: String }))
vi.mock('@/messages', () => ({ t: (key: string) => key }))

function mountCard() {
  return mount(AccountCard, {
    props: {
      account: { id: 42, name: 'Demo', platform: 'openai', type: 'oauth', priority: 7, status: 'active', schedulable: false } as AccountListItem,
      selected: false, pending: false, now: Date.now(), usageLoading: false,
      usage: { updated_at: '2026-12-17T10:41:56Z', five_hour: { utilization: 30 }, seven_day: { utilization_unknown: true } } as AccountUsageInfo
    },
    global: { stubs: { Icon: true } }
  })
}

describe('personal account card', () => {
  const forecastNow = Date.parse('2026-12-23T08:00:00Z')
  const weekReset = '2026-12-26T11:00:00Z'
  const exhaustion = '2026-12-24T12:05:00Z'
  const ready = (patch: Partial<AccountForecast> = {}, receivedAt = forecastNow): AccountForecastRead => ({
    kind: 'ready',
    receivedAt,
    item: {
      account_id: 42, week_used_pct: 72, daily_used_pct: 0, projected_week_pct: 150,
      projected_month_pct: 642, exhaust_at: exhaustion, reset_at: weekReset, samples: 9, ...patch
    }
  })

  it.each([
    ['plus', 'Plus'], ['prolite', 'Pro 100'], ['pro', 'Pro 200'], ['promax', 'Pro 500'],
    ['unmapped-tier', 'unmapped-tier'], ['unknown', 'Unknown'], [undefined, 'OAuth']
  ])('labels the saved OpenAI plan %s without guessing from quota', async (plan_type, label) => {
    const card = mountCard()
    await card.setProps({ account: { ...card.props('account'), credentials: { plan_type } }, forecast: ready() })
    expect(card.get('[data-testid="account-plan"]').text()).toBe(label)
  })

  it('keeps API Key, Spark, and another provider distinct from OpenAI subscriptions', async () => {
    const card = mountCard()
    const account = { ...card.props('account'), credentials: { plan_type: 'pro' } }
    const plan = () => card.get('[data-testid="account-plan"]').text()
    const forecast = () => card.get('[data-testid="weekly-forecast"]')
    await card.setProps({ account: { ...account, type: 'apikey' }, forecast: ready() })
    expect(plan()).toBe('API Key')
    expect(forecast().text()).toContain('weeklyForecast.unsupported')
    await card.setProps({ account: { ...account, parent_account_id: 12 } })
    expect(plan()).toBe('Spark')
    expect(forecast().text()).toContain('weeklyForecast.unsupported')
    await card.setProps({ account: { ...account, platform: 'gemini' } })
    expect(plan()).toBe('pro')
    expect(forecast().text()).toContain('weeklyForecast.unsupported')
    await card.setProps({ account: { ...account, extra: { codex_7d_window_minutes: 1440 } } })
    expect(forecast().text()).toContain('weeklyForecast.unsupported')
    expect(forecast().find('time').exists()).toBe(false)
  })

  it.each([false, true])('shows the server time in Beijing, retaining existing meters and actions (compact=%s)', async compact => {
    const card = mountCard()
    await card.setProps({ compact, forecast: ready(), now: forecastNow })
    const row = card.get('[data-testid="weekly-forecast"]')
    const predicted = row.get('summary time')
    expect(predicted.attributes('datetime')).toBe(exhaustion)
    expect(predicted.text()).toContain('20:05')
    expect(predicted.text()).toContain('weeklyForecast.beijing')
    expect(row.findAll('dd').map(cell => cell.text()).slice(0, 3)).toEqual(['0', '150', '642'])
    expect(row.get('dl time').attributes('datetime')).toBe(weekReset)
    expect(card.text()).toContain('5h')
    expect(card.text()).toContain('7d')
    expect(card.get('[data-testid="card-stats"]').text()).toBe('统计')
    await card.setProps({ accessPending: true })
    expect(card.find('[data-testid="weekly-forecast"]').exists()).toBe(false)
  })

  it('distinguishes loading, unsupported evidence, missing, sufficient, unforecastable, and exhausted states', async () => {
    const card = mountCard()
    const states: { forecast: AccountForecastRead | undefined; state: string }[] = [
      { forecast: { kind: 'loading' }, state: 'loading' },
      { forecast: { kind: 'unavailable' }, state: 'unavailable' },
      { forecast: undefined, state: 'missing' },
      { forecast: { kind: 'missing' }, state: 'missing' },
      { forecast: ready({ exhaust_at: null, projected_week_pct: null, projected_month_pct: null }), state: 'insufficient' },
      { forecast: ready({ exhaust_at: null, reset_at: null, week_used_pct: null, samples: 0 }), state: 'insufficient' },
      { forecast: ready({ exhaust_at: null, projected_week_pct: 12, projected_month_pct: 51 }), state: 'sufficient' },
      { forecast: ready({ exhaust_at: null }), state: 'noEstimate' },
      { forecast: ready({ week_used_pct: 100, exhaust_at: '2026-12-23T07:50:00Z' }), state: 'exhausted' }
    ]
    for (const { forecast, state } of states) {
      await card.setProps({ forecast, now: forecastNow })
      const row = card.get('[data-testid="weekly-forecast"]')
      expect(row.text()).toContain('weeklyForecast.' + state)
      expect(row.find('summary time').exists()).toBe(false)
    }
  })

  it('does not show a stale or invalid estimated time as already exhausted or as enough', async () => {
    const card = mountCard()
    for (const forecast of [
      ready({ exhaust_at: '2026-12-23T07:50:00Z' }), ready({ exhaust_at: weekReset }),
      ready({ exhaust_at: 'invalid' }), ready({ exhaust_at: '2026-12-24T12:05:00' }),
      ready({ reset_at: '2026-12-23T07:50:00Z' }), ready({ reset_at: '2026-12-26' }),
      ready({ exhaust_at: null, reset_at: null, week_used_pct: null, samples: 8 }),
      ready({}, forecastNow - 2 * 60 * 60_000)
    ]) {
      await card.setProps({ forecast, now: forecastNow })
      const row = card.get('[data-testid="weekly-forecast"]')
      expect(row.text()).toContain('weeklyForecast.stale')
      expect(row.find('time').exists()).toBe(false)
    }
  })

  it('displays pool membership only when provided by the account list', async () => {
    const card = mountCard()
    expect(card.find('[data-testid="account-pools"]').exists()).toBe(false)
    await card.setProps({ account: { ...card.props('account'), pool_names: ['池 A', '池 B'] } })
    expect(card.get('[data-testid="account-pools"]').text()).toContain('池 A、池 B')
    card.unmount()
  })

  it('separates the clock from the master switch and prioritizes a manual pause', async () => {
    const card = mountCard()
    const account: AccountListItem = {
      ...card.props('account'), schedulable: true,
      extra: { account_schedule: { enabled: true, days: ['fri'], start: '23:00', end: '06:00' } },
    }
    await card.setProps({ account, overview: {
      category: 'paused', schedule_paused: true, testable: true, refreshable: true,
      schedulable: true, five_full: false, seven_full: false,
    } })
    expect(card.text()).toContain('admin.accounts.schedule.paused')
    expect(card.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    const clock = card.get('[data-testid="account-schedule"]')
    expect(clock.text()).toContain('23:00–06:00')
    expect(clock.attributes('title')).toContain('admin.accounts.schedule.days.fri')
    await clock.trigger('click')
    expect(card.emitted('edit-schedule')).toHaveLength(1)
    expect(card.emitted('schedule')).toBeUndefined()
    await card.setProps({ account: { ...account, schedulable: false } })
    expect(card.text()).toContain('已暂停')
    expect(card.text()).not.toContain('admin.accounts.schedule.paused')
    await card.setProps({ accessPending: true })
    expect(card.find('[data-testid="account-schedule"]').exists()).toBe(false)
  })

  it('shows the local subscription date on both layouts and warns at seven and three days', async () => {
    const card = mountCard()
    const expiry = new Date(2027, 0, 13, 0, 30)
    const at = expiry.toISOString()
    const day = 86_400_000
    const overview = { category: 'available' as const, schedulable: true, testable: true, refreshable: true,
      five_full: false, seven_full: false, subscription_expires_at: at }
    const selector = '[data-testid="subscription-expiry"]'
    await card.setProps({ account: { ...card.props('account'), schedulable: true,
      credentials: { plan_type: 'plus', expires_at: '2026-12-20T00:00:00Z' } } })
    expect(card.find(selector).exists()).toBe(false)
    for (const compact of [true, false]) {
      await card.setProps({ overview, compact, now: expiry.getTime() - 8 * day })
      expect(card.get(selector).text()).toBe('01-13 到期')
      expect(card.get(selector).attributes('datetime')).toBe(at)
      expect(card.get(selector).attributes('title')).toContain(at)
      expect(card.get(selector).classes()).toContain('text-gray-500')
      await card.setProps({ now: expiry.getTime() - 7 * day })
      expect(card.get(selector).classes()).toContain('text-orange-600')
      await card.setProps({ now: expiry.getTime() - 3 * day })
      expect(card.get(selector).classes()).toContain('text-rose-600')
      await card.setProps({ now: expiry.getTime() })
      expect(card.get(selector).text()).toBe('01-13 已到期')
      expect(card.get('[role=switch]').attributes('aria-checked')).toBe('true')
    }
    await card.setProps({ overview: { ...overview, subscription_expires_at: 'invalid' } })
    expect(card.find(selector).exists()).toBe(false)
  })

  it('holds account actions until the first access check completes', async () => {
    const card = mountCard()
    await card.setProps({ accessPending: true })
    expect(card.find('[role=switch], [data-testid=query-usage], [title="common.edit"]').exists()).toBe(false)
    expect(card.get('[data-testid="card-actions"]').text()).not.toMatch(/恢复|测试|重授权|刷新/)
    await card.setProps({ accessPending: false })
    expect(card.find('[data-testid=query-usage]').exists()).toBe(true)
  })

  it('保留封禁时最后读数，过了重置时间也不清零，不显示操作开关', async () => {
    const card = mountCard()
    const confirmed = '2026-01-10T01:02:03Z'
    await card.setProps({ overview: {
      category: 'deleted', testable: false, refreshable: false, schedulable: false, five_full: false, seven_full: false,
      deletion: { confirmed_at: confirmed, source: 'renew', five_used: 0, seven_used: 93, seven_reset: '2026-01-11T00:00:00Z' }
    }, now: Date.parse('2026-02-01T12:00:00Z') })
    for (const compact of [true, false]) {
      await card.setProps({ compact })
      expect(card.text()).toContain('已封禁')
      const snap = card.get('[data-testid="access-snapshot"]')
      expect(snap.text()).toContain(confirmed)
      expect(snap.text()).toContain('5h 已用0%')
      expect(snap.text()).toContain('7d 已用93%')
      expect(card.find('[role=switch], [data-testid=query-usage], .quota-recovery').exists()).toBe(false)
    }
  })

  it('需二验保留首次验证类型、时间和最后额度，缺失值不会显示为零', async () => {
    const card = mountCard()
    const at = '2026-12-18T12:34:56Z'
    await card.setProps({ overview: {
      category: 'verification', testable: false, refreshable: false, schedulable: false, five_full: false, seven_full: false,
      verification: { confirmed_at: at, source: 'renew', reason: 'email_verification_required', five_used: 11 }
    } })
    for (const compact of [true, false]) {
      await card.setProps({ compact })
      expect(card.text()).toContain('需二验')
      expect(card.text()).toContain('邮箱验证')
      expect(card.text()).toContain(at)
      expect(card.text()).toContain('5h 已用11%')
      expect(card.text()).toContain('7d 已用暂无数据')
      expect(card.find('[data-testid=query-usage]').exists()).toBe(false)
      expect(card.find('[role=switch]').exists()).toBe(false)
      expect(card.text()).not.toContain('admin.accounts.training')
      const actions = card.get('[data-testid="card-actions"]')
      expect(actions.text()).not.toMatch(/恢复|测试|刷新/)
      await actions.get('[data-testid="manual-reauth"]').trigger('click')
      expect(card.emitted('reauth')).toBeTruthy()
    }
  })

  it.each([false, true])('shows automatic mode while idle and counts in-flight requests (compact=%s)', async compact => {
    const card = mountCard()
    const badge = () => card.get('[data-testid="concurrency"]').text()
    await card.setProps({ compact, liveCount: 0 })
    expect(badge()).toBe('并发模式：自动')
    await card.setProps({ liveCount: 2 })
    expect(badge()).toBe('请求中2')
    await card.setProps({ liveCount: null })
    expect(badge()).toContain('—')
    expect(badge()).not.toContain('请求中')
    await card.setProps({ liveCount: 0 })
    expect(badge()).toBe('并发模式：自动')
  })

  it('shows actual automatic concurrency and only shows a limit for fixed mode', async () => {
    const card = mountCard()
    const account = { ...card.props('account'), current_concurrency: 6, concurrency: 10 }
    await card.setProps({ account })
    expect(card.get('[data-testid="concurrency"]').text()).toContain('请求中6')
    expect(card.classes()).toContain('border-emerald-500')
    expect(card.text()).not.toContain('6/10')
    await card.setProps({ account: { ...account, extra: { concurrency_mode: 'fixed' } } })
    expect(card.get('[data-testid="concurrency"]').text()).toContain('请求中6/10')
    await card.setProps({ liveCount: 0, selected: true })
    expect(card.get('[data-testid="concurrency"]').text()).toContain('固定0/10')
    expect(card.classes()).not.toContain('border-emerald-500')
    expect(card.classes()).toContain('ring-2')
    await card.setProps({ liveCount: null })
    expect(card.text()).not.toContain('请求中')
    expect(card.get('[data-testid="concurrency"]').text()).toContain('—/10')
  })

  it('shows an authentication error and identifies the old quota without marking audio degraded', async () => {
    const card = mountCard()
    await card.setProps({
      account: { ...card.props('account'), status: 'error', error_message: 'HTTP 401' },
      usage: { ...card.props('usage'), error_code: 'unauthenticated' } as AccountUsageInfo,
      overview: {
        category: 'abnormal', testable: false, schedulable: false, five_full: false, seven_full: false,
        audio: { checked_at: '2026-12-18T04:00:00Z', verdict: 'inconclusive', http_status: 401, reason: 'upstream', automatic: false }
      }
    })
    expect(card.text()).toContain('异常 401')
    expect(card.get('[role="alert"]').text()).toContain('401 认证失败，显示上次额度')
    expect(card.get('[data-testid="audio-check"]').text()).toContain('401 认证失败')
    await card.setProps({ compact: true })
    expect(card.text()).toContain('异常 401')
    expect(card.text()).not.toContain('禁用原因：降智')
  })

  it('distinguishes revoked authorization from a generic 401 and a ban', async () => {
    const card = mountCard()
    await card.setProps({
      usage: { ...card.props('usage'), error_code: 'token_revoked' } as AccountUsageInfo
    })
    expect(card.get('[role="alert"]').text()).toContain('授权已失效，请重新登录，显示上次额度')
    expect(card.text()).not.toContain('已封禁')
    await card.setProps({
      account: { ...card.props('account'), status: 'error', error_message: 'HTTP 401 · OAuth 授权已失效，请重新授权' },
      usage: undefined, compact: true
    })
    expect(card.text()).toContain('授权已失效')
    expect(card.text()).not.toContain('异常 401')
  })

  it('keeps unknown usage distinct from a zero reading', () => {
    const card = mountCard()
    expect(card.text()).toContain('30%')
    expect(card.text()).toContain('—')
    expect(card.text()).not.toContain('undefined%')
  })

  it('places refresh first in the quota row and keeps statistics in the footer', async () => {
    const card = mountCard()
    expect(card.get('time').attributes('datetime')).toBe('2026-12-17T10:41:56Z')
    expect(card.find('[data-testid="account-priority-cell"]').exists()).toBe(false)
    expect(card.get('.quota-actions').findAll('button')).toHaveLength(4)
    expect(card.get('.quota-actions button:first-child').text()).toBe('刷新')
    expect(card.find('[data-testid="card-actions"] [data-testid="query-usage"]').exists()).toBe(false)
    expect(card.find('[data-testid="referral-open"]').exists()).toBe(false)
    await card.get('[data-testid="query-usage"]').trigger('click')
    await card.get('[data-testid="card-stats"]').trigger('click')
    expect(card.emitted('query')).toHaveLength(1)
    expect(card.emitted('stats')).toHaveLength(1)
    expect(card.emitted('details')).toBeUndefined()
    await card.setProps({ usageLoading: true })
    expect(card.get('[data-testid="query-usage"]').attributes('disabled')).toBeDefined()
  })

  it('keeps the existing meters and basic actions in compact mode', async () => {
    const card = mountCard()
    await card.setProps({ compact: true })
    expect(card.find('.quota-actions, time, [data-testid="account-priority-cell"]').exists()).toBe(false)
    expect(card.get('[data-testid="card-stats"]').text()).toBe('统计')
    expect(card.get('[data-testid="card-actions"] button:first-child').text()).toBe('刷新')
    expect(card.text()).toContain('5h')
    expect(card.text()).toContain('7d')
    expect(card.text()).toContain('详情')
    await card.setProps({ compact: false })
    expect(card.find('.quota-actions').exists()).toBe(true)
  })

  it('shows only usage before exhaustion and warns from 80% without rounding up to full', async () => {
    const card = mountCard()
    const resets_at = '2026-12-17T13:00:00Z'
    const now = Date.parse(resets_at) - 60 * 60_000
    await card.setProps({ now, usage: {
      five_hour: { utilization: 79.9, resets_at }, seven_day: { utilization: 80, resets_at }
    } as AccountUsageInfo })
    const fills = card.findAll('.quota-used')
    expect(fills[0].classes()).toContain('bg-[#12b981]')
    expect(fills[1].classes()).toContain('bg-[#f2a51b]')
    expect(card.find('.quota-recovery').exists()).toBe(false)
    await card.setProps({ usage: { five_hour: { utilization: 99.9, resets_at } } as AccountUsageInfo })
    expect(card.text()).toContain('99%')
    expect(card.get('.quota-used').attributes('style')).toContain('width: 99.9%')
    expect(card.find('.quota-recovery').exists()).toBe(false)
  })

  it('fills only the exhausted window as reset approaches, including in compact mode', async () => {
    const card = mountCard()
    const five = '2026-12-17T14:30:00Z'
    const seven = '2026-12-19T06:00:00Z'
    const now = Date.parse('2026-12-17T12:00:00Z')
    await card.setProps({ now, usage: {
      five_hour: { utilization: 100, resets_at: five }, seven_day: { utilization: 73, resets_at: seven }
    } as AccountUsageInfo })
    const widths = () => card.findAll('.quota-track').map(track => [
      (track.get('.quota-used').element as HTMLElement).style.width,
      track.element.querySelector<HTMLElement>('.quota-recovery')?.style.width
    ])
    expect(widths()).toEqual([['100%', '50%'], ['73%', undefined]])
    expect(card.get('.quota-used').classes()).toContain('bg-[#ee6464]')
    expect(card.get('.quota-recovery').classes()).toContain('bg-[#29bb92]')
    expect(card.findAll('time').map(el => el.text())).toEqual(['2h 30m', '1d 18h'])
    expect(card.findAll('time').map(el => el.attributes('datetime'))).toEqual([five, seven])
    await card.setProps({ compact: true, now: now + 30 * 60_000 })
    expect(widths()[0]).toEqual(['100%', '60%'])
    expect(card.find('time').exists()).toBe(false)
    expect(card.text()).not.toContain('距重置')
    expect(card.findAll('[title*="重置时间"]').map(el => el.attributes('title'))).toEqual([
      expect.stringContaining(five), expect.stringContaining(seven)
    ])
    await card.get('.quota-recovery').trigger('click')
    expect(card.emitted('details')).toHaveLength(1)
    await card.setProps({ compact: false })
    expect(card.findAll('time').map(el => el.text())).toEqual(['2h 0m', '1d 17h'])
  })

  it('calculates each recovery using its configured window and falls back to 5h and 7d', async () => {
    const card = mountCard()
    const now = Date.parse('2026-12-17T12:00:00Z')
    await card.setProps({ now, usage: {
      five_hour: { utilization: 100, resets_at: '2026-12-17T13:00:00Z' },
      seven_day: { utilization: 100, resets_at: '2026-12-19T06:00:00Z' }
    } as AccountUsageInfo })
    const widths = () => card.findAll('.quota-recovery').map(fill => (fill.element as HTMLElement).style.width)
    expect(widths()).toEqual(['80%', '75%'])
    const account = card.props('account')
    await card.setProps({ account: { ...account, extra: { codex_5h_window_minutes: 120, codex_7d_window_minutes: 3360 } } })
    expect(widths()).toEqual(['50%', '25%'])
    await card.setProps({ account: { ...account, extra: { codex_5h_window_minutes: 0, codex_7d_window_minutes: -1 } } })
    expect(widths()).toEqual(['80%', '75%'])
  })

  it('counts down to zero without changing the last usage reading or inventing a reset time', async () => {
    const card = mountCard()
    const at = '2026-12-17T13:00:00Z'
    const end = Date.parse(at)
    await card.setProps({ now: end - 2 * 60_000, usage: {
      five_hour: { utilization: 100, resets_at: at }, seven_day: { utilization: 0, resets_at: 'invalid' }
    } as AccountUsageInfo })
    expect(card.findAll('.quota-recovery')).toHaveLength(1)
    expect(card.get('time').text()).toBe('2m')
    await card.setProps({ now: end - 15_000 })
    expect(card.get('time').text()).toBe('<1m')
    await card.setProps({ now: end + 15_000 })
    expect(card.get('time').text()).toBe('待更新')
    expect(card.find('.quota-recovery').exists()).toBe(false)
    expect(card.text()).toContain('100%')
  })

  it('omits recovery for unknown usage and missing resets and clamps both fills to the track', async () => {
    const card = mountCard()
    const now = Date.parse('2026-12-17T12:00:00Z')
    await card.setProps({ now, usage: {
      five_hour: { utilization: 100, utilization_unknown: true, resets_at: '2026-12-17T17:10:00Z' },
      seven_day: { utilization: 101, resets_at: null }
    } as AccountUsageInfo })
    expect(card.findAll('.quota-used')).toHaveLength(1)
    expect(card.find('.quota-recovery').exists()).toBe(false)
    expect(card.get('.quota-used').attributes('style')).toContain('width: 100%')
    expect(card.get('time').text()).toBe('5h 10m')
    expect(card.text()).toContain('101%')
    await card.setProps({ usage: {
      five_hour: { utilization: 100, resets_at: '2026-12-17T17:10:00Z' },
      seven_day: { utilization: 100, resets_at: 'invalid' }
    } as AccountUsageInfo })
    expect(card.findAll('.quota-recovery')).toHaveLength(1)
    expect(card.get('.quota-recovery').attributes('style')).toContain('width: 0%')
  })

  it('keeps manual sampling available without data and omits OAuth actions for keys', async () => {
    const card = mountCard()
    await card.setProps({ usage: null, usageError: 'Failed' })
    expect(card.find('time').exists()).toBe(false)
    expect(card.get('[role="alert"]').text()).toContain('quotaRefreshFailedUnknown')
    await card.get('[data-testid="query-usage"]').trigger('click')
    expect(card.emitted('query')).toHaveLength(1)
    await card.setProps({ account: { ...card.props('account'), type: 'apikey' } })
    expect(card.find('.quota-actions').exists()).toBe(false)
    expect(card.find('[data-testid="query-usage"], [data-testid="account-priority-cell"]').exists()).toBe(false)
    expect(card.text()).toContain('复制')
    expect(card.text()).not.toContain('重授权')
  })

  it('keeps test and disable times on both layouts and permits retesting paused accounts', async () => {
    const card = mountCard()
    const overview = {
      category: 'paused' as const, five_full: false, seven_full: false, schedulable: false,
      testable: true, disabled_at: '2026-12-17T10:00:00Z', disable_reason: 'manual' as const,
      audio: { checked_at: '2026-12-17T11:00:00Z', verdict: 'healthy' as const, automatic: false, reason: 'audio_accepted' }
    }
    await card.setProps({ overview })
    expect(card.get('[data-testid="disable-info"]').text()).toContain('禁用原因：手动')
    expect(card.get('[data-testid="audio-check"] time').attributes('datetime')).toBe(overview.audio.checked_at)
    await card.setProps({ compact: true, overview: { ...overview, disable_reason: 'degraded', audio: { ...overview.audio, verdict: 'degraded' } } })
    expect(card.get('[data-testid="disable-info"]').text()).toContain('禁用原因：降智')
    expect(card.get('[data-testid="disable-info"] time').attributes('datetime')).toBe(overview.disabled_at)
    expect(card.get('[data-testid="audio-check"]').text()).toContain('降智')
    expect(card.findAll('time')).toHaveLength(2)
    await card.get('[data-testid="audio-check"] button').trigger('click')
    expect(card.emitted('audio')).toHaveLength(1)
    await card.setProps({ overview: { ...overview, testable: false } })
    expect(card.get('[data-testid="audio-check"] button').attributes('disabled')).toBeDefined()
  })

  it('separates selecting an account from resuming it', async () => {
    const card = mountCard()
    expect(card.text()).toContain('已暂停')
    await card.get('input').setValue(true)
    expect(card.emitted('select')).toHaveLength(1)
    expect(card.emitted('schedule')).toBeUndefined()
    await card.get('[role="switch"]').trigger('click')
    expect(card.emitted('schedule')).toHaveLength(1)
  })
})
