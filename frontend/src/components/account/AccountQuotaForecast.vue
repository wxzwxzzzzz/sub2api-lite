<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { t } from '@/messages'
import { languageTag } from '@/messages/locale'
import { forecastDisplay, forecastNumber, forecastTimestamp, type AccountForecastRead } from '@/utils/accountQuotaForecast'

const { supported, read, now } = defineProps<{
  supported: boolean
  read?: AccountForecastRead
  now: number
}>()

const key = 'admin.accounts.weeklyForecast.'
const display = computed(() => forecastDisplay(supported, read, now))
const estimate = computed(() => display.value.state === 'expected' ? display.value.at : undefined)
const note = computed(() => t(key + display.value.state))
const dateFormat = computed(() => new Intl.DateTimeFormat(languageTag.value, {
  timeZone: 'Asia/Shanghai', year: 'numeric', month: 'short', day: 'numeric',
  hour: '2-digit', minute: '2-digit', hourCycle: 'h23'
}))
const numberFormat = computed(() => new Intl.NumberFormat(languageTag.value, { maximumFractionDigits: 2 }))
const formatTime = (value: string) => dateFormat.value.format(Date.parse(value))

const detail = computed(() => {
  if (read?.kind !== 'ready' || display.value.state === 'unsupported' || display.value.state === 'stale') return null
  const { daily_used_pct, projected_week_pct, projected_month_pct, reset_at } = read.item
  if (!reset_at || !Number.isFinite(forecastTimestamp(reset_at))) return null
  return {
    usage: [
      ['today', daily_used_pct],
      ['nextWeek', projected_week_pct],
      ['nextMonth', projected_month_pct]
    ].filter((metric): metric is [string, number] => forecastNumber(metric[1]))
      .map(([label, value]) => ({ label: t(key + label), value: numberFormat.value.format(value) })),
    reset: reset_at
  }
})
</script>

<template>
  <component :is="detail ? 'details' : 'div'" class="min-w-0 rounded-md bg-gray-50 px-2 py-1.5 text-[11px] leading-4 text-gray-600 dark:bg-dark-900/55 dark:text-gray-300"
    data-testid="weekly-forecast">
    <component :is="detail ? 'summary' : 'div'" class="forecast-summary flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-0.5"
      :class="detail && 'cursor-pointer rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500'"
      :title="estimate ? undefined : note">
      <span class="font-medium">{{ t(key + 'label') }}</span>
      <template v-if="estimate">
        <span class="text-gray-600 dark:text-gray-300">{{ note }}</span>
        <time class="min-w-0 font-medium tabular-nums text-amber-700 [overflow-wrap:anywhere] dark:text-amber-300"
          :datetime="estimate">{{ formatTime(estimate) }} ({{ t(key + 'beijing') }})</time>
      </template>
      <span v-else class="min-w-0 [overflow-wrap:anywhere]"
        :class="display.state === 'exhausted' ? 'font-medium text-rose-700 dark:text-rose-300' : ''">{{ note }}</span>
      <span v-if="detail" class="ml-auto inline-flex shrink-0 self-center text-gray-500 dark:text-gray-400">
        <Icon name="chevronDown" size="xs" aria-hidden="true" />
        <span class="sr-only">{{ t(key + 'details') }}</span>
      </span>
    </component>
    <template v-if="detail">
      <dl class="mt-1.5 grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-2 gap-y-1 border-t border-gray-200 pt-1.5 dark:border-dark-700">
        <template v-for="metric in detail.usage" :key="metric.label">
          <dt>{{ metric.label }}</dt>
          <dd class="text-right tabular-nums">{{ metric.value }}</dd>
        </template>
        <template v-if="detail.reset">
          <dt>{{ t(key + 'reset') }}</dt>
          <dd class="min-w-0 text-right tabular-nums [overflow-wrap:anywhere]">
            <time :datetime="detail.reset">{{ formatTime(detail.reset) }} ({{ t(key + 'beijing') }})</time>
          </dd>
        </template>
      </dl>
      <p v-if="detail.usage.length" class="mt-1 break-words text-gray-500 dark:text-gray-400">{{ t(key + 'units') }}</p>
    </template>
  </component>
</template>

<style scoped>
.forecast-summary { list-style: none; }
.forecast-summary::-webkit-details-marker { display: none; }
</style>
