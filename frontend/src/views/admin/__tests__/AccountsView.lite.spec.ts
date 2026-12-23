import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'

import AccountsView from '../AccountsView.vue'
import AccountCard from '@/components/account/AccountCard.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'
import BulkEditAccountModal from '@/components/account/BulkEditAccountModal.vue'
import AccountLoginDialog from '@/components/account/AccountLoginDialog.vue'

const audioApi = vi.hoisted(() => ({ liveConcurrency: vi.fn(), overview: vi.fn(), overviewWithAccessStock: vi.fn(), check: vi.fn(), refreshSettings: vi.fn(), saveRefreshSettings: vi.fn() }))
vi.mock('@/api/admin/accountAudio', () => ({ accountAudio: audioApi }))

const {
  listAccounts,
  listWithEtag,
  batchRefresh,
  duplicate,
  getById,
  getBatchTodayStats,
  getBatchUsage,
  getQuotaForecast,
  updateAccount,
  showError,
  showWarning
} = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  batchRefresh: vi.fn(),
  duplicate: vi.fn(),
  getById: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getBatchUsage: vi.fn(),
  getQuotaForecast: vi.fn(),
  updateAccount: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      list: listAccounts,
      getById,
      listWithEtag,
      getBatchTodayStats,
      getBatchUsage,
      getQuotaForecast,
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh,
      duplicate,
      toggleSchedulable: vi.fn(),
      update: updateAccount
    },
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showWarning, showSuccess: vi.fn(), showInfo: vi.fn() })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ token: 'test-token', isSimpleMode: false })
}))

vi.mock('@/messages', () => ({ t: (key: string) => key }))

const EditAccountModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null }, proxies: Array },
  template: '<div data-test="edit-account">{{ show ? account?.name : "" }}</div>'
})

const AccountTestModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="test-account">{{ show ? account?.name : "" }}</div>'
})

const AccountStatsModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="stats-account">{{ show ? account?.name : "" }}</div>'
})

function mountView() {
  return mount(AccountsView, {
    attachTo: document.body,
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        AccountTableActions: { props: ['hideRefresh'], template: `<div><button v-if="!hideRefresh" data-test="manual-refresh" @click="$emit('refresh')">refresh</button><button data-test="open-create" @click="$emit('create')">create</button><slot name="after" /></div>` },
        AccountTableFilters: true,
        AccountBulkActionsBar: true,
        Pagination: true,
        ConfirmDialog: true,
        BaseDialog: { name: 'BaseDialog', props: ['show'], template: '<section v-if="show" data-test="detail"><slot /></section>' },
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountLoginDialog: true,
        AccountTestModal: AccountTestModalStub,
        AccountStatsModal: AccountStatsModalStub,
        TempUnschedStatusModal: true,
        CreateAccountModal: true,
        EditAccountModal: EditAccountModalStub,
        BulkEditAccountModal: true,
        AccountTodayStatsCell: true,
        HelpTooltip: true,
        Icon: true,
        Teleport: true
      }
    }
  })
}

const listRow = {
  id: 42,
  name: 'compact row',
  platform: 'openai',
  type: 'oauth',
  status: 'active',
  schedulable: true,
  concurrency: 2,
  priority: 1,
  group_ids: [7],
  extra: {},
  credentials: {}
}

const fullAccount = {
  ...listRow,
  groups: [{ id: 7, name: 'codex', platform: 'openai' }],
  account_groups: [{ account_id: 42, group_id: 7 }],
  credentials: { api_key: 'redacted' },
  extra: { detail_only: true }
}

enableAutoUnmount(afterEach)

