<template>
  <AppLayout>
    <div class="space-y-5">
      <ApiAccessCard />
      <div class="flex items-center gap-3">
        <h2 class="font-semibold text-gray-900 dark:text-white">账号与用量</h2>
        <span v-if="updated" class="text-xs tabular-nums text-gray-500">更新于 {{ updated }}</span>
        <router-link to="/usage" class="ml-auto text-sm text-primary-600 hover:underline dark:text-primary-400">
          使用记录与趋势 →
        </router-link>
        <button type="button" class="btn btn-secondary btn-sm gap-1.5" :disabled="loading" :aria-label="t('common.refresh')" @click="refresh">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />{{ t('common.refresh') }}
        </button>
      </div>
      <div v-if="loading && !stats" class="flex justify-center py-12"><LoadingSpinner /></div>
      <div v-else-if="!stats && failed" class="card flex items-center justify-center gap-3 p-6 text-sm text-gray-500" role="alert">
        {{ t('admin.dashboard.failedToLoad') }}
        <button type="button" class="btn btn-secondary" @click="refresh">{{ t('common.refresh') }}</button>
      </div>
      <template v-else-if="stats">
        <div class="grid grid-cols-2 gap-3 xl:grid-cols-[minmax(0,1.6fr)_repeat(4,minmax(0,1fr))]">
          <router-link to="/admin/accounts" class="card col-span-2 min-w-0 p-4 transition-colors hover:border-primary-400 xl:col-span-1">
            <div class="flex items-center justify-between gap-2 text-sm text-gray-500 dark:text-gray-400">
              当前可用 / 全部账号
              <Icon name="users" size="sm" class="text-primary-500" />
            </div>
            <div class="my-1 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ counts ? formatNumber(counts.available) : '—' }} / {{ formatNumber(counts?.[''] ?? stats.total_accounts) }}
            </div>
            <div class="flex flex-wrap gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
              <template v-if="counts">
                <span v-for="[key, label] in otherCategories" :key="key" class="whitespace-nowrap">
                  {{ label }} <b class="tabular-nums">{{ formatNumber(counts[key]) }}</b>
                </span>
              </template>
              <span v-else>{{ accountsLoading ? t('common.loading') : t('admin.dashboard.failedToLoad') }}</span>
            </div>
          </router-link>
          <router-link v-for="item in metrics" :key="item.label" to="/usage?period=today"
            class="card min-w-0 p-4 transition-colors hover:border-primary-400">
            <div class="flex items-center justify-between gap-2 text-sm text-gray-500 dark:text-gray-400">
              {{ item.label }}<Icon :name="item.icon" size="sm" class="text-primary-500" />
            </div>
            <div class="my-1 break-words text-2xl font-semibold tabular-nums text-gray-900 dark:text-white" :title="'title' in item ? item.title : undefined">{{ item.value }}</div>
            <div class="flex flex-wrap gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
              <span v-for="hint in item.hints" :key="hint">{{ hint }}</span>
            </div>
          </router-link>
        </div>
        <p v-if="failed" role="alert" class="text-sm text-amber-600">刷新失败，仍显示上次的用量。</p>
      </template>
      <DashboardOperations v-if="settings.opsMonitoringEnabled" :refresh-key="refreshKey" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, shallowRef, computed, onMounted } from 'vue'
import { t } from '@/messages'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { adminAPI } from '@/api/admin'
import { accountAudio } from '@/api/admin/accountAudio'
import { categoryCounts, overviewCategories } from '@/utils/accountOverview'
import type { DashboardStats } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import DashboardOperations from './DashboardOperations.vue'
import { cacheHitRate, formatTokens, formatUsageCost, percent } from '@/components/charts/modelTokenTrend'
import ApiAccessCard from './ApiAccessCard.vue'

const settings = useAdminSettingsStore()
const stats = ref<DashboardStats | null>(null)
const counts = shallowRef<ReturnType<typeof categoryCounts> | null>(null)
const accountsLoading = ref(false)
const otherCategories = computed(() => overviewCategories.filter(([key]) =>
  key && key !== 'available' && counts.value?.[key]))
const loading = ref(false)
const failed = ref(false)
const updated = ref('')
const refreshKey = ref(0)
const formatNumber = (value?: number) => (value ?? 0).toLocaleString('zh-CN')

const metrics = computed(() => {
  const s = stats.value
  if (!s) return []
  const total = '累计 '
  const hitRate = (input: number, read: number, created: number) => percent(cacheHitRate(input, read, created))
  return [
    { label: '今日请求', icon: 'chart', value: formatNumber(s.today_requests),
      hints: [total + formatNumber(s.total_requests)] },
    { label: '今日 Token', icon: 'bolt', value: formatTokens(s.today_tokens),
      title: formatNumber(s.today_tokens) + ' / ' + formatNumber(s.total_tokens), hints: [total + formatTokens(s.total_tokens)] },
    { label: '今日缓存命中率', icon: 'database',
      value: hitRate(s.today_input_tokens, s.today_cache_read_tokens, s.today_cache_creation_tokens),
      hints: [total + hitRate(s.total_input_tokens, s.total_cache_read_tokens, s.total_cache_creation_tokens)] },
    { label: '今日账号成本', icon: 'dollar', value: formatUsageCost(s.today_account_cost),
      hints: [total + formatUsageCost(s.total_account_cost)] }
  ] as const
})

async function loadAccountCounts() {
  const seq = refreshKey.value
  accountsLoading.value = true
  try {
    const rows = await accountAudio.overview({})
    if (seq === refreshKey.value) counts.value = categoryCounts(rows)
  } catch {
    if (seq === refreshKey.value) counts.value = null
  } finally {
    if (seq === refreshKey.value) accountsLoading.value = false
  }
}

async function refresh() {
  const seq = ++refreshKey.value
  loading.value = true
  failed.value = false
  void loadAccountCounts()
  try {
    const result = await adminAPI.dashboard.getStats()
    if (seq !== refreshKey.value) return
    stats.value = result
    updated.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch {
    if (seq === refreshKey.value) failed.value = true
  } finally {
    if (seq === refreshKey.value) loading.value = false
  }
}

onMounted(refresh)
</script>
