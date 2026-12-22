<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { t } from '@/messages'
import { languageTag, zh } from '@/messages/locale'
import { liteProxiesAPI, type LiteProxyInput, type LiteProxyNode } from '@/api/liteProxies'
import type { ProxyQualityCheckResult } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import Pagination from '@/components/common/Pagination.vue'
import ProxyDetails from '@/components/admin/proxy/ProxyDetails.vue'
import ProxyEditor from '@/components/admin/proxy/ProxyEditor.vue'
import ProxyImport from '@/components/admin/proxy/ProxyImport.vue'
import ProxyListRow from '@/components/admin/proxy/ProxyListRow.vue'
import { exportProxyCatalog, protocols, proxyAddress, proxyConfig } from '@/components/admin/proxy/proxyCatalog'
import { useProxyChecks } from '@/components/admin/proxy/useProxyChecks'
import { useAppStore } from '@/stores/app'

type Action = { kind: 'delete' | 'disable'; nodes: LiteProxyNode[] }
const app = useAppStore()
const nodes = shallowRef<LiteProxyNode[]>([])
const selected = ref(new Set<number>())
const loading = shallowRef(false)
const failed = shallowRef(false)
const saving = shallowRef(false)
const formError = shallowRef('')
const editing = shallowRef<LiteProxyNode | null>()
const importing = shallowRef(false)
const pending = shallowRef<Action>()
const details = shallowRef<{ node: LiteProxyNode; report?: ProxyQualityCheckResult }>()
const query = shallowRef('')
const protocol = shallowRef('')
const status = shallowRef('')
const sort = shallowRef('newest')
const page = shallowRef(1)
const pageSize = shallowRef(20)
const { checking, progress, result, check, cancel } = useProxyChecks()
const busy = computed(() => loading.value || saving.value || checking.value)
const enabled = computed(() => nodes.value.filter(n => n.status === 'active').length)
const filtered = computed(() => {
  const text = query.value.trim().toLowerCase()
  const rows = nodes.value.filter(n => (!status.value || n.status === status.value) && (!protocol.value || n.protocol === protocol.value)
    && `${n.name} ${proxyAddress(n)} ${n.protocol} ${result(n)?.report?.exit_ip ?? ''}`.toLowerCase().includes(text))
  if (sort.value === 'name') return rows.sort((a,b) => a.name.localeCompare(b.name, languageTag.value, { numeric: true }))
  if (sort.value === 'accounts') return rows.sort((a,b) => b.account_count - a.account_count)
  if (sort.value === 'latency') {
    const latency = (n: LiteProxyNode) => result(n)?.report?.exit_ip ? result(n)?.report?.base_latency_ms ?? 0 : Number.MAX_VALUE
    return rows.sort((a,b) => latency(a) - latency(b))
  }
  return rows.sort((a,b) => b.id - a.id)
})
const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const picked = computed(() => filtered.value.filter(n => selected.value.has(n.id)))
const pageSelected = computed(() => visible.value.filter(n => selected.value.has(n.id)).length)
const scope = computed(() => picked.value.length ? picked.value : filtered.value)
const checks = computed(() => scope.value.filter(n => n.status === 'active'))
const removable = computed(() => picked.value.filter(n => !n.account_count))
let disposed = false
onUnmounted(() => { disposed = true })
watch([query, protocol, status], () => { page.value = 1; selected.value.clear() })
watch([sort, pageSize], () => { page.value = 1 })
watch(() => filtered.value.length, count => { page.value = Math.max(1, Math.min(page.value, Math.ceil(count / pageSize.value))) })

function togglePage() {
  const selectAll = pageSelected.value < visible.value.length
  visible.value.forEach(n => selectAll ? selected.value.add(n.id) : selected.value.delete(n.id))
}

async function reload() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  selected.value.clear()
  try {
    const data = await liteProxiesAPI.list()
    if (!Array.isArray(data?.items)) throw new Error('Invalid catalog')
    nodes.value = data.items
  } catch { failed.value = true; nodes.value = [] }
  finally { loading.value = false }
}
onMounted(reload)

