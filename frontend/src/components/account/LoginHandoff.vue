<template>
  <BaseDialog show title="登录验证" width="desktop" :close-on-escape="false" @close="close">
    <template #title>
      <span class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <strong class="break-all">{{ job.name || '登录验证' }}</strong>
        <span v-if="job.account_id" class="text-sm font-normal text-gray-500">#{{ job.account_id }}</span>
        <span class="rounded-full bg-amber-50 px-2 py-1 text-sm font-medium text-amber-800 dark:bg-amber-900/40 dark:text-amber-300">
          {{ names[reason] || '等待用户操作' }}
        </span>
        <span v-if="expires" class="text-xs font-normal tabular-nums text-gray-500 dark:text-gray-400">剩余 {{ remaining }}</span>
      </span>
    </template>
    <div class="flex h-full min-h-0 flex-col gap-3">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
        <div v-if="job.email" class="flex min-w-0 items-center gap-2">
          <span class="select-text break-all">{{ job.email }}</span>
          <button type="button" aria-label="复制账号邮箱" title="复制账号邮箱" class="shrink-0 p-1 text-gray-500 hover:text-primary-600"
            @click="copyToClipboard(job.email, '已复制账号邮箱')"><Icon :name="copied ? 'check' : 'copy'" size="sm" /></button>
        </div>
        <div class="ml-auto flex items-center gap-3">
          <div role="group" aria-label="登录页缩放" class="inline-flex gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-700">
            <button v-for="level in zoomLevels" :key="level" type="button" :aria-pressed="zoom === level" :disabled="!connected || busy"
              class="rounded-md px-2.5 py-1 text-xs font-medium tabular-nums disabled:opacity-60"
              :class="zoom === level ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-600 dark:text-primary-300' : 'text-gray-600 hover:text-primary-600 dark:text-gray-300'"
              @click="setZoom(level)">{{ level }}%</button>
          </div>
          <button type="button" class="btn btn-secondary" :disabled="!connected" @click="fullscreen">{{ full ? '退出全屏' : '全屏' }}</button>
        </div>
      </div>
      <div class="relative min-h-0 flex-1 overflow-hidden rounded-xl bg-gray-950">
        <div ref="screen" role="application" aria-label="登录浏览器" class="login-desktop h-full w-full"
          @keydown.capture="capturePaste" @paste.capture.prevent="paste" />
        <div v-if="!connected" role="status" class="absolute inset-0 flex flex-col items-center justify-center gap-3 text-sm text-white">
          {{ message }}
          <button v-if="retryable" type="button" class="btn btn-primary" :disabled="busy" @click="connect">重新连接</button>
        </div>
      </div>
      <p v-if="error" role="alert" class="text-sm text-rose-600 dark:text-rose-400">{{ error }}</p>
    </div>
    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-end gap-2">
        <span class="mr-auto text-xs text-gray-500 dark:text-gray-400">在网页中完成验证后，点击「继续」恢复自动登录。</span>
        <button class="btn btn-secondary text-rose-600" :disabled="busy" @click="finish(true)">结束本次登录</button>
        <button class="btn btn-secondary" @click="close">稍后处理</button>
        <button class="btn btn-primary" :disabled="busy || !connected" @click="finish(false)">继续</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useEventListener, useIntervalFn, useLocalStorage } from '@vueuse/core'
import type RFB from '@novnc/novnc'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { loginHandoffAPI, type PendingLogin } from '@/api/loginHandoff'
import { cancelLoginJob, names } from '@/api/purchaseBook'

const props = defineProps<{ job: PendingLogin }>()
const emit = defineEmits<{ close: []; ended: [] }>()
// The parent keys this component by handoff ID. Never adopt a later round on reconnect.
const job = props.job
const screen = ref<HTMLElement>()
const reason = ref(job.reason), expires = ref(job.expires_at), now = ref(Date.now())
const error = ref(''), busy = ref(false), connected = ref(false), full = ref(false)
const { copied, copyToClipboard } = useClipboard()
const zoomLevels = [100, 150, 200, 300] as const
type Zoom = typeof zoomLevels[number]
const preference = useLocalStorage<number>('lite.login.zoom', 150)
const zoom = ref<Zoom>(zoomLevels.find(level => level === preference.value) ?? 150)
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
    rfb.resizeSession = true
    rfb.showDotCursor = true
    watchdog = setTimeout(lost, 12000)
    rfb.addEventListener('connect', () => {
      if (client !== rfb) return
      clearTimeout(watchdog)
      failures = 0
      connected.value = true
      setZoom(zoom.value)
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

// Chromium's native page zoom reflows the remote site, independently of
// Xvnc's screen resolution. Reset first so reconnects never compound zoom.
function setZoom(level: Zoom) {
  if (!client || !connected.value) return
  const increments = { 100: 0, 150: 3, 200: 5, 300: 7 }
  client.focus({ preventScroll: true })
  client.sendKey(0xffe3, 'ControlLeft', true)
  try {
    client.sendKey(0x30, 'Digit0')
    for (let i = 0; i < increments[level]; i++) client.sendKey(0x3d, 'Equal')
  } finally {
    client.sendKey(0xffe3, 'ControlLeft', false)
  }
  zoom.value = preference.value = level
}

// Allow the browser's own paste event to run before noVNC consumes Ctrl/Cmd+V.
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
    client?.focus({ preventScroll: true })
  } catch (e) { failed(e) } finally { busy.value = false }
}
async function finish(cancel: boolean) {
  if ((!connected.value && !cancel) || busy.value) return
  finishing = busy.value = true
  error.value = ''
  try {
    if (cancel) await cancelLoginJob({ ...job, phase: 'login_manual' })
    else await loginHandoffAPI.control(job, viewer, { type: 'continue' }, abort.signal)
    ended()
  } catch (e) {
    failed(e)
    if (connected.value) client?.focus({ preventScroll: true })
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
    if (document.fullscreenElement) await document.exitFullscreen()
    else await screen.value?.closest('.modal-content')?.requestFullscreen()
    client?.focus()
  } catch { error.value = '浏览器暂时无法进入全屏' }
}
useEventListener(document, 'fullscreenchange', () => { full.value = !!document.fullscreenElement })
onMounted(connect)
onBeforeUnmount(dispose)
useIntervalFn(() => {
  now.value = Date.now()
  if (expires.value && now.value >= expires.value) ended()
}, 1000)
</script>

<style>
.modal-content:fullscreen:has(.login-desktop) {
  max-height: none;
  border: 0;
  border-radius: 0;
}
</style>
