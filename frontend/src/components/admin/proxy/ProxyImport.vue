<script setup lang="ts">
import { computed, onUnmounted, shallowRef } from 'vue'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { liteProxiesAPI, type LiteProxyNode } from '@/api/liteProxies'
import { maxImportRows, maxImportSize, parseProxyImport } from './proxyCatalog'

const props = defineProps<{ nodes: LiteProxyNode[] }>()
const emit = defineEmits<{ close: [changed: boolean] }>()
const raw = shallowRef('')
const reading = shallowRef(false)
const fileError = shallowRef(false)
const parsed = computed(() => parseProxyImport(raw.value, props.nodes))
const busy = shallowRef(false)
const unconfirmedLimits = shallowRef<number[]>([])
const summary = shallowRef<{ created: number; failed: number[]; invalid: number[]; duplicate: number[] }>()
const done = shallowRef(0)
let disposed = false
onUnmounted(() => { disposed = true })

async function load(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file || busy.value || reading.value) return
  input.value = ''
  raw.value = ''
  fileError.value = false
  reading.value = true
  try {
    if (file.size > maxImportSize) throw new Error()
    raw.value = await file.text()
  } catch { fileError.value = true }
  finally { reading.value = false }
}

async function submit() {
  if (busy.value || reading.value || summary.value || !parsed.value.items.length) return
  busy.value = true
  const { items, invalid, duplicate } = parsed.value
  const failed: number[] = []
  for (const { line, input } of items) {
    if (disposed) return
    try {
      const node = await liteProxiesAPI.create(input)
      if (input.max_ws_connections != null && node?.max_ws_connections !== input.max_ws_connections) {
        unconfirmedLimits.value.push(line)
      }
    } catch { failed.push(line) }
    done.value++
  }
  raw.value = ''
  summary.value = { created: items.length - failed.length, failed, invalid, duplicate }
  busy.value = false
}

function close() {
  if (!busy.value) emit('close', !!summary.value)
}
</script>

<template>
  <BaseDialog :show="true" :title="t('admin.proxies.dataImportTitle')" :show-close-button="!busy"
    :close-on-escape="!busy" :close-on-click-outside="!busy" @close="close">
    <div v-if="summary" class="space-y-2 break-words text-sm" role="status">
      <h3 class="font-semibold">{{ zh ? `已添加 ${summary.created} 个代理` : `${summary.created} proxies added` }}</h3>
      <p v-if="unconfirmedLimits.length" class="text-amber-800 dark:text-amber-300">
        {{ zh ? '服务未确认以下行的 WS 上限，请核对节点列表：' : 'Check the node list. WS limits were not confirmed for rows: ' }}{{ unconfirmedLimits.join(', ') }}
      </p>
      <p v-if="summary.duplicate.length">{{ zh ? '跳过重复行：' : 'Duplicates skipped: ' }}{{ summary.duplicate.join(', ') }}</p>
      <p v-if="summary.invalid.length">{{ zh ? '格式无效或缺少认证：' : 'Invalid or missing credentials: ' }}{{ summary.invalid.join(', ') }}</p>
      <p v-if="summary.failed.length" class="text-red-600">{{ zh ? '未确认写入，请刷新核对行号：' : 'Write unconfirmed. Verify rows: ' }}{{ summary.failed.join(', ') }}</p>
    </div>
    <div v-else class="space-y-4 text-sm">
      <p>{{ zh ? `每行一个地址，或选择旧版代理 JSON。每次最多 ${maxImportRows} 个节点、256 KiB。` : `One address per line, or a legacy proxy JSON file. Limit: ${maxImportRows} rows, 256 KiB.` }}</p>
      <input type="file" accept=".txt,.json,text/plain,application/json" :aria-label="t('admin.proxies.dataImportFile')" class="block w-full text-sm" :disabled="busy || reading" @change="load" />
      <textarea v-model="raw" class="input font-mono text-xs" rows="6" autocomplete="off" :spellcheck="false" :disabled="busy || reading" :aria-label="t('admin.proxies.batchInput')"
        :placeholder="'http://proxy.example.com:8080\nsocks5://user:pass@[2001:db8::1]:1080'" @input="fileError = false" />
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ zh ? '粘贴内容在此处可见。仅导入节点、WS 上限、状态和认证信息，不导入账号绑定或回退规则。相同名称会跳过，不会覆盖已有节点。' : 'Pasted values are visible here. Imports endpoints, WS limits, status and credentials only, not bindings or fallback rules. Existing names are skipped.' }}</p>
      <p v-if="fileError || parsed.error" class="input-error-text" role="alert">{{ zh ? '请检查文件格式、大小和行数。' : 'Check file format, size and row count.' }}</p>
      <div v-else class="flex flex-wrap gap-x-4 gap-y-2 text-sm" role="status">
        <span class="text-primary-700 dark:text-primary-400">{{ t('admin.proxies.parsedCount', { count: parsed.items.length }) }}</span>
        <span>{{ t('admin.proxies.duplicateCount', { count: parsed.duplicate.length }) }}</span>
        <span>{{ t('admin.proxies.invalidCount', { count: parsed.invalid.length }) }}</span>
        <p v-if="parsed.invalid.length" class="w-full break-words text-amber-700 dark:text-amber-400">{{ zh ? '以下行格式错误或缺少认证，将跳过：' : 'Invalid rows or missing credentials, skipping: ' }}{{ parsed.invalid.join(', ') }}</p>
      </div>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t(summary ? 'common.close' : 'common.cancel') }}</button>
        <button v-if="!summary" type="button" class="btn btn-primary" :disabled="busy || reading || !parsed.items.length" @click="submit">
          {{ busy ? `${done} / ${parsed.items.length}` : t('admin.proxies.importProxies', { count: parsed.items.length }) }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>
