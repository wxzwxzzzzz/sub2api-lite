<template>
  <div class="flex items-stretch gap-2 text-left text-xs">
    <span data-testid="latency-bar" class="w-1 shrink-0 rounded-full" :style="{ background: gradient }" aria-hidden="true" />
    <div class="grid grid-cols-[max-content_max-content] items-baseline gap-x-2 gap-y-0.5 text-gray-400 dark:text-gray-500">
      <span>{{ t('usage.latencyFirstToken') }}</span>
      <span class="font-medium tabular-nums" :class="first && LATENCY_TEXT_CLASSES[first]">
        {{ formatDuration(row.first_token_ms) }}
      </span>
      <span>{{ t('usage.latencyDuration') }}</span>
      <span class="font-medium tabular-nums" :class="duration && LATENCY_TEXT_CLASSES[duration]">
        {{ formatDuration(row.duration_ms) }}
      </span>
      <span>{{ excludeFirstTokenTime ? t('usage.outputTps') : (zh ? '平均 TPS' : 'Average TPS') }}</span>
      <span
        data-testid="latency-tps" class="font-medium tabular-nums"
        :class="speed && LATENCY_TEXT_CLASSES[speed]" :title="t(excludeFirstTokenTime ? 'usage.outputTpsExcludingFirstTokenHint' : 'usage.outputTpsHint')"
      >{{ formatUsageOutputRate(tps) }}</span>
      <span>{{ t('usage.latencyCacheRate') }}</span>
      <span
        data-testid="latency-cache-rate" class="font-medium tabular-nums"
        :class="cacheRate && LATENCY_TEXT_CLASSES.good" :title="cacheHint"
      >{{ cacheRate ?? '-' }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import type { UsageLog } from '@/types'
import { cacheCreationValue } from '@/utils/cacheCreation'
import { formatUsageCacheRate } from '@/utils/usageCacheRate'
import {
  LATENCY_BAR_COLORS,
  LATENCY_TEXT_CLASSES,
  durationSeverity,
  firstTokenSeverity,
  formatUsageOutputRate,
  tpsSeverity,
  usageOutputRate,
} from '@/utils/latencyHealth'

const { row, excludeFirstTokenTime = false } = defineProps<{ row: UsageLog, excludeFirstTokenTime?: boolean }>()
const first = computed(() => row.first_token_ms == null ? null : firstTokenSeverity(row.first_token_ms))
const duration = computed(() => row.duration_ms == null ? null : durationSeverity(row.duration_ms))
const tps = computed(() => usageOutputRate(row, excludeFirstTokenTime))
const speed = computed(() => tps.value == null ? null : tpsSeverity(tps.value))
const cacheRate = computed(() => formatUsageCacheRate(row))
const cacheHint = computed(() => cacheRate.value ? t('usage.cacheRateHint', {
  input: (row.input_tokens ?? 0).toLocaleString(),
  read: (row.cache_read_tokens ?? 0).toLocaleString(),
  write: cacheCreationValue(row).toLocaleString('zh-CN'),
}) : undefined)

const gradient = computed(() => {
  const total = duration.value ?? 'good'
  const start = LATENCY_BAR_COLORS[first.value ?? total]
  const middle = LATENCY_BAR_COLORS[total]
  const end = LATENCY_BAR_COLORS[speed.value ?? total]
  // 缓存率占最后四分之一，独立于上面三项的速度分档。
  return `linear-gradient(to bottom, ${start} 22.5%, ${middle} 37.5%, ${end} 52.5%, ${end} 75%, ${LATENCY_BAR_COLORS.good} 75%)`
})

function formatDuration(ms: number | null): string {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return '-'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(2)}s`
  const totalSec = Math.round(ms / 1000)
  if (totalSec < 3600) return `${Math.floor(totalSec / 60)}m ${totalSec % 60}s`
  return `${Math.floor(totalSec / 3600)}h ${Math.floor((totalSec % 3600) / 60)}m`
}
</script>
