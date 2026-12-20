import common from './common'
import dashboard from './dashboard'
import admin from './admin'
import misc from './misc'

export const messages = {
  ...common,
  ...dashboard,
  admin,
  ...misc,
}

// 对于没有中文说明的错误码，保留接口返回的原文。
export function t(key: string, params?: Record<string, unknown> | string): string {
  const fallback = typeof params === 'string' ? params : key
  let value: unknown = messages
  for (const part of key.split('.')) {
    if (!value || typeof value !== 'object' || !Object.prototype.hasOwnProperty.call(value, part)) {
      return fallback
    }
    value = (value as Record<string, unknown>)[part]
  }
  if (typeof value !== 'string') return fallback
  if (!params || typeof params === 'string') return value
  return value.replace(/\{(\w+)\}/g, (_, name: string) => String(params[name] ?? ''))
}
