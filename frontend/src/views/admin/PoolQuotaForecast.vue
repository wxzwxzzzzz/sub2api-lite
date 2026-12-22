<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, shallowRef } from 'vue'
import { t } from '@/messages'
import { languageTag, zh } from '@/messages/locale'
import type { ChannelAccount } from '@/api/channels'
import { poolSchedulingAPI, type AccountForecast } from '@/api/poolScheduling'

const props = defineProps<{ channelId: number; accounts: ChannelAccount[] }>()
const items = shallowRef<AccountForecast[]>([])
const loading = shallowRef(false)
const failed = shallowRef(false)
const controller = new AbortController()
const names = computed(() => new Map(props.accounts.map(account => [account.id, account.name])))
const unknown = computed(() => zh.value ? '未知' : 'Unknown')
const dateFormat = computed(() => new Intl.DateTimeFormat(languageTag.value, {
  timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', hourCycle: 'h23'
}))

function amount(n: number | null) {
  if (n == null || !Number.isFinite(n) || n < 0) return unknown.value
  return n.toLocaleString(languageTag.value, { maximumSignificantDigits: 12 })
}

function time(timestamp: string | null) {
  if (!timestamp) return unknown.value
  const ms = Date.parse(timestamp)
  return Number.isFinite(ms) ? dateFormat.value.format(ms) : unknown.value
}

async function load() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  try {
    const data = await poolSchedulingAPI.forecast(props.channelId, controller.signal)
    if (data?.items !== null && !Array.isArray(data?.items)) throw new Error('Invalid forecast')
    items.value = data.items ?? []
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}
onMounted(load)
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <div class="space-y-3">
    <div class="flex items-center justify-between gap-3">
      <h4 class="font-semibold">{{ zh ? '本池账号额度' : 'Account usage in this pool' }}</h4>
      <button type="button" class="btn btn-sm btn-secondary" :disabled="loading" @click="load">{{ t('common.refresh') }}</button>
    </div>
    <div id="forecast-notes" class="space-y-1 text-xs leading-5 text-gray-600 dark:text-gray-300">
      <p>{{ zh ? '用量单位为周额度百分点，100 代表一周额度。按可靠历史估算未来 7 天和 30 天的消耗，可超过 100。30 天预测不代表月额度上限。' : 'Usage is in percentage points of weekly quota. 100 equals one week’s quota. Forecasts for the next 7 and 30 days use reliable history and may exceed 100. The 30-day estimate is not a monthly cap.' }}</p>
      <p>{{ zh ? '时间为北京时间（UTC+8）。今日消耗仅累计账号当日可验证的全局增量，缺少证据时显示未知。' : 'Beijing time (UTC+8). Today includes only verified consumption across all pools for this account. Missing evidence is shown as unknown.' }}</p>
    </div>
    <p v-if="loading" role="status">{{ t('common.loading') }}</p>
    <p v-else-if="failed" role="alert" class="text-red-700 dark:text-red-300">
      {{ zh ? '无法读取额度预测，请刷新重试。' : 'Unable to load forecasts. Refresh to retry.' }}
    </p>
    <p v-else-if="!items.length" role="status">{{ zh ? '本池暂无额度数据。' : 'No quota data for this pool yet.' }}</p>
    <div v-else class="max-h-[52vh] overflow-auto rounded-lg border border-gray-200 focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-dark-600"
      role="region" :aria-label="zh ? '按账号查看额度预测' : 'Quota forecasts by account'" tabindex="0">
      <table class="forecast w-full text-left text-xs tabular-nums" aria-describedby="forecast-notes">
        <caption class="sr-only">{{ zh ? '本池额度预测（周额度百分点）' : 'Pool forecast in percentage points of weekly quota' }}</caption>
        <thead>
          <tr>
            <th scope="col">{{ zh ? '账号' : 'Account' }}</th>
            <th scope="col">{{ zh ? '周额度已用' : 'Weekly usage' }}</th>
            <th scope="col">{{ zh ? '今日消耗' : 'Today' }}</th>
            <th scope="col">{{ zh ? '未来 7 天' : 'Next 7 days' }}</th>
            <th scope="col">{{ zh ? '未来 30 天' : 'Next 30 days' }}</th>
            <th scope="col">{{ zh ? '预计耗尽' : 'Estimated exhaustion' }}</th>
            <th scope="col">{{ zh ? '重置时间' : 'Reset time' }}</th>
            <th scope="col">{{ zh ? '样本数' : 'Samples' }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in items" :key="row.account_id">
            <th scope="row" class="left-0 sticky bg-white dark:bg-dark-800">
              <div class="w-24 break-all sm:w-32">{{ names.get(row.account_id) || `#${row.account_id}` }}</div>
            </th>
            <td>{{ amount(row.week_used_pct) }}</td>
            <td>{{ amount(row.daily_used_pct) }}</td>
            <td>{{ amount(row.projected_week_pct) }}</td>
            <td>{{ amount(row.projected_month_pct) }}</td>
            <td>{{ time(row.exhaust_at) }}</td>
            <td>{{ time(row.reset_at) }}</td>
            <td>{{ amount(row.samples) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<style scoped>
.forecast th, .forecast td { @apply border-b border-gray-100 px-3 py-3 dark:border-dark-700; }
.forecast thead th { @apply sticky top-0 z-10 whitespace-nowrap bg-gray-50 font-medium text-gray-600 dark:bg-dark-900 dark:text-gray-300; }
.forecast thead th:first-child { @apply left-0 z-20; }
.forecast td { @apply whitespace-nowrap; }
</style>
