import { apiClient } from './client'

export interface ObservationConfig {
  mode: 'off' | 'observe'
  template: 'stable' | 'rotation'
  minimum_ready: number
  generation: number
}

export interface ObservedTurn {
  at: string
  model: string
  endpoint: 'responses' | 'chat'
  tier: string
  signal: 'explicit' | 'unverified' | 'previous_response'
  actual: number
  original?: number
  suggested: number | null
  if_new?: number
  candidates: number
  outcome: string
  reason: string
  load_gap?: number
  first_ms?: number
  input: number
  cached?: number
  simulated_ns: number
}

export interface PoolMetric {
  model: string
  endpoint: string
  tier: string
  size: string
  interval: string
  count: number
  success: number
  failures: number
  canceled: number
  bound_same: number
  bound_other: number
  bound_one_busier: number
  known_cache: number
  zero_cache: number
  input: number
  cached: number
  first_p95: number | null
}

export interface ObservationReport {
  config: ObservationConfig
  count: number
  dropped: number
  recent: ObservedTurn[]
  metrics: PoolMetric[]
}

const path = (id: number) => `/admin/channels/${id}/observation`
export const poolObservationAPI = {
  async report(id: number) {
    return (await apiClient.get<ObservationReport>(path(id))).data
  },
  async configure(id: number, revision: number, config: ObservationConfig) {
    return (await apiClient.put<ObservationReport>(path(id), { revision, ...config })).data
  }
}
