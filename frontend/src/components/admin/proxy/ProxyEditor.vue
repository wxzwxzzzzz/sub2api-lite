<script setup lang="ts">
import { computed, reactive, shallowRef } from 'vue'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { LiteProxyInput, LiteProxyNode } from '@/api/liteProxies'
import { normalizeHost, protocols, proxyConfig, validAuth, validWsLimit } from './proxyCatalog'

const props = defineProps<{ node: LiteProxyNode | null; saving: boolean; error: string }>()
const emit = defineEmits<{ close: []; save: [value: LiteProxyInput] }>()
const initial = props.node
const form = reactive<LiteProxyInput>(initial ? proxyConfig(initial) : {
  name: '', protocol: 'http', host: '', port: 8080, status: 'active'
})
const initialLimit = initial ? initial.max_ws_connections ?? '' : 0
const wsLimit = shallowRef<number | ''>(initialLimit)
const invalidLimit = computed(() => wsLimit.value !== initialLimit && !validWsLimit(wsLimit.value))
const username = shallowRef('')
const password = shallowRef('')
const clearAuth = shallowRef(false)
const targetChanged = computed(() => initial && (normalizeHost(form.host) !== normalizeHost(initial.host)
  || form.protocol !== initial.protocol || form.port !== initial.port))
const needsAuth = computed(() => initial?.has_auth && targetChanged.value && !clearAuth.value && !username.value)
const invalidAuth = computed(() => !clearAuth.value && !validAuth(username.value, password.value))
const valid = computed(() => form.name.trim() && !form.name.includes('@') && normalizeHost(form.host)
  && Number.isInteger(form.port) && form.port > 0 && form.port <= 65535 && !invalidAuth.value && !needsAuth.value
  && !invalidLimit.value)

function save() {
  if (!valid.value || props.saving) return
  const input: LiteProxyInput = { ...form, name: form.name.trim(), host: normalizeHost(form.host) }
  if (wsLimit.value !== initialLimit && validWsLimit(wsLimit.value)) input.max_ws_connections = wsLimit.value
  if (initial) input.revision = initial.revision
  if (clearAuth.value) input.clear_auth = true
  else if (username.value) {
    input.username = username.value
    input.password = password.value
  }
  emit('save', input)
}
</script>

