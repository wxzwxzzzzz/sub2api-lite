import { apiClient } from './client'

export interface LoginFrame {
  image: string
  reason: string
  expires_at: number
}

export type LoginInput =
  | { type: 'click'; x: number; y: number }
  | { type: 'text'; text: string }
  | { type: 'key'; key: string }
  | { type: 'scroll'; delta: number }
  | { type: 'continue' | 'cancel' }

export const loginHandoffAPI = {
  async frame(id: number, signal?: AbortSignal) {
    return (await apiClient.get<LoginFrame>('/procurement/login/' + id, { signal })).data
  },
  async input(id: number, input: LoginInput, signal?: AbortSignal) {
    await apiClient.post('/procurement/login/' + id, input, { signal })
  }
}
