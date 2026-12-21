<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useDebounceFn } from '@vueuse/core'
import Icon from '@/components/icons/Icon.vue'
import Pagination from '@/components/common/Pagination.vue'
import { useClipboard } from '@/composables/useClipboard'
import { opsAPI, type OpsRequestDetailsParams, type OpsWindow } from '@/api/admin/ops'
import type { OpsRequestDetailsPreset } from './OpsRequestDetailsModal.vue'
import { formatDateTime, formatOpsDuration } from '../utils/opsFormatters'
import { useOpsData } from '../utils/useOpsData'

export type RequestView = OpsRequestDetailsPreset & {
  slow?: boolean
  account?: { id: number; name: string }
}

const props = defineProps<{ scope: OpsWindow; view: RequestView; p95?: number | null }>()
const emit = defineEmits<{
  'update:view': [value: RequestView]
  error: [id: number]
  errors: []
}>()
const { copyToClipboard } = useClipboard()
const page = ref(1)
const pageSize = ref(10)
const search = ref('')
const query = ref('')
const applySearch = useDebounceFn(() => { query.value = search.value.trim() }, 250)
const views: RequestView[] = [
  { title: '全部', kind: 'all' },
  { title: '慢请求', kind: 'success', slow: true, sort: 'duration_desc' },
  { title: '失败', kind: 'error' }
]
const columns = [
  { label: '首个 Token', sort: 'ttft_desc', title: '首个 Token 最慢优先' },
  { label: '总时长', sort: 'duration_desc', title: '总时长最长优先' },
  { label: '输出速度', sort: 'output_tps_asc', title: '输出速度最低优先' }
] as const
const description = computed(() => {
  const view = props.view
  if (view.slow && props.p95 != null) return '成功请求 · 总时长 ≥ P95（' + formatOpsDuration(props.p95) + '）'
  if (view.sort) return '成功请求 · ' + columns.find(c => c.sort === view.sort)?.title
  if (view.kind === 'success') return '仅成功请求'
  return ''
})
function select(view: RequestView) {
  emit('update:view', { ...view, account: props.view.account })
}
watch([() => props.view, pageSize, query], () => { page.value = 1 })
const params = computed<OpsRequestDetailsParams>(() => ({
  start_time: props.scope.start_time, end_time: props.scope.end_time,
  platform: props.scope.platform, group_id: props.scope.group_id,
  page: page.value, page_size: pageSize.value, q: query.value || undefined,
  account_id: props.view.account?.id, kind: props.view.kind, sort: props.view.sort,
  min_duration_ms: props.view.slow ? props.p95 ?? undefined : props.view.min_duration_ms,
  max_duration_ms: props.view.max_duration_ms
}))
const { data, loading, failed, reload } = useOpsData(() => params.value, (args, signal) =>
  opsAPI.listRequestDetails(args, { signal }))
watch(data, result => {
  if (result && result.total <= (page.value - 1) * pageSize.value && page.value > 1) {
    page.value = Math.max(1, Math.ceil(result.total / pageSize.value))
  }
})
</script>

