export interface Change {
  id: number
  observed_at: string
  kind: 'check' | 'schedule'
  result: string
  previous: string | null
  source: string
  recovered_at: string | null
  merchant_id: number | null
  order_id: number | null
  shop: string | null
}

export interface HistoryAccount {
  id: number
  name: string
  removed_at: string | null
  schedulable: boolean
  disable_reason: string | null
  events: Change[]
  last_check: Pick<Change, 'id' | 'observed_at' | 'source' | 'result'> | null
}

export interface History {
  from: string
  until: string
  historical: boolean
  checked: number
  uncertain: number
  accounts: HistoryAccount[]
}

export function elapsed(start: string, end: string) {
  const seconds = Math.max(0, Math.floor((Date.parse(end) - Date.parse(start)) / 1000))
  if (seconds < 60) return seconds ? seconds + ' 秒' : '不足 1 秒'
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return minutes + ' 分钟'
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return hours + ' 小时' + (minutes % 60 ? ' ' + minutes % 60 + ' 分钟' : '')
  return Math.floor(hours / 24) + ' 天' + (hours % 24 ? ' ' + hours % 24 + ' 小时' : '')
}

export function automaticPause(event: Change) {
  return event.kind === 'schedule' && event.previous === 'enabled' && event.result === 'degraded' &&
    (event.source === 'automatic_check' || event.source === 'manual_check')
}

export function actionLabel(event: Change) {
  if (automaticPause(event)) return '自动暂停调度'
  if (event.result === 'enabled') return event.source === 'manual_check' ? '复测后自动启用调度' : '重新启用调度'
  if (event.result === 'degraded') return event.previous === 'manual' ? '手动暂停转为降智暂停' : '降智暂停'
  return '暂停调度'
}

export function verdictLabel(event: Change) {
  if (event.result === 'healthy') return '复测恢复正常'
  if (event.recovered_at) return '再次降智'
  return event.previous ? '转为降智' : '首次检测即降智'
}

export function sourceLabel(event: Pick<Change, 'source'>) {
  return event.source === 'automatic_check' ? '自动检测' : event.source === 'manual_check' ? '手动检测' : ''
}

function last<T>(values: T[]) {
  return values[values.length - 1] as T | undefined
}

export function accountChange(account: HistoryAccount, history: History) {
  const from = Date.parse(history.from)
  const inRange = account.events.filter(e => Date.parse(e.observed_at) >= from)
  const checks = account.events.filter(e => e.kind === 'check')
  const latest = last(checks)
  const schedule = last(account.events.filter(e => e.kind === 'schedule'))
  const relapse = last(inRange.filter(e => e.kind === 'check' && e.result === 'degraded' && e.recovered_at))
  const paused = last(inRange.filter(automaticPause))
  const removed = !!account.removed_at && Date.parse(account.removed_at) < Date.parse(history.until)
  const unsure = account.last_check?.result === 'inconclusive'
  const degraded = !removed && !unsure && latest?.result === 'degraded'
  const recovered = !removed && !unsure && latest?.result === 'healthy'
  const status = removed ? '已移除' : unsure ? '复测待确认' : !latest ? '无检测结论'
    : recovered ? '已恢复' : latest.recovered_at ? '再次降智' : '降智'
  const scheduling = removed ? '已移除' : history.historical ? (schedule ? actionLabel(schedule) : '—')
    : account.schedulable ? '调度已启用'
      : account.disable_reason === 'degraded'
        ? (schedule && automaticPause(schedule) ? '自动暂停调度' : '降智暂停')
        : account.disable_reason === 'manual' ? '手动暂停' : '调度已暂停'
  const latestBad = last(checks.filter(e => e.result === 'degraded'))
  return {
    account, latest, latestBad, schedule, paused, relapse, status, scheduling, removed, unsure, degraded, recovered,
    events: [...account.events].reverse(),
    changedAt: Date.parse(last(account.events)?.observed_at || history.from),
    source: latestBad ?? latest ?? schedule
  }
}

export type AccountChange = ReturnType<typeof accountChange>
export type RecordFilter = 'all' | 'degraded' | 'paused' | 'recovered' | 'relapse'

export function accountRows(history: History) {
  return history.accounts.map(account => accountChange(account, history))
    .sort((a, b) => Number(b.degraded) - Number(a.degraded) || b.changedAt - a.changedAt || a.account.id - b.account.id)
}
