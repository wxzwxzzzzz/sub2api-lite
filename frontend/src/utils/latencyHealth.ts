import type { UsageLog } from '@/types'
import { BILLING_MODE_IMAGE, BILLING_MODE_VIDEO } from './billingMode'

/**
 * 请求延迟健康度分档（用于用量明细"延迟"列的纵向健康扫视）。
 *
 * 首 Token（TTFT）：10s 内正常，10-30s 偏慢，30-60s 缓慢，60s 及以上严重。
 * 总耗时：流式请求整体时长天然更长，阈值放宽为 1min / 3min / 5min。
 */
export type LatencySeverity = 'good' | 'warn' | 'slow' | 'critical'

export const FIRST_TOKEN_THRESHOLDS_MS = {
  warn: 10_000,
  slow: 30_000,
  critical: 60_000,
} as const

export const DURATION_THRESHOLDS_MS = {
  warn: 60_000,
  slow: 180_000,
  critical: 300_000,
} as const

interface Thresholds {
  warn: number
  slow: number
  critical: number
}

const classify = (ms: number, thresholds: Thresholds): LatencySeverity => {
  if (ms >= thresholds.critical) return 'critical'
  if (ms >= thresholds.slow) return 'slow'
  if (ms >= thresholds.warn) return 'warn'
  return 'good'
}

export const firstTokenSeverity = (ms: number): LatencySeverity =>
  classify(ms, FIRST_TOKEN_THRESHOLDS_MS)

export const durationSeverity = (ms: number): LatencySeverity =>
  classify(ms, DURATION_THRESHOLDS_MS)

export const LATENCY_TEXT_CLASSES: Record<LatencySeverity, string> = {
  good: 'text-emerald-600 dark:text-emerald-400',
  warn: 'text-amber-600 dark:text-amber-400',
  slow: 'text-orange-600 dark:text-orange-400',
  critical: 'text-red-600 dark:text-red-400',
}

export const LATENCY_BAR_COLORS: Record<LatencySeverity, string> = {
  good: '#10b981',
  warn: '#fbbf24',
  slow: '#f97316',
  critical: '#ef4444',
}

export function tpsSeverity(rate: number): LatencySeverity {
  if (rate < 10) return 'critical'
  if (rate < 20) return 'warn'
  return 'good'
}

// 仅影响使用记录的显示。未记录首字耗时时，沿用总耗时。
export const usageOutputRate = (row: Pick<UsageLog,
  'output_tokens' | 'duration_ms' | 'image_count' | 'image_output_tokens' | 'billing_mode' | 'request_type'
> & Partial<Pick<UsageLog, 'first_token_ms'>>, excludeFirstTokenTime = false): number | null => {
  const { output_tokens: outputTokens, duration_ms: durationMs } = row
  const waitMs = excludeFirstTokenTime ? row.first_token_ms ?? 0 : 0
  if (row.image_count > 0 || row.image_output_tokens > 0
    || row.billing_mode === BILLING_MODE_IMAGE || row.billing_mode === BILLING_MODE_VIDEO
    || (row.request_type && !['sync', 'stream', 'ws_v2', 'cyber'].includes(row.request_type))
    || !Number.isFinite(outputTokens) || outputTokens < 2
    || !Number.isFinite(waitMs) || waitMs < 0
    || durationMs == null || !Number.isFinite(durationMs) || durationMs <= waitMs) {
    return null
  }
  const rate = outputTokens * 1000 / (durationMs - waitMs)
  return Number.isFinite(rate) ? rate : null
}

export function formatUsageOutputRate(rate: number | null): string {
  if (rate == null) return '-'
  return `${rate.toFixed(1)} tok/s`
}
