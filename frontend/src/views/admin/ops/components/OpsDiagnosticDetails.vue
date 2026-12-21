<script setup lang="ts">
import { computed } from 'vue'
import {
  opsAPI, type OpsWindow, type OpsDashboardSnapshotV2Response,
  type OpsMetricThresholds, type OpsPercentiles
} from '@/api/admin/ops'
import { formatOpsDuration } from '../utils/opsFormatters'
import { useOpsData } from '../utils/useOpsData'
import OpsThroughputTrendChart from './OpsThroughputTrendChart.vue'
import OpsLatencyChart from './OpsLatencyChart.vue'
import OpsErrorDistributionChart from './OpsErrorDistributionChart.vue'
import OpsErrorTrendChart from './OpsErrorTrendChart.vue'
import OpsOpenAITokenStatsCard from './OpsOpenAITokenStatsCard.vue'

const props = defineProps<{
  scope: OpsWindow
  snapshot: OpsDashboardSnapshotV2Response
  thresholds?: OpsMetricThresholds
  timeRange: string
  showTokens: boolean
  refreshToken: number
}>()
const emit = defineEmits<{ errors: [type: 'request' | 'upstream']; requests: []; group: [id: number] }>()
const tokenBounds = computed(() => ({ start_time: props.scope.start_time, end_time: props.scope.end_time }))
const overview = computed(() => props.snapshot.overview)
const throughput = computed(() => props.snapshot.throughput_trend)
const { data: latency, loading: loadingLatency, failed: latencyFailed } = useOpsData(
  () => overview.value.success_count ? props.scope : null, (params, signal) => opsAPI.getLatencyHistogram(params, { signal }))
const { data: distribution, loading: loadingErrors, failed: errorsFailed } = useOpsData(
  () => overview.value.error_count_total ? props.scope : null, (params, signal) => opsAPI.getErrorDistribution(params, { signal }))
const anyErrors = computed(() => {
  const o = overview.value
  return o.error_count_total + o.upstream_error_count_excl_429_529 + o.upstream_429_count + o.upstream_529_count > 0
})
const pct = (value: number) => overview.value.request_count_sla ? (value * 100).toFixed(2) + '%' : '—'
const speed = (value: number | null | undefined) => value == null ? '—' : value.toFixed(1)
const output = computed(() => overview.value.output_tps)
const rateRows = computed(() => [
  { label: '请求 / 秒 (QPS)', value: overview.value.qps },
  { label: 'Token / 秒 (TPS)', value: overview.value.tps }
])
const latencyRows = computed(() => [
  { label: '首个 Token', value: overview.value.ttft },
  { label: '总时长', value: overview.value.duration }
])
const percentiles: (keyof OpsPercentiles)[] = ['p50_ms', 'p90_ms', 'p95_ms', 'p99_ms', 'max_ms']
</script>

