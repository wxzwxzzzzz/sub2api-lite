<script setup lang="ts">
import { onMounted, shallowRef } from 'vue'
import { t } from '@/messages'
import { channelsAPI, type Channel } from '@/api/channels'
import { workspaceAPI } from '@/api/workspace'
import { siteConsole } from '@/api/url'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ channel: Channel }>()
const emit = defineEmits<{ close: [] }>()
const app = useAppStore()
const base = shallowRef(siteConsole ? '' : window.location.origin)
const copying = shallowRef(false)

onMounted(async () => {
  if (!siteConsole) return
  try {
    const { gateway_url } = await workspaceAPI.access()
    // The Sub2API adapter supplies /v1 when it builds the upstream request.
    base.value = (gateway_url || '').replace(/\/+$/, '').replace(/\/v1$/, '')
  } catch {
    app.showError('无法读取内网地址')
  }
})

async function copy(field: 'address' | 'key') {
  copying.value = true
  try {
    const value = field === 'key' ? await channelsAPI.copyKey(props.channel.id) : base.value
    await navigator.clipboard.writeText(value)
    app.showSuccess('已复制到剪贴板')
  } catch {
    app.showError('复制失败，请刷新并检查剪贴板权限')
  } finally {
    copying.value = false
  }
}
</script>

<template>
  <BaseDialog show :title="`New API · ${channel.name}`" @close="emit('close')">
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <p>在 New API 添加或编辑渠道，类型选择 Sub2API，并勾选要使用这批账号的客户分组。</p>
      <div>
        <div class="input-label">代理地址（Base URL）</div>
        <div class="flex items-center gap-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900">
          <code class="min-w-0 flex-1 break-all text-xs">{{ base || ('请配置 Lite 内网地址') }}</code>
          <button class="btn btn-secondary btn-sm gap-1" :disabled="!base || copying" @click="copy('address')">
            <Icon name="copy" size="sm" />复制地址
          </button>
        </div>
        <p v-if="!siteConsole" class="input-hint">如果 New API 在其他容器或主机上，请填写它能访问的 Lite 内网地址。</p>
      </div>
      <div>
        <div class="input-label">渠道密钥</div>
        <div class="flex items-center gap-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900">
          <code class="min-w-0 flex-1 break-all text-xs">{{ channel.masked_key }}</code>
          <button class="btn btn-primary btn-sm gap-1" :disabled="copying" @click="copy('key')">
            <Icon name="copy" size="sm" />复制密钥
          </button>
        </div>
      </div>
      <p>Lite 按密钥选择账号池。分组名称和收费倍率在 New API 设置。</p>
      <p v-if="!channel.enabled" class="text-amber-600">渠道已停用，启用后才能接收请求。</p>
    </div>
    <template #footer>
      <div class="flex justify-end"><button class="btn btn-secondary" @click="emit('close')">{{ t('common.close') }}</button></div>
    </template>
  </BaseDialog>
</template>
