import type { AccountForecast } from '@/api/poolScheduling'
import type { Account } from '@/types'

export type AccountForecastRead =
  | { kind: 'loading' | 'unavailable' | 'missing' }
  | { kind: 'ready'; item: AccountForecast; receivedAt: number }

const weekMinutes = 7 * 24 * 60
const weekMs = weekMinutes * 60_000
// A screen left open must not present an old read indefinitely. This expires
// the display only; it never refreshes a quota reading or starts a request.
const maxDisplayAgeMs = 2 * 60 * 60_000

export function supportsWeeklyForecast(account: Pick<Account, 'platform' | 'type' | 'parent_account_id' | 'extra'>) {
  const window = account.extra?.codex_7d_window_minutes
  return account.platform === 'openai' && account.type === 'oauth' && !account.parent_account_id &&
    (window == null || String(window) === '' || String(window) === String(weekMinutes))
}

// The upstream account ID also marks identity changes in the forecast's
// sample history. Compare only the sanitized identity metadata already on
// this page, never auth secrets, usage timestamps or frequently updated fields.
export function accountForecastIdentity(account: Account): string {
  if (account.platform !== 'openai' || account.type !== 'oauth') return ''
  return JSON.stringify([account.created_at,
    ...['chatgpt_account_id', 'chatgpt_user_id', 'organization_id'].map(key => {
      const value = account.credentials?.[key]
      return typeof value === 'string' ? value : ''
    })])
}

export function forecastNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
}

export function forecastTimestamp(value: unknown) {
  // Go emits RFC3339 (possibly with nanoseconds). An unzoned value would
  // otherwise be interpreted in the viewer's local time.
  return typeof value === 'string' && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/.test(value)
    ? Date.parse(value) : NaN
}

export type ForecastDisplay =
  | { state: 'unsupported' | 'loading' | 'unavailable' | 'missing' | 'insufficient' | 'stale' | 'exhausted' | 'sufficient' | 'noEstimate' }
  | { state: 'expected'; at: string }

export function forecastDisplay(supported: boolean, read: AccountForecastRead | undefined, now: number): ForecastDisplay {
  if (!supported) return { state: 'unsupported' }
  if (!read || read.kind === 'missing') return { state: 'missing' }
  if (read.kind !== 'ready') return { state: read.kind }

  const item = read.item
  const used = item.week_used_pct
  const reset = forecastTimestamp(item.reset_at)
  if (now - read.receivedAt >= maxDisplayAgeMs) return { state: 'stale' }
  if (used == null && item.reset_at == null && item.exhaust_at == null) {
    // A history count without a usable current weekly window is not an
    // estimate (the shared engine rejects stale or uncorroborated readings).
    return { state: (item.samples ?? 0) > 0 ? 'stale' : 'insufficient' }
  }
  if (!forecastNumber(used) || used > 100 || !Number.isFinite(reset) || reset <= now) return { state: 'stale' }
  if (used === 100) return { state: 'exhausted' }

  if (item.exhaust_at != null) {
    const exhaust = forecastTimestamp(item.exhaust_at)
    return exhaust > now && exhaust < reset ? { state: 'expected', at: item.exhaust_at } : { state: 'stale' }
  }

  const projected = item.projected_week_pct
  if (!forecastNumber(projected) || !forecastNumber(item.projected_month_pct)) return { state: 'insufficient' }
  // A missing timestamp can also mean the engine declined to report a
  // crossing already in the past. Only label "enough" when the returned
  // full seven-day forecast fits the remaining capacity for the entire
  // interval that includes this reset. Never extrapolate a time client-side.
  if (reset - now <= weekMs && projected < 100 - used) return { state: 'sufficient' }
  return { state: 'noEstimate' }
}
