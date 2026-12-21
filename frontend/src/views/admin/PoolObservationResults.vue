<script setup lang="ts">
import { languageTag, zh } from '@/messages/locale'
import type { ObservationReport } from '@/api/poolObservation'

const props = defineProps<{ report: ObservationReport; names: Map<number, string> }>()
function name(id?: number | null) {
  return id ? props.names.get(id) ?? `#${id}` : '—'
}
function percent(n: number, d: number) {
  return d ? `${(n / d * 100).toFixed(1)}%` : '—'
}
const labels: Record<string, [string, string]> = {
  unverified: ['暂无法评估，客户归属未核实', 'Unavailable, unverified customer'],
  owner_unavailable: ['原绑定已不在候选中', 'Owner unavailable'],
  no_snapshot: ['缺少同次快照', 'No matching snapshot'],
  history_unknown: ['缺少同一会话历史', 'Unknown history'],
  insufficient_cache: ['复用证据不足', 'Insufficient reuse evidence'],
  capacity_guard: ['受负载或上限限制', 'Capacity limit'],
  response_owner: ['原响应约束', 'Response constraint'],
  subagent: ['子代理沿用实际分流', 'Subagent routing applies'],
  under_1m: ['1 分钟内', 'Within 1 min'],
  under_10m: ['10 分钟内', 'Within 10 min'],
  older: ['超过 10 分钟', 'Over 10 min'],
  unknown: ['未知', 'Unknown'],
  success: ['成功', 'Success'],
  failure: ['上游失败', 'Upstream failure'],
  canceled: ['已取消', 'Canceled'],
  small: ['小于 8,192', '< 8,192'],
  medium: ['8,192–31,999', '8,192–31,999'],
  long: ['至少 32,000', '≥ 32,000']
}
function label(code: string) {
  return labels[code]?.[zh.value ? 0 : 1] ?? code
}
</script>

<template>
  <p v-if="report.config.mode === 'off'" class="rounded-lg bg-gray-50 p-4 dark:bg-dark-800">{{ zh ? '观察已关闭。可以直接预览成员变更。' : 'Observations are off. Membership preview is available.' }}</p>
  <template v-else>
    <p class="rounded-lg bg-amber-50 p-3 text-amber-900 dark:bg-amber-950/30 dark:text-amber-200">
      {{ zh ? '共享入口缺少可信客户标识，续聊留号建议和会话间隔暂无法评估。相同绑定只说明路由关系。客户实扣未验证。' : 'Shared credentials cannot verify the customer or turn interval. Binding counts describe routing only. Customer charges are unverified.' }}
    </p>
    <p class="font-medium">{{ zh ? `已记录 ${report.count} 次首次转发，跳过 ${report.dropped} 次采样` : `${report.count} first attempts recorded, ${report.dropped} samples dropped` }}</p>
    <p v-if="!report.count" class="text-gray-500">{{ zh ? '等待本池的 Responses 或 Chat Completions 流式文本请求。' : 'Waiting for streaming Responses or Chat Completions text requests.' }}</p>
    <template v-else>
      <div class="max-h-72 overflow-auto">
        <table class="w-full whitespace-nowrap text-left text-xs">
          <thead><tr>
            <th>{{ zh ? '时间 / 接口' : 'Time / endpoint' }}</th><th>{{ zh ? '模型' : 'Model' }}</th>
            <th>{{ zh ? '原绑定' : 'Binding' }}</th><th>{{ zh ? '实测原结果' : 'Actual' }}</th>
            <th>{{ zh ? '若为新会话的模拟候选' : 'If new, simulated' }}</th><th>{{ zh ? '续聊留号建议' : 'Continuation' }}</th>
            <th>{{ zh ? '原号负载差' : 'Load gap' }}</th><th>{{ zh ? '结果' : 'Outcome' }}</th>
          </tr></thead>
          <tbody><tr v-for="(row, index) in report.recent" :key="`${row.at}-${index}`">
            <td>{{ new Date(row.at).toLocaleTimeString(languageTag) }} / {{ row.endpoint }}</td><td>{{ row.model }}</td>
            <td>{{ name(row.original) }}</td><td class="font-semibold">{{ name(row.actual) }}</td>
            <td>{{ row.if_new ? name(row.if_new) : (zh ? '暂无法评估' : 'Unavailable') }}</td><td>{{ row.suggested ? name(row.suggested) : label(row.reason) }}</td>
            <td>{{ row.load_gap ?? '—' }}</td><td>{{ label(row.outcome) }}</td>
          </tr></tbody>
        </table>
      </div>
      <h3 class="font-semibold">{{ zh ? '按模型、接口、档位、输入量和间隔统计' : 'By model, endpoint, tier, input size and interval' }}</h3>
      <div class="max-h-64 overflow-auto">
        <table class="w-full whitespace-nowrap text-left text-xs">
          <thead><tr>
            <th>{{ zh ? '模型 / 接口' : 'Model / endpoint' }}</th><th>{{ zh ? '档位 / 输入 Token / 间隔' : 'Tier / input tokens / interval' }}</th>
            <th>{{ zh ? '样本' : 'Attempts' }}</th><th>{{ zh ? '同绑定 / 异号 / 异号差 1' : 'Same / other / gap 1' }}</th>
            <th>{{ zh ? '缓存读比例 / 已知样本' : 'Read share / known' }}</th><th>{{ zh ? '明确为零 / 未知' : 'Reported zero / unknown' }}</th><th>{{ zh ? '首字 P95' : 'TTFT P95' }}</th>
            <th>{{ zh ? '失败率 / 取消' : 'Failure / canceled' }}</th>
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
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ zh ? '仅展示最近 24 条详情。缓存读比例为已知样本的缓存读量除以总输入。失败率只计成功和可归因的上游失败。缺少同级样本或可靠会话证据时，沿用原平局顺序。' : 'Showing the latest 24 details. Cache reads use known input totals. Failures exclude canceled and unclassified attempts. Insufficient evidence preserves the original tie order.' }}</p>
    </template>
  </template>
</template>

<style scoped>
th, td { @apply border-b border-gray-100 px-3 py-2 dark:border-dark-700; }
th { @apply sticky top-0 bg-gray-50 font-medium text-gray-600 dark:bg-dark-800 dark:text-gray-300; }
</style>