<template>
  <BaseDialog :show="true" :title="t(initial ? 'admin.proxies.editProxy' : 'admin.proxies.createProxy')"
    :show-close-button="!saving" :close-on-escape="!saving" :close-on-click-outside="!saving" @close="emit('close')">
    <form id="proxy-editor" autocomplete="off" @submit.prevent="save">
      <fieldset class="space-y-4" :disabled="saving">
        <p v-if="initial?.account_count" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950/40 dark:text-amber-300">
          {{ zh ? `此节点绑定了 ${initial.account_count} 个账号。修改出口会影响这些账号的新请求。` : `${initial.account_count} linked accounts will use the new endpoint on their next request.` }}
        </p>
        <div class="grid grid-cols-[1fr_7.5rem] gap-3">
          <label class="min-w-0"><span class="input-label">{{ t('admin.proxies.name') }}</span>
            <input id="proxy-name" v-model="form.name" class="input" required maxlength="100" :placeholder="zh ? '例如：主线路 01' : 'e.g. Primary 01'" />
          </label>
          <label><span class="input-label">{{ t('admin.proxies.protocol') }}</span>
            <select id="proxy-protocol" v-model="form.protocol" class="input"><option v-for="p in protocols" :key="p" :value="p">{{ p.toUpperCase() }}</option></select>
          </label>
        </div>
        <div class="grid grid-cols-[1fr_7.5rem] gap-3">
          <label class="min-w-0"><span class="input-label">{{ zh ? 'IP 或域名' : 'IP or hostname' }}</span>
            <input id="proxy-host" v-model="form.host" class="input" required maxlength="255" placeholder="proxy.example.com" :spellcheck="false" />
          </label>
          <label><span class="input-label">{{ t('admin.proxies.port') }}</span>
            <input id="proxy-port" v-model.number="form.port" class="input" type="number" min="1" max="65535" required />
          </label>
        </div>
        <div>
          <label for="proxy-ws-limit" class="input-label">{{ zh ? '上游 WS 连接上限' : 'Upstream WS connection limit' }}</label>
          <input id="proxy-ws-limit" v-model.number="wsLimit" class="input" type="number" min="0" max="1000"
            :required="initialLimit !== ''" :placeholder="zh ? '未提供' : 'Not reported'"
            :aria-invalid="invalidLimit" aria-describedby="proxy-ws-help" />
          <p id="proxy-ws-help" class="mt-1 text-xs text-gray-600 dark:text-gray-300">
            {{ zh ? '单实例内经此代理建立的上游 WebSocket 物理连接总数，所有账号共享。0 不限，或填 1–1000 的整数。' : 'Total upstream WebSocket connections through this proxy on one instance, shared by all accounts. Use 0 for unlimited or an integer from 1 to 1000.' }}
          </p>
          <p v-if="invalidLimit" role="alert" class="mt-1 text-xs text-red-700 dark:text-red-300">
            {{ zh ? '请输入 0–1000 的整数。' : 'Enter an integer from 0 to 1000.' }}
          </p>
        </div>
        <p v-if="form.name.includes('@') || (form.host && !normalizeHost(form.host))" class="input-error-text" role="alert">
          {{ zh ? '请单独填写 IP 或域名，不要把认证信息放在名称或主机中。' : 'Enter just the host. Keep credentials out of the name and host.' }}
        </p>
        <div class="border-t border-gray-200 pt-4 dark:border-dark-700">
          <div class="flex flex-wrap items-center justify-between gap-2 text-sm">
            <span class="font-medium">{{ t('admin.proxies.optionalAuth') }}</span>
            <label v-if="initial?.has_auth" class="flex items-center gap-2">
              <input v-model="clearAuth" type="checkbox" class="accent-primary-600" />{{ zh ? '清除已保存的认证' : 'Clear saved credentials' }}
            </label>
          </div>
          <p v-if="initial?.has_auth && !clearAuth" class="input-hint mt-1">{{ zh ? '已设置认证。两项留空可保留原凭据；更换出口时需重新填写或清除。' : 'Leave both blank to keep credentials. Replace or clear them when changing endpoints.' }}</p>
          <div v-if="!clearAuth" class="mt-3 grid gap-3 sm:grid-cols-2">
            <label class="min-w-0"><span class="input-label">{{ t('admin.proxies.username') }}</span>
              <input id="proxy-user" v-model="username" class="input" maxlength="100" autocomplete="off" :spellcheck="false" /></label>
            <label class="min-w-0"><span class="input-label">{{ t('admin.proxies.password') }}</span>
              <input id="proxy-secret" v-model="password" class="input" type="password" maxlength="100" autocomplete="new-password" /></label>
          </div>
          <p v-if="invalidAuth || needsAuth" class="input-error-text mt-2" role="alert">{{ zh ? '请同时填写用户名和密码，每项不超过 100 字节；用户名不能含冒号。' : 'Enter both username and password, up to 100 bytes each. No colon in usernames.' }}</p>
        </div>
        <label class="flex items-center gap-2 text-sm">
          <input v-model="form.status" type="checkbox" true-value="active" false-value="inactive" class="accent-primary-600" :disabled="!!initial?.account_count" />
          {{ zh ? '启用节点' : 'Enable node' }}
        </label>
        <p v-if="error" role="alert" class="input-error-text">{{ error }}</p>
      </fieldset>
    </form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button type="submit" form="proxy-editor" :disabled="!valid || saving" class="btn btn-primary">{{ t(saving ? 'admin.proxies.saving' : 'common.save') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>
