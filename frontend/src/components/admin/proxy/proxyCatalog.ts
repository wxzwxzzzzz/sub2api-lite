import type { LiteProxyInput, LiteProxyNode, LiteProxyProtocol } from '@/api/liteProxies'

export const protocols: LiteProxyProtocol[] = ['http', 'https', 'socks5', 'socks5h']
export const maxImportRows = 200
export const maxImportSize = 256 * 1024

export function proxyAddress({ host, port }: { host: string; port: number }) {
  return `${host.includes(':') ? `[${host}]` : host}:${port}`
}

export function validWsLimit(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 && value <= 1000
}

export function proxyConfig({ name, protocol, host, port, status, max_ws_connections }: LiteProxyNode): LiteProxyInput {
  const config: LiteProxyInput = { name, protocol, host, port, status }
  if (max_ws_connections != null) config.max_ws_connections = max_ws_connections
  return config
}

export function normalizeHost(input: string): string {
  const host = input.trim().toLowerCase()
  if (host.includes(':')) {
    const ip = host.replace(/^\[([^\]]+)\]$/, '$1')
    if (!/^[a-f0-9.:]+$/.test(ip)) return ''
    try {
      return new URL(`http://[${ip}]/`).hostname.slice(1, -1)
    } catch { return '' }
  }
  if (/^[0-9.]+$/.test(host)) {
    const octets = host.split('.')
    return octets.length === 4 && octets.every(s => /^(0|[1-9]\d{0,2})$/.test(s) && Number(s) <= 255) ? host : ''
  }
  if (host.length > 253) return ''
  return host.replace(/\.$/, '').split('.').every(label =>
    /^[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9_])?$/.test(label)) ? host : ''
}

export function validAuth(user: string, password: string) {
  if (!user && !password) return true
  const encoder = new TextEncoder()
  return Boolean(user && password && !user.includes(':') && !/\p{Cc}/u.test(user + password)
    && encoder.encode(user).length <= 100 && encoder.encode(password).length <= 100)
}

function parseLine(line: string) {
  const parts = /^(?:(https?|socks5h?):\/\/)?(?:([^:@/?#\s]+):([^@/?#\s]+)@)?(\[[a-f0-9:.]+\]|[a-z0-9_.-]+):(\d{1,5})$/i.exec(line)
  if (!parts) return null
  try {
    return { protocol: parts[1] || 'http', username: decodeURIComponent(parts[2] ?? ''),
      password: decodeURIComponent(parts[3] ?? ''), host: parts[4], port: Number(parts[5]) }
  } catch { return null }
}

function parseRecord(value: unknown): LiteProxyInput | null {
  if (!value || typeof value !== 'object') return null
  const v = value as Record<string, unknown>
  const protocol = String(v.protocol || '').toLowerCase() as LiteProxyProtocol
  const host = typeof v.host === 'string' && normalizeHost(v.host)
  const port = v.port
  const username = v.username ?? ''
  const password = v.password ?? ''
  if (!host || !protocols.includes(protocol) || typeof port !== 'number' || !Number.isInteger(port) || port < 1 || port > 65535) return null
  if (typeof username !== 'string' || typeof password !== 'string' || !validAuth(username, password)) return null
  // Never silently import a sanitized export as a usable unauthenticated node.
  if (v.has_auth && !username) return null
  const status = v.status ?? 'active'
  if (status !== 'active' && status !== 'inactive') return null
  const name = typeof v.name === 'string' && v.name.trim() || `${protocol}://${proxyAddress({ host, port })}`
  if (name.length > 100 || /\p{Cc}/u.test(name) || name.includes('@')) return null
  const input: LiteProxyInput = { protocol, host, port, status, name, ...(username ? { username, password } : {}) }
  if (v.max_ws_connections !== undefined) {
    if (!validWsLimit(v.max_ws_connections)) return null
    input.max_ws_connections = v.max_ws_connections
  }
  return input
}

export function parseProxyImport(raw: string, nodes: LiteProxyNode[]) {
  const items: { line: number; input: LiteProxyInput }[] = []
  const invalid: number[] = []
  const duplicate: number[] = []
  const result = { items, invalid, duplicate, error: '' as '' | 'size' | 'json' }
  if (raw.length > maxImportSize) return { ...result, error: 'size' as const }
  let rows: unknown[]
  const trimmed = raw.trimStart()
  const json = trimmed.startsWith('{') || (trimmed.startsWith('[') && !/^\[[\da-f:.]+\]:/i.test(trimmed))
  if (json) {
    try {
      const data = JSON.parse(raw)
      rows = Array.isArray(data) ? data : data?.proxies
      if (!Array.isArray(rows)) throw new Error()
    } catch { return { ...result, error: 'json' as const } }
  } else rows = raw.split(/\r?\n/)
  if (rows.length > maxImportRows + (rows[rows.length - 1] === '' ? 1 : 0)) return { ...result, error: 'size' as const }
  const names = new Set(nodes.map(n => n.name.toLowerCase()))
  const endpoints = new Set(nodes.filter(n => !n.has_auth).map(n => `${n.protocol}://${proxyAddress(n)}`))
  const identities = new Set<string>()
  rows.forEach((row, index) => {
    if (!json && !String(row).trim()) return
    const input = parseRecord(json ? row : parseLine(String(row).trim()))
    const line = index + 1
    if (!input) { invalid.push(line); return }
    const address = `${input.protocol}://${proxyAddress(input)}`
    const identity = JSON.stringify([address, input.username, input.password])
    // Some vendors reuse one endpoint with different account credentials.
    if (identities.has(identity) || (!input.username && endpoints.has(address))) { duplicate.push(line); return }
    if (names.has(input.name.toLowerCase())) {
      if (json || !input.username || nodes.some(n => n.name.toLowerCase() === input.name.toLowerCase())) {
        duplicate.push(line); return
      }
      input.name = `${input.name.slice(0, 94)} #${line}`
      if (names.has(input.name.toLowerCase())) { duplicate.push(line); return }
    }
    identities.add(identity)
    names.add(input.name.toLowerCase())
    items.push({ line, input })
  })
  return result
}

// Credentials and account metadata are intentionally absent from both export and copy.
export function exportProxyCatalog(nodes: LiteProxyNode[]) {
  return JSON.stringify({ type: 'lite-proxies', version: 1,
    proxies: nodes.map(n => ({ ...proxyConfig(n), has_auth: n.has_auth })) }, null, 2)
}
