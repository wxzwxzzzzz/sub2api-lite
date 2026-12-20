<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useEventListener, useIntervalFn } from '@vueuse/core'
import { useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAdminSettingsStore } from '@/stores'
import {
  opsAPI, type OpsAdvancedSettings, type OpsMetricThresholds,
  type OpsQueryMode, type OpsWindow
} from '@/api/admin/ops'
import { readOpsPeriod, opsBounds } from './utils/opsPeriod'
import { useOpsData } from './utils/useOpsData'
import OpsDashboardHeader, { type OpsTab } from './components/OpsDashboardHeader.vue'
import OpsPersonalOverview from './components/OpsPersonalOverview.vue'
import OpsDiagnosticRequests, { type RequestView } from './components/OpsDiagnosticRequests.vue'

const OpsDiagnosticDetails = defineAsyncComponent(() => import('./components/OpsDiagnosticDetails.vue'))
const OpsAccountDiagnostics = defineAsyncComponent(() => import('./components/OpsAccountDiagnostics.vue'))
const OpsSystemStatus = defineAsyncComponent(() => import('./components/OpsSystemStatus.vue'))
const OpsAlertEventsCard = defineAsyncComponent(() => import('./components/OpsAlertEventsCard.vue'))
const OpsSystemLogTable = defineAsyncComponent(() => import('./components/OpsSystemLogTable.vue'))
const OpsAlertRulesCard = defineAsyncComponent(() => import('./components/OpsAlertRulesCard.vue'))
const OpsSettingsDialog = defineAsyncComponent(() => import('./components/OpsSettingsDialog.vue'))
const OpsErrorDetailsModal = defineAsyncComponent(() => import('./components/OpsErrorDetailsModal.vue'))
const OpsErrorDetailModal = defineAsyncComponent(() => import('./components/OpsErrorDetailModal.vue'))
const OpsRequestDetailsModal = defineAsyncComponent(() => import('./components/OpsRequestDetailsModal.vue'))

const route = useRoute()
const router = useRouter()
const admin = useAdminSettingsStore()
const ready = ref(false)
const settings = shallowRef<OpsAdvancedSettings>()
const thresholds = shallowRef<OpsMetricThresholds>()
const lastUpdated = ref<Date | null>(null)
const refreshToken = ref(0)
const countdown = ref(0)
const expanded = ref(false)
const showLogs = ref(false)
const showSettings = ref(false)
const showRules = ref(false)
const showErrors = ref(false)
const showError = ref(false)
const showRequests = ref(false)
const errorType = ref<'request' | 'upstream'>('request')
const errorStatus = ref<number>()
const selectedError = ref<number | null>(null)
const backTo = ref<'errors' | 'requests' | null>(null)
const resumeState = ref(false)
const view = ref<RequestView>({ kind: 'all', title: '全部' })
const modalOpen = computed(() => showSettings.value || showRules.value || showErrors.value || showError.value || showRequests.value)

