<template>
  <AppLayout>
    <section class="space-y-4 text-sm tabular-nums text-gray-700 dark:text-gray-200">
      <div class="flex flex-wrap items-center gap-3">
        <div class="mr-auto inline-flex gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
          <button v-for="tab in views" :key="tab.key" type="button" class="rounded-lg px-3 py-1.5 font-medium"
            :aria-pressed="view === tab.key"
            :class="view === tab.key ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500'"
            @click="view = tab.key">{{ tab.label }}</button>
        </div>
        <DateRangePicker v-bind="period" :max-days="93" @change="period = $event" />
        <select v-model.number="merchant" aria-label="来源" class="input !w-40" @change="batch = 0; account = 0">
          <option :value="0">全部商家</option>
          <option :value="-1">未关联</option>
          <option v-for="[id, name] in shops" :key="id" :value="id">{{ name }} #{{ id }}</option>
        </select>
        <select v-model.number="batch" aria-label="批次" class="input !w-36" :disabled="merchant === -1" @change="account = 0">
          <option :value="0">全部批次</option>
          <option v-for="o in orders" :key="o.id" :value="o.id">
            #{{ o.id }} · {{ merchantLabel(o.shop, books?.merchants?.[o.merchant_id]) }}
          </option>
        </select>
        <select v-model.number="account" aria-label="账号" class="input !w-48">
          <option :value="0">全部账号</option>
          <option v-for="a in books?.accounts" :key="a.id" :value="a.id">{{ a.name }} #{{ a.id }}</option>
        </select>
        <button type="button" class="btn btn-secondary !p-2.5" :disabled="busy" aria-label="刷新" title="刷新" @click="load">
          <Icon name="refresh" :class="{ 'animate-spin': busy }" size="sm" />
        </button>
      </div>
      <p v-if="bookError" role="alert" class="text-amber-600">筛选项读取失败，仍可查看检测结果。<button class="underline" @click="loadBooks">重试</button></p>
      <p v-if="error" class="text-rose-600" role="alert">{{ error }}</p>
      <p v-else-if="busy">正在汇总检测记录…</p>
      <DegradationAccounts v-else-if="view === 'accounts' && history" :data="history" :books="books" />
      <template v-else-if="view === 'details' && data">
        <details class="card space-y-4 p-4">
          <summary class="cursor-pointer font-medium">
            负载与分组对比
            <span class="ml-2 text-xs font-normal text-gray-500">可比 {{ paired.length }} 段 · 有并发和额度数据 {{ usable }} 段 · 无法确认 {{ data.uncertain }} 次</span>
          </summary>
          <div class="flex flex-wrap items-center gap-4">
            <label
              >按<select v-model="dimension" class="input !inline-block !w-auto">
                <option v-for="item in dimensions" :key="item" :value="item">{{ item }}</option>
              </select></label
            >
            <template v-if="dimension === '负载'">
              <label
                >并发峰值 ≥ <input v-model.number="peak" type="number" min="1" class="input !inline-block !w-20"
              /></label>
              <label
                >5h 每分钟消耗 ≥
                <input v-model.number="rate" type="number" min="0" step="0.1" class="input !inline-block !w-20" />
                个百分点</label
              >
            </template>
            <button v-if="focus" class="text-primary-600" @click="focus = ''">清除分组 ×</button>
          </div>
          <p v-if="transitions" class="text-xs" :class="includedTransitions ? 'text-gray-500' : 'text-amber-600 dark:text-amber-400'">
            已加载记录中有 {{ transitions }} 次从正常转为降智，其中 {{ includedTransitions }} 次符合当前对比条件。
          </p>
          <div v-if="groups.length" class="max-h-64 space-y-2 overflow-auto">
            <div v-for="g in groups" :key="g.key" class="flex items-center gap-4 rounded p-1 hover:bg-gray-50 dark:hover:bg-dark-800">
              <div v-if="g.source" class="w-56 shrink-0">
                <MerchantName :shop="g.source.shop" :merchant="books?.merchants?.[g.source.merchant_id]" />
                <span class="text-xs text-gray-500"> #{{ g.source.merchant_id }}</span>
              </div>
              <button class="flex flex-1 items-center gap-4 text-left" :aria-label="g.key" :aria-pressed="focus === g.key"
                @click="focus = focus === g.key ? '' : g.key">
                <span v-if="!g.source" class="w-56 shrink-0 truncate" :class="{ 'text-primary-600': focus === g.key }">{{ g.key }}</span>
                <span class="h-2 flex-1 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                  <span class="block h-full rounded-full bg-amber-500" :class="{ '!bg-primary-500': focus === g.key }" :style="{ width: g.percent + '%' }"></span>
                </span>
                <b class="w-32">{{ g.bad }} / {{ g.total }} · {{ g.percent.toFixed(1) }}%</b>
                <span class="w-28 text-xs text-gray-500">{{ g.total < 20 ? '样本较少' : '' }} {{ g.count }} 个账号</span>
              </button>
            </div>
          </div>
          <p v-else class="py-4 text-center text-gray-500">暂无符合条件的可比时段</p>
          <p class="text-xs leading-5 text-gray-500">
            分子是正常转为降智的次数，分母含保持正常的时段。仅对比相同版本、模型和间隔的相邻自动检测。负载取前次正常之前
            10 分钟，缺失或跨重置的样本不参与负载分组。音频检测只反映输入支持情况，关联不代表原因。
          </p>
        </details>
        <div v-if="data.truncated" class="flex flex-wrap items-center gap-3 text-xs text-amber-600">
            <span>当前汇总已加载的 {{ rows.length.toLocaleString('zh-CN') }} 条明确检测。无法确认次数按查询全时段统计。</span>
            <button class="btn btn-secondary btn-sm" :disabled="loadingMore || dirty" @click="more">
              {{ loadingMore ? '读取中…' : dirty ? '条件已变，请重新查询' : '加载更早的检测并合并统计' }}
            </button>
            <span v-if="moreError" role="alert">{{ moreError }}</span>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <button
            v-for="(label, key) in categories"
            :key="key"
            class="rounded-md px-3 py-1.5 text-xs"
            :class="filter === key ? 'bg-primary-600 text-white' : 'bg-gray-100 dark:bg-dark-700'"
            @click="selectCategory(String(key))"
          >
            {{ label }} {{ count(String(key)) }}
          </button>
        </div>
        <div class="card max-h-96 overflow-auto">
          <table class="w-full whitespace-nowrap text-left text-xs">
            <thead>
              <tr>
                <th>检测时间</th>
                <th>账号 / 来源</th>
                <th>结果 / 方式</th>
                <th>模型 / 间隔</th>
                <th>峰值 / 发起</th>
                <th>5h / 7d 每分钟</th>
                <th>同分钟转变</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in visible.slice(0, limit)" :key="r.id">
                <td>{{ dateTime(r.observed_at) }}</td>
                <td>
                  <button class="text-primary-600 hover:underline" @click="review = r">{{ r.name }}</button> ·
                  <MerchantName v-if="r.shop" :shop="r.shop" :merchant="books?.merchants?.[r.merchant_id]" />
                  <template v-else>未关联</template>
                </td>
                <td :class="r.verdict === 'degraded' ? 'text-rose-600' : ''">
                  {{
                    transition(r)
                      ? '转为降智'
                      : r.verdict === 'healthy'
                        ? (r.prior_verdict === 'degraded' ? '恢复正常' : '正常')
                        : r.prior_verdict
                          ? '持续降智'
                          : '初次检出'
                  }}
                  · {{ sourceLabel(r) }}
                </td>
                <td>{{ r.model || '—' }} / {{ r.interval_minutes || '—' }} 分</td>
                <td>{{ r.peak ?? '—' }} / {{ r.starts ?? '—' }}</td>
                <td>{{ r.five_rate ?? '—' }} / {{ r.seven_rate ?? '—' }}</td>
                <td>{{ simultaneous.get(dateTime(r.observed_at))?.size || 0 }} 个账号</td>
              </tr>
            </tbody>
          </table>
          <p v-if="!visible.length" class="py-6 text-center text-gray-500">暂无记录</p>
          <button v-if="visible.length > limit" class="w-full py-3 text-primary-600" @click="limit += 100">
            显示更多
          </button>
        </div>
      </template>
      <AccountReview
        v-if="review"
        :account="{ id: review.account_id, name: review.name }"
        :event="review.id"
        @close="review = undefined"
      />
    </section>
  </AppLayout>
