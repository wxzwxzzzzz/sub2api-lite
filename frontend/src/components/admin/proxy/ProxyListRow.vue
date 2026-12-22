<script setup lang="ts">
import { computed } from 'vue'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import { useClipboard } from '@/composables/useClipboard'
import Icon from '@/components/icons/Icon.vue'
import Toggle from '@/components/common/Toggle.vue'
import type { LiteProxyNode } from '@/api/liteProxies'
import type { ProxyQualityCheckResult } from '@/types'
import type { CheckState } from './useProxyChecks'
import { proxyAddress } from './proxyCatalog'

const props = defineProps<{ node: LiteProxyNode; selected: boolean; busy: boolean; check?: CheckState }>()
const emit = defineEmits<{
  select: []; edit: []; remove: []; toggle: []; inspect: [report?: ProxyQualityCheckResult]; test: [quality: boolean]
}>()
const { copyToClipboard } = useClipboard()
const report = computed(() => props.check?.report)
const address = computed(() => proxyAddress(props.node))
const inUse = computed(() => props.node.account_count > 0)
const canTest = computed(() => props.node.status === 'active' && !props.busy)
const lockHint = computed(() => inUse.value ? (zh.value ? '请先解除账号绑定，再停用或删除' : 'Unbind accounts before disabling or deleting') : undefined)
</script>

<template>
  <tr class="proxy-row" :class="{ 'is-selected': selected }">
    <td class="pick">
      <input type="checkbox" :checked="selected" :disabled="busy" class="size-4 accent-primary-600" :aria-label="`${zh ? '选择' : 'Select'}: ${node.name}`" @change="emit('select')" />
    </td>
    <td class="identity">
      <span class="block break-all font-semibold text-gray-900 dark:text-gray-100">{{ node.name }}</span>
      <span class="mt-1 flex items-center gap-1.5 text-xs text-gray-500 dark:text-dark-300">
        {{ node.protocol.toUpperCase() }}
        <span v-if="node.has_auth" class="inline-flex items-center gap-1"><Icon name="lock" size="xs" />{{ zh ? '已设认证' : 'Auth set' }}</span>
      </span>
      <span v-if="node.max_ws_connections != null" class="mt-1 block text-xs text-gray-600 dark:text-gray-300">
        {{ zh ? 'WS 上限' : 'WS limit' }} · {{ node.max_ws_connections === 0 ? (zh ? '不限' : 'Unlimited') : node.max_ws_connections }}
      </span>
    </td>
    <td class="address">
      <button class="inline-flex max-w-full items-center gap-1 break-all text-left hover:text-primary-600"
        :title="zh ? '只复制地址，不含认证信息' : 'Copy endpoint without credentials'" :aria-label="`${t('admin.proxies.copyProxyUrl')}: ${address}`"
        @click="copyToClipboard(`${node.protocol}://${address}`)">
        {{ address }} <Icon name="copy" size="xs" class="shrink-0 text-gray-400" />
      </button>
    </td>
    <td class="proxy-status-cell" :title="lockHint">
      <Toggle :model-value="node.status === 'active'" :aria-label="`${t('common.status')}: ${node.name}`" :disabled="busy || inUse"
        class="align-middle disabled:cursor-not-allowed" @update:model-value="emit('toggle')" />
    </td>
    <td class="bindings">
      <button class="inline-flex items-center gap-1 rounded-md px-2 py-1 text-primary-700 hover:bg-primary-50 dark:text-primary-400 dark:hover:bg-primary-950"
        :aria-label="`${node.name} · ${t('admin.proxies.accountsTitle')}`" @click="emit('inspect')">
        <Icon name="users" size="sm" />{{ node.account_count }}
      </button>
    </td>
    <td class="health" aria-live="polite">
      <button v-if="report" class="text-left tabular-nums" :title="t('admin.proxies.qualityReportTitle')" @click="emit('inspect', report)">
        <span class="flex flex-wrap items-center gap-1 text-xs font-medium" :class="report.failed_count || report.challenge_count ? 'text-red-600 dark:text-red-400' : report.warn_count ? 'text-amber-600' : 'text-emerald-700 dark:text-emerald-400'">
          <Icon :name="report.failed_count || report.challenge_count || report.warn_count ? 'exclamationCircle' : 'checkCircle'" size="sm" />
          {{ report.exit_ip ? `${report.base_latency_ms ?? 0} ms` : t('admin.proxies.testFailed') }}
          <span v-if="report.items.length > 1" class="underline decoration-dotted underline-offset-2">{{ report.grade }} · {{ report.score }}</span>
        </span>
        <span v-if="report.exit_ip" class="break-all text-xs text-gray-500 dark:text-gray-400">{{ report.exit_ip }}</span>
      </button>
      <span v-else-if="check?.state === 'running'" class="text-primary-600">{{ t('admin.proxies.testing') }}</span>
      <span v-else-if="check?.state === 'failed'" class="text-red-600 dark:text-red-400">{{ t('admin.proxies.failedToTest') }}</span>
      <span v-else class="text-gray-500 dark:text-gray-400">{{ zh ? '未检测' : 'Not tested' }}</span>
    </td>
    <td class="controls">
      <div class="flex flex-wrap items-center justify-end gap-1">
        <button class="btn btn-ghost btn-sm px-2" :disabled="!canTest" @click="emit('test', false)">{{ t('admin.proxies.testConnection') }}</button>
        <button class="btn btn-ghost btn-sm px-2" :disabled="!canTest" @click="emit('test', true)">{{ t('admin.proxies.qualityCheck') }}</button>
        <button class="btn btn-ghost btn-sm px-2" :disabled="busy" :aria-label="`${t('common.edit')}: ${node.name}`" :title="t('common.edit')" @click="emit('edit')"><Icon name="edit" size="sm" /></button>
        <span :title="lockHint"><button class="btn btn-ghost btn-sm px-2 text-red-600 dark:text-red-400" :disabled="busy || inUse" :aria-label="`${t('common.delete')}: ${node.name}`" :title="lockHint || t('common.delete')" @click="emit('remove')"><Icon name="trash" size="sm" /></button></span>
      </div>
    </td>
  </tr>
</template>

<style scoped>
.proxy-row { @apply border-t border-gray-100 hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-700/40; }
.proxy-row.is-selected { @apply bg-primary-50/70 dark:bg-primary-950/40; }
.proxy-row > td { @apply px-3 py-3; }
.pick { @apply w-10 text-center; }
.identity, .address { @apply max-w-56; }
.health { @apply max-w-44 text-xs; }
.controls { @apply w-60; }
@media (max-width: 1199px) {
  .proxy-row { display:grid; grid-template-columns: 1.25rem minmax(0,1fr) auto; grid-template-areas: 'pick identity switch' '. address address' '. health bindings' 'controls controls controls'; align-items:center; gap: .45rem .75rem; padding:1rem; }
  .proxy-row > td { width:auto; max-width:none; padding:0; min-width:0; }
  .pick { grid-area:pick; align-self:start; }
  .identity { grid-area:identity; }
  .proxy-status-cell { grid-area:switch; }
  .address { grid-area:address; }
  .bindings { grid-area:bindings; }
  .health { grid-area:health; }
  .controls { grid-area:controls; }
  .controls > div { @apply justify-between; }
}
</style>
