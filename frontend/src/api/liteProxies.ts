import { apiClient } from './client'

export type LiteProxyProtocol = 'http' | 'https' | 'socks5' | 'socks5h'
export interface LiteProxyNode {
  id: number
  name: string
  protocol: LiteProxyProtocol
  host: string
  port: number
  status: 'active' | 'inactive'
  max_ws_connections?: number
  has_auth: boolean
  account_count: number
  revision: number
}

export interface LiteProxyInput extends Pick<LiteProxyNode, 'name' | 'protocol' | 'host' | 'port' | 'status' | 'max_ws_connections'> {
  username?: string
  password?: string
  clear_auth?: boolean
  revision?: number
}

const path = '/admin/proxies'
export const liteProxiesAPI = {
  async list() {
    return (await apiClient.get<{ items: LiteProxyNode[] }>(path)).data
  },
  async create(input: LiteProxyInput) {
    return (await apiClient.post<LiteProxyNode>(path, input)).data
  },
  async update(id: number, input: LiteProxyInput) {
    return (await apiClient.put<LiteProxyNode>(`${path}/${id}`, input)).data
  },
  async remove(id: number, revision: number): Promise<void> {
    await apiClient.delete(`${path}/${id}`, { params: { revision } })
  }
}
