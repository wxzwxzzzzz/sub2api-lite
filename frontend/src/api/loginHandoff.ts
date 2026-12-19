import { apiClient } from './client'
import { buildApiUrl } from './url'
import type { LoginRef } from './purchaseBook'

export interface HandoffStatus {
  reason: string
  expires_at: number
  busy: boolean
}

export interface PendingLogin extends LoginRef, HandoffStatus {
  attempts: number
  handoff_id: string
  updated_at: string
  account_id: number
  name: string
  email: string
}

function reference(job: LoginRef) {
  return { attempt: job.attempts, handoff_id: job.handoff_id }
}

const path = (job: LoginRef) => '/procurement/login/' + job.id

export const loginHandoffAPI = {
  async pending(signal: AbortSignal) {
    return (await apiClient.get<PendingLogin[]>('/procurement/login', { signal, timeout: 5000 })).data
  },
  async status(job: LoginRef, signal: AbortSignal) {
    return (await apiClient.get<HandoffStatus>(path(job), { params: reference(job), signal })).data
  },
  desktop(job: LoginRef, viewer: string) {
    const url = new URL(buildApiUrl(path(job) + '/desktop'), window.location.origin)
    if (url.origin !== window.location.origin) throw new Error('请通过同一地址打开本机管理页面')
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
    url.search = new URLSearchParams({ attempt: String(job.attempts), handoff_id: job.handoff_id || '', viewer }).toString()
    return url.href
  },
  async control(job: LoginRef, viewer: string, command: { type: 'continue' } | { type: 'text'; text: string }, signal: AbortSignal) {
    await apiClient.post(path(job), { ...reference(job), viewer, ...command }, { signal })
  }
}