</template>
<script setup lang="ts">
import DegradationAccounts from './DegradationAccounts.vue'
import { sourceLabel, type History } from './degradationHistory'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import { dateRange, rangeBounds } from '@/utils/dateRange'
import { ref, shallowRef, computed, onMounted, watch } from 'vue'
import { useStorage } from '@vueuse/core'
import { apiClient } from '@/api/client'
import { bookAPI, dateTime, type Books } from '@/api/purchaseBook'
import AccountReview from '@/components/account/AccountReview.vue'
import MerchantName from '@/components/common/MerchantName.vue'
import { merchantLabel } from '@/utils/merchant'
type Row = {
  id: number
  account_id: number
  name: string
  shop: string
  merchant_id: number
  order_id: number
  source: string
  prior_verdict: string
  observed_at: string
  verdict: string
  coverage: string
  peak: number | null
  starts: number | null
  five_rate: number | null
  seven_rate: number | null
  interval_minutes: string
  model: string
  age_hours: number | null
}
const views = [{ key: 'accounts', label: '账号变化' }, { key: 'details', label: '检测明细' }] as const
const view = ref<'accounts' | 'details'>('accounts')
const history = shallowRef<History>()
const bookError = ref(false)
const period = ref(dateRange('7days'))
const initial = new URLSearchParams(window.location.search)
const account = ref(Number(initial.get('account')) || 0),
  merchant = ref(Number(initial.get('merchant')) || 0),
  batch = ref(Number(initial.get('batch')) || 0),
  error = ref(''),
  busy = ref(false),
  review = ref<Row>()
