<script setup lang="ts">
import { computed, nextTick, onUnmounted, shallowRef, useTemplateRef } from 'vue'
import type { Channel, ChannelAccount } from '@/api/channels'
import type { SchedulingPolicy, SchedulingReport } from '@/api/poolScheduling'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { t } from '@/messages'
import { languageTag, zh } from '@/messages/locale'
import PoolQuotaForecast from './PoolQuotaForecast.vue'
import PoolPolicyForm from './PoolPolicyForm.vue'
import { usePoolScheduling } from './usePoolScheduling'

const props = defineProps<{ channel: Channel; accounts: ChannelAccount[] }>()
const emit = defineEmits<{ close: []; refresh: [] }>()
const { report, draft, loading, saving, saved, error, invalidWeights, invalidLimits, dirty, canSave, read, save } =
  usePoolScheduling(props.channel)
const forecasting = shallowRef(false)
const confirming = shallowRef(false)
const submitButton = useTemplateRef<HTMLButtonElement>('submitButton')
const opener = document.activeElement
onUnmounted(() => {
  if (opener instanceof HTMLElement && opener.isConnected) opener.focus()
})

async function cancelConfirmation() {
  confirming.value = false
  await nextTick()
  submitButton.value?.focus()
}
const modes: Record<SchedulingPolicy['mode'], [string, string]> = {
  off: ['关闭', 'Off'], observe: ['仅观察', 'Observe only'], enforce: ['实际执行', 'Enforce']
}
const stats: Record<keyof SchedulingReport['stats'], [string, string]> = {
  evaluated: ['已评估', 'Evaluated'], changed: ['选择变化', 'Changed'], waited: ['等待', 'Waited'],
  spilled: ['分流', 'Spilled over'], blocked: ['阻止', 'Blocked']
}
const feedback = computed(() => {
  switch (error.value) {
    case 'conflict': return zh.value ? '渠道或策略版本已变更。请重新读取后再编辑。' : 'The channel or policy changed. Reload before editing.'
    case 'channel': return zh.value ? '渠道已变更。请刷新渠道列表，再打开策略。' : 'The channel changed. Refresh the channel list and reopen the policy.'
    case 'load': return zh.value ? '无法读取完整策略，请确认服务支持该功能后重试。' : 'Policy unavailable. Check server support and retry.'
    case 'save': return zh.value ? '保存未确认。请重新读取策略，核对生效配置。' : 'Save unconfirmed. Reload to check the active policy.'
    default: return ''
  }
})
const metrics = computed(() => Object.entries(stats).map(([key, labels]) => {
  const n = report.value?.stats?.[key as keyof SchedulingReport['stats']]
  return {
    key, label: labels[zh.value ? 0 : 1],
    value: n != null && Number.isSafeInteger(n) && n >= 0 ? n.toLocaleString(languageTag.value) : (zh.value ? '未知' : 'Unknown')
  }
}))

function submit() {
  if (!canSave.value || confirming.value || forecasting.value) return
  if (draft.value?.mode === 'enforce') confirming.value = true
  else void save()
}

function confirm() {
  if (!confirming.value) return
  confirming.value = false
  void save()
}
</script>

