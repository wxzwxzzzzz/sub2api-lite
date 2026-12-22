<script setup lang="ts">
import { weightKeys, type SchedulingPolicy, type WeightKey } from '@/api/poolScheduling'
import { zh } from '@/messages/locale'

defineProps<{
  modes: Record<SchedulingPolicy['mode'], [string, string]>
  disabled: boolean
  invalidWeights: boolean
  invalidLimits: boolean
}>()
const draft = defineModel<SchedulingPolicy>({ required: true })
defineEmits<{ submit: [] }>()

const weights: Record<WeightKey, [string, string]> = {
  load: ['负载', 'Load'], quota: ['剩余额度', 'Quota'], health: ['健康度', 'Health'],
  ttft: ['首字延迟', 'Time to first token'], reset: ['重置时间', 'Reset time'], queue: ['排队', 'Queue']
}
const strategies = {
  balanced: ['均衡', 'Balanced'], stable: ['稳定池', 'Stable pool'], rotation: ['换号池', 'Rotation pool']
}
const affinities = {
  relaxed: ['宽松', 'Relaxed'], preferred: ['优先沿用', 'Preferred'], strict: ['严格', 'Strict']
}
</script>

<template>
  <form id="pool-policy" @submit.prevent="$emit('submit')">
    <fieldset :disabled="disabled" class="min-w-0 space-y-4">
      <legend class="sr-only">{{ zh ? '调度策略' : 'Scheduling policy' }}</legend>
      <div class="grid gap-3 sm:grid-cols-3">
        <label><span class="input-label">{{ zh ? '运行模式' : 'Mode' }}</span>
          <select v-model="draft.mode" class="input" data-testid="policy-mode" aria-describedby="mode-help">
            <option v-for="(labels, key) in modes" :key="key" :value="key">{{ labels[zh ? 0 : 1] }}</option>
          </select>
        </label>
        <label><span class="input-label">{{ zh ? '策略模板' : 'Strategy' }}</span>
          <select v-model="draft.strategy" class="input" data-testid="policy-strategy">
            <option v-for="(labels, key) in strategies" :key="key" :value="key">{{ labels[zh ? 0 : 1] }}</option>
          </select>
        </label>
        <label><span class="input-label">{{ zh ? '会话亲和' : 'Session affinity' }}</span>
          <select v-model="draft.affinity" class="input" data-testid="policy-affinity" aria-describedby="affinity-help">
            <option v-for="(labels, key) in affinities" :key="key" :value="key">{{ labels[zh ? 0 : 1] }}</option>
          </select>
        </label>
      </div>
      <div class="space-y-1 text-xs leading-5 text-gray-600 dark:text-gray-300">
        <p id="mode-help" aria-live="polite">
          <template v-if="draft.mode === 'off'">{{ zh ? '关闭时沿用原调度。' : 'Off keeps the original routing.' }}</template>
          <template v-else-if="draft.mode === 'observe'">{{ zh ? '仅比较选号结果，实际请求沿用原调度。' : 'Compare selections while live requests keep the original routing.' }}</template>
          <template v-else>{{ zh ? '实际执行会改变本渠道的选号与等待，保存时需确认。' : 'Enforcement affects live routing and waiting. Confirm when saving.' }}</template>
        </p>
        <p id="affinity-help">{{ zh ? '共享网关的普通会话标识无法核实客户身份。三种亲和偏好仅在安全、同档、同负载的候选间生效，既不额外占用并发，也不让未核实的会话强制等待。' : 'A shared gateway cannot verify customer identity from a session ID alone. All affinity preferences apply only to safe candidates with equal tier and load. They reserve no extra concurrency and never force unverified sessions to wait.' }}</p>
        <p>{{ zh ? '需要优先复用缓存时，可选「优先沿用」。复用账号不等于实际缓存命中，请核对请求的缓存读取量。' : 'Choose Preferred to favor account reuse. Reuse alone does not confirm a cache hit. Check the reported cache reads.' }}</p>
      </div>
      <fieldset class="min-w-0" aria-describedby="weight-help">
        <legend class="font-semibold">{{ zh ? '评分权重' : 'Scoring weights' }}</legend>
        <p id="weight-help" class="mb-3 mt-1 text-xs text-gray-600 dark:text-gray-300">{{ zh ? '每项 0–10，可填小数。至少一项大于 0。' : 'Use 0–10, including decimals. At least one weight must be positive.' }}</p>
        <div class="grid grid-cols-2 items-end gap-3 sm:grid-cols-3 lg:grid-cols-6">
          <label v-for="key in weightKeys" :key="key" class="min-w-0">
            <span class="input-label">{{ weights[key][zh ? 0 : 1] }}</span>
            <input v-model.number="draft.weights[key]" class="input" type="number" min="0" max="10" step="any" required
              :data-testid="'weight-' + key" :aria-invalid="invalidWeights" />
          </label>
        </div>
        <p v-if="invalidWeights" role="alert" class="mt-2 text-red-700 dark:text-red-300">
          {{ zh ? '请填写 0–10 的权重，且不能全部为 0。' : 'Enter weights from 0 to 10 with at least one positive value.' }}
        </p>
      </fieldset>
      <div class="grid items-end gap-3 sm:grid-cols-3">
        <label><span class="input-label">{{ zh ? '最长等待（毫秒）' : 'Wait limit (ms)' }}</span>
          <input v-model.number="draft.wait_ms" data-testid="policy-wait" class="input" type="number" min="0" max="30000" required aria-describedby="queue-help" />
        </label>
        <label><span class="input-label">{{ zh ? '排队上限' : 'Queue limit' }}</span>
          <input v-model.number="draft.max_waiting" data-testid="policy-queue" class="input" type="number" min="0" max="100" required aria-describedby="queue-help" />
        </label>
        <label><span class="input-label">{{ zh ? '日上限（百分点）' : 'Daily limit (points)' }}</span>
          <input v-model.number="draft.daily_limit_pct" data-testid="policy-daily" class="input" type="number" min="0" max="100" required aria-describedby="daily-help" />
        </label>
      </div>
      <p v-if="invalidLimits" role="alert" class="text-red-700 dark:text-red-300">
        {{ zh ? '请输入整数。等待范围 0–30000，排队和日上限范围 0–100。' : 'Use integers. Wait 0–30000, queue and daily limits 0–100.' }}
      </p>
      <div class="space-y-1 text-xs leading-5 text-gray-600 dark:text-gray-300">
        <p id="queue-help">{{ zh ? '等待 0–30000 毫秒，排队 0–100。任一为 0 则不排队。' : 'Wait 0–30000 ms, queue 0–100. Zero in either disables queueing.' }}</p>
        <p id="daily-help">{{ zh ? '日上限 0–100，0 关闭。按北京时间统计单账号全局周额度的当日消耗，按已观测用量限制该账号承接本池新会话，采样可能滞后。' : 'Use 0–100, or 0 to disable. The limit counts each account’s global weekly quota consumed today in Beijing time. It restricts new sessions in this pool. Samples may lag behind live usage.' }}</p>
      </div>
      <label class="flex items-start gap-2">
        <input v-model="draft.spillover" data-testid="policy-spillover" type="checkbox" class="mt-0.5 size-4 shrink-0 accent-primary-600" />
        <span>{{ zh ? '超时后仅对可安全迁移的请求分流，硬绑定保持原账号' : 'On timeout, spill over only safe requests. Hard bindings stay on the original account' }}</span>
      </label>
    </fieldset>
  </form>
</template>
