<script setup lang="ts">
import { computed } from 'vue'
import { opsAPI } from '@/api/admin/ops'
import { useOpsData } from '../utils/useOpsData'

const props = defineProps<{ platformFilter: string; groupIdFilter?: number; refreshToken: number }>()
const emit = defineEmits<{ inspect: [id: number, name: string] }>()
const { data, loading, failed, reload } = useOpsData(
  () => ({ platform: props.platformFilter, group: props.groupIdFilter, refresh: props.refreshToken }),
  ({ platform, group }) => Promise.all([
    opsAPI.getConcurrencyStats(platform, group),
    opsAPI.getAccountAvailabilityStats(platform, group)
  ])
)
const disabled = computed(() => data.value?.some(item => !item.enabled))
const rows = computed(() => {
  const loads = data.value?.[0].account ?? {}
  const health = data.value?.[1].account ?? {}
  return Array.from(new Set([...Object.keys(loads), ...Object.keys(health)]), id => {
    const load = loads[id]
    const account = health[id]
    const remaining = account?.is_rate_limited ? account.rate_limit_remaining_sec : account?.overload_remaining_sec
    return {
      id: Number(id), name: load?.account_name || account?.account_name || '#' + id,
      current: load?.current_in_use ?? 0, capacity: load?.max_capacity ?? 0, queue: load?.waiting_in_queue ?? 0,
      percent: load?.load_percentage ?? 0, available: account?.is_available, message: account?.error_message,
      status: account?.has_error ? '异常' : account?.is_rate_limited ? '限流' : account?.is_overloaded ? '过载'
        : account?.is_available ? '可用' : account ? '不可用' : '未知',
      remaining: remaining && remaining > 0 ? Math.ceil(remaining / 60) + ' 分钟' : ''
    }
  }).sort((a, b) => b.queue - a.queue || b.percent - a.percent || Number(!b.available) - Number(!a.available))
})
const summary = computed(() => rows.value.reduce((sum, row) => ({
  used: sum.used + row.current, capacity: sum.capacity + row.capacity, waiting: sum.waiting + row.queue,
  available: sum.available + Number(!!row.available)
}), { used: 0, capacity: 0, waiting: 0, available: 0 }))
</script>

<template>
  <section class="card flex h-full min-w-0 flex-col p-4" :aria-busy="loading">
    <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
      <h2 class="flex items-center gap-2 text-sm font-semibold">
        账号负载 <span class="rounded bg-emerald-50 px-1.5 py-0.5 text-xs font-normal text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-400">实时</span>
      </h2>
      <span v-if="rows.length" class="text-xs tabular-nums text-gray-500 dark:text-gray-400">
        可用 {{ summary.available }}/{{ rows.length }} · 并发 {{ summary.used }}/{{ summary.capacity }} · 排队 {{ summary.waiting }}
      </span>
    </div>
    <div v-if="!rows.length || disabled" class="m-auto text-sm text-gray-500">
      {{ failed ? '负载加载失败' : loading ? '加载中…' : disabled ? '实时监控已关闭' : '暂无账号' }}
      <button v-if="failed" type="button" class="text-primary-600" @click="reload">重试</button>
    </div>
    <div v-else class="min-h-0 overflow-y-auto">
      <table class="w-full text-left text-xs tabular-nums">
        <thead class="sticky top-0 bg-gray-50 text-gray-500 dark:bg-dark-900 dark:text-gray-400">
          <tr><th>账号名称</th><th class="w-32">并发</th><th class="text-center">排队</th><th class="text-right">状态</th></tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <tr v-for="row in rows" :key="row.id">
            <td class="max-w-40">
              <button type="button" class="max-w-full truncate align-middle hover:text-primary-600 hover:underline" :title="row.name"
                @click="emit('inspect', row.id, row.name)">{{ row.name }}</button>
            </td>
            <td>
              <div class="flex items-center gap-2">
                <div class="h-1.5 w-14 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                  <div class="h-full rounded-full" :class="row.percent >= 100 ? 'bg-amber-500' : 'bg-primary-500'"
                    :style="{ width: Math.min(row.percent, 100) + '%' }" />
                </div>
                {{ row.current }}/{{ row.capacity }}
              </div>
            </td>
            <td class="text-center" :class="{ 'text-amber-600': row.queue }">{{ row.queue || '—' }}</td>
            <td class="whitespace-nowrap text-right" :title="row.message"
              :class="row.available ? 'text-emerald-600 dark:text-emerald-400' : row.status === '异常' ? 'text-rose-500' : 'text-gray-500'">{{ row.status }} {{ row.remaining }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<style scoped>
th, td { @apply px-2 py-2 font-normal; }
</style>
