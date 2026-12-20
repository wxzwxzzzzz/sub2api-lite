<template>
  <div v-if="rows.length" class="card overflow-auto">
    <div class="merchant-line border-b text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400">
      <span>商家</span><span>订单</span><span>账号</span><span>购号实付</span>
      <span>当前可用</span><span>曾降智</span><span>需二验</span><span>已封禁</span>
      <span title="需二验或已封禁的账号去重后，除以购号总数。仅降智不计入。">死号率</span><span></span>
    </div>
    <details v-for="r in rows" :key="r.key" class="group border-b last:border-0 dark:border-dark-700">
      <summary class="merchant-line cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700"
        :style="{ '--risk-color': riskColor(r.deadRate) }">
        <div class="min-w-0">
          <MerchantName class="font-medium" :shop="r.shop" :merchant="books.merchants?.[r.id]" />
          <div v-if="favorites.has(r.sourceId) || blocked.has(r.sourceId)" class="mt-1 flex flex-wrap gap-1.5">
            <span v-if="favorites.has(r.sourceId)" class="shop-flag bg-amber-50 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300">
              <Icon name="star" size="xs" class="fill-current" />已收藏
            </span>
            <span v-if="blocked.has(r.sourceId)" class="shop-flag bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300">
              <Icon name="ban" size="xs" />已拉黑
            </span>
          </div>
        </div>
        <Metric :value="r.orders" /><Metric :value="r.accountUnits" />
        <Metric :value="r.paid" :currency="r.currency" />
        <Metric :value="r.available || '-'" :title="r.available === '—' ? '暂时无法读取' : undefined" />
        <span v-for="key in riskCounts" :key="key" :class="{ 'risk-value font-bold': r[key] }">{{ r[key] || '-' }}</span>
        <span :class="{ 'risk-value font-bold': r.deadRate }" :title="r.accountUnits ? `需二验或已封禁，去重后 ${r.dead} 个 / 共购入 ${r.accountUnits} 个` : '暂无购号记录'">
          {{ r.accountUnits ? formatRate(r.deadRate) : '-' }}
        </span>
        <span class="text-center text-gray-400 transition-transform group-open:rotate-90">›</span>
      </summary>
      <div class="space-y-3 px-5 pb-4">
        <div class="flex items-center gap-5 text-xs">
          <span>账号总成本 <Metric :value="r.cost" :currency="r.currency" /></span>
          <span>未启用 <Metric :value="r.storedNow" /></span>
          <a class="ml-auto text-primary-600 hover:underline" :href="consoleBase + 'degradation?merchant=' + r.id" target="_blank" rel="noopener">降智分析 ↗</a>
        </div>
        <div class="flex flex-wrap gap-x-5 gap-y-2 border-t pt-3 text-xs dark:border-dark-700">
          <span>购入满 7 天 <Metric :value="r.mature" /> 份 · 当时已启用 <Metric :value="r.activated" /> / 在库 <Metric :value="r.stored" />
            / 未收到卡密 <Metric :value="r.undelivered" /> / 已失效 <Metric :value="r.inactive" /></span>
          <span>启用满 7 天 <Metric :value="r.week.length" /> 个 · 正常 <Metric :value="r.healthy" /> / 异常 <Metric :value="r.abnormal" />
            / 未知 <Metric :value="r.week.length - r.healthy - r.abnormal - r.pending" />
            <template v-if="r.pending"> / 待采样 <Metric :value="r.pending" /></template></span>
          <span>每个正常号成本
            <Metric v-if="!r.pending && r.healthy" :value="Math.round(r.weekCost / r.healthy)" :currency="r.currency" />
            <template v-else>{{ r.pending ? '待采样' : '暂无数据' }}</template>
          </span>
        </div>
        <details v-if="r.week.length" class="text-xs">
          <summary class="cursor-pointer text-primary-600">
            查看七日样本 · 总成本 <Metric :value="r.weekCost" :currency="r.currency" /> ÷ <Metric :value="r.healthy" /> 个明确正常账号
          </summary>
          <div class="mt-3 max-h-80 overflow-auto">
            <table class="w-full whitespace-nowrap text-left tabular-nums">
              <thead><tr><th>账号 / 批次</th><th>启用满七天</th><th>判定</th><th>依据 / 观察时间</th>
                <th>购号</th><th>总成本</th></tr></thead>
              <tbody>
                <tr v-for="s in r.week" :key="s.id">
                  <td><button v-if="s.owner" class="text-primary-600 hover:underline" @click="$emit('review', s.owner)">{{ s.owner.name }}</button>
                    <span v-else>#{{ s.id }}</span> ·
                    <RouterLink class="text-primary-600" :to="{ query: { view: 'orders', order: s.unit.order_id } }">
                      批次 #{{ s.unit.order_id }}
                    </RouterLink>
                  </td>
                  <td>{{ dateTime(s.evidence?.as_of) }}</td>
                  <td>{{ verdict[s.verdict] }}</td>
                  <td>{{ evidence[s.evidence?.result ?? ''] ?? (s.unit.void_at && s.evidence && Date.parse(s.unit.void_at) <= Date.parse(s.evidence.as_of) ? '来源已失效' : '无有效记录') }}
                    <small v-if="s.evidence?.observed_at" class="mt-1 block text-xs text-gray-500">{{ dateTime(s.evidence.observed_at) }}</small>
                  </td>
                  <td><Metric :value="s.paid" :currency="r.currency" /></td>
                  <td><Metric :value="s.cost" :currency="r.currency" /></td>
                </tr>
              </tbody>
            </table>
          </div>
        </details>
      </div>
    </details>
  </div>
  <p v-else class="card p-12 text-center text-gray-500">暂无匹配的账号采购记录</p>
