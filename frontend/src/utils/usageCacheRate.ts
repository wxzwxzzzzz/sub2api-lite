import type { UsageLog } from '@/types'

// 入库时已将未缓存输入、缓存读取和写入分开，写入时长明细属于写入总量。
export function promptCacheRate(input: number, read: number, write: number): number | null {
  if (![input, read, write].every(value => Number.isFinite(value) && value >= 0)) return null
  const total = input + read + write
  return total > 0 && Number.isFinite(total) ? read / total : null
}

type PromptTokens = Partial<Pick<UsageLog, 'input_tokens' | 'cache_read_tokens' | 'cache_creation_tokens'>>

export function formatUsageCacheRate(row: PromptTokens): string | null {
  const rate = promptCacheRate(row.input_tokens ?? 0, row.cache_read_tokens ?? 0, row.cache_creation_tokens ?? 0)
  if (rate == null) return null
  if (rate === 0) return '0%'
  const percent = Math.round(rate * 1000) / 10
  if (percent === 0) return '<0.1%'
  if (percent === 100) return '100%'
  return `${percent.toFixed(1)}%`
}
