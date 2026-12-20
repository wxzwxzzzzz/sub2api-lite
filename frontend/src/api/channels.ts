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

const path = '/admin/channels'

export const channelsAPI = {
  async list() {
    return (await apiClient.get<{ items: Channel[]; accounts: ChannelAccount[] }>(path)).data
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
