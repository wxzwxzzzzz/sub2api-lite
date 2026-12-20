<template>
  <div v-if="!overview && loading" class="space-y-5" role="status" :aria-label="t('common.loading')">
    <div class="card h-32 animate-pulse" />
    <div class="card h-80 animate-pulse" />
  </div>
  <div v-else-if="!overview" class="card flex items-center justify-center gap-3 p-8 text-sm" role="alert">
    {{ t('admin.ops.failedToLoadOverview') }}
    <button class="btn btn-secondary" type="button" @click="emit('refresh')">{{ t('common.refresh') }}</button>
  </div>
  <div v-else class="space-y-5" :aria-busy="loading">
    <OpsOverviewMetrics :overview="overview" interactive @open-request-details="emit('openRequestDetails', $event)" />

    <div class="grid min-w-0 gap-5 xl:grid-cols-[minmax(0,1.8fr)_minmax(320px,1fr)]">
      <section class="card min-w-0 p-4 sm:p-5" aria-labelledby="ops-activity">
        <div class="mb-5 flex flex-wrap items-center justify-between gap-3">
          <h2 id="ops-activity" class="flex items-center gap-2 font-semibold text-gray-900 dark:text-white">
            <Icon name="chartBar" size="sm" class="text-primary-500" />{{ t('admin.ops.personal.activity') }}
          </h2>
          <div class="flex items-center gap-4 text-xs tabular-nums">
            <button class="inline-flex items-center gap-1.5 hover:underline" type="button"
              @click="emit('openRequestDetails', { title: t('admin.ops.personal.succeeded'), kind: 'success' })">
              <span class="h-2.5 w-2.5 rounded-[3px] bg-[#0dad9c]" />
              {{ t('admin.ops.personal.succeeded') }} {{ number(overview.success_count) }}
            </button>
            <button class="inline-flex items-center gap-1.5 hover:underline" type="button" @click="emit('openErrorDetails', 'request')">
              <span class="h-2.5 w-2.5 rounded-[3px] bg-[#ef6479]" />
              {{ t('admin.ops.personal.failed') }} {{ number(overview.error_count_total) }}
            </button>
          </div>
        </div>
        <OpsRequestActivity v-if="overview.request_count_total && traffic?.points?.length && errors && traffic.bucket === errors.bucket"
          :traffic="traffic.points" :errors="errors.points ?? []" />
        <div v-else class="flex h-56 items-center justify-center text-sm text-gray-500 dark:text-dark-400">
          {{ t(overview.request_count_total ? 'admin.ops.failedToLoadThroughputTrend' : 'admin.ops.personal.idle') }}
        </div>
      </section>

      <OpsRecentErrors :overview="overview" @open-error="emit('openError', $event)"
        @open-error-details="emit('openErrorDetails', $event)" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import OpsOverviewMetrics from './OpsOverviewMetrics.vue'
import {
  type OpsDashboardOverview, type OpsErrorTrendResponse, type OpsThroughputTrendResponse
} from '@/api/admin/ops'
import OpsRecentErrors from './OpsRecentErrors.vue'
import type { OpsRequestDetailsPreset } from './OpsRequestDetailsModal.vue'
import OpsRequestActivity from './OpsRequestActivity.vue'

defineProps<{
  overview: OpsDashboardOverview | null
  traffic: OpsThroughputTrendResponse | null
  errors: OpsErrorTrendResponse | null
  loading: boolean
}>()
const emit = defineEmits<{
  openRequestDetails: [preset: OpsRequestDetailsPreset]
  openErrorDetails: [kind: 'request' | 'upstream']
  openError: [id: number]
  refresh: []
}>()
const { t, locale } = useI18n()
const number = (n: number) => n.toLocaleString(locale.value)
</script>
