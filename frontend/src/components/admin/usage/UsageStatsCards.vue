<template>
  <div class="grid grid-cols-2 gap-3 tabular-nums xl:grid-cols-5" :class="{ 'embedded mt-4': embedded }" aria-live="polite">
    <div class="card col-span-2 p-4 xl:col-span-1">
      <p class="stat-label">{{ t('usage.totalRequests') }}<Icon name="document" size="sm" class="text-blue-500" /></p>
      <p class="my-1 text-xl font-bold">{{ stats?.total_requests?.toLocaleString('zh-CN') || '0' }}</p>
      <p class="stat-details">{{ t('usage.inSelectedRange') }}</p>
    </div>
    <div class="card p-4">
      <p class="stat-label">{{ t('usage.tokenUsage') }}<Icon name="bolt" size="sm" class="text-amber-500" /></p>
      <p class="my-1 text-xl font-bold" :title="stats?.total_tokens?.toLocaleString('zh-CN')">{{ formatTokens(stats?.total_tokens) }}</p>
      <p class="stat-details">
        <span>{{ t('usage.in') }} {{ formatTokens(stats?.total_input_tokens) }}</span>
        <span>{{ t('usage.out') }} {{ formatTokens(stats?.total_output_tokens) }}</span>
        <span>{{ t('usage.cacheTotal') }} {{ formatTokens(stats?.total_cache_tokens) }}</span>
      </p>
    </div>
    <div class="card p-4">
      <p class="stat-label">{{ t('usage.cacheHitRate') }}<Icon name="database" size="sm" class="text-cyan-500" /></p>
      <p class="my-1 text-xl font-bold">{{ percent(hitRate) }}</p>
      <p class="stat-details">
        <span>{{ t('usage.cacheReadTokensLabel') }} {{ formatTokens(stats?.total_cache_read_tokens) }}</span>
        <span :title="creation.title">{{ t('usage.cacheCreationTokensLabel') }} {{ creation.label }}</span>
      </p>
    </div>
    <div class="card p-4">
      <p class="stat-label">{{ t('usage.actualSpending') }}<Icon name="dollar" size="sm" class="text-green-500" /></p>
      <p class="my-1 break-all text-xl font-bold text-green-600">{{ formatUsageCost(stats?.total_actual_cost) }}</p>
      <p class="stat-details">
        <span v-if="showAccountCost && totalAccountCost != null" class="text-orange-500">
          {{ t('usage.accountCost') }} {{ formatUsageCost(totalAccountCost) }}
        </span>
        <span>
          {{ t('usage.standardCost') }}
          <span :class="{ 'line-through': strikeStandardCost }">{{ formatUsageCost(stats?.total_cost) }}</span>
        </span>
      </p>
    </div>
    <div class="card p-4">
      <p class="stat-label">{{ t('usage.avgDuration') }}<Icon name="clock" size="sm" class="text-purple-500" /></p>
      <p class="my-1 text-xl font-bold">{{ formatDuration(stats?.average_duration_ms || 0) }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { cacheCreationSummary } from '@/utils/cacheCreation'
import { t } from '@/messages'
import type { AdminUsageStatsResponse } from '@/api/admin/usage'
import type { UsageStatsResponse } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import { cacheHitRate, formatTokens, formatUsageCost, percent } from '@/components/charts/modelTokenTrend'

const props = withDefaults(defineProps<{
  stats: (AdminUsageStatsResponse | UsageStatsResponse) | null
  showAccountCost?: boolean
  strikeStandardCost?: boolean
  embedded?: boolean
}>(), {
  showAccountCost: true,
  strikeStandardCost: false,
})

const creation = computed(() => cacheCreationSummary(
  formatTokens(props.stats?.total_cache_creation_tokens), props.stats?.total_requests ?? 0, props.stats ?? {}
))

const hitRate = computed(() => cacheHitRate(
  props.stats?.total_input_tokens, props.stats?.total_cache_read_tokens, props.stats?.total_cache_creation_tokens
))

const totalAccountCost = computed(() =>
  props.stats && 'total_account_cost' in props.stats ? props.stats.total_account_cost : null
)

const formatDuration = (ms: number) =>
  ms < 1000 ? `${ms.toFixed(0)}ms` : `${(ms / 1000).toFixed(2)}s`
</script>

<style scoped>
.embedded > .card {
  @apply rounded-xl border-0 bg-gray-50 p-3 shadow-none dark:bg-dark-900;
}
.stat-label {
  @apply flex items-center justify-between gap-2 text-sm text-gray-500 dark:text-gray-400;
}
.stat-details {
  @apply flex flex-wrap gap-x-2 gap-y-1 text-xs text-gray-500 dark:text-gray-400;
}
</style>
