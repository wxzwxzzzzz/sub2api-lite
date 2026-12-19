<template>
  <div v-if="rows.length" class="card overflow-auto">
    <div class="merchant-line border-b text-xs text-gray-500 dark:border-dark-700">
      <span>商家</span><span>订单</span><span>账号</span><span>购号实付</span>
      <span>当前可用</span><span>曾降智</span><span>需二验</span><span>已封禁</span><span>本地移除</span><span></span>
    </div>
    <details v-for="r in rows" :key="r.key" class="group border-b last:border-0 dark:border-dark-700">
      <summary class="merchant-line cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700">
        <MerchantName class="min-w-0 text-left font-medium" :shop="r.shop" :merchant="books.merchants?.[r.id]" />
        <Metric :value="r.orders" /><Metric :value="r.accountUnits" />
        <Metric :value="r.paid" :currency="r.currency" /><Metric :value="r.available" />
        <Metric :value="r.degraded" /><Metric :value="r.verification" />
        <Metric :value="r.banned" /><Metric :value="r.removed" />
        <span class="text-center text-gray-400 transition-transform group-open:rotate-90">›</span>
      </summary>
      <div class="space-y-3 px-5 pb-4">
        <div class="flex items-center gap-5 text-xs">
          <span>账号总成本 <Metric :value="r.cost" :currency="r.currency" /></span>
          <span>未启用 <Metric :value="r.storedNow" /></span>
          <a class="ml-auto text-primary-600 hover:underline" :href="'/degradation?merchant=' + r.id" target="_blank" rel="noopener">降智分析 ↗</a>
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
import { computed, ref, watch } from 'vue'
import { accountAudio, type OverviewRows } from '@/api/admin/accountAudio'
import { dateTime, type Books, type Owner } from '@/api/purchaseBook'
import { merchantQuality } from './merchantQuality'
import MerchantName from '@/components/common/MerchantName.vue'
import Metric from './MerchantMetric.vue'

const props = defineProps<{ books: Books; search: string }>()
defineEmits<{ review: [owner: Owner] }>()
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
  min-width: 840px;
  grid-template-columns: minmax(150px, 2fr) repeat(2, 0.7fr) 1.3fr minmax(64px, 1fr) repeat(4, 0.85fr) 24px;
  gap: 0.75rem;
  align-items: center;
  padding: 0.85rem 1.25rem;
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.merchant-line > :first-child { text-align: left; }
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
