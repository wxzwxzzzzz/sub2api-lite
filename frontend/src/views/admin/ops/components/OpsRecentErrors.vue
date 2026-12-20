<template>
  <section class="card flex min-w-0 flex-col p-4 sm:p-5" aria-labelledby="ops-recent">
    <div class="flex items-center justify-between gap-2">
      <h2 id="ops-recent" class="font-semibold text-gray-900 dark:text-white">{{ t('admin.ops.personal.recent') }}</h2>
      <button type="button" class="text-xs font-medium text-primary-600 hover:underline dark:text-primary-400"
        @click="emit('openErrorDetails', 'request')">{{ t('admin.ops.personal.viewAll') }}</button>
    </div>
    <div v-if="recent.length" class="mt-2 flex-1 divide-y divide-gray-100 dark:divide-dark-700">
      <button v-for="row in recent" :key="row.id" type="button" class="group block w-full py-3 text-left text-xs"
        @click="emit('openError', row.id)">
        <span class="flex items-center gap-2">
          <span class="rounded bg-rose-50 px-1.5 py-0.5 font-semibold text-rose-600 dark:bg-rose-950 dark:text-rose-300">{{ row.status_code }}</span>
          <span class="truncate font-medium text-gray-900 group-hover:text-primary-600 dark:text-white">{{ row.requested_model || row.model || row.type }}</span>
          <time class="ml-auto shrink-0 tabular-nums text-gray-500 dark:text-dark-400" :datetime="row.created_at" :title="formatDateTime(row.created_at)">
            {{ formatDateTime(row.created_at).slice(-8) }}
          </time>
        </span>
        <span class="mt-1.5 block truncate text-gray-500 dark:text-dark-400">{{ row.message || row.type }}</span>
      </button>
    </div>
    <div v-else class="flex min-h-32 flex-1 flex-col items-center justify-center gap-2 text-sm text-gray-500 dark:text-dark-400">
      <template v-if="!overview.error_count_total">
        <Icon v-if="overview.request_count_total" name="checkCircle" class="h-7 w-7 text-emerald-500" />
        {{ t('admin.ops.personal.noFailures') }}
      </template>
      <template v-else-if="recentLoading">{{ t('common.loading') }}</template>
      <template v-else>{{ t(recentFailed ? 'admin.ops.personal.listFailed' : 'admin.ops.noData') }}</template>
    </div>
    <button type="button" class="flex items-center gap-2 border-t border-gray-100 pt-3 text-xs text-gray-500 hover:text-primary-600 dark:border-dark-700 dark:text-dark-400"
      @click="emit('openErrorDetails', 'upstream')">
      {{ t('admin.ops.upstreamErrors') }}
      <span class="ml-auto tabular-nums">429 · {{ number(overview.upstream_429_count) }}</span>
      <span class="tabular-nums">529 · {{ number(overview.upstream_529_count) }}</span>
      <span class="tabular-nums">{{ t('admin.ops.other') }} · {{ number(overview.upstream_error_count_excl_429_529) }}</span>
      <Icon name="chevronRight" size="sm" />
    </button>
  </section>
</template>

<script setup lang="ts">
import { watch, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { opsAPI, type OpsDashboardOverview, type OpsErrorLog } from '@/api/admin/ops'
import { formatDateTime } from '../utils/opsFormatters'

const props = defineProps<{ overview: OpsDashboardOverview }>()
const emit = defineEmits<{
  openErrorDetails: [kind: 'request' | 'upstream']
  openError: [id: number]
}>()
const { t, locale } = useI18n()
const number = (n: number) => n.toLocaleString(locale.value)

const recent = shallowRef<OpsErrorLog[]>([])
const recentLoading = ref(false)
const recentFailed = ref(false)
watch(() => props.overview, async (overview, _, onCleanup) => {
  recent.value = []
  recentFailed.value = false
  recentLoading.value = false
  if (!overview.error_count_total) return
  let stale = false
  onCleanup(() => { stale = true })
  recentLoading.value = true
  try {
    const { items } = await opsAPI.listRequestErrors({
      page: 1, page_size: 3, view: 'all', sort_by: 'created_at', sort_order: 'desc',
      start_time: overview.start_time, end_time: overview.end_time,
      platform: overview.platform, group_id: overview.group_id ?? undefined
    })
    if (!stale) recent.value = items ?? []
  } catch {
    if (!stale) {
      recent.value = []
      recentFailed.value = true
    }
  } finally {
    if (!stale) recentLoading.value = false
  }
}, { immediate: true })
</script>
