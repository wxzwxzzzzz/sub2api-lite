<template>
  <BaseDialog show title="等待用户操作" width="full" :close-on-escape="false" @close="close">
    <div class="mb-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
      <strong class="break-all">{{ name }}</strong>
      <span class="text-amber-700 dark:text-amber-400">{{ names[reason] || '等待用户操作' }}</span>
      <span v-if="expires" class="ml-auto text-xs tabular-nums text-gray-500">剩余 {{ remaining }}</span>
      <button type="button" class="btn btn-secondary" :disabled="!connected" @click="fullscreen">全屏</button>
    </div>
    <p class="mb-2 text-xs text-gray-500">点击画面后可拖动、滚动、输入或粘贴。完成验证后请交回自动登录。</p>
    <div class="relative overflow-hidden rounded-xl bg-gray-950">
      <div ref="screen" role="application" aria-label="登录浏览器" class="login-desktop"
        @keydown.capture="capturePaste" @paste.capture.prevent="paste" />
      <div v-if="!connected" role="status" class="absolute inset-0 flex flex-col items-center justify-center gap-3 text-sm text-white">
        {{ message }}
        <button v-if="retryable" type="button" class="btn btn-primary" :disabled="busy" @click="connect">重新连接</button>
      </div>
    </div>
    <p v-if="error" role="alert" class="mt-2 text-sm text-rose-600">{{ error }}</p>
    <form class="mt-3 flex gap-2" @submit.prevent="insert(text)">
      <input v-model="text" type="text" class="input min-w-0 flex-1" autocomplete="off" spellcheck="false"
        aria-label="输入到登录页面" placeholder="先点击页面中的输入框，再填写手机号、邮箱或验证码" :disabled="!connected || busy" />
      <button class="btn btn-secondary" :disabled="!text || !connected || busy">输入</button>
    </form>
    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-end gap-2">
        <span class="mr-auto text-xs text-gray-500">关闭窗口后仍会等待，超时结束本次登录。</span>
        <button class="btn btn-secondary text-rose-600" :disabled="busy" @click="finish(true)">结束本次登录</button>
        <button class="btn btn-secondary" @click="close">稍后处理</button>
        <button class="btn btn-primary" :disabled="busy || !connected" @click="finish(false)">交回自动登录</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import type RFB from '@novnc/novnc'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { loginHandoffAPI } from '@/api/loginHandoff'
import { cancelLoginJob, names, type Job } from '@/api/purchaseBook'

const props = defineProps<{ job: Job; name: string }>()
const emit = defineEmits<{ close: []; ended: [] }>()
// The parent keys this component by handoff ID. Never adopt a later round on reconnect.
const job = props.job
const screen = ref<HTMLElement>()
const reason = ref(''), expires = ref(0), now = ref(Date.now())
const text = ref(''), error = ref(''), busy = ref(false), connected = ref(false)
const message = ref('正在连接登录浏览器…'), retryable = ref(false)
const remaining = computed(() => {
  const seconds = Math.max(0, Math.ceil((expires.value - now.value) / 1000))
  return Math.floor(seconds / 60) + ' 分 ' + seconds % 60 + ' 秒'
})
const abort = new AbortController()
let client: RFB | undefined
let viewer = '', failures = 0, finishing = false
let retry: ReturnType<typeof setTimeout> | undefined
let watchdog: ReturnType<typeof setTimeout> | undefined

function disconnect() {
  clearTimeout(retry)
  clearTimeout(watchdog)
  const old = client
  client = undefined
  connected.value = false
  old?.disconnect()
}
function dispose() {
  abort.abort()
  disconnect()
  text.value = ''
}
function close() {
  dispose()
  emit('close')
}
function ended() {
  if (abort.signal.aborted) return
  dispose()
  emit('ended')
}
function failed(e: unknown) {
  if (abort.signal.aborted) return
  if ((e as { status?: number }).status === 410) return ended()
  error.value = (e as Error).message || '暂时无法操作登录浏览器，请重试'
}
function lost() {
  disconnect()
  if (abort.signal.aborted || finishing) return
  if (failures < 3) {
    message.value = '连接中断，正在重连…'
    retry = setTimeout(connect, 700 * 2 ** failures++)
  } else {
    retryable.value = true
    message.value = '连接中断，请重新连接'
  }
}
async function connect() {
  if (abort.signal.aborted || finishing) return
  disconnect()
  retryable.value = false
  message.value = '正在连接登录浏览器…'
  error.value = ''
  try {
    const info = await loginHandoffAPI.status(job, abort.signal)
    if (abort.signal.aborted) return
    reason.value = info.reason
    expires.value = info.expires_at
    if (info.busy) {
      message.value = '该浏览器已在其他窗口打开，请先关闭原窗口'
      retryable.value = true
      return
    }
    const { default: RemoteDesktop } = await import('@novnc/novnc')
    if (!screen.value || abort.signal.aborted) return
    viewer = crypto.randomUUID()
    const rfb = new RemoteDesktop(screen.value, loginHandoffAPI.desktop(job, viewer), { shared: false })
    client = rfb
    rfb.scaleViewport = true
    rfb.resizeSession = false
    rfb.showDotCursor = true
    watchdog = setTimeout(lost, 12000)
    rfb.addEventListener('connect', () => {
      if (client !== rfb) return
      clearTimeout(watchdog)
      failures = 0
      connected.value = true
      rfb.focus({ preventScroll: true })
    })
    rfb.addEventListener('disconnect', () => {
      if (client !== rfb) return
      client = undefined
      lost()
    })
  } catch (e) {
    failed(e)
    if (!abort.signal.aborted) lost()
  }
}

// Allow the browser's own paste event to run before noVNC consumes Ctrl/Cmd+V.
// Explicit text insertion also supports IME input without clipboard syncing.
function capturePaste(event: KeyboardEvent) {
  if (((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'v') ||
      (event.shiftKey && event.key === 'Insert')) event.stopPropagation()
}
function paste(event: ClipboardEvent) {
  const value = event.clipboardData?.getData('text/plain')
  if (value) void insert(value)
}
async function insert(value: string) {
  if (!value || !connected.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await loginHandoffAPI.control(job, viewer, { type: 'text', text: value }, abort.signal)
    text.value = ''
    client?.focus({ preventScroll: true })
  } catch (e) { failed(e) } finally { busy.value = false }
}
async function finish(cancel: boolean) {
  if ((!connected.value && !cancel) || busy.value) return
  finishing = busy.value = true
  error.value = ''
  try {
    if (cancel) await cancelLoginJob(job)
    else await loginHandoffAPI.control(job, viewer, { type: 'continue' }, abort.signal)
    ended()
  } catch (e) {
    failed(e)
    if (!connected.value && !abort.signal.aborted) {
      retryable.value = true
      message.value = '请重新连接并核对登录状态'
    }
  } finally {
    finishing = busy.value = false
  }
}
async function fullscreen() {
  try {
    await screen.value?.requestFullscreen()
    client?.focus()
  } catch { error.value = '浏览器暂时无法进入全屏' }
}
onMounted(connect)
onBeforeUnmount(dispose)
useIntervalFn(() => {
  now.value = Date.now()
  if (expires.value && now.value >= expires.value) ended()
}, 1000)
</script>

<style scoped>
.login-desktop {
  width: 100%;
  height: clamp(14rem, calc(90dvh - 20rem), 56.25rem);
}
.login-desktop:fullscreen {
  height: 100%;
  background: #111827;
}
</style>
