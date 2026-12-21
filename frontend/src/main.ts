import './installation'
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import { useAppStore } from '@/stores/app'
import { updateFavicon } from '@/utils/branding'
import { isIOSDevice } from '@/utils/device'
import { flushObservations } from './api/clientObservations'
import { siteConsole } from './api/url'
import { haveOwnerAccess, watchConsole } from './siteOwner'
import { initLocale, zh } from './messages/locale'
import './style.css'

function initIOSViewportZoomFix() {
  // iOS Safari 在输入框字号小于 16px 时聚焦会自动放大页面，且失焦后不会恢复。
  // 限制 maximum-scale 可阻止该行为；iOS 10+ 用户仍可双指手动缩放，不影响可访问性。
  // 仅在 iOS 设备上注入，避免影响 Android Chrome 的手动缩放能力。
  if (!isIOSDevice()) return

  const viewport = document.querySelector('meta[name="viewport"]')
  if (!viewport) return

  const content = viewport.getAttribute('content') || ''
  if (/maximum-scale/i.test(content)) return
  viewport.setAttribute('content', `${content}, maximum-scale=1.0`)
}

function initThemeClass() {
  const savedTheme = localStorage.getItem('theme')
  const shouldUseDark =
    savedTheme === 'dark' ||
    (!savedTheme && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', shouldUseDark)
}

async function bootstrap() {
  if (siteConsole) {
    if (!await haveOwnerAccess().catch(() => false)) {
      const { default: SiteLogin } = await import('./SiteLogin.vue')
      document.title = '号池管理登录 · Sub2API Lite'
      createApp(SiteLogin).mount('#app')
      return
    }
    watchConsole()
  } else {
    // Only the standalone console owns these legacy storage keys.
    for (const key of ['auth_token', 'auth_user', 'refresh_token', 'token_expires_at', 'pending_auth_session',
      'lite.pay.operator', 'lite.pay.project', 'lite.pay.payer']) {
      localStorage.removeItem(key)
    }
    sessionStorage.removeItem('auth_expired')
  }
  // Apply theme class globally before app mount to keep all routes consistent.
  initThemeClass()
  await initLocale()
  initIOSViewportZoomFix()

  const app = createApp(App)
  const pinia = createPinia()
  app.use(pinia)

  // Initialize settings from injected config BEFORE mounting (prevents flash)
  // This must happen after pinia is installed but before router
  const appStore = useAppStore()
  appStore.initFromInjectedConfig()

  // Set document title immediately after config is loaded
  if (appStore.siteName && appStore.siteName !== 'Sub2API') {
    document.title = `${appStore.siteName} - AI API ${zh.value ? '网关' : 'Gateway'}`
  }
  updateFavicon(appStore.siteLogo)

  app.use(router)

  // 等待路由器完成初始导航后再挂载，避免竞态条件导致的空白渲染
  await router.isReady()
  app.mount('#app')
  window.addEventListener('online', flushObservations)
  flushObservations()
}

bootstrap()
