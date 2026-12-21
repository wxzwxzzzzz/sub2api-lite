import type { CacheCreationCoverage, UsageLog } from '@/types'

export function cacheCreationValue(log: Pick<UsageLog, 'cache_creation_tokens' | 'cache_creation_reported'>) {
  if (log.cache_creation_tokens > 0 || log.cache_creation_reported) return log.cache_creation_tokens
  return log.cache_creation_reported === false ? '未上报' : '未知'
}

export function cacheCreationSummary(amount: string, requests: number, coverage: CacheCreationCoverage) {
  const missing = coverage.cache_creation_unreported_requests ?? 0
  const unknown = coverage.cache_creation_unknown_requests ?? 0
  const reported = requests - missing - unknown
  if (!requests) return { label: '—' }
  if (!missing && !unknown) return { label: amount }

  const label = reported > 0 ? amount + '（部分上报）' : unknown ? '未知' : '未上报'
  const details = [
    reported && reported.toLocaleString('zh-CN') + ' 次已上报',
    missing && missing.toLocaleString('zh-CN') + ' 次未上报缓存创建量',
    unknown && unknown.toLocaleString('zh-CN') + ' 次历史记录无法区分未上报和 0'
  ]
  return { label, title: details.filter(Boolean).join('，') }
}