<template>
  <section class="card min-w-0 overflow-hidden" aria-label="请求明细" :aria-busy="loading">
    <div class="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="text-sm font-semibold">请求明细 <span class="ml-1 font-normal tabular-nums text-gray-500">{{ data?.total.toLocaleString('zh-CN') ?? '—' }}</span></h2>
        <div class="inline-flex rounded-lg bg-gray-100 p-0.5 dark:bg-dark-900">
          <button v-for="option in views" :key="option.title" type="button"
            class="rounded-md px-3 py-1.5 text-xs text-gray-600 aria-pressed:bg-white aria-pressed:font-semibold aria-pressed:text-primary-700 aria-pressed:shadow-sm dark:text-gray-400 dark:aria-pressed:bg-dark-700 dark:aria-pressed:text-primary-300"
            :aria-pressed="option.slow ? !!view.slow : view.kind === option.kind"
            @click="select(option)">{{ option.title }}</button>
        </div>
        <button v-if="view.account" type="button" class="inline-flex max-w-60 items-center gap-2 rounded-md bg-primary-50 px-2 py-1 text-xs text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
          title="取消账号筛选" @click="emit('update:view', { ...view, account: undefined })">
          <span class="truncate">{{ view.account.name }}</span> ×
        </button>
      </div>
      <div class="flex items-center gap-3">
        <button type="button" class="text-xs text-primary-600 hover:underline dark:text-primary-400" @click="emit('errors')">错误分析</button>
        <input v-model="search" type="search" class="input h-8 w-48 text-xs" placeholder="模型、请求 ID 或错误信息" aria-label="搜索请求" @input="applySearch" />
      </div>
    </div>
    <div v-if="description" class="flex items-center gap-2 px-4 pb-3 text-xs text-gray-500 dark:text-gray-400">
      {{ description }}
      <button class="text-primary-600 hover:underline dark:text-primary-400" type="button" @click="select(views[0])">重置</button>
    </div>
    <div class="overflow-x-auto">
      <table class="w-full whitespace-nowrap text-left text-sm tabular-nums" data-testid="diagnostic-requests">
        <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-900/60 dark:text-gray-400">
          <tr>
            <th><button type="button" title="最新请求优先" @click="select(views[0])">时间 {{ view.sort ? '' : '↓' }}</button></th>
            <th>账号名称</th><th>模型</th>
            <th v-for="col in columns" :key="col.sort" class="text-right">
              <button type="button" :title="col.title" :class="{ 'text-primary-600 dark:text-primary-400': view.sort === col.sort }"
                @click="select(view.sort === col.sort ? views[0] : { title: col.title, kind: 'success', sort: col.sort })">
                {{ col.label }} {{ view.sort === col.sort ? (col.sort === 'output_tps_asc' ? '↑' : '↓') : '↕' }}
              </button>
            </th>
            <th class="text-center">状态</th><th class="text-center">请求 ID</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700" :class="{ 'opacity-50': loading }">
          <tr v-for="(row, index) in data?.items" :key="row.request_id + row.created_at + index" class="hover:bg-gray-50 dark:hover:bg-dark-700/40">
            <td class="text-xs text-gray-500 dark:text-gray-400">{{ formatDateTime(row.created_at) }}</td>
            <td class="max-w-56 truncate" :title="row.account_name">
              <button v-if="row.account_id" type="button" class="max-w-full truncate align-middle hover:text-primary-600 hover:underline"
                @click="emit('update:view', { ...view, account: { id: row.account_id, name: row.account_name || '#' + row.account_id } })">
                {{ row.account_name || '#' + row.account_id }}
              </button>
              <span v-else>未分配</span>
            </td>
            <td class="max-w-48 truncate" :title="row.model">{{ row.model || '—' }}</td>
            <td class="text-right">{{ formatOpsDuration(row.first_token_ms) }}</td>
            <td class="text-right">{{ formatOpsDuration(row.duration_ms) }}</td>
            <td class="text-right">{{ row.output_tps == null ? '—' : row.output_tps.toFixed(1) + ' tok/s' }}</td>
            <td class="text-center">
              <span v-if="row.kind === 'success'" class="text-xs text-emerald-600 dark:text-emerald-400">成功</span>
              <button v-else type="button" class="text-xs font-medium text-rose-600 hover:underline dark:text-rose-400"
                :title="row.message || '查看错误详情'" @click="row.error_id && emit('error', row.error_id)">{{ row.status_code }} 失败 ›</button>
            </td>
            <td class="text-center">
              <button v-if="row.request_id" type="button" class="text-gray-400 hover:text-primary-600" :title="'复制 ' + row.request_id"
                aria-label="复制请求 ID" @click="copyToClipboard(row.request_id, '已复制请求 ID')"><Icon name="copy" size="sm" /></button>
              <span v-else>—</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="failed" role="alert" class="p-6 text-center text-sm text-gray-500">请求明细加载失败 <button type="button" class="text-primary-600" @click="reload">重试</button></p>
    <p v-else-if="!data?.items?.length" class="p-6 text-center text-sm text-gray-500">{{ loading ? '加载中…' : view.kind === 'error' ? '当前条件下没有失败请求' : '没有符合条件的请求' }}</p>
    <Pagination v-if="data?.total" v-model:page="page" v-model:page-size="pageSize" :total="data.total" :page-size-options="[10, 20, 50, 100]" />
  </section>
</template>

<style scoped>
th, td { @apply px-3 py-2.5; }
th { @apply font-medium; }
th:first-child, td:first-child { @apply pl-4; }
</style>