function query(key: string) {
  const value = route.query[key]
  return String(Array.isArray(value) ? value[0] ?? '' : value ?? '')
}
function flag(key: string) {
  return ['1', 'true'].includes(query(key))
}
function replace(values: Record<string, string | undefined>) {
  return router.replace({ query: { ...route.query, ...values } })
}
const fullscreen = computed(() => flag('fullscreen'))
const tab = computed<OpsTab>(() => {
  if (query('tab') === 'system' || flag('open_alert_rules') || Number(query('alert_rule_id')) > 0) return 'system'
  if (query('tab') === 'accounts' || (flag('open_error_details') && query('error_type') === 'upstream')) return 'accounts'
  return 'requests'
})
const group = computed(() => Number(query('group_id')) > 0 ? Number(query('group_id')) : undefined)
const mode = computed<OpsQueryMode>(() => {
  const value = query('mode') || admin.opsQueryModeDefault
  return value === 'preagg' || value === 'auto' ? value : 'raw'
})
const period = computed(() => readOpsPeriod(query('tr'), query('preset'), query('from'), query('to')))
const bounds = shallowRef(opsBounds(period.value))
const invalid = computed(() => Date.parse(bounds.value.start_time) >= Date.parse(bounds.value.end_time))
const scope = computed<OpsWindow>(() => ({ ...bounds.value, platform: 'openai', group_id: group.value, mode: mode.value }))
const manual = ref(false)
function refresh(force = true) {
  manual.value = force
  bounds.value = opsBounds(period.value)
  refreshToken.value++
  countdown.value = settings.value?.auto_refresh_interval_seconds || 30
}
function setPeriod(tr: string, from?: string, to?: string, preset?: string) {
  void replace({ tr, from: preset ? undefined : from, to: preset ? undefined : to, preset })
}
function selectTab(value: OpsTab) {
  void replace({ tab: value === 'requests' ? undefined : value })
}
watch([() => query('tr'), () => query('from'), () => query('to'), () => query('preset'), group, mode], () => {
  view.value = { title: '全部', kind: 'all' }
  lastUpdated.value = null
  refresh(false)
})

// Keep the same snapshot when moving between requests and accounts. The
// system tab only needs a live resource sample, regardless of the log range.
const historical = computed(() => ready.value && !invalid.value && tab.value !== 'system' ? scope.value : null)
const { data: snapshot, loading: loadingData, failed: failedData } = useOpsData(
  () => historical.value, async (params, signal) => {
    try {
      const result = await opsAPI.getDashboardSnapshotV2(manual.value ? { ...params, refresh: 1 } : params, { signal })
      return { ...result, scope: params }
    } catch (error) {
      if (signal.aborted) throw error
      const [overview, throughput, errors] = await Promise.all([
        opsAPI.getDashboardOverview(params, { signal }), opsAPI.getThroughputTrend(params, { signal }),
        opsAPI.getErrorTrend(params, { signal })
      ])
      return { scope: params, overview, throughput_trend: throughput, error_trend: errors, generated_at: new Date().toISOString() }
    }
  })
const { data: system, loading: loadingSystem, failed: failedSystem } = useOpsData(
  () => ready.value && tab.value === 'system' ? refreshToken.value : null,
  (_, signal) => opsAPI.getSystemStatus({ signal }))
const loading = computed(() => !ready.value || loadingData.value || loadingSystem.value)
const failed = computed(() => failedData.value || failedSystem.value)
watch([snapshot, system], ([s, live]) => {
  lastUpdated.value = s || live ? new Date() : null
})
const overview = computed(() => snapshot.value?.overview)
const warning = computed(() => {
  const o = overview.value
  const limits = thresholds.value
  if (!o?.request_count_sla || !limits) return ''
  if (limits.request_error_rate_percent_max != null && o.error_rate * 100 > limits.request_error_rate_percent_max) {
    return 'SLA 失败率 ' + (o.error_rate * 100).toFixed(2) + '%，超过设定的 ' + limits.request_error_rate_percent_max + '%'
  }
  if (limits.sla_percent_min != null && o.sla * 100 < limits.sla_percent_min) {
    return 'SLA 成功率 ' + (o.sla * 100).toFixed(2) + '%，低于设定的 ' + limits.sla_percent_min + '%'
  }
  return ''
})

