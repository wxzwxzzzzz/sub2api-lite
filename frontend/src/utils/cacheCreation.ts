import { languageTag, zh } from '@/messages/locale'
import type { CacheCreationCoverage, UsageLog } from '@/types'

function unavailable(unknown: boolean) {
  if (zh.value) return unknown ? '未知' : '未上报'
  return unknown ? 'Unknown' : 'Not reported'
}

export function cacheCreationValue(log: Pick<UsageLog, 'cache_creation_tokens' | 'cache_creation_reported'>) {
  if (log.cache_creation_tokens > 0 || log.cache_creation_reported) return log.cache_creation_tokens
  return unavailable(log.cache_creation_reported !== false)
}

export function cacheCreationSummary(amount: string, requests: number, coverage: CacheCreationCoverage) {
  const missing = coverage.cache_creation_unreported_requests ?? 0
  const unknown = coverage.cache_creation_unknown_requests ?? 0
  const reported = requests - missing - unknown
  if (!requests) return { label: '—' }
  if (!missing && !unknown) return { label: amount }

  const label = reported > 0
    ? amount + (zh.value ? '（部分上报）' : ' (partially reported)')
    : unavailable(unknown > 0)
  const details = [
    reported && reported.toLocaleString(languageTag.value) + (zh.value ? ' 次已上报' : ' reported'),
    missing && missing.toLocaleString(languageTag.value) + (zh.value ? ' 次未上报缓存创建量' : ' missing cache creation counts'),
    unknown && unknown.toLocaleString(languageTag.value) + (zh.value ? ' 次历史记录无法区分未上报和 0' : ' historical records with an unknown reporting status')
  ]
  return { label, title: details.filter(Boolean).join(zh.value ? '，' : ', ') }
}
