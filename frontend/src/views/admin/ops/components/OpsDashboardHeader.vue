<script setup lang="ts">
import { computed } from 'vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import Icon from '@/components/icons/Icon.vue'
import { dateRange, rangeBounds, shortPresets, type DateRange } from '@/utils/dateRange'
import { formatDateTimeLocalInput } from '@/utils/format'

const tabs = [
  { id: 'requests', title: '请求诊断', icon: 'chartBar' },
  { id: 'accounts', title: '账号与上游', icon: 'users' },
  { id: 'system', title: '系统与告警', icon: 'server' }
] as const
export type OpsTab = typeof tabs[number]['id']

const props = defineProps<{
  tab: OpsTab
  timeRange: string
  customPreset?: string | null
  customStartTime?: string | null
  customEndTime?: string | null
  loading: boolean
  lastUpdated: Date | null
  countdown?: number
  fullscreen?: boolean
}>()
const emit = defineEmits<{
  'update:tab': [value: OpsTab]
  'update:timeRange': [value: string]
  'update:customTimeRange': [from: string, to: string, preset?: string]
  refresh: []
  openSettings: []
  toggleFullscreen: []
}>()

const period = computed<DateRange>(() => {
  if (props.timeRange === 'custom' && props.customStartTime && props.customEndTime) {
    if (props.customPreset) return dateRange(props.customPreset)
    return {
      startDate: formatDateTimeLocalInput(Date.parse(props.customStartTime) / 1000),
      endDate: formatDateTimeLocalInput(Date.parse(props.customEndTime) / 1000),
      preset: null
    }
  }
  return dateRange(props.timeRange === '24h' ? 'last24Hours' : props.timeRange === 'custom' ? '1h' : props.timeRange)
})

function handleTimeRangeChange(range: DateRange) {
  const preset = range.preset
  if (preset && (shortPresets.includes(preset) || preset === 'last24Hours')) {
    emit('update:timeRange', preset === 'last24Hours' ? '24h' : preset)
    return
  }
  const { from, to } = rangeBounds(range)
  if (preset) emit('update:customTimeRange', from, to, preset)
  else emit('update:customTimeRange', from, to)
}

</script>

<template>
  <header class="flex flex-wrap items-center justify-between gap-3">
    <nav aria-label="运维监控" class="inline-flex max-w-full gap-1 overflow-x-auto rounded-xl bg-gray-100 p-1 dark:bg-dark-800">
      <button v-for="item in tabs" :key="item.id" type="button" :data-tab="item.id"
        :aria-current="tab === item.id ? 'page' : undefined"
        class="flex shrink-0 items-center gap-2 rounded-lg px-3.5 py-2 text-sm font-medium transition-colors"
        :class="tab === item.id ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white'"
        @click="emit('update:tab', item.id)">
        <Icon :name="item.icon" size="sm" />{{ item.title }}
      </button>
    </nav>
    <div class="flex flex-wrap items-center gap-2">
      <span v-if="lastUpdated" class="mr-1 hidden text-xs tabular-nums text-gray-500 xl:inline dark:text-gray-400">
        {{ lastUpdated.toLocaleTimeString('zh-CN', { hour12: false }) }} 更新<span v-if="countdown"> · {{ countdown }}s</span>
      </span>
      <DateRangePicker v-bind="period" :quick="shortPresets" precise :max-days="31" @change="handleTimeRangeChange" />
      <button class="tool" type="button" aria-label="刷新" title="刷新" :disabled="loading" @click="emit('refresh')">
        <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
      </button>
      <button class="tool" type="button" aria-label="运维设置" title="运维设置" @click="emit('openSettings')">
        <Icon name="cog" size="sm" />
      </button>
      <button class="tool" type="button" :title="fullscreen ? '退出全屏 (Esc)' : '全屏'"
        :aria-label="fullscreen ? '退出全屏' : '全屏'" @click="emit('toggleFullscreen')">
        <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path :d="fullscreen ? 'M3 9h6V3m6 0v6h6M3 15h6v6m6 0v-6h6' : 'M3 9V3h6m6 0h6v6M3 15v6h6m6 0h6v-6'" />
        </svg>
      </button>
    </div>
  </header>
</template>

<style scoped>
.tool {
  @apply inline-flex h-9 w-9 items-center justify-center rounded-lg border border-gray-200 bg-white text-gray-500 hover:bg-gray-50 hover:text-primary-600 disabled:opacity-60 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300 dark:hover:bg-dark-700;
}
</style>
