import { afterEach, describe, expect, it, vi } from 'vitest'
import { messages, t } from '..'
import english from '../en'
import { initLocale, languageTag, locale, setLocale } from '../locale'
import { cacheCreationSummary, cacheCreationValue } from '@/utils/cacheCreation'

function catalog(value: object, prefix = ''): Record<string, string[]> {
  const entries: Record<string, string[]> = {}
  for (const [part, child] of Object.entries(value)) {
    const key = prefix + part
    if (typeof child === 'string') {
      expect(child.trim(), key).not.toBe('')
      expect(child.replace(/\{\w+\}/g, ''), key).not.toMatch(/[{}]/)
      entries[key] = [...new Set(child.match(/\{\w+\}/g))].sort()
    } else {
      Object.assign(entries, catalog(child, key + '.'))
    }
  }
  return entries
}

describe('Lite console language', () => {
  afterEach(async () => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    localStorage.setItem('sub2api_locale', 'zh')
    await initLocale()
    localStorage.removeItem('sub2api_locale')
  })

  it('keeps the legacy English catalog aligned with Chinese keys and named arguments', () => {
    expect(catalog(english)).toEqual(catalog(messages))
  })

  it('prefers a saved language to the browser and keeps interpolated text literal', async () => {
    vi.spyOn(navigator, 'language', 'get').mockReturnValue('zh-TW')
    localStorage.setItem('sub2api_locale', 'en')
    await initLocale()
    expect(document.documentElement.lang).toBe('en')
    expect(languageTag.value).toBe('en-US')
    expect(t('admin.accounts.liteProxy.direct')).toBe('Direct connection')
    expect(t('admin.accounts.schedule.action')).toBe('Hours')
    expect(t('admin.accounts.dataImportResultSummary', {
      account_created: 1, account_skipped: 2, account_failed: 0
    })).toContain('skipped 2')
    expect(t('common.daysRemaining', { days: '{days}' })).toBe('{days} days left')
  })

  it('uses the browser for an invalid preference and falls back to Chinese for a missing translation', async () => {
    localStorage.setItem('sub2api_locale', 'invalid')
    vi.spyOn(navigator, 'language', 'get').mockReturnValue('en-GB')
    await initLocale()
    expect(locale.value).toBe('en')
    const save = english.common.save
    try {
      Reflect.deleteProperty(english.common, 'save')
      expect(t('common.save')).toBe('保存')
      english.common.save = ' '
      expect(t('common.save')).toBe('保存')
    } finally {
      english.common.save = save
    }
    expect(t('common.constructor', 'fallback')).toBe('fallback')
    expect(t('unknown.reason', 'server text')).toBe('server text')
  })

  it('reloads once for a changed preference and retains other settings', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { ...window.location, reload })
    localStorage.setItem('sub2api_locale', 'zh')
    localStorage.setItem('lite.usage.tpsExcludeFirstToken', 'false')
    await initLocale()
    setLocale('zh')
    expect(reload).not.toHaveBeenCalled()
    setLocale('en')
    expect(localStorage.getItem('sub2api_locale')).toBe('en')
    expect(reload).toHaveBeenCalledOnce()
    expect(localStorage.getItem('lite.usage.tpsExcludeFirstToken')).toBe('false')
    localStorage.removeItem('lite.usage.tpsExcludeFirstToken')
  })

  it('keeps unknown, unreported and zero cache creation distinct in English', async () => {
    localStorage.setItem('sub2api_locale', 'en')
    await initLocale()
    expect(cacheCreationValue({cache_creation_tokens: 0})).toBe('Unknown')
    expect(cacheCreationValue({cache_creation_tokens: 0, cache_creation_reported: false})).toBe('Not reported')
    expect(cacheCreationValue({cache_creation_tokens: 0, cache_creation_reported: true})).toBe(0)
    expect(cacheCreationSummary('321', 5, {
      cache_creation_unreported_requests: 1, cache_creation_unknown_requests: 2
    }).label).toBe('321 (partially reported)')
  })
})