type Analysis = { rows: Row[]; uncertain: number; truncated: boolean }
const books = shallowRef<Books>(), data = shallowRef<Analysis>()
const loadingMore = ref(false), moreError = ref('')
const selection = computed(() => [view.value, period.value.preset, period.value.startDate, period.value.endDate, account.value, merchant.value, batch.value].join('|'))
const lastQuery = ref('')
const dirty = computed(() => lastQuery.value !== selection.value)
let queryVersion = 0
const shops = computed(() => new Map(books.value?.orders.map(o =>
  [o.merchant_id, merchantLabel(o.shop, books.value?.merchants?.[o.merchant_id])])))
const orders = computed(() => books.value?.orders.filter(o => o.product === 'account' && (!merchant.value || o.merchant_id === merchant.value)))
const categories: Record<string, string> = {
  all: '全部',
  degraded: '降智',
  recovered: '恢复正常',
  first: '首次检测',
  automatic: '自动检测',
  manual: '手动检测'
}
const dimensions = ['负载', '账号', '模型', '时段', '来源', '批次', '启用时长', '间隔']
const dimension = ref('负载'),
  focus = ref(''),
  filter = ref('all'),
  limit = ref(100)
const peak = useStorage('lite.analysis.peak', 3),
  rate = useStorage('lite.analysis.rate', 1)
