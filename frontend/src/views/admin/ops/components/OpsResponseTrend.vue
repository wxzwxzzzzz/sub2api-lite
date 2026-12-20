<script setup lang="ts">
import { computed, ref } from 'vue'
import { useMutationObserver } from '@vueuse/core'
import { Line } from 'vue-chartjs'
import { CategoryScale, Chart, LinearScale, LineElement, PointElement, Tooltip, type ChartOptions } from 'chart.js'
import type { OpsThroughputTrendPoint } from '@/api/admin/ops'
import { formatDateTime, formatOpsDuration } from '../utils/opsFormatters'

Chart.register(CategoryScale, LinearScale, LineElement, PointElement, Tooltip)
const props = defineProps<{ points: OpsThroughputTrendPoint[] }>()
const mode = ref<'time' | 'speed'>('time')
const root = document.documentElement
const dark = ref(root.classList.contains('dark'))
useMutationObserver(root, () => { dark.value = root.classList.contains('dark') }, { attributeFilter: ['class'] })
const chart = computed(() => {
  const line = (label: string, key: 'avg_first_token_ms' | 'avg_duration_ms' | 'avg_output_tps', color: string) => ({
    label, data: props.points.map(p => p[key] ?? null), borderColor: color, backgroundColor: color,
    borderWidth: 2, pointRadius: props.points.length < 100 ? 2 : 1, pointHoverRadius: 4,
    spanGaps: false, tension: 0.15, cubicInterpolationMode: 'monotone' as const
  })
  return {
    labels: props.points.map(p => formatDateTime(p.bucket_start).slice(0, 11)),
    datasets: mode.value === 'time'
      ? [line('首个 Token', 'avg_first_token_ms', '#3784ed'), line('总时长', 'avg_duration_ms', '#9871e9')]
      : [line('输出速度', 'avg_output_tps', '#0dad9c')]
  }
})
const hasData = computed(() => chart.value.datasets.some(d => d.data.some(v => v != null)))
const options = computed<ChartOptions<'line'>>(() => {
  const color = dark.value ? '#94a3b8' : '#64748b'
  const labels = chart.value.labels
  const showDay = labels[0]?.slice(0, 5) !== labels[labels.length - 1]?.slice(0, 5)
  const speed = mode.value === 'speed'
  return {
    responsive: true, maintainAspectRatio: false, animation: false, interaction: { mode: 'index', intersect: false },
    plugins: { legend: { display: false }, tooltip: { padding: 12, boxHeight: 9, boxWidth: 9, boxPadding: 4,
      callbacks: { label: ctx => ctx.dataset.label + '  ' + (speed ? Number(ctx.raw).toFixed(1) + ' tok/s' : formatOpsDuration(Number(ctx.raw))) } } },
    scales: {
      x: { grid: { display: false }, border: { display: false }, ticks: {
        color, maxRotation: 0, autoSkipPadding: 14, font: { size: 11 },
        callback(value) {
          const label = this.getLabelForValue(Number(value))
          return showDay ? label.split(' ') : label.slice(-5)
        }
      } },
      y: { beginAtZero: true, grid: { drawTicks: false, color: dark.value ? '#334155' : '#e5eaf0' },
        border: { display: false, dash: [4, 4] }, ticks: {
          color, maxTicksLimit: 5, padding: 10, font: { size: 11 },
          callback: v => speed ? v : Number(v) / 1000 + 's'
        } }
    }
  }
})
</script>

<template>
  <section class="card min-w-0 p-4">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-sm font-semibold">平均响应趋势</h2>
      <div class="flex items-center gap-3 text-xs text-gray-500 dark:text-gray-400">
        <span v-for="line in chart.datasets" :key="line.label" class="inline-flex items-center gap-1.5">
          <i class="h-2 w-2 rounded-full" :style="{ backgroundColor: line.borderColor }" />
          {{ line.label }}{{ mode === 'speed' ? ' (tok/s)' : '' }}
        </span>
        <button type="button" class="text-primary-600 hover:underline dark:text-primary-400"
          @click="mode = mode === 'speed' ? 'time' : 'speed'">{{ mode === 'speed' ? '看时长' : '看速度' }}</button>
      </div>
    </div>
    <div class="relative h-44 min-w-0">
      <Line v-if="hasData" :data="chart" :options="options" aria-label="平均响应趋势" />
      <p v-else class="grid h-full place-items-center text-sm text-gray-500">所选时段暂无有效样本</p>
    </div>
  </section>
</template>
