<template>
  <div class="space-y-4">
    <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <button v-for="card in cards" :key="card.key" type="button" class="card p-4 text-left transition-colors hover:border-primary-400"
        :class="{ 'border-primary-500 ring-1 ring-primary-500': selected === card.key }"
        :aria-pressed="selected === card.key" @click="choose(selected === card.key ? 'all' : card.key)">
        <span class="flex items-center justify-between gap-2">
          <span class="font-medium">{{ card.title }}</span>
          <Icon :name="card.icon" :class="card.color" size="sm" />
        </span>
        <strong class="my-1 block text-2xl font-semibold" :class="card.count ? card.color : 'text-gray-500'">{{ card.count }}</strong>
        <span class="text-xs text-gray-500 dark:text-dark-400">{{ card.hint }}</span>
      </button>
    </div>

    <div class="card overflow-hidden">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ activeTitle }} · {{ visible.length }} 个账号</h2>
        <button v-if="selected !== 'all'" type="button" class="text-xs text-primary-600 hover:underline dark:text-primary-400"
          @click="choose('all')">查看全部</button>
        <span class="ml-auto text-xs text-gray-500 dark:text-dark-400">
          期间检测 {{ data.checked }} 个账号<template v-if="data.uncertain"> · {{ data.uncertain }} 次未确认</template>
          · 截至 {{ stamp(data.until) }}
        </span>
      </div>
      <div v-if="visible.length" class="overflow-x-auto">
        <table class="w-full min-w-[810px] text-left">
          <thead>
            <tr class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-900/60 dark:text-dark-400">
              <th>账号 / 来源</th>
              <th>{{ data.historical ? '期末状态' : '检测状态' }}</th>
              <th>恢复情况</th>
              <th>{{ data.historical ? '最近调度变化' : '当前调度' }}</th>
              <th class="text-right">记录</th>
            </tr>
          </thead>
          <tbody v-for="r in visible.slice(0, limit)" :key="r.account.id" class="border-b border-gray-100 last:border-0 dark:border-dark-700">
            <tr class="hover:bg-gray-50/70 dark:hover:bg-dark-700/40">
              <td class="max-w-[320px]">
                <button type="button" class="block max-w-full truncate font-medium text-gray-900 hover:text-primary-600 dark:text-white"
                  :title="r.account.name" @click="openReview(r)">{{ r.account.name }}</button>
                <div class="minor truncate">
                  <MerchantName v-if="r.source?.shop" :shop="r.source.shop"
                    :merchant="books?.merchants?.[r.source.merchant_id ?? 0]" />
                  <template v-else>未关联</template>
                  <span v-if="r.source?.order_id"> · 批次 #{{ r.source.order_id }}</span>
                </div>
              </td>
              <td>
                <span class="inline-flex items-center gap-1.5 font-medium"
                  :class="r.degraded ? 'text-rose-600 dark:text-rose-400' : r.recovered ? 'text-emerald-600 dark:text-emerald-400' : 'text-gray-500'">
                  <span class="h-1.5 w-1.5 rounded-full bg-current"></span>{{ r.status }}
                </span>
                <div v-if="r.latest && !r.unsure" class="minor" :title="fullStamp(r.latest.observed_at)">
                  {{ stamp(r.latest.observed_at) }} · {{ sourceLabel(r.latest) }}
                </div>
                <div v-else-if="r.account.last_check" class="minor">{{ stamp(r.account.last_check.observed_at) }}</div>
              </td>
              <td>
                <template v-if="r.recovered && r.latest && selected !== 'relapse'">
                  <span>已恢复 {{ elapsed(r.latest.observed_at, data.until) }}</span>
                  <div class="minor">{{ stamp(r.latest.observed_at) }} 测得正常</div>
                </template>
                <template v-else-if="r.latestBad?.recovered_at">
                  <span>恢复 {{ elapsed(r.latestBad.recovered_at, r.latestBad.observed_at) }}后再检出</span>
                  <div class="minor">{{ stamp(r.latestBad.recovered_at) }} → {{ stamp(r.latestBad.observed_at) }}</div>
                </template>
                <span v-else class="text-gray-500">{{ r.degraded ? '尚未测得恢复' : '—' }}</span>
              </td>
              <td>
                <span :class="{ 'font-medium text-amber-700 dark:text-amber-400': r.scheduling === '自动暂停调度' }">{{ r.scheduling }}</span>
                <div v-if="r.paused && r.scheduling !== '自动暂停调度'" class="minor">{{ stamp(r.paused.observed_at) }} 曾自动暂停</div>
                <div v-else-if="r.schedule && !r.removed" class="minor">{{ stamp(r.schedule.observed_at) }} {{ sourceLabel(r.schedule) }}</div>
              </td>
              <td class="text-right">
                <button type="button" class="inline-flex items-center gap-1 text-primary-600 hover:underline dark:text-primary-400"
                  :aria-expanded="expanded === r.account.id" @click="expanded = expanded === r.account.id ? null : r.account.id">
                  {{ expanded === r.account.id ? '收起' : '时间线' }}
                  <Icon :name="expanded === r.account.id ? 'chevronUp' : 'chevronDown'" size="xs" />
                </button>
              </td>
            </tr>
            <tr v-if="expanded === r.account.id">
              <td colspan="5" class="bg-gray-50/80 dark:bg-dark-900/50">
                <div class="flex items-center justify-between gap-4">
                  <span class="text-xs text-gray-500">
                    只列状态变化，重复检出不重复计时。<template v-if="r.account.last_check">最近检测 {{ fullStamp(r.account.last_check.observed_at) }} ·
                      {{ r.unsure ? '未确认' : r.account.last_check.result === 'healthy' ? '正常' : '降智' }}</template>
                  </span>
                  <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="openReview(r)">账号回看 →</button>
                </div>
                <ol class="ml-2 mt-3 max-h-72 overflow-auto border-l border-gray-200 pl-4 text-xs dark:border-dark-600">
                  <li v-for="e in r.events" :key="e.id" class="flex flex-wrap items-center gap-x-4 gap-y-1 py-2">
                    <time class="text-gray-500" :datetime="e.observed_at">{{ fullStamp(e.observed_at) }}</time>
                    <strong :class="e.kind === 'schedule' ? 'font-medium' : e.result === 'degraded' ? 'text-rose-600 dark:text-rose-400' : 'text-emerald-600 dark:text-emerald-400'">
                      {{ e.kind === 'schedule' ? actionLabel(e) : verdictLabel(e) }}
                    </strong>
                    <span v-if="sourceLabel(e)">{{ sourceLabel(e) }}</span>
                    <span v-if="e.recovered_at">恢复 {{ elapsed(e.recovered_at, e.observed_at) }}后再次检出</span>
                    <span v-if="Date.parse(e.observed_at) < Date.parse(data.from)" class="text-gray-500">所选时段前</span>
                    <button v-if="e.kind === 'check'" type="button" class="text-primary-600 hover:underline dark:text-primary-400"
                      @click="openReview(r, e.id)">回看此时</button>
                  </li>
                </ol>
              </td>
            </tr>
          </tbody>
        </table>
        <button v-if="visible.length > limit" type="button" class="w-full py-3 text-primary-600" @click="limit += 50">显示更多</button>
      </div>
      <p v-else class="px-4 py-12 text-center text-gray-500">
        {{ selected !== 'all' ? '没有符合此条件的账号' : data.checked ? '所选时段内未发现降智' : '所选时段内暂无检测记录' }}
      </p>
    </div>
    <p class="text-xs leading-5 text-gray-500 dark:text-dark-400">
      按账号去重。恢复时长从首次复测正常算到再次检出或统计截止，实际变化可能发生在两次检测之间。降智判定仅反映音频输入支持情况。
    </p>
    <AccountReview v-if="review" :account="review.account" :event="review.id" @close="review = undefined" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Books } from '@/api/purchaseBook'
