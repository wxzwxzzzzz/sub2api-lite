<script setup lang="ts">
import { computed, onMounted, shallowRef } from 'vue'
import { t } from '@/messages'
import { languageTag, zh } from '@/messages/locale'
import { channelsAPI, type Channel, type ChannelAccount, type ChannelConfig } from '@/api/channels'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { ObservationConfig } from '@/api/poolObservation'
import PoolSchedulingDialog from './PoolSchedulingDialog.vue'
import PoolObservationDialog from './PoolObservationDialog.vue'
import PoolMemberPreview from './PoolMemberPreview.vue'
import ChannelEditor from './ChannelEditor.vue'
import ChannelConnection from './ChannelConnection.vue'

const app = useAppStore()
const channels = shallowRef<Channel[]>([])
const accounts = shallowRef<ChannelAccount[]>([])
const loading = shallowRef(false)
const failed = shallowRef(false)
const saving = shallowRef(false)
const query = shallowRef('')
const editing = shallowRef<Channel | null | undefined>()
const formError = shallowRef('')
const preview = shallowRef<Channel>()
const scheduling = shallowRef<Channel>()
const observing = shallowRef<Channel>()
const connection = shallowRef<Channel>()
const pending = shallowRef<{ kind: 'reset' | 'remove' | 'disable'; channel: Channel }>()
const busy = computed(() => loading.value || saving.value)
const defaults = computed(() => channels.value.find(c => c.is_default))
const accountNames = computed(() => new Map(accounts.value.map(a => [a.id, a.name])))
const filtered = computed(() => {
  const text = query.value.trim().toLowerCase()
  return channels.value.filter(c => c.name.toLowerCase().includes(text))
})
const confirmation = computed(() => {
  if (!pending.value) return null
  const { kind, channel } = pending.value
  const name = channel.name
  if (kind === 'reset') return {
    title: zh.value ? `重置「${name}」的密钥？` : `Reset key for ${name}?`,
    message: zh.value ? '旧密钥会立即失效。请将新密钥同步到对应的 New API 渠道。' : 'The old key will expire immediately. Update the corresponding channel in New API.',
    confirm: zh.value ? '重置密钥' : 'Reset key'
  }
  if (kind === 'disable') return {
    title: zh.value ? `停用「${name}」？` : `Disable ${name}?`,
    message: zh.value ? '使用这把密钥的新请求将被拒绝，重新启用后可继续使用原密钥。' : 'New requests using this key will be denied until you re-enable it.',
    confirm: zh.value ? '停用' : 'Disable'
  }
  return {
    title: zh.value ? `删除「${name}」？` : `Delete ${name}?`,
    message: zh.value ? '该渠道密钥将永久失效，账号和历史用量会保留。' : 'The key will be retired permanently. Accounts and usage history will be kept.',
    confirm: t('common.delete')
  }
})