function edit(node: LiteProxyNode | null) {
  formError.value = ''
  editing.value = node
}

async function save(input: LiteProxyInput, node?: LiteProxyNode | null) {
  if (busy.value) return
  saving.value = true
  formError.value = ''
  try {
    const result = node ? await liteProxiesAPI.update(node.id, input) : await liteProxiesAPI.create(input)
    editing.value = undefined
    if (!node) { query.value = protocol.value = status.value = ''; page.value = 1; sort.value = 'newest' }
    await reload()
    if (input.max_ws_connections != null && result?.max_ws_connections !== input.max_ws_connections) {
      app.showError(zh.value ? '节点已保存，但服务未确认 WS 上限，请核对节点列表。' : 'Node saved. The server did not confirm the WS limit. Check the node list.')
      return
    }
    app.showSuccess(t(node ? 'admin.proxies.proxyUpdated' : 'admin.proxies.proxyCreated'))
  } catch (error) {
    const { reason, status: code } = error as { reason?: string; status?: number }
    const stale = code === 404 || (code === 409 && reason !== 'LITE_PROXY_NAME')
    if (stale) { editing.value = undefined; await reload() }
    const message = reason === 'LITE_PROXY_NAME' ? (zh.value ? '名称已存在，请使用其他名称。' : 'Choose a different name.')
      : stale ? (zh.value ? '节点或绑定已修改，请刷新后重试。' : 'Node or bindings changed. Refresh and retry.')
      : t('admin.proxies.failedToSave')
    if (editing.value !== undefined) formError.value = message
    else app.showError(message)
  } finally { saving.value = false }
}

function changeStatus(node: LiteProxyNode) {
  if (node.status === 'active') pending.value = { kind: 'disable', nodes: [node] }
  else void save({ ...proxyConfig(node), status: 'active', revision: node.revision }, node)
}

async function confirm() {
  const action = pending.value
  pending.value = undefined
  if (!action || busy.value) return
  if (action.kind === 'disable') {
    const [node] = action.nodes
    return save({ ...proxyConfig(node), status: 'inactive', revision: node.revision }, node)
  }
  saving.value = true
  let deleted = 0
  try {
    for (const n of action.nodes) {
      if (disposed) return
      if (n.account_count) continue
      try { await liteProxiesAPI.remove(n.id, n.revision); deleted++ }
      catch { /* Stale or newly bound nodes stay in the list. */ }
    }
    const skipped = action.nodes.length - deleted
    const message = t('admin.proxies.batchDeleteDone', { deleted, skipped })
    if (skipped) app.showError(message)
    else app.showSuccess(message)
    await reload()
  } finally { saving.value = false }
}

