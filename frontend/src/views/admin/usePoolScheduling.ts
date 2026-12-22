import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import type { Channel } from '@/api/channels'
import { poolSchedulingAPI, weightKeys, type SchedulingPolicy, type SchedulingReport } from '@/api/poolScheduling'

function validWeights(weights: SchedulingPolicy['weights']) {
  return weightKeys.every(key => Number.isFinite(weights?.[key]) && weights[key] >= 0 && weights[key] <= 10)
    && weightKeys.some(key => weights[key] > 0)
}

function validInteger(n: number, max: number) {
  return Number.isInteger(n) && n >= 0 && n <= max
}

function validLimits(policy: SchedulingPolicy) {
  return validInteger(policy.wait_ms, 30000) && validInteger(policy.max_waiting, 100)
    && validInteger(policy.daily_limit_pct, 100)
}

function knownPolicy(policy: SchedulingPolicy) {
  return policy && validInteger(policy.generation, Number.MAX_SAFE_INTEGER)
    && ['off', 'observe', 'enforce'].includes(policy.mode)
    && ['balanced', 'stable', 'rotation'].includes(policy.strategy)
    && ['relaxed', 'preferred', 'strict'].includes(policy.affinity)
    && typeof policy.spillover === 'boolean' && validWeights(policy.weights) && validLimits(policy)
}

export function usePoolScheduling(channel: Channel) {
  const report = shallowRef<SchedulingReport>()
  const draft = ref<SchedulingPolicy>()
  const loading = shallowRef(false)
  const saving = shallowRef(false)
  const saved = shallowRef(false)
  const error = shallowRef<'load' | 'conflict' | 'channel' | 'save'>()
  const controller = new AbortController()

  const invalidWeights = computed(() => draft.value && !validWeights(draft.value.weights))
  const invalidLimits = computed(() => draft.value && !validLimits(draft.value))
  const dirty = computed(() => draft.value && JSON.stringify(draft.value) !== JSON.stringify(report.value?.policy))
  const canSave = computed(() => dirty.value && !loading.value && !saving.value && !error.value
    && !invalidWeights.value && !invalidLimits.value)

  function receive(data: SchedulingReport) {
    if (data?.revision !== channel.revision) {
      error.value = 'channel'
      return
    }
    if (!knownPolicy(data.policy)) {
      error.value = 'load'
      return
    }
    report.value = data
    draft.value = { ...data.policy, weights: { ...data.policy.weights } }
  }

  async function read() {
    if (loading.value || saving.value) return
    loading.value = true
    error.value = undefined
    saved.value = false
    try {
      receive(await poolSchedulingAPI.read(channel.id, controller.signal))
    } catch {
      error.value = 'load'
    } finally {
      loading.value = false
    }
  }

  async function save() {
    if (!canSave.value || !draft.value || !knownPolicy(draft.value)) return
    saving.value = true
    saved.value = false
    try {
      receive(await poolSchedulingAPI.save(channel.id, channel.revision, draft.value))
      saved.value = !error.value
    } catch (e) {
      const { status, code } = e as { status?: number; code?: number }
      error.value = status === 409 || code === 409 ? 'conflict' : 'save'
    } finally {
      saving.value = false
    }
  }

  onMounted(read)
  onBeforeUnmount(() => controller.abort())
  return { report, draft, loading, saving, saved, error, invalidWeights, invalidLimits, dirty, canSave, read, save }
}
