import { ref, shallowRef, watch } from 'vue'

// Only the active range can publish results, even if the transport ignores abort.
export function useOpsData<P, T>(params: () => P | null, load: (params: P, signal: AbortSignal) => Promise<T>) {
  const data = shallowRef<T>()
  const failed = ref(false)
  const loading = ref(false)
  const retry = ref(0)
  watch([params, retry], async ([value], _, onCleanup) => {
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    const { signal } = controller
    failed.value = false
    loading.value = value !== null
    if (value === null) {
      data.value = undefined
      return
    }
    try {
      const result = await load(value, signal)
      if (!signal.aborted) data.value = result
    } catch {
      if (!signal.aborted) {
        data.value = undefined
        failed.value = true
      }
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }, { immediate: true })
  return { data, loading, failed, reload: () => retry.value++ }
}
