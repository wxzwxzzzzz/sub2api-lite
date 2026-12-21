<script setup lang="ts">
import { computed, ref } from 'vue'
import { opsAPI, type OpsAccountPerformance, type OpsDashboardSnapshotV2Response, type OpsWindow } from '@/api/admin/ops'
import type { RequestView } from './OpsDiagnosticRequests.vue'
import OpsConcurrencyCard from './OpsConcurrencyCard.vue'
import OpsSwitchRateTrendChart from './OpsSwitchRateTrendChart.vue'
import { formatOpsDuration } from '../utils/opsFormatters'
import { useOpsData } from '../utils/useOpsData'

const props = defineProps<{
  scope: OpsWindow
  snapshot: OpsDashboardSnapshotV2Response
  refreshToken: number
  realtime: boolean
  timeRange: string
  upstreamLimit?: number | null
}>()
const emit = defineEmits<{ inspect: [view: RequestView]; upstream: [status?: number] }>()
const { data, loading, failed, reload } = useOpsData(() => props.scope,
  (scope, signal) => opsAPI.getAccountPerformance(scope, { signal }))
const overview = computed(() => props.snapshot.overview)
const points = computed(() => props.snapshot.throughput_trend.points ?? [])
const switches = computed(() => points.value.reduce((count, p) => count + (p.switch_count ?? 0), 0))
const rate = computed(() => overview.value.request_count_sla ? overview.value.upstream_error_rate * 100 : null)
const duration = ref(false)
const slowest = computed(() => {
  const field = duration.value ? 'avg_duration_ms' : 'avg_first_token_ms'
  return (data.value ?? []).filter(row => row[field] != null)
    .sort((a, b) => Number(b[field]) - Number(a[field]) || b.requests - a.requests)
})
const mostFailed = computed(() => (data.value ?? []).filter(row => row.failures > 0)
  .sort((a, b) => b.failures - a.failures || b.failures / b.requests - a.failures / a.requests))
const ranks = computed(() => [
  { label: '响应最慢的账号', rows: slowest.value, failures: false },
  { label: '失败最多的账号', rows: mostFailed.value, failures: true }
])
function inspect(id: number, name: string) {
  emit('inspect', { title: '全部', kind: 'all', account: { id, name } })
}
function inspectRank(row: OpsAccountPerformance, failures: boolean) {
  const account = { id: row.account_id, name: row.name || '#' + row.account_id }
  emit('inspect', failures ? { title: '失败', kind: 'error', account }
    : { title: '响应最慢', kind: 'success', sort: duration.value ? 'duration_desc' : 'ttft_desc', account })
}
</script>

<template>
  <section class="card px-4 py-3">
    <div class="grid grid-cols-2 gap-3 tabular-nums lg:grid-cols-4">
      <div class="metric"><span>账号切换</span><strong>{{ switches.toLocaleString('zh-CN') }} 次</strong></div>
      <button type="button" class="metric hover:text-primary-600" @click="emit('upstream', 429)">
        <span>429 限流 ›</span><strong :class="{ 'text-amber-600': overview.upstream_429_count }">{{ overview.upstream_429_count }}</strong>
      </button>
      <button type="button" class="metric hover:text-primary-600" @click="emit('upstream', 529)">
        <span>529 过载 ›</span><strong :class="{ 'text-amber-600': overview.upstream_529_count }">{{ overview.upstream_529_count }}</strong>
      </button>
      <div class="metric"><span>其他上游错误</span>
        <strong :class="{ 'text-rose-600': rate != null && upstreamLimit != null && rate > upstreamLimit }">{{ overview.upstream_error_count_excl_429_529 }}</strong>
      </div>
    </div>
    <div class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-gray-100 pt-3 text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400">
      <span>上游异常包含重试后成功的记录。本时段最终失败 {{ overview.error_count_total }} 次。</span>
      <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="emit('upstream')">全部上游错误 ›</button>
    </div>
  </section>
  <div class="grid min-w-0 gap-4" :class="{ 'lg:grid-cols-2': realtime }">
    <div v-if="realtime" class="h-[310px] min-w-0">
      <OpsConcurrencyCard :platform-filter="scope.platform" :group-id-filter="scope.group_id" :refresh-token="refreshToken" @inspect="inspect" />
    </div>
    <div class="h-[310px] min-w-0">
      <OpsSwitchRateTrendChart :points="points" :loading="false" :time-range="timeRange" :fullscreen="false" />
    </div>
  </div>
  <p v-if="failed" role="alert" class="card p-5 text-sm">账号统计加载失败 <button type="button" class="text-primary-600" @click="reload">重试</button></p>
  <div v-else class="grid min-w-0 gap-4 lg:grid-cols-2" :aria-busy="loading">
    <section v-for="rank in ranks" :key="rank.label" class="card min-w-0 p-4">
      <header class="mb-3 flex min-h-7 items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ rank.label }}</h2>
        <span v-if="rank.failures">仅统计已分配账号的失败请求</span>
        <div v-else class="flex gap-3">
          <button type="button" :aria-pressed="!duration" class="aria-pressed:text-primary-600 dark:aria-pressed:text-primary-400" @click="duration = false">首个 Token</button>
          <button type="button" :aria-pressed="duration" class="aria-pressed:text-primary-600 dark:aria-pressed:text-primary-400" @click="duration = true">总时长</button>
        </div>
      </header>
      <div v-if="rank.rows.length" class="max-h-64 overflow-y-auto">
        <table class="w-full text-left text-sm tabular-nums">
          <thead class="sticky top-0 bg-gray-50 text-xs text-gray-500 dark:bg-dark-900 dark:text-gray-400">
            <tr><th>账号名称</th><th>{{ rank.failures ? '失败 / 请求' : '有效样本' }}</th>
              <th>{{ rank.failures ? '失败率' : duration ? '平均总时长' : '平均首个 Token' }}</th></tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="row in rank.rows" :key="row.account_id" class="cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700/50" @click="inspectRank(row, rank.failures)">
              <td class="max-w-44 truncate">
                <button type="button" class="max-w-full truncate align-middle hover:text-primary-600 hover:underline" :title="row.name">{{ row.name || '#' + row.account_id }}</button>
              </td>
              <td>{{ rank.failures ? row.failures + ' / ' + row.requests : duration ? row.duration_samples : row.first_token_samples }}</td>
              <td :class="{ 'text-rose-600 dark:text-rose-400': rank.failures }">
                {{ rank.failures ? (row.failures / row.requests * 100).toFixed(1) + '%' : formatOpsDuration(duration ? row.avg_duration_ms : row.avg_first_token_ms) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="py-8 text-center text-sm text-gray-500">{{ loading ? '加载中…' : rank.failures ? '没有可归到账号的失败请求' : '暂无有效样本' }}</p>
    </section>
  </div>
</template>

<style scoped>
.metric { @apply flex flex-col gap-1 px-2 text-left; }
.metric span { @apply text-xs text-gray-500 dark:text-gray-400; }
.metric strong { @apply text-xl font-semibold; }
th, td { @apply whitespace-nowrap px-2 py-2 font-normal; }
th:not(:first-child), td:not(:first-child) { @apply text-right; }
</style>
