<script setup lang="ts">
import type { ObservationReport } from '@/api/poolObservation'

const props = defineProps<{ report: ObservationReport; names: Map<number, string> }>()
function name(id?: number | null) {
  return id ? props.names.get(id) ?? `#${id}` : '—'
}
function percent(n: number, d: number) {
  return d ? `${(n / d * 100).toFixed(1)}%` : '—'
}
const labels: Record<string, string> = {
  unverified: '暂无法评估，客户归属未核实',
  owner_unavailable: '原绑定已不在候选中',
  no_snapshot: '缺少同次快照',
  history_unknown: '缺少同一会话历史',
  insufficient_cache: '复用证据不足',
  capacity_guard: '受负载或上限限制',
  response_owner: '原响应约束',
  subagent: '子代理沿用实际分流',
  under_1m: '1 分钟内',
  under_10m: '10 分钟内',
  older: '超过 10 分钟',
  unknown: '未知',
  success: '成功',
  failure: '上游失败',
  canceled: '已取消',
  small: '小于 8,192',
  medium: '8,192–31,999',
  long: '至少 32,000'
}
function label(code: string) {
  return labels[code] ?? code
}
</script>

<template>
  <p v-if="report.config.mode === 'off'" class="rounded-lg bg-gray-50 p-4 dark:bg-dark-800">观察已关闭。可以直接预览成员变更。</p>
  <template v-else>
    <p class="rounded-lg bg-amber-50 p-3 text-amber-900 dark:bg-amber-950/30 dark:text-amber-200">
      共享入口缺少可信客户标识，续聊留号建议和会话间隔暂无法评估。相同绑定只说明路由关系。客户实扣未验证。
    </p>
    <p class="font-medium">{{ `已记录 ${report.count} 次首次转发，跳过 ${report.dropped} 次采样` }}</p>
    <p v-if="!report.count" class="text-gray-500">等待本池的 Responses 或 Chat Completions 流式文本请求。</p>
    <template v-else>
      <div class="max-h-72 overflow-auto">
        <table class="w-full whitespace-nowrap text-left text-xs">
          <thead><tr>
            <th>时间 / 接口</th><th>模型</th>
            <th>原绑定</th><th>实测原结果</th>
            <th>若为新会话的模拟候选</th><th>续聊留号建议</th>
            <th>原号负载差</th><th>结果</th>
          </tr></thead>
          <tbody><tr v-for="(row, index) in report.recent" :key="`${row.at}-${index}`">
            <td>{{ new Date(row.at).toLocaleTimeString('zh-CN') }} / {{ row.endpoint }}</td><td>{{ row.model }}</td>
            <td>{{ name(row.original) }}</td><td class="font-semibold">{{ name(row.actual) }}</td>
            <td>{{ row.if_new ? name(row.if_new) : '暂无法评估' }}</td><td>{{ row.suggested ? name(row.suggested) : label(row.reason) }}</td>
            <td>{{ row.load_gap ?? '—' }}</td><td>{{ label(row.outcome) }}</td>
          </tr></tbody>
        </table>
      </div>
      <h3 class="font-semibold">按模型、接口、档位、输入量和间隔统计</h3>
      <div class="max-h-64 overflow-auto">
        <table class="w-full whitespace-nowrap text-left text-xs">
          <thead><tr>
            <th>模型 / 接口</th><th>档位 / 输入 Token / 间隔</th>
            <th>样本</th><th>同绑定 / 异号 / 异号差 1</th>
            <th>缓存读比例 / 已知样本</th><th>明确为零 / 未知</th><th>首字 P95</th>
            <th>失败率 / 取消</th>
          </tr></thead>
          <tbody><tr v-for="(row, index) in report.metrics" :key="index">
            <td>{{ row.model }} / {{ row.endpoint }}</td><td>{{ label(row.tier) }} / {{ label(row.size) }} / {{ label(row.interval) }}</td>
            <td>{{ row.count }}</td><td>{{ row.bound_same }} / {{ row.bound_other }} / {{ row.bound_one_busier }}</td>
            <td>{{ percent(row.cached, row.input) }} / {{ row.known_cache }}</td>
            <td>{{ row.zero_cache }} / {{ row.success - row.known_cache }}</td>
            <td>{{ row.first_p95 == null ? '—' : `${row.first_p95} ms` }}</td>
            <td>{{ percent(row.failures, row.success + row.failures) }} / {{ row.canceled }}</td>
          </tr></tbody>
        </table>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400">仅展示最近 24 条详情。缓存读比例为已知样本的缓存读量除以总输入。失败率只计成功和可归因的上游失败。缺少同级样本或可靠会话证据时，沿用原平局顺序。</p>
    </template>
  </template>
</template>

<style scoped>
th, td { @apply border-b border-gray-100 px-3 py-2 dark:border-dark-700; }
th { @apply sticky top-0 bg-gray-50 font-medium text-gray-600 dark:bg-dark-800 dark:text-gray-300; }
</style>
