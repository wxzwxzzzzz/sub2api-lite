<template>
  <section class="card grid grid-cols-2 gap-px overflow-hidden bg-gray-100 dark:bg-dark-700"
    :class="{ 'md:grid-cols-3 lg:grid-cols-5': interactive }"
    :aria-label="t('admin.ops.overview')">
    <component v-for="item in metrics" :key="item.label" :is="interactive && item.preset ? 'button' : 'div'"
      :type="interactive && item.preset ? 'button' : undefined"
      class="group min-w-0 bg-white p-4 text-left tabular-nums dark:bg-dark-800"
      :data-metric="item.preset?.sort ?? item.preset?.kind"
      :title="interactive ? item.action : undefined"
      :class="[interactive ? 'transition-colors hover:bg-gray-50 dark:hover:bg-dark-700' : 'sm:p-5',
        interactive && active === (item.preset?.sort ?? item.preset?.kind) ? 'shadow-[inset_0_-3px_0_0_var(--accent)] [--accent:#0d9488]' : '']"
      @click="interactive && item.preset && emit('openRequestDetails', item.preset)">
      <span class="flex items-center justify-between gap-1 text-xs font-medium text-gray-500 sm:text-sm dark:text-dark-400">
        {{ item.label }}
        <Icon v-if="interactive && item.preset" name="chevronRight" size="sm" class="shrink-0 text-gray-400 group-hover:text-primary-500" />
      </span>
      <strong class="mt-2 block text-2xl font-semibold tracking-tight"
        :class="item.warning ? 'text-rose-600 dark:text-rose-400' : 'text-gray-900 dark:text-white'">
        {{ item.value }} <span v-if="item.unit" class="text-sm font-normal tracking-normal text-gray-500 dark:text-dark-400">{{ item.unit }}</span>
      </strong>
      <span class="mt-1 block text-xs" :class="item.hintWarning ? 'text-rose-600 dark:text-rose-400' : 'text-gray-500 dark:text-dark-400'">{{ item.hint }}</span>
    </component>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { formatOpsDuration as duration } from '../utils/opsFormatters'
import type { OpsDashboardOverview } from '@/api/admin/ops'
import type { OpsRequestDetailsPreset } from './OpsRequestDetailsModal.vue'

const props = defineProps<{ overview: OpsDashboardOverview; interactive?: boolean; active?: string; ttftLimit?: number | null }>()
const emit = defineEmits<{ openRequestDetails: [preset: OpsRequestDetailsPreset] }>()
const { t, locale } = useI18n()
const number = (n: number) => n.toLocaleString(locale.value)
interface Metric {
  action?: string
  warning?: boolean
  hintWarning?: boolean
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
  const ttftWarning = props.ttftLimit != null && o.ttft?.p99_ms != null && o.ttft.p99_ms > props.ttftLimit
  const result: Metric[] = [
    {
      label: t('admin.ops.personal.successRate'), action: '查看全部请求',
      value: total ? (100 * o.success_count / total).toFixed(2) + '%' : '—',
      hint: t('admin.ops.personal.successOfTotal', { success: number(o.success_count), total: number(total) }),
      preset: { title: t('admin.ops.requestDetails.title'), kind: 'all' }
    },
    {
      label: t('admin.ops.avgTtft'), action: '按首个 Token 延迟从高到低查看', hintWarning: ttftWarning, value: duration(o.ttft?.avg_ms),
      hint: ttftWarning ? 'P99 ' + duration(o.ttft.p99_ms) + ' > ' + duration(props.ttftLimit) : 'P95 · ' + duration(o.ttft?.p95_ms),
      preset: { title: t('admin.ops.ttftLabel'), kind: 'success', sort: 'ttft_desc' }
    },
    {
      label: t('admin.ops.avgLatency'), action: '按总时长从长到短查看', value: duration(o.duration?.avg_ms),
      hint: 'P95 · ' + duration(o.duration?.p95_ms),
      preset: { title: t('admin.ops.latencyDuration'), kind: 'success', sort: 'duration_desc' }
    },
    {
      label: t('admin.ops.personal.outputSpeed'), action: '按单次请求输出速度从低到高查看',
      preset: { title: t('admin.ops.personal.outputSpeed'), kind: 'success', sort: 'output_tps_asc' }, value: speed == null ? '—' : speed.toFixed(1),
      unit: speed == null ? '' : 'tok/s',
      hint: t('admin.ops.outputTpsSamples', { count: o.output_tps ? number(o.output_tps.sample_count) : '—' })
    }
  ]
  if (props.interactive) result.push({
    label: '失败请求', value: number(o.error_count_total), warning: o.error_count_total > 0,
    action: '只看最终失败的请求', preset: { title: '失败请求', kind: 'error' },
    hint: total ? '失败率 ' + (100 * o.error_count_total / total).toFixed(2) + '%' : '暂无请求'
  })
  return result
})
</script>
