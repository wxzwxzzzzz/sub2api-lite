import type { ObservationConfig } from './poolObservation'
import type { LiteRoutingStats } from './admin/ops'
import { apiClient } from './client'

export interface ChannelConfig {
  name: string
  enabled: boolean
  all_accounts: boolean
  account_ids: number[]
  models: string[]
  allow_image_generation: boolean
  force_openai_fast: boolean
  force_openai_ultrafast: boolean
  revision: number
}

export interface Channel extends ChannelConfig {
  id: number
  is_default: boolean
  observation?: ObservationConfig
  masked_key: string
  last_used_at: string | null
}

export interface ChannelAccount {
  id: number
  name: string
  type: string
  status: string
  schedulable: boolean
}

export interface PreviewMember {
  id: number
  action: 'add' | 'keep' | 'exit'
  reason: string
  conflict_pools?: number[]
  duplicate_of?: number
  load: number | null
  waiting: number | null
  limit: number
  local_bindings: number | null
  recent_use: boolean
  recent_turns: number
  recent_known_reads: number
  recent_reads: number
  recovering: boolean
  low_reserve: boolean
  exit_risk?: string
}

export interface PoolPreview {
  members: PreviewMember[]
  repeated: number[]
  following: number[]
  ready_before: number
  ready_after: number
  ready_additions: number
  remaining_ready: number
  below_floor: boolean
  needs_review: boolean
  in_flight: number
  waiting: number
  load_known: boolean
  full_pool: boolean
  trial_batch: number
  min_new_sessions: number
  observed: (LiteRoutingStats & { since: string; read: CacheVolume; write: CacheVolume }) | null
}

interface CacheVolume {
  tokens: number
  zero: number
  unknown: number
}

export interface PoolDraft {
  revision: number
  template: 'stable' | 'rotation'
  members: number[]
  minimum_ready: number
  model: string
}

const path = '/admin/channels'

export const channelsAPI = {
  async list() {
    return (await apiClient.get<{ items: Channel[]; accounts: ChannelAccount[] }>(path)).data
  },
  async preview(id: number, draft: PoolDraft) {
    return (await apiClient.post<PoolPreview>(`${path}/${id}/preview`, draft)).data
  },
  async save(config: ChannelConfig, id?: number) {
    const result = id
      ? await apiClient.put<{ id: number }>(`${path}/${id}`, config)
      : await apiClient.post<{ id: number }>(path, config)
    return result.data.id
  },
  async copyKey(id: number) {
    return (await apiClient.post<{ key: string }>(`${path}/${id}/copy`)).data.key
  },
  async reset({ id, revision }: Channel) {
    await apiClient.post(`${path}/${id}/reset`, { revision })
  },
  async remove({ id, revision }: Channel) {
    await apiClient.delete(`${path}/${id}`, { params: { revision } })
  }
}
