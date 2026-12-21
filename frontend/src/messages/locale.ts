import { computed, shallowRef } from 'vue'

export const availableLocales = [
  { code: 'en', name: 'English', flag: '🇺🇸' },
  { code: 'zh', name: '中文', flag: '🇨🇳' }
] as const
export type Locale = typeof availableLocales[number]['code']
const preference = 'sub2api_locale'

// Load the local English catalog only for an English console.
const english = shallowRef<typeof import('./en').default>()
export const englishMessages = computed(() => english.value)
export const locale = computed<Locale>(() => english.value ? 'en' : 'zh')
export const zh = computed(() => locale.value === 'zh')
export const languageTag = computed(() => zh.value ? 'zh-CN' : 'en-US')

function preferredLocale(): Locale {
  try {
    const saved = localStorage.getItem(preference)
    if (saved === 'zh' || saved === 'en') return saved
  } catch {
    // Storage may be unavailable in a private browsing context.
  }
  return navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en'
}

export async function initLocale() {
  if (preferredLocale() === 'en') {
    try {
      english.value = (await import('./en')).default
    } catch {
      // The main bundle carries the full Chinese catalog even if an asset fails.
      english.value = undefined
    }
  } else {
    english.value = undefined
  }
  document.documentElement.lang = locale.value
}

export function setLocale(code: Locale) {
  if (code === locale.value) return
  localStorage.setItem(preference, code)
  // Re-fetch localized group names and recreate labels captured during setup.
  window.location.reload()
}
