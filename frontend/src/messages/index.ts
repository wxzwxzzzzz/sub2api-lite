import { englishMessages } from './locale'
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

function lookup(catalog: unknown, key: string) {
  let value = catalog
  for (const part of key.split('.')) {
    if (!value || typeof value !== 'object' || !Object.prototype.hasOwnProperty.call(value, part)) return
    value = (value as Record<string, unknown>)[part]
  }
  if (typeof value === 'string' && value.trim()) return value
}

// Keep the bundled Chinese message when an English entry is unavailable.
export function t(key: string, params?: Record<string, unknown> | string): string {
  const en = englishMessages.value
  const value = (en && lookup(en, key)) ?? lookup(messages, key)
  if (value === undefined) return typeof params === 'string' ? params : key
  if (!params || typeof params === 'string') return value
  return value.replace(/\{(\w+)\}/g, (_, name: string) => String(params[name] ?? ''))
}
