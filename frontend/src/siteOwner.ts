import { buildApiUrl, consoleBase } from './api/url'

const ticket = buildApiUrl('/console-session')
export const loginPath = `${consoleBase}login`
let expiryTimer: number | undefined
let signingOut = false
let renewal: Promise<boolean> | undefined

type LoginData = {
  access_token?: string
  access_expires_at?: number
  require_verification?: boolean
  flow_token?: string
  methods?: { method: string; available: boolean }[]
  user?: { id: number; role: number; status: number }
}

type LoginEndpoint = '/api/user/login' | '/api/user/login/2fa' | '/api/user/auth/refresh'

const sameOrigin: RequestInit = { credentials: 'same-origin', cache: 'no-store', redirect: 'error' }

export async function submitLogin(endpoint: LoginEndpoint, payload?: object): Promise<LoginData> {
  const response = await fetch(endpoint, {
    ...sameOrigin,
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    signal: AbortSignal.timeout(16000),
    body: payload ? JSON.stringify(payload) : undefined
  })
  if (response.status === 429) throw new Error('请求太频繁，请稍后再试。')
  if (response.status >= 500) throw new Error('登录服务暂时不可用，请稍后重试。')
  const data = await response.json()
  if (!response.ok || !data.success || !data.data) {
    throw new Error(endpoint.endsWith('2fa') ? '验证码无效或已过期。' : '登录未成功，请检查账号和密码。')
  }
  return data.data
}

export async function enterConsole(data: LoginData) {
  if (data.user?.id !== 1 || data.user.role !== 100 || data.user.status !== 1) {
    throw new Error('此账号没有号池管理权限，请使用站长账号。')
  }
  if (!data.access_token || !data.access_expires_at || signingOut) throw new Error('登录已失效，请重新登录。')
  const response = await fetch(ticket, {
    ...sameOrigin,
    method: 'POST',
    headers: { Authorization: `Bearer ${data.access_token}` },
    signal: AbortSignal.timeout(9000)
  })
  if (response.status !== 204) {
    throw new Error(response.status === 403 ? '此账号没有号池管理权限。' : '站长身份核验失败，请重新登录。')
  }
  scheduleRefresh(Math.max(30000, data.access_expires_at * 1000 - Date.now() - 60000))
}

async function renewSession() {
  if (signingOut) return
  await enterConsole(await submitLogin('/api/user/auth/refresh'))
}

// Share New API's lock while rotating its HttpOnly refresh cookie across tabs.
function scheduleRefresh(delay: number) {
  window.clearTimeout(expiryTimer)
  if (signingOut) return
  expiryTimer = window.setTimeout(async () => {
    const refresh = navigator.locks
      ? navigator.locks.request('new-api:auth-refresh', renewSession)
      : renewSession()
    renewal = refresh.then(() => true, () => false)
    const ok = await renewal
    renewal = undefined
    if (!ok && !signingOut) location.replace(loginPath)
  }, delay)
}

export async function haveOwnerAccess() {
  if (location.pathname === loginPath) return false
  const existing = await fetch(ticket, { ...sameOrigin, signal: AbortSignal.timeout(7000) })
  if (existing.status !== 204) return false
  scheduleRefresh(60000)
  return true
}

export async function leaveConsole() {
  if (signingOut) return
  signingOut = true
  window.clearTimeout(expiryTimer)
  try {
    if (renewal) await renewal
    const result = await fetch(ticket, { ...sameOrigin, method: 'DELETE', signal: AbortSignal.timeout(8000) })
    if (result.status !== 204) throw new Error('logout')
    if ('BroadcastChannel' in window) {
      const bus = new BroadcastChannel('guts-lite-logout')
      bus.postMessage('logout')
      bus.close()
    }
    location.replace(loginPath)
  } catch {
    signingOut = false
    window.alert('退出未完成，请检查网络后重试。')
  }
}

export function watchConsole() {
  window.addEventListener('pageshow', event => {
    if (event.persisted) location.reload()
  })
  if ('BroadcastChannel' in window) {
    new BroadcastChannel('guts-lite-logout').onmessage = () => location.replace(loginPath)
    new BroadcastChannel('new-api:auth-session').onmessage = event => {
      if (event.data?.kind === 'signed_out' || event.data?.kind === 'authenticated') void leaveConsole()
    }
  }
}