const transition = (r: Row) => r.prior_verdict === 'healthy' && r.verdict === 'degraded'
const rows = computed(() => data.value?.rows ?? [])
const paired = computed(() => rows.value.filter((r) => r.coverage === 'paired'))
const usable = computed(() => paired.value.filter(r => r.peak != null && r.five_rate != null).length)
const transitions = computed(() => rows.value.filter(transition).length)
const includedTransitions = computed(() => groups.value.reduce((count, g) => count + g.bad, 0))
const simultaneous = computed(() => {
  const m = new Map<string, Set<number>>()
  for (const r of rows.value.filter(transition)) {
    const k = dateTime(r.observed_at)
    if (!m.has(k)) m.set(k, new Set())
    m.get(k)?.add(r.account_id)
  }
  return m
})
function selectCategory(key:string) {
  filter.value=key
  focus.value=''
  limit.value=100
}
function group(r: Row) {
  switch (dimension.value) {
    case '账号':
      return r.name + ' #' + r.account_id
    case '来源':
      return r.merchant_id ? (shops.value.get(r.merchant_id) || r.shop) + ' #' + r.merchant_id : '未关联'
    case '模型':
      return r.model || '未知'
    case '时段':
      return dateTime(r.observed_at).slice(11, 13) + ' 时'
    case '批次':
      return r.order_id ? '#' + r.order_id : '未关联'
    case '启用时长':
      return r.age_hours == null || r.age_hours < 0
        ? '未知'
        : r.age_hours < 24
          ? '不足 1 天'
          : r.age_hours < 168
            ? '1 至 7 天'
            : '7 天以上'
    case '间隔':
      return (r.interval_minutes || '未知') + ' 分钟'
  }
  if (r.peak == null || r.five_rate == null) return ''
  const high = r.peak >= peak.value,
    fast = r.five_rate >= rate.value
  return high && fast ? '高并发且消耗快' : high ? '仅高并发' : fast ? '仅消耗快' : '两者均未出现'
}
const groups = computed(() => {
  const m = new Map<string, Row[]>()
  for (const r of paired.value) {
    const key = group(r)
    if (!key) continue
    if (!m.has(key)) m.set(key, [])
    m.get(key)?.push(r)
  }
  return [...m].map(([key, items]) => {
    const bad = items.filter(transition).length
    return {
      key,
      source: dimension.value === '来源' && items[0].merchant_id ? items[0] : undefined,
      bad,
      total: items.length,
      count: new Set(items.map((i) => i.account_id)).size,
      percent: (100 * bad) / items.length
    }
  })
})
function matches(r: Row, key: string) {
  if (key === 'first') return !r.prior_verdict
  if (key === 'degraded') return r.verdict === 'degraded'
  if (key === 'recovered') return r.verdict === 'healthy' && r.prior_verdict === 'degraded'
  return key === 'all' || r.source === key + '_check'
}
const count = (key: string) => rows.value.filter(r => matches(r, key)).length
const visible = computed(() => rows.value.filter(r => focus.value
  ? r.coverage === 'paired' && group(r) === focus.value
  : matches(r, filter.value)))
watch([dimension, peak, rate], () => (focus.value = ''))
let queriedRange = rangeBounds(period.value)
function queryParams() {
  return { ...queriedRange, account: account.value, merchant: merchant.value, batch: batch.value }
}
async function more() {
  const current = data.value
  if (!current?.truncated || dirty.value || loadingMore.value || busy.value) return
  const before = current.rows[current.rows.length - 1]?.id
  if (!before) return
  const version = queryVersion
  loadingMore.value = true
  moreError.value = ''
  try {
    const params = { ...queryParams(), before }
    const next = (await apiClient.get<Analysis>('/procurement/analysis', { params })).data
    if (version !== queryVersion || dirty.value) return
    data.value = { rows: current.rows.concat(next.rows), uncertain: current.uncertain, truncated: next.truncated }
  } catch (e) {
    if (version === queryVersion) moreError.value = (e as Error).message || '读取失败，请重试'
  } finally {
    if (version === queryVersion) loadingMore.value = false
  }
}
async function load() {
  const version = ++queryVersion
  loadingMore.value = false
  moreError.value = ''
  queriedRange = rangeBounds(period.value)
  lastQuery.value = selection.value
  limit.value = 100
  busy.value = true
  error.value = ''
  focus.value = ''
  filter.value = 'all'
  review.value = undefined
  try {
    if (view.value === 'accounts') {
      const result = await apiClient.get<History>('/procurement/analysis', { params: { ...queryParams(), view: 'accounts' } })
      if (version === queryVersion) history.value = result.data
      return
    }
    const next = (await apiClient.get<Analysis>('/procurement/analysis', { params: queryParams() })).data
    if (version === queryVersion) data.value = next
  } catch (e) {
    if (version === queryVersion) error.value = (e as Error).message || '分析读取失败'
  } finally {
    if (version === queryVersion) busy.value = false
  }
}
async function loadBooks() {
  bookError.value = false
  try {
    books.value = await bookAPI.read()
  } catch {
    bookError.value = true
  }
}
watch(selection, load)
onMounted(() => {
  void loadBooks()
  void load()
})
</script>
<style scoped>
label {
  font-size: 12px;
}
th,
td {
  padding: 10px 15px;
  border-bottom: 1px solid rgb(148 163 184 / 0.18);
}
th {
  font-weight: 500;
  color: #8793a6;
}
</style>
