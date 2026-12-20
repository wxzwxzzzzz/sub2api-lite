import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import type { DashboardStats } from '@/types'
import DashboardView from '../DashboardView.vue'
import { useAdminSettingsStore } from '@/stores/adminSettings'

const getDashboardOverview = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin/ops', () => ({ opsAPI: { getDashboardOverview } }))

const { overview, getStats, getUserUsageTrend, getUserSpendingRanking } = vi.hoisted(() => ({
  overview: vi.fn(),
  getStats: vi.fn(),
  getUserUsageTrend: vi.fn(),
  getUserSpendingRanking: vi.fn()
}))

vi.mock('@/api/admin/accountAudio', () => ({ accountAudio: { overview } }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    dashboard: {
      getStats,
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
  today_account_cost: 1399.25,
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
    getStats.mockReset()
    getUserUsageTrend.mockReset()
    getUserSpendingRanking.mockReset()

    getStats.mockResolvedValue(createDashboardStats())
    getDashboardOverview.mockReset().mockResolvedValue({
      success_count: 70, request_count_total: 80, error_count_total: 0, upstream_429_count: 0,
      upstream_529_count: 0, upstream_error_count_excl_429_529: 0, ttft: { avg_ms: 215 },
      duration: { avg_ms: 2200 }, output_tps: { avg: 74.25, sample_count: 60 }
    })
  })

  function render() {
    return mount(DashboardView, {
      global: { stubs: {
        AppLayout: { template: '<div><slot /></div>' }, ApiAccessCard: true, LoadingSpinner: true, Icon: true,
        RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' }
      } }
    })
  }

  it('separates live usage from one-hour health and links today to the same dates', async () => {
    const wrapper = render()
    await flushPromises()
    expect(getUserUsageTrend).not.toHaveBeenCalled()
    expect(getUserSpendingRanking).not.toHaveBeenCalled()
    expect(getStats).toHaveBeenCalledTimes(1)
    const account = wrapper.get('a[href="/admin/accounts"]')
    expect(account.text()).toContain('1 / 6')
    for (const status of ['5h 用尽 1', '7d 用尽 2', '降智 1', '需二验 1', '已封禁 1']) {
      expect(account.text()).toContain(status)
    }
    const cards = wrapper.findAll('a[href="/usage?period=today"]')
    expect(cards).toHaveLength(4)
    expect(cards[0].text()).toContain('今日请求4累计 123')
    expect(cards[1].text()).toContain('累计 190')
    expect(cards[2].text()).toContain('累计 70.0%')
    expect(cards[3].text()).toContain('$1399.2500')
    expect(cards[3].text()).toContain('$9.4500')
    expect(wrapper.find('canvas').exists()).toBe(false)
    expect(getDashboardOverview).toHaveBeenCalledWith({ time_range: '1h', platform: 'openai', mode: 'raw' }, expect.anything())
    expect(wrapper.text()).toContain('87.50%')
    expect(wrapper.text()).toContain('215 ms')
    expect(wrapper.text()).toContain('74.3 tok/s')
    expect(wrapper.find('a[href="/admin/ops"]').exists()).toBe(true)
    overview.mockRejectedValueOnce(new Error('unavailable'))
    getStats.mockResolvedValueOnce({ ...createDashboardStats(), today_requests: 17 })
    await wrapper.get('button[aria-label="common.refresh"]').trigger('click')
    await flushPromises()
    expect(getStats).toHaveBeenCalledTimes(2)
    expect(getDashboardOverview).toHaveBeenCalledTimes(2)
    expect(overview).toHaveBeenCalledTimes(2)
    expect(account.text()).toContain('— / 6')
    expect(cards[0].text()).toContain('今日请求17')
    wrapper.unmount()
  })

  it('keeps usage available on an ops error and hides monitoring when disabled', async () => {
    getDashboardOverview.mockRejectedValueOnce(new Error('offline'))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('今日请求4')
    expect(wrapper.text()).toContain('admin.ops.failedToLoadOverview')
    wrapper.unmount()
    useAdminSettingsStore().opsMonitoringEnabled = false
    const disabled = render()
    await flushPromises()
    expect(getDashboardOverview).toHaveBeenCalledTimes(1)
    expect(disabled.text()).not.toContain('运行状况')
    disabled.unmount()
  })
})
