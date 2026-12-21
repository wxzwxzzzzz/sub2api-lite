import { computed, onUnmounted, reactive, shallowRef } from 'vue'
import type { LiteProxyNode } from '@/api/liteProxies'
import { proxyDiagnostics } from '@/api/liteProxyDiagnostics'
import type { ProxyQualityCheckResult } from '@/types'

export type CheckState = { revision: number; state: 'running' | 'failed' | 'complete'; report?: ProxyQualityCheckResult }

/** Only display diagnostics for the node revision that was actually checked. */
export function useProxyChecks() {
  const results = reactive(new Map<number, CheckState>())
  const progress = shallowRef<{ done: number; total: number }>()
  const checking = computed(() => Boolean(progress.value))
  let controller: AbortController | undefined

  function cancel() {
    controller?.abort()
  }
  onUnmounted(cancel)

  function result(node: LiteProxyNode) {
    const record = results.get(node.id)
    return record?.revision === node.revision ? record : undefined
  }

  async function check(nodes: LiteProxyNode[], quality: boolean) {
    if (checking.value) return
    const tasks = nodes.filter(n => n.status === 'active')
    const total = tasks.length
    controller = new AbortController()
    const { signal } = controller
    let done = 0
    progress.value = { done, total }
    async function worker() {
      while (!signal.aborted) {
        const node = tasks.shift()
        if (!node) return
        const { id, revision } = node
        results.set(id, { revision, state: 'running' })
        try {
          const report = await proxyDiagnostics.check(node, quality, signal)
          if (report?.proxy_id !== id || !report.items?.length) throw new Error('Invalid diagnostic response')
          results.set(id, { revision, state: 'complete', report })
        } catch {
          results.set(id, { revision, state: 'failed' })
        } finally {
          if (signal.aborted) results.delete(id)
          progress.value = { done: ++done, total }
        }
      }
    }
    try { await Promise.all([worker(), worker()]) }
    finally { progress.value = undefined; controller = undefined }
  }
  return { checking, progress, result, check, cancel }
}