function openErrors(type: 'request' | 'upstream', status?: number) {
  errorType.value = type
  errorStatus.value = status
  showErrors.value = true
}
function openError(id: number) {
  if (!showErrors.value) errorType.value = 'request'
  backTo.value = showErrors.value ? 'errors' : showRequests.value ? 'requests' : null
  selectedError.value = id
  showRequests.value = showErrors.value = false
  showError.value = true
}
async function backToList() {
  resumeState.value = true
  showError.value = false
  showErrors.value = backTo.value === 'errors'
  showRequests.value = backTo.value === 'requests'
  backTo.value = null
  await nextTick()
  resumeState.value = false
}
watch([() => query('open_error_details'), () => query('error_type'), () => query('open_alert_rules'), () => query('alert_rule_id')], () => {
  if (flag('open_error_details')) openErrors(query('error_type') === 'upstream' ? 'upstream' : 'request')
  if (flag('open_alert_rules') || Number(query('alert_rule_id')) > 0) showRules.value = true
}, { immediate: true })
watch([showErrors, showRules], ([errors, rules]) => {
  if ((!errors && flag('open_error_details')) || (!rules && (flag('open_alert_rules') || query('alert_rule_id')))) {
    void replace({ tab: tab.value === 'requests' ? undefined : tab.value, open_error_details: undefined,
      error_type: undefined, open_alert_rules: undefined, alert_rule_id: undefined })
  }
})
function inspect(value: RequestView) {
  view.value = value
  if (tab.value !== 'requests') selectTab('requests')
  expanded.value = false
}
useEventListener('keydown', event => {
  if (fullscreen.value && event.key === 'Escape' && !modalOpen.value) void replace({ fullscreen: undefined })
})
async function loadSettings() {
  const [advanced, limits] = await Promise.allSettled([opsAPI.getAdvancedSettings(), opsAPI.getMetricThresholds()])
  if (advanced.status === 'fulfilled') settings.value = advanced.value
  if (limits.status === 'fulfilled') thresholds.value = limits.value
  countdown.value = settings.value?.auto_refresh_interval_seconds || 30
}
async function onSaved() {
  await loadSettings()
  refresh()
}
useIntervalFn(() => {
  if (!settings.value?.auto_refresh_enabled || loading.value || modalOpen.value || document.hidden) return
  if (--countdown.value <= 0) refresh(false)
}, 1000)
onMounted(async () => {
  await admin.fetch()
  if (!admin.opsMonitoringEnabled) {
    await router.replace('/admin/settings')
    return
  }
  ready.value = true
  void loadSettings()
})
</script>

