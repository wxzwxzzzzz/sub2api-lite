<script setup lang="ts">
import { zh } from '@/messages/locale'
import { computed, onMounted, shallowRef } from 'vue'
import type { Channel, ChannelAccount } from '@/api/channels'
import { poolObservationAPI, type ObservationConfig, type ObservationReport } from '@/api/poolObservation'
import BaseDialog from '@/components/common/BaseDialog.vue'
import PoolMemberPreview from './PoolMemberPreview.vue'
import PoolObservationResults from './PoolObservationResults.vue'

const props = defineProps<{ channel: Channel; accounts: ChannelAccount[]; channels: Channel[] }>()
const emit = defineEmits<{ close: []; changed: [config: ObservationConfig] }>()
const report = shallowRef<ObservationReport>()
const mode = shallowRef<ObservationConfig['mode']>('off')
const template = shallowRef<ObservationConfig['template']>('stable')
const minimum = shallowRef(1)
const busy = shallowRef(false)
const failed = shallowRef(false)
const preview = shallowRef(false)
const saved = computed(() => report.value?.config)
const valid = computed(() => mode.value === 'off' ||
  (Number.isInteger(minimum.value) && minimum.value >= 1 && minimum.value <= 128))
const changed = computed(() => saved.value && (mode.value !== saved.value.mode || (mode.value === 'observe' &&
  (template.value !== saved.value.template || minimum.value !== saved.value.minimum_ready))))
const names = computed(() => new Map(props.accounts.map(a => [a.id, a.name])))

async function load(save = false) {
  if (busy.value || (save && (!valid.value || !changed.value))) return
  busy.value = true
  failed.value = false
  try {
    const result = save && saved.value
      ? await poolObservationAPI.configure(props.channel.id, props.channel.revision, {
        mode: mode.value, template: template.value, generation: saved.value.generation,
        minimum_ready: mode.value === 'off' ? saved.value.minimum_ready : minimum.value
      })
      : await poolObservationAPI.report(props.channel.id)
    report.value = result
    mode.value = result.config.mode
    template.value = result.config.template
    minimum.value = result.config.minimum_ready
    emit('changed', result.config)
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
onMounted(() => load())
</script>

<template>
  <BaseDialog show width="extra-wide" :show-close-button="!busy" :title="channel.name + (zh ? ' · 调度观察' : ' · Scheduling observations')" @close="!busy && emit('close')">
    <section class="space-y-4 text-sm text-gray-800 dark:text-gray-100">
      <div class="flex flex-wrap items-center gap-2">
        <button type="button" class="btn btn-sm" :class="preview ? 'btn-secondary' : 'btn-primary'" @click="preview = false">{{ zh ? '选号对比' : 'Selections' }}</button>
        <button type="button" class="btn btn-sm" :class="preview ? 'btn-primary' : 'btn-secondary'" @click="preview = true">{{ zh ? '批次与退出预览' : 'Membership preview' }}</button>
        <button type="button" class="btn btn-secondary btn-sm ml-auto" :disabled="busy" @click="load()">{{ zh ? '刷新观察记录' : 'Refresh' }}</button>
      </div>
      <p v-if="failed" role="alert" class="text-red-600">{{ zh ? '读取或保存失败，请刷新确认渠道版本。' : 'Unable to read or save. Refresh the channel version.' }}</p>
      <p v-if="!report && busy">{{ zh ? '加载中…' : 'Loading…' }}</p>
      <template v-if="report">
        <div v-if="!preview" class="space-y-4">
          <form class="grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-4" @submit.prevent="load(true)">
            <label><span class="input-label">{{ zh ? '运行模式' : 'Mode' }}</span>
              <select v-model="mode" class="input" :disabled="busy" data-testid="observation-mode">
                <option value="off">{{ zh ? '关闭' : 'Off' }}</option>
                <option value="observe">{{ zh ? '仅观察' : 'Observe only' }}</option>
              </select>
            </label>
            <label><span class="input-label">{{ zh ? '模拟模板' : 'Simulation template' }}</span>
              <select v-model="template" class="input" :disabled="busy || mode === 'off'" data-testid="observation-template">
                <option value="stable">{{ zh ? '稳定池' : 'Stable pool' }}</option>
                <option value="rotation">{{ zh ? '换号池' : 'Rotation pool' }}</option>
              </select>
            </label>
            <label><span class="input-label">{{ zh ? '预览可用账号下限' : 'Preview minimum' }}</span>
              <input v-model.number="minimum" class="input" type="number" min="1" max="128" required :disabled="busy || mode === 'off'" />
            </label>
            <button class="btn btn-primary" type="submit" :disabled="!valid || !changed || busy">{{ zh ? '保存观察设置' : 'Save observations' }}</button>
          </form>
          <p class="text-gray-600 dark:text-gray-300">{{ zh ? '实际请求沿用原选号。稳定池保留原顺序。换号池仅在并发、优先级、额度重置档位和恢复状态相同时模拟新会话轮换。' : 'Live routing stays in control. Stable keeps the current order. Rotation compares tied accounts with equivalent load, priority, quota windows and recovery status.' }}</p>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ zh ? '当前实例保留近 24 小时最多 1,024 条首轮流式文本样本。重启、关闭观察或变更渠道及观察设置会清空样本。' : 'This instance holds up to 1,024 first streaming text attempts over 24 hours. Restarting, disabling or changing the channel or observation settings clears samples.' }}</p>
          <PoolObservationResults :report="report" :names="names" />
        </div>
        <PoolMemberPreview v-else :key="report.config.generation" :channel="channel"
          :channels="channels" :accounts="accounts" :config="report.config" />
      </template>
    </section>
  </BaseDialog>
</template>