<template>
  <div class="space-y-4" data-testid="diagnostic-details">
    <section class="card space-y-4 p-4 text-sm tabular-nums">
      <div class="flex flex-wrap items-center gap-x-7 gap-y-2">
        <span :class="{ 'text-rose-600': overview.request_count_sla && thresholds?.sla_percent_min != null && overview.sla * 100 < thresholds.sla_percent_min }">
          SLA 成功率 <b>{{ pct(overview.sla) }}</b>
        </span>
        <button class="hover:underline" :class="{ 'text-rose-600': thresholds?.request_error_rate_percent_max != null && overview.error_rate * 100 > thresholds.request_error_rate_percent_max }" type="button" @click="emit('errors', 'request')">
          SLA 失败率 <b>{{ pct(overview.error_rate) }}</b>
        </button>
        <span class="text-xs text-gray-500 dark:text-gray-400">SLA 排除了 {{ overview.business_limited_count }} 次额度、并发等业务限制</span>
      </div>
      <div class="grid gap-5 xl:grid-cols-[1.3fr_1fr]">
        <div class="overflow-auto">
          <table>
            <thead><tr><th>成功请求</th><th>P50</th><th>P90</th><th>P95</th><th>P99</th><th>最大</th></tr></thead>
            <tbody>
              <tr v-for="row in latencyRows" :key="row.label">
                <td>{{ row.label }}</td>
                <td v-for="key in percentiles" :key="key">{{ formatOpsDuration(row.value?.[key]) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="overflow-auto">
          <table>
            <thead><tr><th>流量</th><th>末 60 秒</th><th>峰值</th><th>时段平均</th></tr></thead>
            <tbody>
              <tr v-for="row in rateRows" :key="row.label">
                <td>{{ row.label }}</td>
                <td>{{ row.value?.partial ? '—' : row.value?.current?.toLocaleString('zh-CN') }}</td>
                <td>{{ row.value?.partial ? '—' : row.value?.peak?.toLocaleString('zh-CN') }}</td>
                <td>{{ row.value?.avg?.toLocaleString('zh-CN') }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <div data-testid="output-tps-card" class="flex flex-wrap items-center gap-x-6 gap-y-2 rounded-xl bg-gray-50 px-3 py-2.5 text-xs dark:bg-dark-900">
        <span class="font-medium">单次请求输出速度 (tok/s)</span>
        <span>平均 <b data-testid="output-tps-avg">{{ speed(output?.avg) }}</b></span>
        <span>P5 <b data-testid="output-tps-p5">{{ speed(output?.p5) }}</b></span>
        <span>P10 <b data-testid="output-tps-p10">{{ speed(output?.p10) }}</b></span>
        <span>P50 <b data-testid="output-tps-p50">{{ speed(output?.p50) }}</b></span>
        <span data-testid="output-tps-samples" class="text-gray-500 dark:text-gray-400">{{ output?.sample_count?.toLocaleString('zh-CN') ?? '—' }} 个有效样本</span>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400">单次输出速度按每次文本请求的输出 Token 数除以总时长计算。流量 TPS 包含输入、输出和缓存，峰值取最高的连续 60 秒。</p>
    </section>
    <p v-if="latencyFailed || errorsFailed" role="alert" class="text-sm text-rose-600">部分分布数据加载失败，请刷新重试。</p>
    <div v-if="overview.request_count_total" class="grid min-w-0 gap-4 lg:grid-cols-2">
      <div class="h-80 min-w-0" :class="{ 'lg:col-span-2': !overview.success_count }">
        <OpsThroughputTrendChart :points="throughput.points" :top-groups="throughput.top_groups ?? []"
          :loading="false" :time-range="timeRange" :fullscreen="false" @select-group="emit('group', $event)" @open-details="emit('requests')" />
      </div>
      <OpsLatencyChart v-if="overview.success_count && !latencyFailed" :latency-data="latency ?? null" :loading="loadingLatency" />
    </div>
    <div v-if="anyErrors" class="grid gap-4" :class="{ 'lg:grid-cols-2': overview.error_count_total }">
      <OpsErrorTrendChart :points="snapshot.error_trend.points" :loading="false" :time-range="timeRange"
        @open-request-errors="emit('errors', 'request')" @open-upstream-errors="emit('errors', 'upstream')" />
      <OpsErrorDistributionChart v-if="overview.error_count_total && !errorsFailed" :data="distribution ?? null"
        :loading="loadingErrors" @open-details="emit('errors', 'request')" />
    </div>
    <OpsOpenAITokenStatsCard v-if="showTokens" :bounds="tokenBounds" :platform-filter="scope.platform"
      :group-id-filter="scope.group_id" :refresh-token="refreshToken" />
  </div>
</template>

<style scoped>
table { @apply w-full whitespace-nowrap text-right text-xs; }
th { @apply font-medium text-gray-500 dark:text-gray-400; }
td, th { @apply px-2 py-2.5; }
td:first-child, th:first-child { @apply text-left; }
tr { @apply border-b border-gray-100 dark:border-dark-700; }
</style>