async function reload() {
  loading.value = true
  failed.value = false
  try {
    const result = await channelsAPI.list()
    channels.value = result.items
    accounts.value = result.accounts
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

function updateObservation(config: ObservationConfig) {
  const selected = observing.value
  if (selected) {
    channels.value = channels.value.map(ch => ch.id === selected.id && ch.revision === selected.revision
      ? { ...ch, observation: config } : ch)
  }
}

function openEditor(channel: Channel | null) {
  formError.value = ''
  editing.value = channel
}

async function mutate(action: () => Promise<number | void>) {
  if (busy.value) return
  saving.value = true
  formError.value = ''
  try {
    const connectID = await action()
    editing.value = undefined
    query.value = ''
    await reload()
    if (connectID && !failed.value) connection.value = channels.value.find(c => c.id === connectID)
    app.showSuccess(t('common.saved'))
  } catch (e) {
    const { message, status } = e as { message?: string; status?: number }
    const error = message || (zh.value ? '保存失败，请刷新后重试。' : 'Save failed. Refresh and retry.')
    if (status === 409 || status === 404) await reload()
    const previous = editing.value
    if (previous && !channels.value.some(c => c.id === previous.id && c.revision === previous.revision)) {
      editing.value = undefined
    }
    if (editing.value !== undefined) formError.value = error
    else app.showError(error)
  } finally {
    saving.value = false
  }
}

function save(config: ChannelConfig) {
  const id = editing.value?.id
  void mutate(async () => {
    const saved = await channelsAPI.save(config, id)
    if (!id) return saved
  })
}

function setEnabled(channel: Channel, enabled: boolean) {
  void mutate(async () => {
    await channelsAPI.save({ ...channel, enabled }, channel.id)
  })
}

function confirmAction() {
  if (!pending.value) return
  const { kind, channel } = pending.value
  pending.value = undefined
  if (kind === 'disable') return setEnabled(channel, false)
  if (kind === 'remove') return void mutate(() => channelsAPI.remove(channel))
  void mutate(async () => {
    await channelsAPI.reset(channel)
    return channel.id
  })
}

onMounted(reload)
</script>

<template>
  <AppLayout>
    <div class="space-y-5">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="relative min-w-0 flex-1 sm:max-w-xs">
          <Icon name="search" size="sm" class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" />
          <input v-model="query" type="search" class="input pl-9" :aria-label="zh ? '搜索渠道' : 'Search channels'" :placeholder="zh ? '搜索渠道名称' : 'Search channels'" />
        </div>
        <div class="flex items-center gap-2">
          <button class="btn btn-secondary btn-icon" :aria-label="t('common.refresh')" :disabled="busy" @click="reload">
            <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
          </button>
          <button class="btn btn-primary gap-1.5" :disabled="busy || failed" @click="openEditor(null)">
            <Icon name="plus" size="sm" />{{ zh ? '新增渠道' : 'Add channel' }}
          </button>
        </div>
      </div>
      <div v-if="failed" class="card p-6 text-center text-sm" role="alert">
        {{ zh ? '无法加载渠道' : 'Could not load channels' }}
        <button class="ml-3 text-primary-600" @click="reload">{{ t('common.refresh') }}</button>
      </div>
      <p v-else-if="loading && !channels.length" class="card p-6 text-center text-sm">{{ t('common.loading') }}</p>
      <p v-else-if="!filtered.length" class="card p-6 text-center text-sm">{{ zh ? '没有匹配的渠道' : 'No matching channels' }}</p>
      <div v-else class="grid gap-4 xl:grid-cols-2 2xl:grid-cols-3">
        <article v-for="ch in filtered" :key="ch.id" class="card flex min-w-0 flex-col p-5" :aria-label="ch.name">
          <header class="flex items-center justify-between gap-3">
            <h2 class="min-w-0 break-all font-semibold text-gray-900 dark:text-white">
              {{ ch.name }} <span v-if="ch.is_default" class="badge badge-primary ml-1 align-middle">{{ zh ? '默认' : 'Default' }}</span>
            </h2>
            <div class="flex shrink-0 items-center gap-2">
              <span class="text-xs text-gray-500">{{ ch.enabled ? t('common.enabled') : t('common.disabled') }}</span>
              <Toggle :model-value="ch.enabled" :disabled="busy" :aria-label="ch.name"
                @update:model-value="ch.enabled ? pending = { kind: 'disable', channel: ch } : setEnabled(ch, true)" />
            </div>
          </header>
          <dl class="my-5 grid flex-1 grid-cols-[auto_1fr] content-start gap-x-4 gap-y-3 text-sm text-gray-800 dark:text-gray-100">
            <dt class="text-gray-500 dark:text-gray-400">{{ zh ? '账号池' : 'Pool' }}</dt>
            <dd class="min-w-0 break-words">
              <span v-if="ch.all_accounts">{{ zh ? `全部账号（${ch.account_ids.length}）` : `All accounts (${ch.account_ids.length})` }}</span>
              <span v-else-if="ch.account_ids.length" class="line-clamp-2 break-all">
                {{ ch.account_ids.map(id => accountNames.get(id) || `#${id}`).join(' · ') }}
              </span>
              <span v-else class="text-amber-600">{{ zh ? '需要重新分配账号' : 'Select accounts' }}</span>
            </dd>
            <template v-if="ch.observation?.mode === 'observe'">
              <dt class="text-gray-500 dark:text-gray-400">{{ zh ? '仅观察' : 'Observe only' }}</dt>
              <dd>{{ ch.observation.template === 'stable' ? (zh ? '稳定池' : 'Stable') : (zh ? '换号池' : 'Rotation') }} · {{ zh ? '可用下限' : 'Minimum' }} {{ ch.observation.minimum_ready }}</dd>
            </template>
            <dt class="text-gray-500 dark:text-gray-400">{{ zh ? '模型' : 'Models' }}</dt>
            <dd class="line-clamp-2 break-all">{{ ch.models.join(', ') || (zh ? '全部可用模型' : 'All supported models') }}</dd>
            <dt class="text-gray-500 dark:text-gray-400">{{ zh ? '密钥' : 'Key' }}</dt>
            <dd><code class="text-xs">{{ ch.masked_key }}</code></dd>
            <dt class="text-gray-500 dark:text-gray-400">{{ zh ? '最近调用' : 'Last used' }}</dt>
            <dd class="tabular-nums">{{ ch.last_used_at ? new Date(ch.last_used_at).toLocaleString(languageTag) : (zh ? '暂无调用' : 'Never') }}</dd>
          </dl>
          <footer class="flex flex-wrap items-center gap-2 border-t border-gray-100 pt-4 dark:border-dark-600">
            <button class="btn btn-secondary btn-sm gap-1.5 text-primary-600" :disabled="busy" @click="connection = ch">
              <Icon name="link" size="sm" />{{ zh ? 'New API 接入' : 'Connect New API' }}
            </button>
            <button class="btn btn-ghost btn-sm" :disabled="busy" @click="scheduling = ch">{{ zh ? '调度策略' : 'Scheduling policy' }}</button>
            <button class="btn btn-ghost btn-sm" :disabled="busy" @click="observing = ch">{{ zh ? '调度观察' : 'Scheduling observations' }}</button>
            <button class="btn btn-ghost btn-sm" :disabled="busy" @click="preview = ch">{{ zh ? '号池预览' : 'Pool preview' }}</button>
            <button class="btn btn-ghost btn-sm" :disabled="busy" @click="openEditor(ch)">{{ t('common.edit') }}</button>
            <button class="btn btn-ghost btn-sm" :disabled="busy" @click="pending = { kind: 'reset', channel: ch }">{{ zh ? '重置密钥' : 'Reset key' }}</button>
            <button v-if="!ch.is_default" class="btn btn-ghost btn-sm ml-auto text-red-600" :disabled="busy" @click="pending = { kind: 'remove', channel: ch }">{{ t('common.delete') }}</button>
          </footer>
        </article>
      </div>
    </div>
    <PoolSchedulingDialog v-if="scheduling" :key="scheduling.id" :channel="scheduling" :accounts="accounts"
      @close="scheduling = undefined" @refresh="scheduling = undefined; reload()" />
    <PoolObservationDialog v-if="observing" :channel="observing" :accounts="accounts" :channels="channels"
      @changed="updateObservation" @close="observing = undefined" />
    <BaseDialog v-if="preview" show :title="preview.name + (zh ? ' · 号池预览' : ' · Pool preview')" width="extra-wide" @close="preview = undefined">
      <PoolMemberPreview :channel="preview" :accounts="accounts" :channels="channels" :config="preview.observation" />
    </BaseDialog>
    <ChannelEditor v-if="editing !== undefined" :channel="editing" :defaults="defaults" :accounts="accounts"
      :saving="saving" :error="formError" @save="save" @close="editing = undefined" />
    <ChannelConnection v-if="connection" :channel="connection" @close="connection = undefined" />
    <ConfirmDialog v-if="confirmation" show danger :title="confirmation.title" :message="confirmation.message"
      :confirm-text="confirmation.confirm" @cancel="pending = undefined" @confirm="confirmAction" />
  </AppLayout>
</template>
