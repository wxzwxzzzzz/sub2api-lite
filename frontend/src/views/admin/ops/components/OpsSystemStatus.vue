<script setup lang="ts">
import { computed } from 'vue'
import type { OpsSystemStatus, OpsJobHeartbeat } from '@/api/admin/ops'
import { formatDateTime, formatMemorySizeMB, formatOpsDuration } from '../utils/opsFormatters'

const props = defineProps<{ status: OpsSystemStatus }>()
const metrics = computed(() => props.status.system_metrics)
const jobs = computed(() => props.status.job_heartbeats ?? [])
const names: Record<string, string> = {
  ops_metrics_collector: '指标采集', ops_alert_evaluator: '告警检查', ops_cleanup: '数据清理',
  ops_preaggregation_hourly: '每小时汇总', ops_preaggregation_daily: '每日汇总', ops_scheduled_reports: '定时报表'
}
function unsuccessful(job: OpsJobHeartbeat) {
  return !!job.last_error_at && (!job.last_success_at || Date.parse(job.last_error_at) > Date.parse(job.last_success_at))
}
const errors = computed(() => jobs.value.filter(unsuccessful))
const percent = (value?: number | null) => value == null ? '—' : value.toFixed(1) + '%'
const health = (ok?: boolean | null) => ok == null ? '—' : ok ? '正常' : '异常'
const cards = computed(() => {
  const m = metrics.value
  return [
    { name: 'CPU', value: percent(m?.cpu_usage_percent) },
    { name: '内存', value: percent(m?.memory_usage_percent) },
    { name: '数据库', value: health(m?.db_ok), ok: m?.db_ok },
    { name: 'Redis', value: health(m?.redis_ok), ok: m?.redis_ok },
    { name: '协程数', value: m?.goroutine_count?.toLocaleString('zh-CN') ?? '—' },
    { name: '排队请求', value: m?.concurrency_queue_depth ?? '—' },
    { name: '后台任务', value: errors.value.length ? errors.value.length + ' 项失败' : jobs.value.length ? jobs.value.length + ' 项' : '—',
      ok: errors.value.length ? false : undefined }
  ]
})
</script>

<template>
  <section class="card p-4 tabular-nums">
    <header class="mb-4 flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-sm font-semibold">系统状态</h2>
      <span class="text-xs text-gray-500 dark:text-gray-400">
        {{ metrics ? '最近采样 ' + formatDateTime(metrics.created_at) : '暂无系统采样' }} · 不随历史时段变化
      </span>
    </header>
    <div class="grid grid-cols-3 gap-4 lg:grid-cols-7">
      <div v-for="item in cards" :key="item.name">
        <div class="mb-1.5 text-xs text-gray-500 dark:text-gray-400">{{ item.name }}</div>
        <strong class="text-lg font-semibold" :class="item.ok == null ? '' : item.ok ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'">
          {{ item.value }}
        </strong>
      </div>
    </div>
    <details class="mt-4 border-t border-gray-100 pt-3 dark:border-dark-700">
      <summary class="cursor-pointer text-xs text-primary-600 dark:text-primary-400">资源用量与后台任务明细</summary>
      <div class="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-xs text-gray-500 dark:text-gray-400">
        <span>内存 {{ formatMemorySizeMB(metrics?.memory_used_mb) }} / {{ formatMemorySizeMB(metrics?.memory_total_mb) }}</span>
        <span>数据库连接 · 活跃 {{ metrics?.db_conn_active ?? '—' }} / 空闲 {{ metrics?.db_conn_idle ?? '—' }} / 等待 {{ metrics?.db_conn_waiting ?? '—' }} / 上限 {{ metrics?.db_max_open_conns ?? '—' }}</span>
        <span>Redis 连接 · 共 {{ metrics?.redis_conn_total ?? '—' }} / 空闲 {{ metrics?.redis_conn_idle ?? '—' }} / 上限 {{ metrics?.redis_pool_size ?? '—' }}</span>
      </div>
      <div v-if="jobs.length" class="mt-4 overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead class="bg-gray-50 text-gray-500 dark:bg-dark-900 dark:text-gray-400">
            <tr><th>任务</th><th>上次运行</th><th>上次成功</th><th>耗时</th><th>最近结果</th></tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="job in jobs" :key="job.job_name">
              <td :title="job.job_name">{{ names[job.job_name] ?? job.job_name }}</td>
              <td>{{ job.last_run_at ? formatDateTime(job.last_run_at) : '—' }}</td>
              <td>{{ job.last_success_at ? formatDateTime(job.last_success_at) : '—' }}</td>
              <td>{{ formatOpsDuration(job.last_duration_ms) }}</td>
              <td class="max-w-80 break-words" :class="{ 'text-rose-500': unsuccessful(job) }">
                {{ unsuccessful(job) ? job.last_error || '失败' : job.last_result || (job.last_success_at ? '成功' : '—') }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </details>
  </section>
</template>

<style scoped>
th, td { @apply px-2 py-2 font-normal; }
th, td:not(:last-child) { @apply whitespace-nowrap; }
</style>
