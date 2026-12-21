<script setup lang="ts">
import { languageTag, zh } from '@/messages/locale'
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import type { ObservationConfig } from '@/api/poolObservation'
import { channelsAPI, type Channel, type ChannelAccount, type PoolDraft, type PoolPreview } from '@/api/channels'

const props = defineProps<{
  channel: Channel
  accounts: ChannelAccount[]
  channels: Channel[]
  config?: ObservationConfig
}>()
const template = ref<PoolDraft['template']>(props.config?.template || 'stable')
const minimum = ref(props.config?.minimum_ready ?? 1)
const accountNames = computed(() => new Map(props.accounts.map(a => [a.id, a.name])))
const members = ref([...props.channel.account_ids])
const search = shallowRef('')
const model = shallowRef('')
const result = shallowRef<PoolPreview>()
const observed = computed(() => result.value?.observed)
const failed = shallowRef(false)
const busy = shallowRef(false)
const filtered = computed(() => props.accounts.filter(a => `${a.name} ${a.id}`.toLowerCase().includes(search.value.toLowerCase().trim())))
const exits = computed(() => result.value?.members.filter(m => m.action === 'exit') ?? [])
const added = computed(() => result.value?.members.filter(m => m.action === 'add').length ?? 0)
const retained = computed(() => result.value?.members.filter(m => m.action === 'keep').length ?? 0)
const reasons: Record<string, [string, string]> = {
  add: ['拟加入', 'Add'], keep: ['保留', 'Keep'], exit: ['拟退出', 'Exit'], ready: ['可用', 'Available'],
  schedule: ['定时关闭', 'Out of hours'], expired: ['已过期', 'Expired'], parent: ['母账号异常', 'Parent unavailable'],
  authorization: ['授权待核实', 'Authorization pending'], quota: ['额度受限', 'Quota limited'], cooldown: ['限流或冷却', 'Cooling down'],
  runtime: ['暂不可用', 'Unavailable'], model: ['模型不匹配', 'Model mismatch'], capability: ['接口不匹配', 'Endpoint mismatch'],
  paused: ['手动或自动暂停', 'Paused'], inactive: ['账号异常', 'Inactive'], disabled: ['渠道已停用', 'Disabled'],
  full: ['并发已满', 'Full'], waiting: ['已有等待', 'Waiting'], unknown_load: ['负载未知', 'Unknown load'],
  busy: ['等待在途和排队结束', 'Wait for active and waiting traffic'], bound: ['核对原响应归属', 'Check response owners'],
  recent: ['近期仍有请求', 'Recent activity'], verify: ['待核查历史绑定', 'Review older bindings'],
  proxy: ['代理不可用', 'Proxy unavailable'], unconfirmed: ['额度待确认', 'Quota pending'],
  unknown_bindings: ['绑定数量未知', 'Unknown bindings']
}
function label(code: string) {
  return reasons[code]?.[zh.value ? 0 : 1] ?? code
}
function channelNames(ids: number[]) {
  return ids.map(id => props.channels.find(c => c.id === id)?.name || `#${id}`).join(zh.value ? '、' : ', ')
}
function account(id: number) {
  return accountNames.value.get(id) ?? `#${id}`
}
function reset() {
  members.value = [...props.channel.account_ids]
  search.value = ''
}
watch([members, model, minimum, template], () => {
  result.value = undefined
  failed.value = false
}, { deep: true })
async function preview() {
  if (busy.value || !Number.isInteger(minimum.value) || minimum.value < 1 || minimum.value > 1000) return
  busy.value = true
  failed.value = false
  result.value = undefined
  try {
    result.value = await channelsAPI.preview(props.channel.id, {
      revision: props.channel.revision,
      template: template.value,
      members: [...members.value],
      model: model.value,
      minimum_ready: minimum.value
    })
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
onMounted(preview)
</script>

<template>
  <div class="space-y-4 text-sm text-gray-800 dark:text-gray-200">
    <section v-if="observed" class="space-y-1.5 rounded-lg bg-gray-50 p-3 tabular-nums dark:bg-dark-800">
      <h3 class="font-semibold">
        <template v-if="zh">本池实测 · 自 {{ new Date(observed.since).toLocaleString(languageTag) }} 起</template>
        <template v-else>Pool results since {{ new Date(observed.since).toLocaleString(languageTag) }}</template>
      </h3>
      <p>
        <template v-if="zh">成功 {{ observed.turns }} 次，已有绑定 {{ observed.bound_turns }} 次，沿用原号 {{ observed.sticky_hits }} 次，子代理新绑定 {{ observed.child_assignments }} 次。</template>
        <template v-else>Successful turns {{ observed.turns }}, bound {{ observed.bound_turns }}, same account {{ observed.sticky_hits }}, new child bindings {{ observed.child_assignments }}.</template>
      </p>
      <p>
        <template v-if="zh">临时分流 {{ observed.spillovers }} 次，额度换号 {{ observed.quota_switches }} 次，降智换号 {{ observed.degraded_switches }} 次，其他换号 {{ observed.other_switches }} 次。</template>
        <template v-else>Spillovers {{ observed.spillovers }}, quota switches {{ observed.quota_switches }}, degradation switches {{ observed.degraded_switches }}, other switches {{ observed.other_switches }}.</template>
      </p>
      <p v-for="metric in (['read', 'write'] as const)" :key="metric">
        <template v-if="zh">缓存{{ metric === 'read' ? '读取' : '创建' }} {{ observed[metric].unknown === observed.turns ? '—' : observed[metric].tokens.toLocaleString(languageTag) }} Token，
        明确为零 {{ observed[metric].zero }} 次，未上报或未知 {{ observed[metric].unknown }} 次。</template>
        <template v-else>Cache {{ metric === 'read' ? 'reads' : 'writes' }} {{ observed[metric].unknown === observed.turns ? '—' : observed[metric].tokens.toLocaleString(languageTag) }} tokens, reported zero {{ observed[metric].zero }}, unknown {{ observed[metric].unknown }}.</template>
      </p>
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ zh ? '统计本进程内可迁移、有会话标记且进入最小并发调度的成功请求，包含本池历史成员。共享密钥下客户归属未知，沿用原号与缓存读取分别统计。' : 'Counts successful movable turns with session markers on the least-busy path in this process. Shared keys cannot verify customers. Bindings and cache reads are counted separately.' }}</p>
    </section>
    <p v-else-if="result">{{ config?.mode === 'off'
        ? (zh ? '调度观察已关闭，仍可预览成员变更。' : 'Observation is off. Membership preview is available.')
        : (zh ? '本池暂无可统计的会话样本。' : 'No eligible samples for this pool yet.') }}</p>
    <form @submit.prevent="preview">
      <fieldset :disabled="busy" class="space-y-3">
        <div class="grid gap-3 sm:grid-cols-2">
          <label>{{ zh ? '预览方式' : 'Preview mode' }}
            <select v-model="template" class="input" data-testid="pool-template">
              <option value="stable">{{ zh ? '稳定池 · 保留原有容量' : 'Stable · keep capacity' }}</option>
              <option value="rotation">{{ zh ? '换号池 · 先补后撤' : 'Rotation · add before removing' }}</option>
            </select>
          </label>
          <label>{{ zh ? '最低可用账号数' : 'Minimum available accounts' }}
            <input v-model.number="minimum" class="input" type="number" min="1" max="1000" required />
          </label>
        </div>
        <p>{{ zh ? '勾选拟保留或加入的账号，取消勾选表示拟退出。此处仅模拟名单，关闭后丢弃草稿。' : 'Check accounts to keep or add. Uncheck accounts to preview exits. Closing discards this draft.' }}</p>
        <div class="grid gap-3 sm:grid-cols-2">
          <input v-model.trim="search" class="input" type="search" :aria-label="zh ? '搜索账号或编号' : 'Search accounts by name or ID'" :placeholder="zh ? '搜索账号或编号' : 'Search accounts by name or ID'" />
          <input v-model.trim="model" class="input" maxlength="100" :aria-label="zh ? '文本模型' : 'Text model'" :placeholder="zh ? '填写模型查看覆盖，留空按账号状态' : 'Filter availability by model (optional)'" />
        </div>
        <div class="grid max-h-40 gap-1 overflow-y-auto rounded-lg border p-2 sm:grid-cols-2 lg:grid-cols-3 dark:border-dark-600">
          <label v-for="item in filtered" :key="item.id" class="flex min-w-0 items-center gap-2 rounded p-2 hover:bg-gray-50 dark:hover:bg-dark-800">
            <input v-model="members" type="checkbox" :value="item.id" class="accent-primary-600" />
            <span class="truncate">{{ item.name }} #{{ item.id }}</span>
          </label>
        </div>
        <div class="flex flex-wrap items-center gap-3">
          <span>{{ zh ? `拟选 ${members.length} 个，底线 ${minimum} 个` : `${members.length} selected, minimum ${minimum}` }}</span>
          <button class="btn btn-sm btn-secondary ml-auto" type="button" @click="reset">{{ zh ? '还原选择' : 'Reset draft' }}</button>
          <button class="btn btn-sm btn-primary" type="submit" data-testid="preview-members">{{ zh ? '预览影响' : 'Preview impact' }}</button>
        </div>
      </fieldset>
    </form>
    <p v-if="busy">{{ zh ? '读取负载中…' : 'Reading load…' }}</p>
    <p v-else-if="failed" role="alert" class="text-red-600">{{ zh ? '预览失败。请核对模型白名单，或刷新渠道名单。' : 'Check the model allowlist or refresh the roster.' }}</p>
    <template v-else-if="result">
      <div class="space-y-2 rounded-lg bg-gray-50 p-3 dark:bg-dark-800">
        <p>{{ zh ? `保留 ${retained}，拟加入 ${added}，拟退出 ${exits.length}。` : `${retained} kept, ${added} proposed additions, ${exits.length} exits.` }}</p>
        <p v-if="result.load_known" class="font-semibold">{{ zh ? `当前可用 ${result.ready_before}，保留可用 ${result.remaining_ready}，新增合格 ${result.ready_additions}，拟调整后 ${result.ready_after}。` : `Available now ${result.ready_before}, retained ${result.remaining_ready}, additional ${result.ready_additions}, projected ${result.ready_after}.` }}</p>
        <p v-if="result.load_known">{{ zh ? `当前成员跨池在途 ${result.in_flight}，等待 ${result.waiting}。` : `Across pools, in flight ${result.in_flight}, waiting ${result.waiting}.` }}</p>
        <p v-else role="alert">{{ zh ? '负载不完整，容量待核实。' : 'Load data incomplete.' }}</p>
        <p v-if="result.load_known && result.below_floor" role="alert" class="text-red-600">{{ template === 'stable'
            ? (zh ? '保留的原账号低于可用下限。建议暂缓移出。' : 'Retained capacity is below the minimum. Defer exits.')
            : (zh ? '补入合格账号后仍低于可用下限。建议暂缓移出。' : 'Projected capacity is below the minimum. Defer exits.') }}</p>
        <p v-if="result.needs_review && !result.full_pool && result.load_known" class="text-amber-700 dark:text-amber-300">{{ zh ? '请核对退出成员、重复身份和跨池使用情况。' : 'Review exits, duplicate identities and use in other pools.' }}</p>
        <p v-if="result.full_pool" class="text-amber-700 dark:text-amber-300">{{ zh ? '此渠道自动跟随全部账号，预览按假设名单计算。' : 'This channel follows all accounts. The proposed roster is hypothetical.' }}</p>
        <p v-if="result.following.length">{{ zh ? '同样接收新账号的全量池' : 'Other pools following new accounts' }} {{ channelNames(result.following) }}</p>
        <p v-if="result.load_known && result.trial_batch">
          <template v-if="zh">首批建议试用 {{ result.trial_batch }} 个新增账号。</template>
          <template v-else>Suggested first batch of {{ result.trial_batch }} new accounts.</template>
          <span v-if="result.min_new_sessions">
            <template v-if="zh">建议至少观察 {{ result.min_new_sessions }} 个新会话。</template>
            <template v-else>Observe at least {{ result.min_new_sessions }} new sessions.</template>
          </span>
          <span v-else>{{ zh ? '新池需先核实容量。' : 'Confirm capacity for a new pool.' }}</span>
        </p>
        <p v-if="result.load_known && template === 'rotation' && exits.length && result.ready_additions">{{ zh ? '先确认新增账号可用，再核实退出清单中的请求和绑定。' : 'Confirm additions are usable before reviewing active requests and bindings for exits.' }}</p>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ zh ? '按文本模型与当前负载估算。新增账号如有跨指定池重叠、重复身份、恢复观察或余量偏低，暂不计入新增合格数。' : 'Estimates use the text model and current load. Overlapping, duplicate, recovering and low-reserve accounts do not count toward new capacity.' }}</p>
      </div>
      <div class="max-h-64 overflow-auto">
        <table class="w-full whitespace-nowrap text-left text-xs">
          <thead><tr><th>{{ zh ? '成员' : 'Member' }}</th><th>{{ zh ? '计划' : 'Plan' }}</th><th>{{ zh ? '可用性' : 'Availability' }}</th><th>{{ zh ? '在途 / 上限 / 等待' : 'Active / limit / waiting' }}</th><th>{{ zh ? '重复身份或跨池' : 'Identity or pool overlap' }}</th></tr></thead>
          <tbody><tr v-for="row in result.members" :key="row.id">
            <td>{{ account(row.id) }}</td>
            <td>{{ label(row.action) }}</td>
            <td>
              {{ label(row.reason) }}
              <span v-if="row.recovering" class="text-amber-600"> · {{ zh ? '恢复观察' : 'Recovering' }}</span>
              <span v-if="row.low_reserve" class="text-amber-600"> · {{ zh ? '余量偏低' : 'Low reserve' }}</span>
            </td>
            <td>{{ row.load ?? '—' }} / {{ row.limit || (zh ? '自动' : 'Auto') }} / {{ row.waiting ?? '—' }}</td>
            <td :class="{ 'text-amber-700 dark:text-amber-300': row.duplicate_of || row.conflict_pools?.length }">
              <span v-if="row.duplicate_of">{{ zh ? '同身份 #' : 'Same as #' }}{{ row.duplicate_of }} </span>
              {{ row.conflict_pools?.length ? channelNames(row.conflict_pools) : (row.duplicate_of ? '' : '—') }}
            </td>
          </tr></tbody>
        </table>
      </div>
      <template v-if="exits.length">
        <h3 class="font-semibold">{{ zh ? '退出影响清单' : 'Exit impact' }}</h3>
        <ul class="space-y-2">
          <li v-for="row in exits" :key="row.id" class="flex flex-wrap gap-x-4 gap-y-1 border-b pb-2 dark:border-dark-700">
            <strong>{{ account(row.id) }}</strong><span>{{ label(row.exit_risk || 'verify') }}</span>
            <span>{{ zh ? '本机响应归属' : 'Local bindings' }} {{ row.local_bindings ?? '—' }}</span>
            <span v-if="config?.mode === 'observe' || row.recent_turns">
              <template v-if="zh">本池近 10 分钟成功 {{ row.recent_turns }} 次，已知缓存读量 {{ row.recent_known_reads ? row.recent_reads.toLocaleString(languageTag) : '—' }} Token
              （{{ row.recent_known_reads }} 次已上报）</template>
              <template v-else>Successes in this pool over 10 min {{ row.recent_turns }}, known cache reads {{ row.recent_known_reads ? row.recent_reads.toLocaleString(languageTag) : '—' }} tokens ({{ row.recent_known_reads }} reported)</template>
            </span>
            <span v-else>{{ zh ? '本池近 10 分钟样本未知' : 'Samples from the last 10 min are unavailable' }}</span>
            <span v-if="row.recent_use">{{ zh ? '此账号近 10 分钟在任一池有使用记录' : 'Used in a pool in the last 10 min' }}</span>
            <span>
              <template v-if="zh">在途 {{ row.load ?? '—' }} · 等待 {{ row.waiting ?? '—' }}</template>
              <template v-else>In flight {{ row.load ?? '—' }} · Waiting {{ row.waiting ?? '—' }}</template>
            </span>
          </li>
        </ul>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ zh ? '本机归属数是下限，仍需检查其他实例及旧绑定。' : 'Local bindings are a lower bound. Review other instances and older bindings.' }}</p>
      </template>
    </template>
  </div>
</template>

<style scoped>
th, td { @apply border-b border-gray-100 px-3 py-2 dark:border-dark-700; }
th { @apply sticky top-0 bg-gray-50 font-medium dark:bg-dark-800; }
</style>
