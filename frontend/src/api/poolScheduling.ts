import { apiClient } from './client'

export const weightKeys = ['load', 'quota', 'health', 'ttft', 'reset', 'queue'] as const
export type WeightKey = typeof weightKeys[number]

export interface SchedulingPolicy {
  generation: number
  mode: 'off' | 'observe' | 'enforce'
  strategy: 'balanced' | 'stable' | 'rotation'
  affinity: 'relaxed' | 'preferred' | 'strict'
  weights: Record<WeightKey, number>
  wait_ms: number
  max_waiting: number
  spillover: boolean
  daily_limit_pct: number
}

export interface SchedulingReport {
  revision: number
  policy: SchedulingPolicy
  stats: Record<'evaluated' | 'changed' | 'waited' | 'spilled' | 'blocked', number>
}

export interface AccountForecast {
  account_id: number
  week_used_pct: number | null
  daily_used_pct: number | null
  projected_week_pct: number | null
  projected_month_pct: number | null
  exhaust_at: string | null
  reset_at: string | null
  samples: number | null
}

const headers = { 'Cache-Control': 'no-store' }
const path = (id: number) => `/admin/channels/${id}/scheduling`

export const poolSchedulingAPI = {
  async read(id: number, signal: AbortSignal) {
    return (await apiClient.get<SchedulingReport>(path(id), { headers, signal })).data
  },
  async save(id: number, revision: number, policy: SchedulingPolicy) {
    return (await apiClient.put<SchedulingReport>(path(id), { revision, policy }, { headers })).data
  },
  async forecast(id: number, signal: AbortSignal) {
    const url = `/admin/channels/${id}/quota-forecast`
    return (await apiClient.get<{ items: AccountForecast[] | null }>(url, { headers, signal })).data
  }
}