<template>
  <component :is="fullscreen ? 'div' : AppLayout" :class="{ 'min-h-screen bg-gray-50 p-5 dark:bg-dark-950': fullscreen }">
    <div class="min-w-0 space-y-4 pb-6 text-gray-900 dark:text-gray-100">
      <OpsDashboardHeader :tab="tab" :time-range="period.timeRange" :custom-preset="period.customPreset"
        :custom-start-time="bounds.start_time" :custom-end-time="bounds.end_time"
        :loading="loading" :last-updated="lastUpdated" :countdown="settings?.auto_refresh_enabled ? countdown : 0"
        :fullscreen="fullscreen" @update:tab="selectTab" @update:time-range="setPeriod"
        @update:custom-time-range="(from, to, preset) => setPeriod('custom', from, to, preset)"
        @refresh="refresh()" @open-settings="showSettings = true" @toggle-fullscreen="replace({ fullscreen: fullscreen ? undefined : '1' })" />
      <button v-if="group && tab !== 'system'" type="button" class="btn btn-secondary text-xs" @click="replace({ group_id: undefined })">分组 #{{ group }} ×</button>
      <p v-if="invalid" class="card p-5 text-sm">这一时段尚未开始，请选择过去的时间。</p>
      <p v-else-if="failed" role="alert" class="card p-5 text-sm text-rose-600">
        {{ tab === 'system' ? '系统状态' : '运维数据' }}加载失败。<button type="button" class="underline" @click="refresh()">重试</button>
      </p>
      <div v-else-if="loading && !snapshot && !system" class="card h-32 animate-pulse" role="status" aria-label="正在加载运维数据" />
      <template v-if="!invalid && snapshot && tab === 'requests'">
        <OpsPersonalOverview :overview="snapshot.overview" :traffic="snapshot.throughput_trend" :errors="snapshot.error_trend"
          :thresholds="thresholds" :active="view.sort ?? view.kind" @open-request-details="inspect" />
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <button type="button" class="text-gray-600 hover:text-primary-600 dark:text-gray-300" :aria-expanded="expanded"
            data-testid="ops-advanced" @click="expanded = !expanded">
            {{ expanded ? '⌃ 收起' : '⌄ 展开' }}分位数、吞吐量与错误分布
          </button>
          <button v-if="warning" type="button" class="text-rose-600 hover:underline dark:text-rose-400" @click="openErrors('request')">{{ warning }} · 查看错误 ›</button>
        </div>
        <OpsDiagnosticDetails v-if="expanded" :scope="snapshot.scope" :snapshot="snapshot" :time-range="period.timeRange"
          :show-tokens="!!settings?.display_openai_token_stats" :thresholds="thresholds" :refresh-token="refreshToken"
          @errors="openErrors" @requests="showRequests = true" @group="replace({ group_id: String($event) })" />
        <OpsDiagnosticRequests :key="JSON.stringify(period)" v-model:view="view" :scope="snapshot.scope" :p95="snapshot.overview.duration?.p95_ms"
          @error="openError" @errors="openErrors('request')" />
      </template>
      <OpsAccountDiagnostics v-if="!invalid && tab === 'accounts' && snapshot" :scope="snapshot.scope" :snapshot="snapshot"
        :refresh-token="refreshToken" :time-range="period.timeRange" :realtime="admin.opsRealtimeMonitoringEnabled"
        :upstream-limit="thresholds?.upstream_error_rate_percent_max" @inspect="inspect" @upstream="openErrors('upstream', $event)" />
      <template v-if="ready && !invalid && tab === 'system'">
        <OpsSystemStatus v-if="system" :status="system" />
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-4 text-sm">
            <button v-for="part in [{ label: '告警事件', logs: false }, { label: '系统日志', logs: true }]" :key="part.label"
              type="button" class="border-b-2 border-transparent py-1.5 text-gray-500 aria-pressed:border-primary-500 aria-pressed:font-semibold aria-pressed:text-primary-600 dark:aria-pressed:text-primary-400"
              :aria-pressed="showLogs === part.logs" @click="showLogs = part.logs">{{ part.label }}</button>
          </div>
          <button type="button" class="btn btn-secondary btn-sm" @click="showRules = true">告警规则</button>
        </div>
        <OpsSystemLogTable v-if="showLogs" :bounds="bounds" :refresh-token="refreshToken" />
        <OpsAlertEventsCard v-else-if="settings?.display_alert_events !== false" :bounds="bounds" />
        <p v-else class="card p-6 text-center text-sm text-gray-500">
          告警事件已隐藏。<button type="button" class="text-primary-600" @click="showSettings = true">前往运维设置</button>
        </p>
      </template>
    </div>
    <OpsSettingsDialog v-if="showSettings" :show="showSettings" @close="showSettings = false" @saved="onSaved" />
    <BaseDialog v-if="showRules" :show="showRules" title="告警规则" width="extra-wide" @close="showRules = false">
      <OpsAlertRulesCard />
    </BaseDialog>
    <template v-if="ready && !invalid">
      <OpsErrorDetailsModal v-if="showErrors || backTo === 'errors'" v-model:show="showErrors"
        time-range="custom" :custom-start-time="bounds.start_time" :custom-end-time="bounds.end_time"
        :platform="scope.platform" :group-id="group" :error-type="errorType" :initial-status="errorStatus"
        :initial-view="errorType === 'request' ? 'all' : 'errors'" :resume-state="resumeState" @open-error-detail="openError" />
      <OpsRequestDetailsModal v-if="showRequests || backTo === 'requests'" v-model="showRequests"
        time-range="custom" :custom-start-time="bounds.start_time" :custom-end-time="bounds.end_time"
        :platform="scope.platform" :group-id="group" :resume-state="resumeState" :preset="{ title: '请求明细', kind: 'all' }" @open-error-detail="openError" />
      <OpsErrorDetailModal v-if="showError" v-model:show="showError" :error-id="selectedError"
        :error-type="errorType" :back-to-list="backTo !== null" @back="backToList" />
    </template>
  </component>
</template>
