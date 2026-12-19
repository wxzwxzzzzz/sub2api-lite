import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import type { DashboardStats } from '@/types'
import DashboardView from '../DashboardView.vue'

const { overview, getSnapshotV2, getUserUsageTrend, getUserSpendingRanking } = vi.hoisted(() => ({
  overview: vi.fn(),
  getSnapshotV2: vi.fn(),
  getUserUsageTrend: vi.fn(),
  getUserSpendingRanking: vi.fn()
}))

vi.mock('@/api/admin/accountAudio', () => ({ accountAudio: { overview } }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    dashboard: {
      getSnapshotV2,
      getUserUsageTrend,
      getUserSpendingRanking
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn()
  })
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: vi.fn()
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      locale: { value: 'zh' }, t: (key: string) => key
    })
  }
})

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

const createDashboardStats = (): DashboardStats => ({
  total_users: 0,
  today_new_users: 0,
  active_users: 0,
  hourly_active_users: 0,
  stats_updated_at: '',
  stats_stale: false,
  total_api_keys: 0,
  active_api_keys: 0,
  total_accounts: 6,
  normal_accounts: 3,
  error_accounts: 0,
  ratelimit_accounts: 0,
  overload_accounts: 0,
  total_requests: 123,
  total_input_tokens: 20,
  total_output_tokens: 90,
  total_cache_creation_tokens: 10,
  total_cache_read_tokens: 70,
  total_tokens: 190,
  total_cost: 0,
  total_actual_cost: 0,
  total_account_cost: 9.45,
  today_requests: 4,
  today_input_tokens: 0,
  today_output_tokens: 0,
  today_cache_creation_tokens: 0,
  today_cache_read_tokens: 0,
  today_tokens: 0,
  today_cost: 0,
  today_actual_cost: 0,
  today_account_cost: 0,
  average_duration_ms: 0,
  uptime: 0,
  rpm: 0,
  tpm: 0
})

describe('admin DashboardView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())

    overview.mockReset().mockResolvedValue({
      1: { category: 'available' },
      2: { category: 'exhausted_5h', five_full: true, seven_full: true },
      3: { category: 'exhausted_7d', seven_full: true },
      4: { category: 'degraded' },
      5: { category: 'verification' },
      6: { category: 'deleted' }
    })
    getSnapshotV2.mockReset()
    getUserUsageTrend.mockReset()
    getUserSpendingRanking.mockReset()

    getSnapshotV2.mockResolvedValue({
      generated_at: new Date().toISOString(),
      stats: createDashboardStats(),
      trend: [],
      models: []
    })
  })

  it('loads personal metrics without user rankings or user trends', async () => {
    const wrapper = mount(DashboardView, {
      global: { stubs: {
        AppLayout: { template: '<div><slot /></div>' }, ApiAccessCard: true, LoadingSpinner: true,
        Icon: true, DateRangePicker: true, ModelTokenTrend: true,
        RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' }
      } }
    })
    await flushPromises()
    expect(getUserUsageTrend).not.toHaveBeenCalled()
    expect(getUserSpendingRanking).not.toHaveBeenCalled()
    const cards = wrapper.findAll('a')
    expect(cards.map(link => link.attributes('href'))).toEqual(['/admin/accounts', '/usage', '/usage', '/usage', '/usage'])
    expect(wrapper.text()).not.toContain('admin.dashboard.totalUsers')
    expect(cards[0].text()).toContain('当前可用 / 全部账号')
    expect(cards[0].text()).toContain('1 / 6')
    for (const status of ['5h 用尽 1', '7d 用尽 2', '降智 1', '需二验 1', '已封禁 1']) {
      expect(cards[0].text()).toContain(status)
    }
    expect(cards[0].text()).not.toContain('暂停')
    expect(cards[1].text()).toContain('123')
    expect(cards[2].text()).toContain('190')
    expect(cards[3].text()).toContain('70.0%')
    expect(cards[4].text()).toContain('$9.45')

    const totals = cards.map(card => card.text())
    wrapper.getComponent({ name: 'ModelTokenTrend' }).vm.$emit('update:selectedModel', 'model-a')
    await wrapper.findAll('button[aria-pressed]')[1].trigger('click')
    await flushPromises()
    expect(overview).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('a').map(card => card.text())).toEqual(totals)

    overview.mockRejectedValueOnce(new Error('unavailable'))
    await wrapper.get('button[aria-label="common.refresh"]').trigger('click')
    await flushPromises()
    expect(overview).toHaveBeenCalledTimes(2)
    expect(cards[0].text()).toContain('— / 6')
    expect(cards[3].text()).toContain('70.0%')
    wrapper.unmount()
  })

  it('uses last 24 hours as default dashboard range', async () => {
    const wrapper = mount(DashboardView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          ApiAccessCard: true, LoadingSpinner: true,
          Icon: true,
          DateRangePicker: true,
          ModelTokenTrend: true,
          RouterLink: true
        }
      }
    })

    await flushPromises()

    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_date: formatLocalDate(yesterday),
      end_date: formatLocalDate(now),
      granularity: 'hour',
      period: 'last24h',
      trend_by_model: true,
      include_model_stats: false
    }))
    expect(wrapper.findAll('model-token-trend-stub')).toHaveLength(1)
    await wrapper.findAll('button[aria-pressed]')[1].trigger('click')
    await flushPromises()
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({
      granularity: 'day', period: 'last24h', include_stats: false, trend_by_model: true
    }))
    wrapper.findComponent({ name: 'DateRangePicker' }).vm.$emit('change', {
      preset: '7days', startDate: '2026-04-01', endDate: '2026-04-07'
    })
    await flushPromises()
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({
      period: undefined, granularity: 'day'
    }))
  })
})