</template>
<script setup lang="ts">
import { consoleBase } from '@/api/url'
import { computed, ref, watch } from 'vue'
import { accountAudio, type OverviewRows } from '@/api/admin/accountAudio'
import { dateTime, type Books, type Owner } from '@/api/purchaseBook'
import { merchantQuality } from './merchantQuality'
import { useMerchantFlags } from './useMerchantFlags'
import MerchantName from '@/components/common/MerchantName.vue'
import Icon from '@/components/icons/Icon.vue'
import Metric from './MerchantMetric.vue'

const props = defineProps<{ books: Books; search: string }>()
defineEmits<{ review: [owner: Owner] }>()
const { favorites, blocked } = useMerchantFlags('chatgpt-plus')
const riskCounts = ['degraded', 'verification', 'banned'] as const

function formatRate(rate: number) {
  return rate === 0 ? '0%' : (rate * 100).toFixed(1) + '%'
}

function riskColor(rate: number) {
  return rate <= 0.5
    ? `color-mix(in srgb, var(--low), var(--mid) ${rate * 200}%)`
    : `color-mix(in srgb, var(--mid), var(--high) ${(rate - 0.5) * 200}%)`
}

const live = ref<OverviewRows>()
const verdict: Record<string, string> = { healthy: '正常', abnormal: '异常', unknown: '未知', pending: '待采样' }
const evidence: Record<string, string> = {
  healthy: '音频正常', degraded: '降智', inconclusive: '无法确认', '401': '认证失效 (401)',
  error: '认证异常', removed: '本地移除', upstream_removed: '已封禁'
}
watch(() => props.books, async (_, __, onCleanup) => {
  let current = true
  onCleanup(() => { current = false })
  live.value = undefined
  try {
    const overview = await accountAudio.overview({})
    if (current) live.value = overview
  } catch { /* Unavailable counts are shown separately from zero. */ }
}, { immediate: true })
const rows = computed(() => merchantQuality(props.books, props.search, live.value))
</script>

<style scoped>
.merchant-line {
  display: grid;
  min-width: 880px;
  grid-template-columns: minmax(200px, 2.6fr) repeat(2, 0.7fr) 1.3fr minmax(64px, 1fr) repeat(4, 0.85fr) 24px;
  gap: 0.75rem;
  align-items: center;
  padding: 0.85rem 1.25rem;
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.merchant-line > :first-child { text-align: left; }
.shop-flag {
  @apply inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium;
}
summary.merchant-line {
  --low: #047857;
  --mid: #b45309;
  --high: #be123c;
}
.dark summary.merchant-line {
  --low: #6ee7b7;
  --mid: #fdba74;
  --high: #fb7185;
}
.risk-value { color: var(--risk-color); }
summary::-webkit-details-marker { display: none; }
th, td {
  padding: 10px 12px;
  border-bottom: 1px solid rgb(148 163 184 / 0.18);
}
th {
  color: #64748b;
  font-weight: 500;
}
th:nth-last-child(-n+2), td:nth-last-child(-n+2) {
  text-align: right;
}
</style>