function exportNodes() {
  const url = URL.createObjectURL(new Blob([exportProxyCatalog(scope.value)], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url
  link.download = 'lite-proxies-redacted.json'
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

async function test(nodes: LiteProxyNode[], quality: boolean) {
  if (busy.value) return
  await check(nodes, quality)
  if (nodes.length !== 1 || disposed) return
  const [node] = nodes
  const report = result(node)?.report
  if (report && quality) details.value = { node, report }
}
</script>

<template>
  <AppLayout>
    <div class="space-y-4 text-sm">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
          <strong class="text-base text-gray-900 dark:text-white">{{ zh ? '独立节点' : 'Proxy nodes' }} <span class="tabular-nums">{{ nodes.length }}</span></strong>
          <span class="flex items-center gap-1.5 text-emerald-700 dark:text-emerald-400"><span class="size-2 rounded-full bg-emerald-500" />{{ enabled }} {{ t('common.enabled') }}</span>
          <RouterLink to="/admin/settings" class="inline-flex items-center gap-1 text-primary-700 hover:underline dark:text-primary-400">{{ zh ? '全局 HTTP 代理' : 'Global HTTP proxy' }}<Icon name="arrowRight" size="xs" /></RouterLink>
        </div>
        <div class="flex flex-wrap gap-2">
          <button class="btn btn-secondary" :disabled="busy || failed" @click="importing = true"><Icon name="upload" size="sm" />{{ t('common.import') }}</button>
          <button class="btn btn-secondary" :disabled="busy || !scope.length" @click="exportNodes"><Icon name="download" size="sm" />{{ zh ? '脱敏导出' : 'Safe export' }}</button>
          <button class="btn btn-primary" :disabled="busy || failed" @click="edit(null)"><Icon name="plus" size="sm" />{{ t('admin.proxies.createProxy') }}</button>
        </div>
      </header>
      <div class="card overflow-hidden">
        <div class="flex flex-wrap items-center gap-2 p-4" :class="{ 'max-sm:[&>select]:basis-36': !zh }">
          <label class="relative min-w-0 basis-full sm:flex-1 sm:basis-52">
            <Icon name="search" size="sm" class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" />
            <input v-model="query" type="search" class="input pl-9" :aria-label="t('common.search')" :placeholder="t('admin.proxies.searchProxies')" />
          </label>
          <select v-model="protocol" class="input w-auto min-w-0 flex-1 sm:flex-none" :aria-label="t('admin.proxies.protocol')">
            <option value="">{{ t('admin.proxies.allProtocols') }}</option>
            <option v-for="p in protocols" :key="p" :value="p">{{ p.toUpperCase() }}</option>
          </select>
          <select v-model="status" class="input w-auto min-w-0 flex-1 sm:flex-none" :aria-label="t('common.status')">
            <option value="">{{ t('admin.proxies.allStatus') }}</option>
            <option value="active">{{ t('common.enabled') }}</option><option value="inactive">{{ t('common.disabled') }}</option>
          </select>
          <select v-model="sort" class="input w-auto min-w-0 flex-1 sm:flex-none" :aria-label="zh ? '排序' : 'Sort by'">
            <option value="newest">{{ zh ? '最近添加' : 'Newest' }}</option>
            <option value="name">{{ zh ? '名称顺序' : 'Name' }}</option>
            <option value="accounts">{{ zh ? '账号最多' : 'Most accounts' }}</option>
            <option value="latency">{{ zh ? '延迟最低' : 'Lowest latency' }}</option>
          </select>
          <button class="btn btn-secondary btn-icon" :aria-label="t('common.refresh')" :disabled="busy" @click="reload"><Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" /></button>
        </div>
        <div v-if="filtered.length || checking" class="flex flex-wrap items-center gap-2 border-t border-gray-100 px-4 py-2 dark:border-dark-700">
          <label class="flex items-center gap-2 text-xs text-gray-600 dark:text-gray-300">
            <input class="size-4 accent-primary-600" type="checkbox" :checked="visible.length > 0 && pageSelected === visible.length" :indeterminate="pageSelected > 0 && pageSelected < visible.length" :disabled="busy" @change="togglePage" />
            {{ zh ? '全选本页' : 'Select page' }}
          </label>
          <span class="mr-auto text-xs text-gray-500 dark:text-gray-400">{{ picked.length ? (zh ? `已选 ${picked.length} 个` : `${picked.length} selected`) : (zh ? `筛选结果 ${filtered.length} 个` : `${filtered.length} results`) }}</span>
          <template v-if="progress">
            <span role="status" class="tabular-nums">{{ progress.done }} / {{ progress.total }}</span>
            <button class="btn btn-ghost btn-sm" @click="cancel">{{ t('common.cancel') }}</button>
          </template>
          <template v-else>
            <button class="btn btn-secondary btn-sm" :disabled="busy || !checks.length" @click="test(checks, false)">{{ zh ? '批量测试' : 'Test connections' }} ({{ checks.length }})</button>
            <button class="btn btn-secondary btn-sm" :disabled="busy || !checks.length" @click="test(checks, true)">{{ t('admin.proxies.batchQualityCheck') }}</button>
            <button v-if="picked.length" class="btn btn-ghost btn-sm text-red-600 dark:text-red-400" :disabled="busy || !removable.length" @click="pending = { kind: 'delete', nodes: picked }">{{ t('admin.proxies.batchDelete') }}</button>
          </template>
        </div>
        <div v-if="failed" role="alert" class="p-8 text-center">{{ t('admin.proxies.failedToLoad') }} <button class="text-primary-600 underline" @click="reload">{{ t('common.refresh') }}</button></div>
        <p v-else-if="loading && !nodes.length" role="status" class="p-8 text-center">{{ t('common.loading') }}</p>
        <div v-else-if="!filtered.length" class="border-t border-gray-100 px-5 py-12 text-center dark:border-dark-700">
          <Icon name="server" size="xl" class="mx-auto mb-3 text-primary-600" />
          <h2 class="font-medium">{{ nodes.length ? (zh ? '没有匹配的代理' : 'No matching proxies') : t('admin.proxies.noProxiesYet') }}</h2>
          <button v-if="nodes.length" class="btn btn-ghost mt-2 text-primary-700" @click="query = protocol = status = ''">{{ t('common.reset') }}</button>
          <p v-else class="mx-auto mt-2 max-w-md text-gray-500 dark:text-dark-300">{{ zh ? '添加代理后，在账号管理中选择使用它的账号。未指定的账号继续沿用全局设置。' : 'Add a proxy and assign it in Accounts. Other accounts keep their existing settings.' }}</p>
        </div>
        <table v-else class="proxy-table w-full text-left" :aria-label="t('nav.proxies')">
          <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-900 dark:text-dark-300">
            <tr>
              <th scope="col" class="px-3"><span class="sr-only">{{ t('common.selectAll') }}</span></th>
              <th scope="col" class="p-3">{{ t('admin.proxies.name') }} / {{ t('admin.proxies.protocol') }}</th>
              <th scope="col" class="p-3">{{ t('admin.proxies.columns.address') }}</th>
              <th scope="col" class="p-3">{{ t('common.status') }}</th>
              <th scope="col" class="p-3">{{ t('admin.proxies.columns.accounts') }}</th>
              <th scope="col" class="p-3">{{ zh ? '延迟 / 出口 IP' : 'Latency / Exit IP' }}</th>
              <th scope="col" class="p-3 text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <ProxyListRow v-for="node in visible" :key="node.id" :node="node" :selected="selected.has(node.id)" :busy="busy" :check="result(node)"
              @edit="edit(node)" @toggle="changeStatus(node)" @remove="pending = { kind: 'delete', nodes: [node] }"
              @select="selected.has(node.id) ? selected.delete(node.id) : selected.add(node.id)" @test="test([node], $event)" @inspect="details = { node, report: $event }" />
          </tbody>
        </table>
        <Pagination v-if="filtered.length > 20" v-model:page="page" v-model:page-size="pageSize" :total="filtered.length" :page-size-options="[20, 50, 100]" />
      </div>
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
        {{ zh ? '检测只在点击后执行。连接测试通过代理向 ipify 查询出口 IP；质量检测额外检查 OpenAI 接口是否可达，不发送账号密钥。导出和复制均不含凭据。' : 'Checks run on demand. Connections use ipify for exit IP; quality checks also test OpenAI reachability without account keys. Copy and export omit credentials.' }}
      </p>
    </div>
    <ProxyEditor v-if="editing !== undefined" :node="editing" :saving="saving" :error="formError" @save="save($event, editing)" @close="editing = undefined" />
    <ProxyImport v-if="importing" :nodes="nodes" @close="importing = false; if ($event) reload()" />
    <ProxyDetails v-if="details" :node="details.node" :report="details.report" @close="details = undefined" />
    <ConfirmDialog v-if="pending" show danger :title="pending.kind === 'disable' ? (zh ? '停用代理' : 'Disable proxy') : t('admin.proxies.deleteProxy')"
      :message="pending.nodes.length === 1 ? pending.nodes[0].name + ' · ' + proxyAddress(pending.nodes[0]) : t('admin.proxies.batchDeleteConfirm', { count: pending.nodes.length })"
      @cancel="pending = undefined" @confirm="confirm" />
  </AppLayout>
</template>

<style scoped>
@media (max-width: 1199px) {
  .proxy-table, .proxy-table > tbody { display: block; }
  .proxy-table > thead { @apply sr-only; }
}
</style>
