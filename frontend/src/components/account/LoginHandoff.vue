<template>
  <BaseDialog show title="等待用户操作" width="extra-wide" :close-on-escape="false" @close="emit('close')">
    <div class="mb-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
      <strong>{{ name }}</strong>
      <span class="text-amber-700 dark:text-amber-400">{{ names[reason] || '等待用户操作' }}</span>
      <span v-if="expires" class="ml-auto text-xs tabular-nums text-gray-500">剩余 {{ remaining }}</span>
    </div>
    <p class="mb-3 text-xs text-gray-500">点击页面后可直接输入或粘贴，也可用下方输入框。验证完成后交回自动登录。</p>
    <div ref="screen" tabindex="0" role="application" aria-label="登录浏览器"
      class="overflow-hidden rounded-xl border border-gray-200 bg-white outline-none focus:ring-2 focus:ring-primary-500 dark:border-dark-600"
      @keydown.stop="keyboard" @paste.prevent="paste">
      <img v-if="frame" :src="frame" alt="当前登录页面" draggable="false" class="block w-full select-none"
        @click="click" />
      <div v-else class="flex h-72 items-center justify-center text-sm text-gray-500">正在打开登录浏览器…</div>
    </div>
    <p v-if="error" role="alert" class="mt-2 text-sm text-rose-600">{{ error }}</p>
    <form class="mt-3 flex gap-2" @submit.prevent="typeText">
      <input v-model="text" type="text" class="input min-w-0 flex-1" autocomplete="off" spellcheck="false"
        aria-label="输入到登录页面" placeholder="先点击页面中的输入框，再填写手机号、邮箱或验证码" />
      <button class="btn btn-secondary" :disabled="!text || busy">输入</button>
      <button type="button" class="btn btn-secondary" aria-label="向上滚动登录页面" @click="send({ type: 'scroll', delta: -480 })">↑</button>
      <button type="button" class="btn btn-secondary" aria-label="向下滚动登录页面" @click="send({ type: 'scroll', delta: 480 })">↓</button>
    </form>
    <template #footer>
      <span class="mr-auto text-xs text-gray-500">关闭窗口后仍会等待，超时结束本次登录。</span>
      <button class="btn btn-secondary text-rose-600" :disabled="busy" @click="finish('cancel')">结束本次登录</button>
      <button class="btn btn-secondary" @click="emit('close')">稍后处理</button>
      <button class="btn btn-primary" :disabled="busy" @click="finish('continue')">交回自动登录</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { loginHandoffAPI, type LoginInput } from '@/api/loginHandoff'
import { names } from '@/api/purchaseBook'

const props = defineProps<{ job: number; name: string }>()
const emit = defineEmits<{ close: []; ended: [] }>()
const frame = ref(''), reason = ref(''), expires = ref(0), now = ref(Date.now())
const text = ref(''), error = ref(''), busy = ref(false)
const screen = ref<HTMLElement>()
const remaining = computed(() => {
  const seconds = Math.max(0, Math.ceil((expires.value - now.value) / 1000))
  return Math.floor(seconds / 60) + ' 分 ' + seconds % 60 + ' 秒'
})
const abort = new AbortController()
let alive = true, fetching = false
let queue = Promise.resolve()
function failed(e: unknown) {
  if (!alive) return
  if ((e as { status?: number }).status === 410) {
    alive = false
    emit('ended')
  } else {
    error.value = (e as Error).message || '暂时无法读取登录页面，请稍后重试'
  }
}
async function refresh() {
  if (!alive || fetching || document.hidden) return
  fetching = true
  try {
    const next = await loginHandoffAPI.frame(props.job, abort.signal)
    if (!alive) return
    frame.value = 'data:image/jpeg;base64,' + next.image
    reason.value = next.reason
    expires.value = next.expires_at
    error.value = ''
  } catch (e) {
    failed(e)
  } finally {
    fetching = false
  }
}
function send(input: LoginInput) {
  const next = queue.then(async () => {
    if (!alive) return false
    busy.value = true
    try {
      await loginHandoffAPI.input(props.job, input, abort.signal)
      error.value = ''
      return true
    } catch (e) {
      failed(e)
      return false
    } finally {
      busy.value = false
    }
  })
  queue = next.then(() => {})
  return next
}
function click(event: MouseEvent) {
  const image = event.currentTarget as HTMLImageElement
  const rect = image.getBoundingClientRect()
  screen.value?.focus()
  void send({ type: 'click', x: (event.clientX - rect.left) * 1100 / rect.width, y: (event.clientY - rect.top) * 720 / rect.height })
}
function keyboard(event: KeyboardEvent) {
  if (event.isComposing) return
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'v') return
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'a') {
    event.preventDefault()
    void send({ type: 'key', key: 'ControlOrMeta+A' })
    return
  }
  if (!event.ctrlKey && !event.metaKey && !event.altKey && event.key.length === 1) {
    event.preventDefault()
    void send({ type: 'text', text: event.key })
  } else if (/^(Backspace|Delete|Enter|Tab|Escape|ArrowUp|ArrowDown|ArrowLeft|ArrowRight|Home|End|PageUp|PageDown)$/.test(event.key)) {
    event.preventDefault()
    void send({ type: 'key', key: event.shiftKey && event.key === 'Tab' ? 'Shift+Tab' : event.key })
  }
}
function paste(event: ClipboardEvent) {
  const value = event.clipboardData?.getData('text/plain')
  if (value) void send({ type: 'text', text: value })
}
async function typeText() {
  const value = text.value
  if (value && await send({ type: 'text', text: value })) {
    text.value = ''
    screen.value?.focus()
    void refresh()
  }
}
async function finish(type: 'continue' | 'cancel') {
  if (await send({ type })) {
    alive = false
    emit('ended')
  }
}
onMounted(refresh)
useIntervalFn(() => { now.value = Date.now(); void refresh() }, 1000)
onUnmounted(() => { alive = false; abort.abort(); text.value = ''; frame.value = '' })
</script>
