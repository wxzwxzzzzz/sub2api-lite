import { apiClient } from './client'
import type { ProcurementProduct } from '@/utils/procurementProducts'
export type { ProcurementProduct } from '@/utils/procurementProducts'

type ProxyEndpoint = { host: string; port: number }
type Access = { masked_key: string; gateway_url?: string }

export interface ProcurementOffer {
  id: string
  sourceId: string
  sourceStoreName: string
  sourceName: string
  sourceTitle: string
  price: number | null
  currency: string
  stockCount: number | null
  status: string
  effectiveStatus: string
  url: string
  shopUrl: string
  sourceUpdatedAt: string
  capturedAt: string
  minOrderQuantity: number | null
  platformSalesText: string
}

export interface MarketPoint {
  interval_minutes: number
  stock: number | null
  stock_samples: number
  at: string
  samples: number
  shops: number
  low: number | null
  median: number | null
  up: number
  down: number
  flat: number
}

export interface PricePoint {
  interval_minutes: number
  at: string
  price: number | null
  currency: string
  stock: number | null
  available: boolean
}

export interface MerchantNameHistory {
  names: string[]
  current: string
  shopUrl?: string | null
}

export interface ProcurementMerchant extends MerchantNameHistory {
  platform: string
  sourceId: string
}

interface ProcurementPage {
  /** Upstream paging position for filtered Gemini results, independent of the visible count. */
  nextOffset?: number | null
  intervalMinutes: number
  observedAt: string
  historyFailed?: boolean
  merchantNames?: Record<string, MerchantNameHistory>
  namesFailed?: boolean
  offers: ProcurementOffer[]
  total: number
  generatedAt: string
  degraded: boolean
}

export const workspaceAPI = {
  offers: async (product: ProcurementProduct, offset = 0, refresh = false) =>
    (await apiClient.get<ProcurementPage>('/procurement/offers', {
      // Four 12-second requests with three 1-second pauses can outlast the default timeout.
      timeout: 60_000, params: { product, offset, refresh: refresh ? 1 : undefined }
    })).data,
  procurementMerchants: async () =>
    (await apiClient.get<ProcurementMerchant[]>('/procurement/merchants')).data,
  procurementSettings: async () =>
    (await apiClient.get<{ interval_minutes: number }>('/procurement/settings')).data,
  saveProcurementSettings: async (interval_minutes: number) =>
    (await apiClient.put<{ interval_minutes: number }>('/procurement/settings', { interval_minutes })).data,
  market: async (product: ProcurementProduct, bounds: { from: string; to: string }) =>
    (await apiClient.get<MarketPoint[]>('/procurement/history', { params: { product, ...bounds } })).data,
  priceHistory: async (product: ProcurementProduct, bounds: { from: string; to: string }, url: string) =>
    (await apiClient.get<PricePoint[]>('/procurement/history', { params: { product, ...bounds, url } })).data,
  access: async () => (await apiClient.get<Access>('/access')).data,
  copyKey: async () => (await apiClient.post<{ key: string }>('/access/copy')).data.key,
  resetKey: async () => (await apiClient.post<Access>('/access/reset')).data,
  proxy: async () => (await apiClient.get<ProxyEndpoint>('/proxy')).data,
  saveProxy: async (proxy: ProxyEndpoint) => (await apiClient.put<ProxyEndpoint>('/proxy', proxy)).data
}
