<script setup lang="ts">
import type { OpsDashboardOverview, OpsErrorTrendResponse, OpsThroughputTrendResponse, OpsMetricThresholds } from '@/api/admin/ops'
import type { OpsRequestDetailsPreset } from './OpsRequestDetailsModal.vue'
import OpsOverviewMetrics from './OpsOverviewMetrics.vue'
import OpsRequestActivity from './OpsRequestActivity.vue'
import OpsResponseTrend from './OpsResponseTrend.vue'

defineProps<{
  overview: OpsDashboardOverview
  traffic: OpsThroughputTrendResponse
  errors: OpsErrorTrendResponse
  active?: string
  thresholds?: OpsMetricThresholds
}>()
const emit = defineEmits<{ openRequestDetails: [preset: OpsRequestDetailsPreset] }>()
</script>

<template>
  <OpsOverviewMetrics :overview="overview" interactive :active="active" :ttft-limit="thresholds?.ttft_p99_ms_max"
    @open-request-details="emit('openRequestDetails', $event)" />
  <div v-if="overview.request_count_total" class="grid min-w-0 gap-4 lg:grid-cols-2">
    <section class="card min-w-0 p-4" aria-labelledby="ops-activity">
      <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
        <h2 id="ops-activity" class="text-sm font-semibold">请求趋势</h2>
        <div class="flex items-center gap-4 text-xs tabular-nums text-gray-500 dark:text-gray-400">
          <button class="inline-flex items-center gap-1.5 hover:underline" type="button"
            @click="emit('openRequestDetails', { title: '成功请求', kind: 'success' })">
            <span class="h-2 w-2 rounded-sm bg-[#0dad9c]" />成功 {{ overview.success_count.toLocaleString('zh-CN') }}
          </button>
          <button class="inline-flex items-center gap-1.5 hover:underline" type="button"
            @click="emit('openRequestDetails', { title: '失败请求', kind: 'error' })">
            <span class="h-2 w-2 rounded-sm bg-[#ef6479]" />失败 {{ overview.error_count_total.toLocaleString('zh-CN') }}
          </button>
        </div>
      </div>
      <OpsRequestActivity v-if="traffic.points?.length && traffic.bucket === errors.bucket"
        :traffic="traffic.points" :errors="errors.points ?? []" />
      <p v-else class="grid h-44 place-items-center text-sm text-gray-500">请求趋势暂不可用</p>
    </section>
    <OpsResponseTrend :points="traffic.points ?? []" />
  </div>
  <div v-else class="card p-6 text-center text-sm text-gray-500">所选时段没有请求，可切换到更长的时间范围。</div>
</template>
