<template>
  <AppLayout>
    <div class="space-y-5">
      <ApiAccessCard />
      <div v-if="loading" class="flex justify-center py-12"><LoadingSpinner /></div>
      <div v-else-if="!stats && chartFailed" class="card flex items-center justify-center gap-3 p-6 text-sm text-gray-500" role="alert">
        {{ t('admin.dashboard.failedToLoad') }}
        <button type="button" class="btn btn-secondary" @click="loadDashboardStats">{{ t('common.refresh') }}</button>
      </div>
      <template v-else-if="stats">
        <div class="grid grid-cols-2 gap-3 xl:grid-cols-[minmax(0,1.6fr)_repeat(4,minmax(0,1fr))]">
          <router-link to="/admin/accounts" class="card col-span-2 min-w-0 p-4 transition-colors hover:border-primary-400 xl:col-span-1">
            <div class="flex items-center justify-between gap-2 text-sm text-gray-500 dark:text-gray-400">
              {{ zh ? '当前可用 / 全部账号' : 'Available / all accounts' }}
              <Icon name="users" size="sm" class="text-primary-500" />
            </div>
            <div class="my-1 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ counts ? formatNumber(counts.available) : '—' }} / {{ formatNumber(counts?.[''] ?? stats.total_accounts) }}
            </div>
            <div class="flex flex-wrap gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
              <template v-if="counts">
                <span v-for="[key, cn, en] in otherCategories" :key="key" class="whitespace-nowrap">
                  {{ zh ? cn : en }} <b class="tabular-nums">{{ formatNumber(counts[key]) }}</b>
                </span>
              </template>
              <span v-else>{{ accountsLoading ? t('common.loading') : t('admin.dashboard.failedToLoad') }}</span>
            </div>
          </router-link>
          <router-link v-for="item in metrics" :key="item.label" to="/usage"
            class="card min-w-0 p-4 transition-colors hover:border-primary-400">
            <div class="flex items-center justify-between gap-2 text-sm text-gray-500 dark:text-gray-400">
              {{ item.label }}<Icon :name="item.icon" size="sm" class="text-primary-500" />
            </div>
            <div class="my-1 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ item.value }}</div>
            <div class="flex flex-wrap gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
              <span v-for="hint in item.hints" :key="hint">{{ hint }}</span>
            </div>
          </router-link>
        </div>

        <TokenTrendCard v-model="range" :points="trendData" :generated-at="generatedAt"
          :loading="chartsLoading" :failed="chartFailed" @change="loadChartData" @refresh="loadDashboardStats" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, shallowRef, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { adminAPI } from '@/api/admin'
import { accountAudio } from '@/api/admin/accountAudio'
import { categoryCounts, overviewCategories } from '@/utils/accountOverview'
import type { DashboardStats, TrendDataPoint } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import TokenTrendCard from '@/components/charts/TokenTrendCard.vue'
import { cacheHitRate, formatTokens, lastDayRange, percent } from '@/components/charts/modelTokenTrend'
import ApiAccessCard from './ApiAccessCard.vue'

const { t, locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const appStore = useAppStore()
const stats = ref<DashboardStats | null>(null)
const counts = shallowRef<ReturnType<typeof categoryCounts> | null>(null)
const accountsLoading = ref(false)
const otherCategories = computed(() => overviewCategories.filter(([key]) =>
  key && key !== 'available' && counts.value?.[key]))
const loading = ref(false)
const chartsLoading = ref(false)
const chartFailed = ref(false)
const trendData = shallowRef<TrendDataPoint[]>([])
const generatedAt = ref('')
const range = ref(lastDayRange())
let chartLoadSeq = 0
let accountLoadSeq = 0

const toFiniteNumber = (value: unknown): number => {
  const numberValue = Number(value)
  return Number.isFinite(numberValue) ? numberValue : 0
}

const formatNumber = (value: number | null | undefined): string => {
  return toFiniteNumber(value).toLocaleString()
}

const formatCost = (value: number | null | undefined): string => {
  const safeValue = toFiniteNumber(value)
  if (safeValue >= 1000) {
    return (safeValue / 1000).toFixed(2) + 'K'
  } else if (safeValue >= 1) {
    return safeValue.toFixed(2)
  } else if (safeValue >= 0.01) {
    return safeValue.toFixed(3)
  }
  return safeValue.toFixed(4)
}

const formatDuration = (ms: number): string => {
  if (ms >= 1000) {
    return `${(ms / 1000).toFixed(2)}s`
  }
  return `${Math.round(ms)}ms`
}

const metrics = computed(() => {
  const s = stats.value
  if (!s) return []
  const today = zh.value ? '今日 ' : 'Today '
  return [
    { label: zh.value ? '累计请求' : 'Total requests', icon: 'chart', value: formatNumber(s.total_requests),
      hints: [today + formatNumber(s.today_requests), t('usage.avgDuration') + ' ' + formatDuration(s.average_duration_ms)] },
    { label: t('dashboard.totalTokens'), icon: 'bolt', value: formatTokens(s.total_tokens),
      hints: [today + formatTokens(s.today_tokens)] },
    { label: zh.value ? '累计缓存命中率' : 'Overall cache hit rate', icon: 'database',
      value: percent(cacheHitRate(s.total_input_tokens, s.total_cache_read_tokens, s.total_cache_creation_tokens)),
      hints: [t('usage.cacheReadTokensLabel') + ' ' + formatTokens(s.total_cache_read_tokens),
        t('usage.cacheCreationTokensLabel') + ' ' + formatTokens(s.total_cache_creation_tokens)] },
    { label: zh.value ? '累计账号成本' : 'Total account cost', icon: 'dollar', value: '$' + formatCost(s.total_account_cost),
      hints: [today + '$' + formatCost(s.today_account_cost)] }
  ] as const
})

async function loadAccountCounts() {
  const seq = ++accountLoadSeq
  accountsLoading.value = true
  try {
    const rows = await accountAudio.overview({})
    if (seq === accountLoadSeq) counts.value = categoryCounts(rows)
  } catch {
    if (seq === accountLoadSeq) counts.value = null
  } finally {
    if (seq === accountLoadSeq) accountsLoading.value = false
  }
}

const loadDashboardSnapshot = async (includeStats: boolean) => {
  const currentSeq = ++chartLoadSeq
  if (includeStats && !stats.value) {
    loading.value = true
  }
  chartsLoading.value = true
  chartFailed.value = false
  try {
    const response = await adminAPI.dashboard.getSnapshotV2({
      start_date: range.value.startDate,
      end_date: range.value.endDate,
      granularity: range.value.granularity,
      include_stats: includeStats,
      include_trend: true,
      period: range.value.rolling ? 'last24h' : undefined,
      trend_by_model: true,
      include_model_stats: false,
      include_group_stats: false
    })
    if (currentSeq !== chartLoadSeq) return
    if (includeStats && response.stats) {
      stats.value = response.stats
    }
    trendData.value = response.trend || []
    generatedAt.value = response.generated_at
  } catch (error) {
    if (currentSeq !== chartLoadSeq) return
    chartFailed.value = true
    appStore.showError(t('admin.dashboard.failedToLoad'))
    console.error('Error loading dashboard snapshot:', error)
  } finally {
    if (currentSeq === chartLoadSeq) {
      loading.value = false
      chartsLoading.value = false
    }
  }
}

const loadDashboardStats = () => {
  void loadAccountCounts()
  return loadDashboardSnapshot(true)
}
const loadChartData = () => loadDashboardSnapshot(false)

onMounted(loadDashboardStats)
</script>
