import { apiClient } from './client'
import type { LiteProxyNode } from './liteProxies'
import type { ProxyQualityCheckResult } from '@/types'

export interface BoundAccount {
  id: number
  name: string
  type: string
}

type Target = Pick<LiteProxyNode, 'id' | 'revision'>

export const proxyDiagnostics = {
  async accounts({ id, revision }: Target, signal: AbortSignal) {
    const { data } = await apiClient.get<BoundAccount[]>(`/admin/proxies/${id}/accounts`, {
      params: { revision }, signal
    })
    return data
  },
  async check({ id, revision }: Target, quality: boolean, signal: AbortSignal) {
    const action = quality ? 'quality-check' : 'test'
    const { data } = await apiClient.post<ProxyQualityCheckResult>(`/admin/proxies/${id}/${action}`, null, {
      params: { revision }, signal
    })
    return data
  }
}
