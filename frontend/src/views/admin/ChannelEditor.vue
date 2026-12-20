<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Channel, ChannelAccount, ChannelConfig } from '@/api/channels'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'

const props = defineProps<{
  channel: Channel | null
  defaults?: Channel
  accounts: ChannelAccount[]
  saving: boolean
  error: string
}>()
const emit = defineEmits<{ close: []; save: [config: ChannelConfig] }>()
const { t, locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const initial = props.channel
const policy = initial ?? props.defaults
const name = shallowRef(initial?.name ?? '')
const allAccounts = shallowRef(initial?.all_accounts ?? false)
const selected = ref(initial?.account_ids.slice() ?? [])
const search = shallowRef('')
const modelText = shallowRef(initial?.models.join(', ') ?? '')
const images = shallowRef(policy?.allow_image_generation ?? false)
const fast = shallowRef(policy?.force_openai_fast ?? false)
const ultrafast = shallowRef(policy?.force_openai_ultrafast ?? false)
const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  return props.accounts.filter(a => `${a.name} ${a.id} ${a.type}`.toLowerCase().includes(q))
})
const models = computed(() => modelText.value.split(/[\s,，]+/).filter(Boolean))
const valid = computed(() => name.value.trim() && (allAccounts.value || selected.value.length) && !props.saving)
const title = computed(() => {
  if (initial) return zh.value ? '编辑渠道' : 'Edit channel'
  return zh.value ? '新增渠道' : 'Add channel'
})

function save() {
  if (!valid.value) return
  emit('save', {
    name: name.value.trim(),
    enabled: initial?.enabled ?? true,
    all_accounts: allAccounts.value,
    account_ids: allAccounts.value ? [] : selected.value,
    models: models.value,
    allow_image_generation: images.value,
    force_openai_fast: fast.value,
    force_openai_ultrafast: ultrafast.value,
    revision: initial?.revision ?? 0
  })
}
</script>

<template>
  <BaseDialog show :title="title" width="wide" :show-close-button="!saving" @close="!saving && emit('close')">
    <form id="channel-editor" class="space-y-5 text-sm text-gray-800 dark:text-gray-100" @submit.prevent="save">
      <div>
        <label for="channel-name" class="input-label">{{ zh ? '渠道名称' : 'Channel name' }}</label>
        <input id="channel-name" v-model="name" required maxlength="100" class="input" :disabled="initial?.is_default"
          :placeholder="zh ? '例如 gpt稳定' : 'For example, GPT Stable'" />
      </div>
      <fieldset>
        <legend class="input-label">{{ zh ? '账号范围' : 'Account pool' }}</legend>
        <div class="flex flex-wrap gap-x-6 gap-y-2">
          <label class="flex items-center gap-2">
            <input v-model="allAccounts" type="radio" :value="false" :disabled="initial?.is_default" class="accent-primary-600" />
            {{ zh ? '指定账号' : 'Selected accounts' }}
          </label>
          <label class="flex items-center gap-2">
            <input v-model="allAccounts" type="radio" :value="true" class="accent-primary-600" />
            {{ zh ? '全部账号，自动加入新账号' : 'All current and future accounts' }}
          </label>
        </div>
        <div v-if="!allAccounts" class="mt-3 overflow-hidden rounded-xl border border-gray-200 dark:border-dark-600">
          <div class="flex items-center gap-3 border-b border-gray-200 px-3 py-2 dark:border-dark-600">
            <input v-model="search" type="search" class="min-w-0 flex-1 bg-transparent py-1 text-sm"
              :aria-label="zh ? '搜索账号' : 'Search accounts'" :placeholder="zh ? '搜索账号名称或编号' : 'Search by name or ID'" />
            <span class="text-xs tabular-nums text-gray-500">{{ zh ? `已选 ${selected.length}` : `${selected.length} selected` }}</span>
          </div>
          <div class="max-h-48 divide-y divide-gray-100 overflow-y-auto dark:divide-dark-700">
            <label v-for="a in filtered" :key="a.id" class="flex cursor-pointer items-center gap-3 px-3 py-2.5 hover:bg-gray-50 dark:hover:bg-dark-800">
              <input v-model="selected" type="checkbox" :value="a.id" class="h-4 w-4 shrink-0 accent-primary-600" />
              <span class="min-w-0 flex-1 break-all">{{ a.name }} <span class="text-xs text-gray-500">#{{ a.id }}</span></span>
              <span class="text-xs uppercase text-gray-500">{{ a.type }}</span>
              <span v-if="!a.schedulable || a.status !== 'active'" class="badge badge-warning">{{ zh ? '未参与调度' : 'Inactive' }}</span>
            </label>
            <p v-if="!filtered.length" class="p-4 text-center text-gray-500">
              {{ accounts.length ? (zh ? '没有匹配账号' : 'No matches') : (zh ? '请先在账号管理中添加账号' : 'Add an account first') }}
            </p>
          </div>
        </div>
        <p class="input-hint">{{ zh ? '同一个账号可以分配给多个渠道。暂停的账号仍保持暂停。' : 'Channels can share accounts. Paused accounts stay paused.' }}</p>
      </fieldset>
      <div>
        <label for="channel-models" class="input-label">{{ zh ? '允许的模型' : 'Allowed models' }}</label>
        <textarea id="channel-models" v-model="modelText" rows="2" class="input" :placeholder="zh ? '留空允许账号支持的全部模型' : 'Leave blank for all supported models'" />
        <p class="input-hint">{{ zh ? '用逗号或换行分隔，支持通配符，例如 gpt-*。' : 'Separate with commas or new lines. Wildcards such as gpt-* are supported.' }}</p>
      </div>
      <div class="flex flex-wrap gap-x-6 gap-y-3">
        <label class="flex items-center gap-2"><Toggle v-model="images" :aria-label="zh ? '允许生图' : 'Images'" />{{ zh ? '允许生图' : 'Images' }}</label>
        <label class="flex items-center gap-2"><Toggle v-model="fast" :aria-label="zh ? '强制 Fast' : 'Force Fast'" />{{ zh ? '强制 Fast' : 'Force Fast' }}</label>
        <label class="flex items-center gap-2"><Toggle v-model="ultrafast" :aria-label="zh ? '强制 Ultrafast' : 'Force Ultrafast'" />{{ zh ? '强制 Ultrafast' : 'Force Ultrafast' }}</label>
      </div>
      <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    </form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button form="channel-editor" type="submit" class="btn btn-primary" :disabled="!valid">
          {{ initial ? t('common.save') : (zh ? '创建并查看接入信息' : 'Create and view connection') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>
