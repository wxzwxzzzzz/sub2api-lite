import { calendarPresets, dateRange, rangeBounds, shortPresets } from '@/utils/dateRange'
import type { OpsBounds } from '@/api/admin/ops'

export interface OpsPeriod {
  timeRange: string
  customPreset?: string
  customStartTime?: string
  customEndTime?: string
}

export function readOpsPeriod(tr: string, preset: string, from: string, to: string): OpsPeriod {
  if (tr === 'custom') {
    if (calendarPresets.includes(preset)) return { timeRange: tr, customPreset: preset }
    if (Date.parse(from) < Date.parse(to)) {
      return { timeRange: tr, customStartTime: from, customEndTime: to }
    }
  }
  return { timeRange: shortPresets.includes(tr) || tr === '24h' ? tr : '1h' }
}

// Keep one exclusive cutoff across charts, pagination, exports and drilldowns.
// Calendar ranges ending today cannot include the rest of the day in the divisor.
export function opsBounds(period: OpsPeriod, now = new Date()): OpsBounds {
  const preset = period.customPreset || (period.timeRange === '24h' ? 'last24Hours' : period.timeRange)
  const { from, to } = period.customStartTime && period.customEndTime
    ? { from: period.customStartTime, to: period.customEndTime }
    : rangeBounds(dateRange(preset, now), now)
  return {
    start_time: new Date(from).toISOString(),
    end_time: new Date(Math.min(Date.parse(to), now.getTime())).toISOString()
  }
}
