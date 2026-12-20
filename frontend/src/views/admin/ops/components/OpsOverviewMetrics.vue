<template>
  <section class="card grid grid-cols-2 gap-px overflow-hidden bg-gray-100 dark:bg-dark-700"
    :class="{ 'lg:grid-cols-4': interactive }"
    :aria-label="t('admin.ops.overview')">
    <component v-for="item in metrics" :key="item.label" :is="interactive && item.preset ? 'button' : 'div'"
      :type="interactive && item.preset ? 'button' : undefined"
      class="group min-w-0 bg-white p-4 text-left tabular-nums sm:p-5 dark:bg-dark-800"
      :class="{ 'transition-colors hover:bg-gray-50 dark:hover:bg-dark-700': interactive && item.preset }"
      @click="interactive && item.preset && emit('openRequestDetails', item.preset)">
      <span class="flex items-center justify-between gap-1 text-xs font-medium text-gray-500 sm:text-sm dark:text-dark-400">
        {{ item.label }}
        <Icon v-if="interactive && item.preset" name="chevronRight" size="sm" class="shrink-0 text-gray-400 group-hover:text-primary-500" />
      </span>
      <strong class="mt-2 block text-2xl font-semibold tracking-tight text-gray-900 dark:text-white">
        {{ item.value }} <span v-if="item.unit" class="text-sm font-normal tracking-normal text-gray-500 dark:text-dark-400">{{ item.unit }}</span>
      </strong>
      <span class="mt-1 block text-xs text-gray-500 dark:text-dark-400">{{ item.hint }}</span>
    </component>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { OpsDashboardOverview } from '@/api/admin/ops'
import type { OpsRequestDetailsPreset } from './OpsRequestDetailsModal.vue'

const props = defineProps<{ overview: OpsDashboardOverview; interactive?: boolean }>()
const emit = defineEmits<{ openRequestDetails: [preset: OpsRequestDetailsPreset] }>()
const { t, locale } = useI18n()
const number = (n: number) => n.toLocaleString(locale.value)
const duration = (ms?: number | null) =>
  ms == null ? '—' : ms < 1000 ? Math.round(ms) + ' ms' : (ms / 1000).toFixed(2) + ' s'

interface Metric {
  label: string
  value: string
  hint: string
  unit?: string
  preset?: OpsRequestDetailsPreset
}

const metrics = computed<Metric[]>(() => {
  const o = props.overview
  const total = o.request_count_total
  const speed = o.output_tps?.avg
  return [
    {
      label: t('admin.ops.personal.successRate'),
      value: total ? (100 * o.success_count / total).toFixed(2) + '%' : '—',
      hint: t('admin.ops.personal.successOfTotal', { success: number(o.success_count), total: number(total) }),
      preset: { title: t('admin.ops.requestDetails.title'), kind: 'all' }
    },
    {
      label: t('admin.ops.avgTtft'), value: duration(o.ttft?.avg_ms),
      hint: 'P95 · ' + duration(o.ttft?.p95_ms),
      preset: { title: t('admin.ops.ttftLabel'), kind: 'success', sort: 'ttft_desc' }
    },
    {
      label: t('admin.ops.avgLatency'), value: duration(o.duration?.avg_ms),
      hint: 'P95 · ' + duration(o.duration?.p95_ms),
      preset: { title: t('admin.ops.latencyDuration'), kind: 'success', sort: 'duration_desc' }
    },
    {
      label: t('admin.ops.personal.outputSpeed'), value: speed == null ? '—' : speed.toFixed(1),
      unit: speed == null ? '' : 'tok/s',
      hint: t('admin.ops.outputTpsSamples', { count: o.output_tps ? number(o.output_tps.sample_count) : '—' })
    }
  ]
})
</script>
