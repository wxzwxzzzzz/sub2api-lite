import { defineStore } from 'pinia'
import { shallowRef } from 'vue'
import { useLocalStorage } from '@vueuse/core'
import { loginHandoffAPI, type PendingLogin } from '@/api/loginHandoff'
import { manualAttempt, type LoginRef } from '@/api/purchaseBook'

export const useLoginHandoffs = defineStore('loginHandoffs', () => {
  const pending = shallowRef<PendingLogin[]>([])
  const active = shallowRef<PendingLogin>()
  // Persist only opaque round references, never the display name or email.
  const deferred = useLocalStorage<string[]>('lite.login.deferred', [], { writeDefaults: false })
  let request: AbortController | undefined

  function selectNext() {
    if (active.value || document.hidden) return
    const dialogs = Array.from(document.querySelectorAll<HTMLElement>('[role="dialog"][aria-modal="true"]'))
      .filter(dialog => !dialog.hidden && dialog.getAttribute('aria-hidden') !== 'true' && dialog.checkVisibility?.() !== false)
    const loginId = dialogs[0]?.querySelector<HTMLElement>('[data-login-job]')?.dataset.loginJob
    if (dialogs.length > 1 || (dialogs.length && !loginId)) return
    active.value = pending.value.find(job =>
      (!loginId || String(job.id) === loginId) && !job.busy && !deferred.value.includes(manualAttempt(job)))
  }

  async function loadPending() {
    if (document.hidden || request) return
    const controller = new AbortController()
    request = controller
    try {
      const jobs = await loginHandoffAPI.pending(controller.signal)
      if (controller.signal.aborted) return
      pending.value = jobs.filter(job => job.expires_at > Date.now())
      const current = new Set(pending.value.map(manualAttempt))
      if (deferred.value.some(key => !current.has(key))) deferred.value = deferred.value.filter(key => current.has(key))
      if (active.value && !current.has(manualAttempt(active.value))) active.value = undefined
      return true
    } catch {
      // A transient polling failure must not end the connected desktop.
    } finally {
      if (request === controller) request = undefined
    }
  }

  async function refresh() {
    if (await loadPending()) selectNext()
  }

  function stop() {
    request?.abort()
    request = undefined
  }
  async function open(ref: LoginRef) {
    const match = (job: PendingLogin) => manualAttempt(job) === manualAttempt(ref)
    if (!pending.value.some(match)) {
      stop()
      await loadPending()
    }
    if (!active.value) active.value = pending.value.find(match)
  }
  function close(ended = false) {
    if (!active.value) return
    const key = manualAttempt(active.value)
    if (ended) pending.value = pending.value.filter(job => manualAttempt(job) !== key)
    else if (!deferred.value.includes(key)) deferred.value = [...deferred.value, key]
    active.value = undefined
    stop()
    void refresh()
  }

  return { pending, active, refresh, stop, open, close }
})