<template>
  <BaseDialog show width="wide" :title="channel.name + (zh ? ' · 调度策略' : ' · Scheduling policy')"
    :show-close-button="!saving && !confirming" :close-on-escape="!saving && !confirming" @close="!saving && !confirming && emit('close')">
    <section class="space-y-4 text-sm text-gray-800 dark:text-gray-100" :inert="confirming">
      <div class="flex flex-wrap items-center gap-2">
        <button type="button" class="btn btn-sm" :class="forecasting ? 'btn-secondary' : 'btn-primary'"
          :aria-pressed="!forecasting" @click="forecasting = false">{{ zh ? '策略设置' : 'Policy' }}</button>
        <button type="button" class="btn btn-sm" :class="forecasting ? 'btn-primary' : 'btn-secondary'"
          :aria-pressed="forecasting" :disabled="saving" @click="forecasting = true">{{ zh ? '额度预测' : 'Quota forecast' }}</button>
        <span v-if="dirty" class="text-xs text-amber-800 dark:text-amber-300">{{ zh ? '有未保存的修改' : 'Unsaved changes' }}</span>
      </div>
      <PoolQuotaForecast v-if="forecasting" :channel-id="channel.id" :accounts="accounts" />
      <template v-else>
        <p v-if="loading" role="status">{{ t('common.loading') }}</p>
        <div v-else-if="feedback" class="flex flex-wrap items-center gap-2 rounded-lg bg-red-50 p-3 text-red-800 dark:bg-red-950/40 dark:text-red-200" role="alert">
          <span class="flex-1">{{ feedback }}</span>
          <button v-if="error === 'channel'" class="btn btn-secondary btn-sm" @click="emit('refresh')">
            {{ zh ? '刷新渠道' : 'Refresh channels' }}
          </button>
          <button v-else class="btn btn-secondary btn-sm" @click="read">
            {{ dirty ? (zh ? '放弃修改并重读' : 'Discard and reload') : t('common.refresh') }}
          </button>
        </div>
        <template v-if="report && draft && !loading">
          <div v-if="!error" class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h4 class="font-semibold">
                {{ zh ? '当前模式' : 'Active mode' }} · {{ modes[report.policy.mode][zh ? 0 : 1] }}
              </h4>
              <button type="button" class="btn btn-sm btn-secondary" :disabled="dirty || saving || !!error" @click="read">
                {{ zh ? '刷新统计' : 'Refresh stats' }}
              </button>
            </div>
            <dl class="my-2 grid grid-cols-3 gap-2 sm:grid-cols-5" data-testid="scheduling-stats">
              <div v-for="metric in metrics" :key="metric.key" class="min-w-0">
                <dt class="text-xs text-gray-600 dark:text-gray-300">{{ metric.label }}</dt>
                <dd class="break-words text-base font-semibold tabular-nums">{{ metric.value }}</dd>
              </div>
            </dl>
            <p class="text-xs text-gray-600 dark:text-gray-300">
              {{ zh ? '仅统计当前进程。更新策略或重启后重新计数。' : 'Counts cover this process and reset on a policy change or restart.' }}
            </p>
          </div>
          <PoolPolicyForm v-model="draft" :modes="modes" :disabled="saving || !!error || confirming"
            :invalid-weights="!!invalidWeights" :invalid-limits="!!invalidLimits" @submit="submit" />
        </template>
      </template>
    </section>
    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-end gap-2" :inert="confirming">
        <span v-if="error && dirty && !forecasting" role="status" class="mr-auto text-sm text-red-700 dark:text-red-300">
          {{ zh ? '未确认保存，请查看上方提示。' : 'Save unconfirmed. See the notice above.' }}
        </span>
        <span v-if="saved && !dirty && !forecasting" role="status" class="mr-auto text-sm text-primary-700 dark:text-primary-300">{{ t('common.saved') }}</span>
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">
          {{ dirty ? (zh ? '放弃修改' : 'Discard') : t('common.close') }}
        </button>
        <button v-if="draft && !forecasting" ref="submitButton" form="pool-policy" type="submit" class="btn btn-primary" :disabled="!canSave">
          {{ saving ? (zh ? '保存中…' : 'Saving…') : (zh ? '保存策略' : 'Save policy') }}
        </button>
      </div>
    </template>
  </BaseDialog>
  <ConfirmDialog v-if="confirming" show :title="zh ? '确认实际执行？' : 'Apply to live requests?'"
    :message="zh ? '此策略将影响该渠道的实际选号与等待。' : 'This policy will affect live account selection and waiting on this channel.'"
    :confirm-text="zh ? '确认执行' : 'Apply policy'" @confirm="confirm" @cancel="cancelConfirmation">
    <p class="break-all font-medium text-gray-900 dark:text-gray-100">{{ channel.name }}</p>
  </ConfirmDialog>
</template>
