import type { Job } from '@/api/purchaseBook'
import type { AccountOverview, OverviewRows } from '@/api/admin/accountAudio'

export const overviewCategories = [
  ['', '全部'],
  ['available', '可用'],
  ['exhausted_5h', '5h 用尽'],
  ['exhausted_7d', '7d 用尽'],
  ['restricted', '其他受限'],
  ['paused', '暂停'],
  ['degraded', '降智'],
  ['abnormal', '异常'],
  ['verification', '需二验'],
  ['deleted', '已封禁'],
  ['unconfirmed', '待确认']
] as const

export function matchesCategory(row: AccountOverview, key: string) {
  if (key === 'exhausted_5h') return row.five_full
  if (key === 'exhausted_7d') return row.seven_full
  return !key || row.category === key
}

export function categoryCounts(rows: OverviewRows) {
  const entries = Object.values(rows)
  const counts: Record<string, number> = {}
  for (const [key] of overviewCategories) {
    counts[key] = entries.reduce((total, row) => matchesCategory(row, key) ? total + 1 : total, 0)
  }
  return counts
}

export function jobIssue(j: Job) {
  if (j.status === 'done') return ''
  if (j.reason === 'account_deleted' || j.reason === 'account_deactivated') return 'banned'
  const reason = j.verification_reason || j.reason
  if (j.status !== 'skipped' && (reason === 'email_verification_required' || reason === 'phone_verification_required')) return 'verification'
  return ''
}