import MerchantName from '@/components/common/MerchantName.vue'
import AccountReview from '@/components/account/AccountReview.vue'
import Icon from '@/components/icons/Icon.vue'
import { accountRows, actionLabel, elapsed, sourceLabel, verdictLabel, type AccountChange, type History, type RecordFilter } from './degradationHistory'

const props = defineProps<{ data: History; books?: Books }>()
const selected = ref<RecordFilter>('all')
const expanded = ref<number | null>(null)
const limit = ref(50)
const review = ref<{ account: { id: number; name: string }; id?: number }>()
const rows = computed(() => accountRows(props.data))
const cards = computed(() => ([
  { key: 'degraded', title: props.data.historical ? '期末降智' : '当前降智', icon: 'exclamationCircle',
    color: 'text-rose-600 dark:text-rose-400', hint: '最近一次检测仍为降智' },
  { key: 'paused', title: '自动暂停', icon: 'ban', color: 'text-amber-600 dark:text-amber-400', hint: '期间由检测触发暂停' },
  { key: 'recovered', title: '已恢复', icon: 'checkCircle', color: 'text-emerald-600 dark:text-emerald-400', hint: '复测正常，调度另计' },
  { key: 'relapse', title: '恢复后再降智', icon: 'sync', color: 'text-violet-600 dark:text-violet-400', hint: '期间曾再次检出' }
] as const).map(card => ({ ...card, count: rows.value.filter(row => row[card.key]).length })))
const activeTitle = computed(() => cards.value.find(card => card.key === selected.value)?.title ?? '降智记录')
const visible = computed(() => {
  const key = selected.value
  return key === 'all' ? rows.value : rows.value.filter(row => row[key])
})
const fullStamp = (s: string) => new Date(s).toLocaleString('sv-SE')
const stamp = (s: string) => fullStamp(s).slice(5, 16)
function choose(key: RecordFilter) {
  selected.value = key
  limit.value = 50
  expanded.value = null
}
function openReview(row: AccountChange, id = row.latest?.id) {
  review.value = { account: { id: row.account.id, name: row.account.name }, id }
}
watch(() => props.data, () => choose('all'))
</script>

<style scoped>
th, td {
  @apply whitespace-nowrap px-4 py-3;
}
th {
  @apply font-medium;
}
.minor {
  @apply mt-1 text-xs text-gray-500 dark:text-dark-400;
}
</style>
