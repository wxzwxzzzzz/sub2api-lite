import { describe, expect, it } from 'vitest'

import { messages, t } from '..'

function flattenLeafKeys(value: unknown, prefix = ''): string[] {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return prefix ? [prefix] : []
  }

  return Object.entries(value as Record<string, unknown>).flatMap(([key, child]) => {
    const path = prefix ? `${prefix}.${key}` : key
    return flattenLeafKeys(child, path)
  })
}

function collectStaticSourceKeys(source: string): string[] {
  const keys = new Set<string>()

  // 动态拼接的键由相应的组件测试覆盖。
  const translationCalls = /\bt\s*\(\s*(['"])([^'"\r\n]+)\1/g
  for (const match of source.matchAll(translationCalls)) {
    const key = match[2]
    if (!key.endsWith('.')) {
      keys.add(key)
    }
  }

  const keyReferences = /(?:titleKey|descriptionKey)\s*[:=]\s*(['"])([^'"\r\n]+)\1/g
  for (const match of source.matchAll(keyReferences)) {
    keys.add(match[2])
  }

  return [...keys]
}

function sourceKeys(): string[] {
  const sourceFiles = import.meta.glob('../../**/*.{ts,vue}', {
    query: '?raw',
    import: 'default',
    eager: true
  }) as Record<string, string>

  return Object.entries(sourceFiles)
    .filter(([path]) => !path.includes('/__tests__/') && !/\.(spec|test)\.ts$/.test(path))
    .flatMap(([, source]) => collectStaticSourceKeys(source))
}

describe('Chinese messages', () => {
  const keys = new Set(flattenLeafKeys(messages))

  it('contains every statically referenced production key', () => {
    expect([...new Set(sourceKeys())].filter(key => !keys.has(key)).sort()).toEqual([])
  })

  it('uses non-empty strings and named placeholders', () => {
    for (const key of keys) {
      const value = t(key)
      expect(value, key).not.toBe(key)
      expect(value.trim(), key).not.toBe('')
      expect(value.replace(/\{\w+\}/g, ''), key).not.toMatch(/[{}]/)
    }
  })

  it('substitutes parameters once and preserves literal characters', () => {
    expect(t('usage.ipGeo.pending', { count: 0 })).toBe('0 个 IP 待获取地区')
    expect(t('admin.proxies.batchDeleteDone', { deleted: 2, skipped: '{deleted}' })).toBe('已删除 2 个代理，跳过 {deleted} 个')
    expect(t('admin.proxies.batchInputHint')).toContain('密码@')
    expect(t('admin.accounts.capacity.rpm.tieredStickyOnly', { buffer: 3 })).toContain(' | 缓冲区: 3')
  })

  it('returns the original key for missing messages and namespaces', () => {
    expect(t('unknown.reason', '原始错误')).toBe('原始错误')
    for (const key of ['admin.ops', 'unknown.reason', 'common.constructor', '__proto__']) {
      expect(t(key)).toBe(key)
    }
  })
})
