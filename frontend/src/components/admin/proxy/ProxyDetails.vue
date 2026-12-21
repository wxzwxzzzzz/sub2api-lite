<script setup lang="ts">
import { computed, onMounted, onUnmounted, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import type { LiteProxyNode } from '@/api/liteProxies'
import { proxyDiagnostics, type BoundAccount } from '@/api/liteProxyDiagnostics'
import type { ProxyQualityCheckResult } from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import IpGeoCell from '@/components/common/IpGeoCell.vue'
import { proxyAddress } from './proxyCatalog'

const props = defineProps<{ node: LiteProxyNode; report?: ProxyQualityCheckResult }>()
const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const bindings = shallowRef<BoundAccount[]>()
const failed = shallowRef(false)
const controller = new AbortController()
const labels = { pass: 'qualityStatusPass', fail: 'qualityStatusFail', warn: 'qualityStatusWarn', challenge: 'qualityStatusChallenge' }
onMounted(async () => {
  if (props.report) return
  try { bindings.value = await proxyDiagnostics.accounts(props.node, controller.signal) }
  catch { failed.value = true }
})
onUnmounted(() => controller.abort())
</script>

<template>
  <BaseDialog :show="true" :title="t(report ? 'admin.proxies.qualityReportTitle' : 'admin.proxies.accountsTitle')" @close="emit('close')">
    <div class="space-y-4 text-sm">
      <p class="break-all font-medium">{{ node.name }} <span class="font-normal text-gray-500 dark:text-gray-400">{{ node.protocol }}://{{ proxyAddress(node) }}</span></p>
      <template v-if="report">
        <div class="flex flex-wrap justify-between gap-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900">
          <div class="min-w-0 break-all">{{ t('admin.proxies.qualityExitIP') }}：{{ report.exit_ip || '—' }}
            <IpGeoCell v-if="report.exit_ip" :ip="report.exit_ip" />
          </div>
          <strong v-if="report.items.length > 1">{{ report.grade }} · {{ report.score }}/100</strong>
        </div>
        <ul class="divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="item in report.items" :key="item.target" class="flex flex-wrap items-center justify-between gap-3 py-3">
            <span>{{ item.target === 'base_connectivity' ? t('admin.proxies.qualityTargetBase') : 'OpenAI' }}</span>
            <span class="ml-auto tabular-nums text-gray-500 dark:text-gray-400">{{ item.http_status ? `HTTP ${item.http_status} · ` : '' }}{{ item.latency_ms ?? 0 }} ms</span>
            <span class="badge" :class="item.status === 'pass' ? 'badge-success' : item.status === 'fail' ? 'badge-danger' : 'badge-warning'">{{ t(`admin.proxies.${labels[item.status]}`) }}</span>
          </li>
        </ul>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ new Date(report.checked_at * 1000).toLocaleString(locale) }}</p>
        <p v-if="report.items.length > 1" class="input-hint">{{ zh ? '检测不携带模型密钥。OpenAI 返回 401 代表接口可达，不代表账号授权或额度可用。' : 'No model key was sent. HTTP 401 means reachable, not that authorization or quota is valid.' }}</p>
      </template>
      <p v-else-if="failed" role="alert" class="input-error-text">{{ t('admin.proxies.accountsFailed') }} · {{ t('common.refresh') }}</p>
      <p v-else-if="!bindings">{{ t('common.loading') }}</p>
      <p v-else-if="!bindings.length">{{ t('admin.proxies.accountsEmpty') }}</p>
      <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="a in bindings" :key="a.id" class="flex items-center justify-between gap-4 py-3">
          <span class="min-w-0 break-all">{{ a.name }} <span class="text-gray-500">#{{ a.id }}</span></span>
          <span class="badge badge-gray uppercase">{{ a.type }}</span>
        </li>
      </ul>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <RouterLink v-if="!report" class="btn btn-secondary" to="/admin/accounts">{{ t('nav.accounts') }}</RouterLink>
        <button class="btn btn-primary" @click="emit('close')">{{ t('common.close') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>
