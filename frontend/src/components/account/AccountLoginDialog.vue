<template>
  <BaseDialog v-if="!browserOpen" show :title="adding ? '添加账号' : '重新登录'" @close="emit('close')">
    <div class="space-y-4 text-sm">
      <strong v-if="account.name" class="block break-all">{{ account.name }}</strong>
      <p class="text-gray-500 dark:text-gray-400">{{ adding ? '填写登录资料后自动登录，成功后加入账号池。' : '使用已保存资料自动登录。' }}遇到手机、邮箱或人机验证时等待用户操作。</p>
      <p v-if="loading && !books" class="text-gray-500">正在读取登录资料…</p>
      <div v-if="current" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-700" role="status">
        <p>{{ names[current.phase || current.status] || names[current.status] || current.status }}</p>
        <p v-if="current.reason && current.status !== 'done'" class="mt-1 text-xs text-gray-500">{{ names[current.reason] || current.reason }}</p>
        <button v-if="current.phase === 'login_manual' && current.status === 'checking'" class="btn btn-primary mt-3" @click="browserOpen = true">打开浏览器</button>
        <a class="mt-2 block text-xs text-primary-600 hover:underline" :href="'/operations?job=' + current.id" target="_blank" rel="noopener">操作日志 ↗</a>
      </div>
      <template v-if="books && !running && current?.status !== 'done'">
        <label v-if="adding" class="block">
          <span class="mb-2 block font-medium">账号名称（选填）</span>
          <input v-model.trim="newName" class="input" maxlength="100" aria-label="账号名称" placeholder="默认使用邮箱" />
        </label>
        <p v-if="hasMaterial && !editing" class="text-gray-500">已找到保存的登录资料。</p>
        <button v-if="hasMaterial && !editing" class="text-xs text-primary-600 hover:underline" @click="editing = true">修改登录资料</button>
        <label v-else class="block">
          <span class="mb-2 block font-medium">{{ hasMaterial ? '更新登录资料' : adding ? '登录资料' : '补充登录资料' }}</span>
          <textarea v-model="content" class="input h-24 w-full font-mono text-xs" autocomplete="off" spellcheck="false"
            aria-label="账号登录资料" placeholder="邮箱----密码----2FA&#10;没有 2FA 可在末尾保留 ----" />
          <span class="mt-2 block text-xs text-gray-500">只填写当前账号的资料，加密保存后用于自动登录。</span>
        </label>
      </template>
      <p v-if="error" role="alert" class="text-rose-600 dark:text-rose-400">{{ error }}</p>
    </div>
    <template #footer>
      <button v-if="account.id || adding && !running" class="btn btn-secondary mr-auto" :disabled="submitting" @click="emit('manual')">{{ adding ? '手动授权 / API Key' : '手动授权' }}</button>
      <button class="btn btn-secondary" @click="emit('close')">{{ running ? '稍后查看' : '关闭' }}</button>
      <button v-if="running" class="btn btn-secondary text-rose-600" :disabled="submitting" @click="cancelLogin">
        {{ submitting ? '提交中…' : '取消登录' }}
      </button>
      <button v-if="!running && current?.status !== 'done'" class="btn btn-primary"
        :disabled="loading || submitting || !books || ((!hasMaterial || editing) && !content.trim())" @click="start">
        {{ submitting ? '提交中…' : '开始自动登录' }}
      </button>
      <button v-if="!books && !loading" class="btn btn-primary" @click="initialize">重新加载</button>
    </template>
  </BaseDialog>
  <LoginHandoff v-if="browserOpen && current" :key="manualAttempt(current)" :job="current" :name="account.name || current.proposed_name || newName || '添加账号'"
    @close="browserOpen = false" @ended="handoffEnded" />
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { bookAPI, cancelLoginJob, manualAttempt, names, type Books } from '@/api/purchaseBook'
import { adminAPI } from '@/api/admin'
import type { Account } from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LoginHandoff from './LoginHandoff.vue'

