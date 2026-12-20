<template>
  <section aria-labelledby="recent-ops" class="space-y-3 tabular-nums" :aria-busy="loading">
    <div class="flex items-center gap-3">
      <h2 id="recent-ops" class="font-semibold text-gray-900 dark:text-white">{{ zh ? '运行状况' : 'Service health' }}</h2>
      <span class="text-xs text-gray-500">{{ zh ? '近 1 小时 · 包含失败请求' : 'Last hour · including failures' }}</span>
      <router-link to="/admin/ops" class="ml-auto text-sm text-primary-600 hover:underline dark:text-primary-400">
        {{ zh ? '运维监控' : 'Monitoring' }} →
      </router-link>
    </div>
    <div v-if="overview" class="grid gap-4 lg:grid-cols-2">
      <OpsOverviewMetrics :overview="overview" />
      <OpsRecentErrors :overview="overview" @open-error="errorId = $event"
        @open-error-details="kind => router.push({ path: '/admin/ops', query: { tr: '1h', open_error_details: '1', error_type: kind } })" />
    </div>
    <div v-else class="card py-10 text-center text-sm text-gray-500" role="status">
      {{ t(loading ? 'common.loading' : 'admin.ops.failedToLoadOverview') }}
    </div>
    <OpsErrorDetailModal v-if="errorId !== null" :show="true" :error-id="errorId" error-type="request"
      @update:show="errorId = null" />
  </section>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { opsAPI, type OpsDashboardOverview } from '@/api/admin/ops'
import OpsOverviewMetrics from './ops/components/OpsOverviewMetrics.vue'
import OpsRecentErrors from './ops/components/OpsRecentErrors.vue'

const OpsErrorDetailModal = defineAsyncComponent(() => import('./ops/components/OpsErrorDetailModal.vue'))
const props = defineProps<{ refreshKey: number }>()
const { t, locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const router = useRouter()
const overview = shallowRef<OpsDashboardOverview | null>(null)
const loading = ref(true)
const errorId = ref<number | null>(null)

// Keep ops failures isolated from the usage and account cards.
watch(() => props.refreshKey, async (key, _, onCleanup) => {
  if (!key) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  loading.value = true
  try {
    const value = await opsAPI.getDashboardOverview({ time_range: '1h', platform: 'openai', mode: 'raw' }, { signal: controller.signal })
    if (!controller.signal.aborted) overview.value = value
  } catch {
    if (!controller.signal.aborted) overview.value = null
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })
</script>