describe('Lite account cards', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    localStorage.clear()
    audioApi.liveConcurrency.mockReset().mockResolvedValue({ 42: 0 })
    audioApi.refreshSettings.mockReset().mockResolvedValue({ enabled: true, interval_minutes: 2 })
    audioApi.saveRefreshSettings.mockReset().mockImplementation(async (enabled, interval_minutes) => ({ enabled, interval_minutes }))
    audioApi.overview.mockReset().mockResolvedValue({})
    audioApi.overviewWithAccessStock.mockReset().mockImplementation(async filters => ({
      rows: await audioApi.overview(filters), access_stock: []
    }))
    audioApi.check.mockReset().mockResolvedValue({ checked_at: '2026-12-18T10:09:08Z', verdict: 'healthy', automatic: false })
    listAccounts.mockReset().mockResolvedValue({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    listWithEtag.mockReset().mockResolvedValue({ notModified: true, etag: 'compact-etag', data: null })
    getById.mockReset().mockResolvedValue(fullAccount)
    getBatchTodayStats.mockReset().mockResolvedValue({ stats: {} })
    getBatchUsage.mockReset().mockResolvedValue({ usage: { '42': { five_hour: { utilization: 21 }, seven_day: { utilization: 31 } } }, errors: {} })
    getQuotaForecast.mockReset().mockResolvedValue({ items: [] })
    batchRefresh.mockReset()
    duplicate.mockReset()
    showError.mockReset()
    showWarning.mockReset()
  })

  afterEach(() => {
    vi.clearAllTimers()
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  async function selectFirstCard() {
    const view = mountView()
    await flushPromises()
    await view.getComponent(AccountCard).get('input[type="checkbox"]').setValue(true)
    return view
  }

  it('loads only the currently visible supported cards and does not poll forecast with live counts', async () => {
    const blocked = { ...listRow, id: 43 }
    const apiKey = { ...listRow, id: 44, type: 'apikey' }
    const spark = { ...listRow, id: 45, parent_account_id: 42 }
    const next = { ...listRow, id: 46, name: 'second page' }
    listAccounts.mockResolvedValueOnce({ items: [listRow, blocked, apiKey, spark], total: 5, pages: 2 })
      .mockResolvedValueOnce({ items: [next], total: 5, pages: 2 })
    audioApi.overview.mockResolvedValue({ 43: { category: 'verification' } })
    const view = mountView()
    await flushPromises()
    expect(getQuotaForecast.mock.calls.map(([ids]) => ids)).toEqual([[42]])
    await vi.advanceTimersByTimeAsync(30000)
    expect(getQuotaForecast).toHaveBeenCalledTimes(1)
    view.getComponent({ name: 'Pagination' }).vm.$emit('update:page', 2)
    await flushPromises()
    expect(view.findAllComponents(AccountCard).map(card => card.props('account').id)).toEqual([46])
    expect(getQuotaForecast.mock.calls.map(([ids]) => ids)).toEqual([[42], [46]])
  })

  it.each([
    { result: { success: 1, failed: 1, errors: [{ account_id: 43 }] }, selected: [43] },
    { result: { success: 2, failed: 0 }, selected: [] },
    { result: { success: 1, failed: 1 }, selected: [42, 43] }
  ])('keeps the correct selection after bulk token refresh ($selected)', async ({ result, selected }) => {
    const items = [listRow, { ...listRow, id: 43 }]
    listAccounts.mockResolvedValue({ items, total: 2, page: 1, page_size: 20, pages: 1 })
    batchRefresh.mockResolvedValue(result)
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    const view = await selectFirstCard()
    const bar = view.getComponent(AccountBulkActionsBar)
    bar.vm.$emit('select-page')
    bar.vm.$emit('refresh-token')
    await flushPromises()
    expect(batchRefresh).toHaveBeenCalledWith([42, 43])
    expect(listAccounts).toHaveBeenCalledTimes(2)
    expect(view.findAllComponents(AccountCard).map(c => c.props('selected'))).toEqual(items.map(a => selected.includes(a.id)))
    if (result.failed) {
      expect(showError).toHaveBeenCalledWith('admin.accounts.bulkActions.partialSuccess')
      bar.vm.$emit('refresh-token')
      await flushPromises()
      expect(batchRefresh).toHaveBeenLastCalledWith(selected)
    } else {
      expect(view.findComponent(AccountBulkActionsBar).exists()).toBe(false)
    }
  })

  it('selects across pages, excludes restricted accounts from bulk edits and clears selection on a filter change', async () => {
    listAccounts.mockResolvedValueOnce({ items: [listRow], total: 3, page: 1, page_size: 1, pages: 3 })
    audioApi.overview.mockResolvedValue({
      42: { category: 'available', schedulable: true },
      43: { category: 'verification' },
      44: { category: 'deleted' }
    })
    const view = await selectFirstCard()
    const bar = view.getComponent(AccountBulkActionsBar)
    listAccounts.mockResolvedValueOnce({ items: [listRow, { id: 43 }, { id: 44 }], total: 3, pages: 1 })
    bar.vm.$emit('select-all-results')
    await flushPromises()
    expect(listAccounts).toHaveBeenCalledWith(1, 1000, expect.objectContaining({ lite: '1', include_scheduler_score: '0' }))
    expect(bar.props('selectedIds')).toEqual([42, 43, 44])
    expect(bar.props('allResultsSelected')).toBe(true)
    bar.vm.$emit('edit-selected')
    await flushPromises()
    const modal = view.getComponent(BulkEditAccountModal)
    expect(modal.props('target')).toMatchObject({ mode: 'selected', accountIds: [42] })
    modal.vm.$emit('close')
    view.getComponent(AccountTableFilters).vm.$emit('change')
    await flushPromises()
    expect(view.findComponent(AccountBulkActionsBar).exists()).toBe(false)
  })

  it('preserves selected cards if fetching all matching IDs fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    listAccounts.mockResolvedValueOnce({ items: [listRow], total: 45, page: 1, page_size: 20, pages: 3 })
    const view = await selectFirstCard()
    const bar = view.getComponent(AccountBulkActionsBar)
    listAccounts.mockRejectedValueOnce(new Error('offline'))
    bar.vm.$emit('select-all-results')
    await flushPromises()
    expect(bar.props('selectedIds')).toEqual([42])
    expect(bar.props('allResultsSelected')).toBe(false)
    expect(showError).toHaveBeenCalledWith('admin.accounts.bulkActions.selectAllFailed')
  })

  it('opens filtered bulk edit with the current search and preview count', async () => {
    const view = mountView()
    await flushPromises()
    view.getComponent(AccountTableFilters).vm.$emit('update:searchQuery', 'compact')
    await vi.advanceTimersByTimeAsync(350)
    await view.getComponent(AccountCard).get('input[type="checkbox"]').setValue(true)
    view.getComponent(AccountBulkActionsBar).vm.$emit('edit-filtered')
    await flushPromises()
    const modal = view.getComponent(BulkEditAccountModal)
    expect(modal.props('show')).toBe(true)
    expect(modal.props('target')).toMatchObject({ mode: 'filtered', filters: { search: 'compact' }, previewCount: 1 })
  })

  it('ignores duplicate clicks while copying an API key account and reloads after success', async () => {
    listAccounts.mockResolvedValue({ items: [{ ...listRow, type: 'apikey' }], total: 1, page: 1, page_size: 20, pages: 1 })
    const view = mountView()
    await flushPromises()
    let finish!: () => void
    duplicate.mockReturnValueOnce(new Promise(resolve => { finish = () => resolve({ name: 'copy' }) }))
    const button = view.get('[title="admin.accounts.duplicateAccount"]')
    await button.trigger('click')
    await button.trigger('click')
    expect(duplicate).toHaveBeenCalledTimes(1)
    expect(duplicate).toHaveBeenCalledWith(42)
    finish()
    await flushPromises()
    expect(listAccounts).toHaveBeenCalledTimes(2)
    vi.spyOn(console, 'error').mockImplementation(() => {})
    duplicate.mockRejectedValueOnce(new Error('copy failed'))
    await button.trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('copy failed')
  })

  it('keeps daily token totals before the cost and actions visible in both modes', async () => {
    getBatchTodayStats.mockResolvedValue({ stats: { 42: { requests: 12, tokens: 1250321, cost: 3.4 } } })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    for (const compact of [false, true]) {
      await view.get('[data-testid="compact-cards"]').setValue(compact)
      const stats = view.get('[data-testid="today-stats"]').findAll('span')
      expect(stats.map(el => el.text())).toEqual(['今日 12 次', '1.3M Token', '$3.40'])
      expect(stats[1].attributes('title')).toBe('1,250,321 Token')
      const actions = view.get('[data-testid="card-actions"]')
      const expected = compact ? ['刷新', '详情', '测试', '重新登录', '统计'] : ['详情', '测试', '重新登录', '统计']
      expect(actions.findAll('button').slice(0, expected.length).map(b => b.text())).toEqual(expected)
      expect(actions.find('[title="common.more"]').exists()).toBe(false)
      expect(view.getComponent(AccountCard).text()).not.toContain('admin.accounts.columns.priority')
    }
    await view.get('[title="详情"]').trigger('click')
    expect(view.get('[data-test="detail"]').text()).toContain('admin.accounts.columns.priority')
  })

  it('shows zero tokens even without a charge', async () => {
    const view = mountView()
    await flushPromises()
    expect(view.get('[data-testid="today-stats"]').text()).toContain('0 Token')
  })

  it('highlights only in-flight requests and clears stale counts without fetching quota', async () => {
    listAccounts.mockResolvedValueOnce({ items: [{ ...listRow, last_used_at: new Date().toISOString() },
      { ...listRow, id: 43, current_concurrency: 1 }], total: 2, page: 1, page_size: 20, pages: 1 })
    audioApi.liveConcurrency.mockResolvedValueOnce({ 42: 2, 43: 0 }).mockRejectedValueOnce(new Error('offline'))
    const view = mountView()
    await flushPromises()
    const cards = view.findAllComponents(AccountCard)
    expect(cards[0].text()).not.toContain('请求中')
    expect(cards[1].text()).toContain('请求中')
    await vi.advanceTimersByTimeAsync(2000)
    expect(audioApi.liveConcurrency).toHaveBeenCalledWith([42, 43], expect.any(AbortSignal))
    expect(cards[0].text()).toContain('请求中')
    expect(cards[0].classes()).toContain('border-emerald-500')
    expect(cards[1].text()).not.toContain('请求中')
    await cards[0].get('input').setValue(true)
    expect(cards[0].classes()).toContain('ring-2')
    await vi.advanceTimersByTimeAsync(2000)
    expect(cards[0].text()).not.toContain('请求中')
    expect(cards[0].get('[data-testid="concurrency"]').text()).toContain('—')
    expect(getBatchUsage).toHaveBeenCalledTimes(1)
    expect(audioApi.check).not.toHaveBeenCalled()
    expect(listWithEtag).not.toHaveBeenCalled()
  })

  it('stops polling while hidden, aborts outstanding reads and ignores late responses', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    let finish!: (counts: Record<number, number>) => void
    audioApi.liveConcurrency.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(4000)
    expect(audioApi.liveConcurrency).toHaveBeenCalledTimes(1)
    hidden.mockReturnValue(true)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(audioApi.liveConcurrency.mock.calls[0][1].aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(2000)
    expect(audioApi.liveConcurrency).toHaveBeenCalledTimes(1)
    hidden.mockReturnValue(false)
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    finish({ 42: 1 })
    await flushPromises()
    expect(audioApi.liveConcurrency).toHaveBeenCalledTimes(2)
    expect(view.getComponent(AccountCard).text()).not.toContain('请求中')
  })

  it('loads a lightweight list and refreshes only the requested card', async () => {
    const second = { ...listRow, id: 43, name: 'second' }
    listAccounts.mockResolvedValueOnce({ items: [listRow, second], total: 2, page: 1, page_size: 20, pages: 1 })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    expect(listAccounts.mock.calls[0]?.[2]).toMatchObject({ lite: '1' })
    expect(getBatchUsage).toHaveBeenCalledWith([42, 43], false)
    expect(view.findAllComponents(AccountCard)).toHaveLength(2)
    getBatchUsage.mockResolvedValueOnce({ usage: { 42: { five_hour: { utilization: 39 } } } })
    await view.get('[data-testid="compact-cards"]').setValue(true)
    await view.get('[data-testid="query-usage"]').trigger('click')
    await vi.advanceTimersByTimeAsync(1)
    expect(getBatchUsage).toHaveBeenLastCalledWith([42], true)
    expect(view.getComponent(AccountCard).text()).toContain('39%')
    expect(getById).not.toHaveBeenCalled()
  })

  it('drops the old estimate as soon as a manual weekly reading succeeds and only rereads that card', async () => {
    vi.setSystemTime(new Date('2026-12-23T08:00:00Z'))
    const oldTime = '2026-12-24T12:00:00Z'
    const newTime = '2026-12-24T08:00:00Z'
    const row = (account_id: number, exhaust_at: string) => ({ account_id, exhaust_at,
      reset_at: '2026-12-27T12:00:00Z', week_used_pct: 70, samples: 12 })
    listAccounts.mockResolvedValue({ items: [listRow, { ...listRow, id: 43 }], total: 2, pages: 1 })
    getQuotaForecast.mockResolvedValueOnce({ items: [row(42, oldTime), row(43, oldTime)] })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    const [first, other] = view.findAllComponents(AccountCard)
    const estimate = '[data-testid="weekly-forecast"] summary time'
    expect(first.get(estimate).attributes('datetime')).toBe(oldTime)
    let sendForecast!: (r: { items: ReturnType<typeof row>[] }) => void
    getQuotaForecast.mockImplementationOnce(() => new Promise(resolve => { sendForecast = resolve }))
    getBatchUsage.mockResolvedValueOnce({ usage: { 42: { seven_day: { utilization: 87 } } }, errors: {} })
    await first.get('[data-testid="query-usage"]').trigger('click')
    await vi.advanceTimersByTimeAsync(1)
    expect(getQuotaForecast.mock.calls.map(([ids]) => ids)).toEqual([[42, 43], [42]])
    expect(first.text()).toContain('87%')
    expect(first.find(estimate).exists()).toBe(false)
    expect(first.get('[data-testid="weekly-forecast"]').text()).toContain('weeklyForecast.loading')
    expect(other.get(estimate).attributes('datetime')).toBe(oldTime)
    sendForecast({ items: [row(42, newTime)] })
    await flushPromises()
    expect(first.get(estimate).attributes('datetime')).toBe(newTime)
    expect(other.get(estimate).attributes('datetime')).toBe(oldTime)
    expect(getBatchUsage.mock.calls.filter(([, force]) => force)).toEqual([[[42], true]])
  })

  it('does not read a fresh forecast for a failed quota check or a late result from the previous page visit', async () => {
    listAccounts.mockResolvedValueOnce({ items: [listRow], total: 2, pages: 2 })
      .mockResolvedValueOnce({ items: [{ ...listRow, id: 43 }], total: 2, pages: 2 })
      .mockResolvedValue({ items: [listRow], total: 2, pages: 2 })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    getBatchUsage.mockResolvedValueOnce({ usage: { 42: { error_code: 'quota_refresh_failed' } }, errors: {} })
    await view.get('[data-testid="query-usage"]').trigger('click')
    await vi.advanceTimersByTimeAsync(1)
    expect(getQuotaForecast).toHaveBeenCalledTimes(1)
    expect(view.get('[data-testid="weekly-forecast"]').text()).toContain('weeklyForecast.unavailable')
    let finish!: (value: unknown) => void
    getBatchUsage.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await view.get('[data-testid="query-usage"]').trigger('click')
    await vi.advanceTimersByTimeAsync(1)
    view.getComponent({ name: 'Pagination' }).vm.$emit('update:page', 2)
    await flushPromises()
    view.getComponent({ name: 'Pagination' }).vm.$emit('update:page', 1)
    await flushPromises()
    finish({ usage: { 42: { seven_day: { utilization: 96 } } }, errors: {} })
    await flushPromises()
    expect(getQuotaForecast.mock.calls.map(([ids]) => ids)).toEqual([[42], [43], [42]])
    expect(view.getComponent(AccountCard).text()).not.toContain('96%')
  })

  it('reloads only the replaced identity when the compact list reuses an account ID', async () => {
    const row = { ...listRow, credentials: { chatgpt_account_id: 'fixture-old' } }
    const second = { ...listRow, id: 43 }
    listAccounts.mockResolvedValue({ items: [row, second], total: 2, pages: 1 })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    view.getComponent(AccountCard).vm.$emit('updated', { ...row, credentials: { chatgpt_account_id: 'fixture-new' } })
    await flushPromises()
    expect(getQuotaForecast.mock.calls.map(([ids]) => ids)).toEqual([[42, 43], [42]])
    expect(getBatchUsage.mock.calls.every(([, force]) => !force)).toBe(true)
  })

  it('keeps a manual query separate from other accounts waiting in the same batch', async () => {
    listAccounts.mockResolvedValueOnce({ items: [listRow, { ...listRow, id: 43 }], total: 2, page: 1, page_size: 20, pages: 1 })
    const view = mountView()
    await flushPromises()
    view.getComponent(AccountCard).vm.$emit('query')
    await vi.advanceTimersByTimeAsync(1)
    expect(getBatchUsage).toHaveBeenCalledWith([42], true)
    expect(getBatchUsage).toHaveBeenCalledWith([43], false)
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
  })

  it('keeps sorting inside a category and checks all eligible matches including paused accounts across pages', async () => {
    const paused = { category: 'paused', schedulable: false, testable: true }
    audioApi.overview.mockResolvedValue({
      42: paused, 43: { ...paused }, 44: { ...paused, testable: false, five_full: true },
      45: { ...paused, category: 'available', schedulable: true }
    })
    listAccounts.mockResolvedValue({ items: [{ ...listRow, schedulable: false }], total: 3, pages: 3 })
    const view = mountView()
    await flushPromises()
    expect(view.get('[data-testid="category-all"]').text()).toMatch(/全部\s*4/)
    expect(view.text()).not.toContain('全选本页')
    expect(view.text()).not.toContain('红色越短')
    await view.get('[data-testid="category-paused"]').trigger('click')
    await flushPromises()
    await view.get('select[aria-label="排序"]').setValue('priority')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: 'paused', sort_by: 'priority' })
    await view.get('[data-testid="audio-batch"]').trigger('click')
    await flushPromises()
    expect(audioApi.check.mock.calls.map(call => call[0])).toEqual([42, 43])
    expect(view.get('[data-testid="category-paused"]').attributes('aria-pressed')).toBe('true')
    expect(JSON.parse(localStorage.getItem('account-filter-values')!).status).toBe('paused')
  })

  it('moves a confirmed manual result into Degraded and allows a filtered retest', async () => {
    const audio = { checked_at: '2026-12-18T10:09:08Z', verdict: 'degraded', reason: 'audio_unsupported', automatic: false }
    const degraded = { category: 'degraded', schedulable: false, disable_reason: 'degraded', disabled_at: '2026-12-18T10:09:08.112345Z', testable: true, audio }
    const paused = { category: 'paused', schedulable: false, testable: true }
    audioApi.overview.mockResolvedValue({ 42: { category: 'available', schedulable: true, testable: true }, 43: paused })
    audioApi.check.mockResolvedValue(audio)
    const view = mountView()
    await flushPromises()
    audioApi.overview.mockResolvedValue({ 42: degraded, 43: paused })
    await view.get('[data-testid="audio-check"] button').trigger('click')
    await flushPromises()
    expect(view.get('[data-testid="category-degraded"]').text()).toMatch(/降智\s*1/)
    expect(view.get('[data-testid="category-paused"]').text()).toMatch(/暂停\s*1/)
    expect(view.get('button[role="switch"]').attributes('aria-checked')).toBe('false')
    expect(view.get('[data-testid="disable-info"]').text()).toContain('禁用原因：降智')
    listAccounts.mockResolvedValue({ items: [{ ...listRow, schedulable: false }], total: 1, pages: 1 })
    await view.get('[data-testid="category-degraded"]').trigger('click')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: 'degraded' })
    await view.get('[data-testid="audio-batch"]').trigger('click')
    await flushPromises()
    expect(audioApi.check.mock.calls.map(call => call[0])).toEqual([42, 42])
    expect(audioApi.check.mock.calls.map(call => call[2])).toEqual([undefined, degraded.disabled_at])
    await view.get('[data-testid="audio-check"] button').trigger('click')
    await flushPromises()
    expect(audioApi.check.mock.lastCall?.[2]).toBe(degraded.disabled_at)
    await view.get('[data-testid="category-all"]').trigger('click')
    await flushPromises()
    await view.get('[data-testid="audio-check"] button').trigger('click')
    await flushPromises()
    expect(audioApi.check.mock.lastCall?.[2]).toBeUndefined()
  })

  it('keeps the server scheduling state when a degraded result does not pause the account', async () => {
    const row = { category: 'available', schedulable: true, testable: true }
    audioApi.overview.mockResolvedValue({ 42: row })
    audioApi.check.mockResolvedValue({ checked_at: '2026-12-18T10:09:08Z', verdict: 'degraded', reason: 'audio_unsupported', automatic: false })
    const view = mountView()
    await flushPromises()
    await view.get('[data-testid="audio-check"] button').trigger('click')
    await flushPromises()
    expect(view.get('button[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(view.get('[data-testid="category-degraded"]').text()).toMatch(/降智\s*0/)
    expect(view.find('[data-testid="disable-info"]').exists()).toBe(false)
  })

  it('separates exhausted windows from other restrictions and puts unknown accounts last', async () => {
    const quota = { category: 'exhausted_7d', seven_full: true, schedulable: true, testable: false }
    const both = { ...quota, category: 'exhausted_5h', five_full: true }
    audioApi.overview.mockResolvedValue({ 42: quota, 43: both })
    const view = mountView()
    await flushPromises()
    const categories = () => view.findAll('[data-testid^="category-"]').map(b => b.attributes('data-testid'))
    expect(categories()).toEqual(['category-all', 'category-available', 'category-exhausted_5h',
      'category-exhausted_7d', 'category-paused', 'category-degraded', 'category-abnormal', 'category-verification', 'category-deleted', 'category-unconfirmed'])
    expect(view.get('[data-testid="category-exhausted_5h"]').text()).toMatch(/5h 用尽\s*1/)
    expect(view.get('[data-testid="category-exhausted_7d"]').text()).toMatch(/7d 用尽\s*2/)
    expect(view.get('[data-testid="audio-batch"]').text()).toBe('一键降智检测')
    expect(view.getComponent(AccountCard).get('[data-testid="audio-check"]').text()).toContain('降智检测')
    expect(view.getComponent(AccountCard).text()).toContain('7d 用尽')
    audioApi.overview.mockResolvedValue({ 42: quota, 43: both, 44: { category: 'restricted', schedulable: true } })
    await vi.advanceTimersByTimeAsync(10001)
    expect(view.get('[data-testid="category-restricted"]').text()).toMatch(/其他受限\s*1/)
    expect(categories().slice(-7)).toEqual(['category-restricted', 'category-paused', 'category-degraded', 'category-abnormal', 'category-verification', 'category-deleted', 'category-unconfirmed'])
  })

  it('resolves automatic sort on the server before pagination, including restored filters', async () => {
    const view = mountView()
    await flushPromises()
    const sort = view.get('select[aria-label="排序"]')
    expect((sort.element as HTMLSelectElement).value).toBe('auto')
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ sort_by: 'last_used_at', sort_order: 'desc' })
    for (const [category, field, order] of [
      ['exhausted_5h', 'reset_5h', 'asc'], ['available', 'last_used_at', 'desc'],
      ['paused', 'disabled_at', 'desc'], ['degraded', 'audio_checked_at', 'desc'],
      ['verification', 'access_confirmed_at', 'desc'], ['deleted', 'access_confirmed_at', 'desc'],
      ['exhausted_7d', 'reset_7d', 'asc']
    ]) {
      await view.get('[data-testid="category-' + category + '"]').trigger('click')
      await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: category, sort_by: field, sort_order: order })
    }
    await sort.setValue('name')
    await sort.setValue('auto')
    await flushPromises()
    view.unmount()
    mountView()
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: 'exhausted_7d', sort_by: 'reset_7d', sort_order: 'asc' })
  })

  it.each(['', 'available'])('refreshes automatic recent use across pages without a quota change (%s)', async status => {
    localStorage.setItem('account-filter-values', JSON.stringify({ status }))
    const page = { total: 2, page: 1, page_size: 1, pages: 2 }
    const other = { ...listRow, id: 43, last_used_at: '2026-12-20T01:00:00Z' }
    listAccounts.mockResolvedValue({ ...page, items: [listRow] })
    const available = { category: 'available', schedulable: true }
    audioApi.overview.mockResolvedValue({ 42: available, 43: available })
    listWithEtag.mockResolvedValueOnce({ etag: 'recent', data: { ...page, items: [other] } })
    const view = mountView()
    await flushPromises()
    expect(view.getComponent(AccountCard).props('account').id).toBe(42)
    await vi.advanceTimersByTimeAsync(10001)
    expect(listWithEtag).toHaveBeenCalledWith(1, expect.any(Number),
      expect.objectContaining({ status, sort_by: 'last_used_at', sort_order: 'desc' }), { etag: null })
    expect(view.getComponent(AccountCard).props('account').id).toBe(43)
    expect(getBatchTodayStats).toHaveBeenLastCalledWith([43])
    const reads = getBatchTodayStats.mock.calls.length
    await vi.advanceTimersByTimeAsync(10000)
    expect(listWithEtag.mock.lastCall?.[3]).toEqual({ etag: 'recent' })
    expect(getBatchTodayStats).toHaveBeenCalledTimes(reads)
    expect(getBatchUsage.mock.calls.every(([, force]) => !force)).toBe(true)
  })

  it('keeps live counts and selection on the same account when recent use changes the order', async () => {
    const second = { ...listRow, id: 43 }
    const page = { total: 2, page: 1, page_size: 20, pages: 1 }
    listAccounts.mockResolvedValue({ ...page, items: [listRow, second] })
    audioApi.liveConcurrency.mockResolvedValue({ 42: 1, 43: 0 })
    listWithEtag.mockResolvedValue({ data: { ...page, items: [second, listRow] } })
    const view = await selectFirstCard()
    await vi.advanceTimersByTimeAsync(10001)
    const cards = view.findAllComponents(AccountCard)
    expect(cards.map(c => c.props('account').id)).toEqual([43, 42])
    expect(cards.map(c => c.props('selected'))).toEqual([false, true])
    expect(cards.map(c => c.props('liveCount'))).toEqual([0, 1])
  })

  it('keeps the list stable in a dialog and catches up on return without polling unrelated sorts', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    const view = mountView()
    await flushPromises()
    await view.get('[title="详情"]').trigger('click')
    await vi.advanceTimersByTimeAsync(10001)
    expect(listWithEtag).not.toHaveBeenCalled()
    view.getComponent({ name: 'BaseDialog' }).vm.$emit('close')
    await flushPromises()
    hidden.mockReturnValue(true)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(10000)
    expect(listWithEtag).not.toHaveBeenCalled()
    hidden.mockReturnValue(false)
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(listWithEtag).toHaveBeenCalledTimes(1)
    await view.get('select[aria-label="排序"]').setValue('subscription_expires_at')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(10000)
    expect(listWithEtag).toHaveBeenCalledTimes(1)
  })

  it('skips verification and banned accounts in passive and manual usage batches', async () => {
    const row = { category: 'verification', verification: { confirmed_at: '2026-12-19T00:00:00Z' }, refreshable: false }
    audioApi.overview.mockResolvedValue({ 42: row, 43: { ...row, category: 'deleted' } })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(50)
    await view.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(getBatchUsage).not.toHaveBeenCalled()
    expect(view.find('[data-testid="manual-reauth"]').exists()).toBe(true)
    for (const category of ['verification', 'deleted']) {
      await view.get('[data-testid="category-' + category + '"]').trigger('click')
      await flushPromises()
      expect(view.find('[data-testid="audio-batch"]').exists()).toBe(false)
      expect(view.find('[data-test="manual-refresh"]').exists()).toBe(false)
    }
  })

  it('lets first-login verification stock reopen automatic login while banned stock stays blocked', async () => {
    listAccounts.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })
    const stock = {
      id: 91, order_id: 8, job_id: 11, name: '首次登录二验', email: 'new@example.invalid',
      category: 'verification', snapshot: { confirmed_at: '2026-12-19T00:00:00Z', source: 'login', reason: 'email_verification_required' },
      shop: '测试', paid_at: null, cost: 100, phone_cost: 0, total_cost: 100, currency: 'CNY',
      merchant: { platform: '16688', sourceId: '16688-s123', names: ['测试', '新店'], current: '新店' }
    }
    audioApi.overviewWithAccessStock.mockResolvedValue({ rows: {}, access_stock: [stock, { ...stock, id: 92, category: 'deleted' }] })
    const view = mountView()
    await flushPromises()
    await view.get('[data-testid="category-verification"]').trigger('click')
    await flushPromises()
    expect(view.get('[data-testid="access-stock"] a[target="_blank"]').text()).toBe('测试（新店）')
    expect(view.get('[data-testid="access-stock"] a[href="/admin/auto-login?order=8"]').text()).toContain('采购 #8')
    await view.get('[data-testid="stock-login"]').trigger('click')
    const dialog = view.getComponent(AccountLoginDialog)
    expect(dialog.props()).toMatchObject({ account: { id: 0, name: stock.name }, unit: 91 })
    dialog.vm.$emit('close')
    await flushPromises()
    await view.get('[data-testid="category-deleted"]').trigger('click')
    await flushPromises()
    expect(view.find('[data-testid="access-stock"]').exists()).toBe(true)
    expect(view.find('[data-testid="stock-login"]').exists()).toBe(false)
  })

  it('offers quota and diagnostic sorts and keeps the selected order across tabs', async () => {
    const view = mountView()
    await flushPromises()
    const sort = view.get('select[aria-label="排序"]')
    expect(sort.findAll('option').map(item => item.attributes('value'))).toEqual([
      'auto', 'remaining_5h', 'remaining_7d', 'reset_5h', 'reset_7d', 'subscription_expires_at', 'quota_updated',
      'audio_checked_at', 'disabled_at', 'access_confirmed_at', 'restriction_reset', 'updated_at', 'created_at', 'last_used_at', 'priority', 'name'
    ])
    await sort.setValue('remaining_7d')
    await flushPromises()
    await view.get('[data-testid="category-available"]').trigger('click')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: 'available', sort_by: 'remaining_7d', sort_order: 'desc' })
    await sort.setValue('reset_5h')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ sort_by: 'reset_5h', sort_order: 'asc' })
    await sort.setValue('subscription_expires_at')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: 'available', sort_by: 'subscription_expires_at', sort_order: 'asc' })
  })

  it('remembers compact mode and restores the controls when unchecked', async () => {
    const view = mountView()
    await flushPromises()
    expect(view.find('.quota-actions').exists()).toBe(true)
    await view.get('[data-testid="compact-cards"]').setValue(true)
    expect(view.find('.quota-actions').exists()).toBe(false)
    expect(localStorage.getItem('account-cards-compact')).toBe('true')
    view.unmount()
    const reopened = mountView()
    await flushPromises()
    expect(reopened.getComponent(AccountCard).props('compact')).toBe(true)
    await reopened.get('[data-testid="compact-cards"]').setValue(false)
    expect(reopened.find('.quota-actions').exists()).toBe(true)
  })

  it('restores filter preferences without saving searches or selecting accounts on reopen', async () => {
    const view = mountView()
    await flushPromises()
    const filters = { status: 'paused' }
    const controls = view.getComponent(AccountTableFilters)
    await view.get('[data-testid="category-paused"]').trigger('click')
    controls.vm.$emit('change')
    controls.vm.$emit('update:searchQuery', 'one-time query')
    await vi.advanceTimersByTimeAsync(310)
    await view.getComponent(AccountCard).get('input').setValue(true)
    expect(view.getComponent(AccountCard).props('selected')).toBe(true)
    expect(JSON.parse(localStorage.getItem('account-filter-values')!)).toEqual(filters)
    view.unmount()
    const reopened = mountView()
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ ...filters, search: '' })
    expect(reopened.getComponent(AccountCard).props('selected')).toBe(false)
  })

  it('discards removed type, status and training filter preferences', async () => {
    localStorage.setItem('account-filter-values', JSON.stringify({ type: 'oauth', status: 'active', privacy_mode: 'training_on' }))
    const view = mountView()
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ status: '' })
    expect(listAccounts.mock.lastCall?.[2]).not.toHaveProperty('privacy_mode')
    expect(audioApi.overview).toHaveBeenCalledWith({ search: '' })
    expect(listAccounts.mock.lastCall?.[2]).not.toHaveProperty('type')
    expect(view.get('[data-testid="category-all"]').attributes('aria-pressed')).toBe('true')
  })

  it('refreshes matching quota across pages even for accounts excluded from audio tests', async () => {
    const row = { category: 'abnormal', schedulable: false, refreshable: true, testable: false }
    audioApi.overview.mockResolvedValue({
      42: row, 43: row, 44: row, 45: row, 46: row, 47: row, 48: row,
      49: { ...row, category: 'paused' }, 50: { ...row, refreshable: false }
    })
    const view = mountView()
    await flushPromises()
    await view.get('[data-testid="category-abnormal"]').trigger('click')
    view.getComponent(AccountTableFilters).vm.$emit('update:searchQuery', 'niu')
    await vi.advanceTimersByTimeAsync(350)
    await view.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(audioApi.overview).toHaveBeenCalledWith({ search: 'niu' })
    expect(getBatchUsage.mock.calls.filter(([, force]) => force)).toEqual([
      [[42, 43, 44, 45, 46, 47], true], [[48], true]
    ])
    expect(audioApi.check).not.toHaveBeenCalled()
  })

  it('saves server refresh settings and polls only local data on a quota change', async () => {
    const view = mountView()
    await flushPromises()
    await view.get('[data-testid="auto-refresh"]').trigger('click')
    await flushPromises()
    await view.get('[data-testid="refresh-minutes-5"]').trigger('click')
    await flushPromises()
    expect(audioApi.saveRefreshSettings).toHaveBeenLastCalledWith(true, 5)
    await view.get('[data-testid="auto-refresh-enabled"]').setValue(false)
    await flushPromises()
    expect(audioApi.saveRefreshSettings).toHaveBeenLastCalledWith(false, 5)
    audioApi.overview.mockResolvedValue({ 42: { category: 'available', schedulable: true, quota_updated: '2026-12-18T01:10:31Z' } })
    await vi.advanceTimersByTimeAsync(10001)
    expect(listWithEtag).toHaveBeenCalledTimes(1)
    expect(getBatchUsage.mock.calls.every(([, force]) => !force)).toBe(true)
    expect(localStorage.getItem('account-auto-refresh')).toBeNull()
  })

  it('opens details without duplicating the quota windows or buttons', async () => {
    audioApi.overview.mockResolvedValue({ 42: { category: 'available', schedulable: true, subscription_expires_at: '2027-01-13T12:30:00Z' } })
    const view = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await view.get('[title="详情"]').trigger('click')
    const detail = view.get('[data-test="detail"]')
    expect(detail.text()).toContain('订阅到期时间')
    expect(detail.text()).toContain('2027')
    expect(detail.text()).not.toContain('5h')
    expect(detail.text()).not.toContain('7d')
    expect(detail.find('.quota-actions').exists()).toBe(false)
    expect(getById).not.toHaveBeenCalled()
  })

  it.each([
    ['[aria-label="common.edit"]', EditAccountModalStub],
    ['[data-testid="card-stats"]', AccountStatsModalStub]
  ] as const)('loads full data before opening %s', async (selector, modal) => {
    const view = mountView()
    await flushPromises()
    await view.get(selector).trigger('click')
    await flushPromises()
    expect(getById).toHaveBeenCalledWith(42)
    expect(view.getComponent(modal).props('account')).toEqual(fullAccount)
    expect(view.getComponent(modal).props('show')).toBe(true)
  })

  it('keeps the editor closed when details cannot be loaded', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    getById.mockRejectedValueOnce(new Error('offline'))
    const view = mountView()
    await flushPromises()
    await view.get('[aria-label="common.edit"]').trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalled()
    expect(view.getComponent(EditAccountModalStub).props('show')).toBe(false)
  })
})