const props = defineProps<{ account: { id: number; name: string }; unit?: number }>()
const emit = defineEmits<{ close: []; manual: []; complete: [account: Account] }>()
const adding = computed(() => !props.account.id && !props.unit)
const newName = ref(props.account.name)
const books = ref<Books>()
const jobId = ref<number>()
const loading = ref(false), submitting = ref(false), editing = ref(false)
const content = ref(''), error = ref(''), browserOpen = ref(false)
const current = computed(() => books.value?.jobs.find(j => j.id === jobId.value))
const running = computed(() => !!current.value && ['login', 'checking', 'renew', 'verify'].includes(current.value.status))
const hasMaterial = computed(() => !!(props.unit && books.value?.delivery_units?.[props.unit]) ||
  !!books.value?.account_login_material?.[props.account.id] ||
  !!books.value?.stock.some(s => s.product === 'account' && s.state === 'used' && s.account_id === props.account.id &&
    !s.void_at && books.value?.delivery_units?.[s.id]))
let alive = true, completed = false
const seenManual = new Set<string>()

async function observe() {
  const job = current.value
  if (!alive) return
  if (!job) { browserOpen.value = false; return }
  if (job.status === 'done' && !completed) {
    const id = props.account.id || job.account_id
    if (!id) throw new Error('登录结果缺少账号，请刷新核对')
    const account = await adminAPI.accounts.getById(id)
    if (!alive) return
    completed = true
    emit('complete', account)
  } else if (job.status === 'checking' && job.phase === 'login_manual') {
    const attempt = manualAttempt(job)
    if (!seenManual.has(attempt)) {
      seenManual.add(attempt)
      browserOpen.value = true
    }
  } else if (browserOpen.value) {
    browserOpen.value = false
  }
}
async function refresh() {
  if (loading.value || !alive) return
  loading.value = true
  try {
    const result = await bookAPI.read()
    if (!alive) return
    books.value = result
    error.value = ''
    await observe()
  } catch (e) {
    if (alive) error.value = (e as Error).message || '无法读取登录状态'
  } finally {
    loading.value = false
  }
}
async function start() {
  if (submitting.value || running.value || !books.value) return
  submitting.value = true
  error.value = ''
  try {
    if (adding.value) {
      const id = await bookAPI.save('add_login', { content: content.value.trim(), name: newName.value.trim() })
      if (!alive) return
      jobId.value = id
    } else if (props.account.id) {
      const data: Record<string, unknown> = { account_id: props.account.id }
      if (content.value.trim()) data.content = content.value.trim()
      const id = await bookAPI.save('relogin', data)
      if (!alive) return
      jobId.value = id
    } else if (props.unit) {
      if (content.value.trim()) await bookAPI.save('login_material', { content: content.value.trim() })
      if (!alive) return
      const queued = await bookAPI.save('login', { unit_ids: [props.unit] })
      if (!alive) return
      if (!queued) throw new Error('账号状态已变化，请刷新后重试')
      books.value = await bookAPI.read()
      if (!alive) return
      jobId.value = latestJob()?.id
      if (!jobId.value) throw new Error('登录任务已提交，请在自动登录页核对进度')
    }
    content.value = ''
    editing.value = false
    await refresh()
  } catch (e) {
    if (alive) error.value = (e as Error).message || '无法启动自动登录'
  } finally {
    submitting.value = false
  }
}
async function cancelLogin() {
  if (submitting.value || !current.value || !running.value) return
  submitting.value = true
  error.value = ''
  try {
    await cancelLoginJob(current.value)
    await refresh()
  } catch (e) {
    if (alive) error.value = (e as Error).message || '无法取消登录，请刷新核对'
  } finally {
    submitting.value = false
  }
}
async function initialize() {
  await refresh()
  if (!alive || !books.value) return
  const active = latestJob(true)
  if (active) {
    jobId.value = active.id
    try { await observe() } catch (e) { if (alive) error.value = (e as Error).message || '无法读取账号' }
  } else if (hasMaterial.value) {
    await start()
  }
}
function latestJob(activeOnly = false) {
  if (adding.value) return undefined
  return books.value?.jobs.filter(j => (props.account.id ? j.account_id === props.account.id : j.unit_id === props.unit) &&
    (!activeOnly || ['login', 'checking', 'renew', 'verify'].includes(j.status)))
    .sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at) || b.id - a.id)[0]
}
function handoffEnded() {
  browserOpen.value = false
  void refresh()
}
onMounted(initialize)
onUnmounted(() => { alive = false; content.value = '' })
useIntervalFn(() => {
  if (jobId.value && !completed && !document.hidden && !submitting.value) void refresh()
}, 3000)
</script>
