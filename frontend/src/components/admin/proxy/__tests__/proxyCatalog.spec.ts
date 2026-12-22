import { describe, expect, it } from 'vitest'
import type { LiteProxyNode } from '@/api/liteProxies'
import { exportProxyCatalog, normalizeHost, parseProxyImport, proxyAddress, validAuth } from '../proxyCatalog'

const saved: LiteProxyNode = { id: 10, name: 'Office', protocol: 'socks5', host: 'gateway.example.com', port: 1080, status: 'active', account_count: 1, revision: 4, has_auth: false }

describe('Lite proxy imports and safe exports', () => {
  it('accepts explicit default ports, IPv6, encoded credentials and the legacy JSON format', () => {
    const batch = parseProxyImport('HTTP://example.com:80\nhttps://a%40b:p%2Fq@[2001:db8::1]:443\n203.0.113.1:3128', [])
    expect(batch.error).toBe('')
    expect(batch.items).toHaveLength(3)
    expect(batch.items[1].input).toMatchObject({ protocol: 'https', host: '2001:db8::1', username: 'a@b', password: 'p/q', port: 443 })
    expect(proxyAddress(batch.items[1].input)).toBe('[2001:db8::1]:443')
    expect(batch.items[1].input.name).not.toContain('p/q')
    expect(parseProxyImport('[2001:db8::2]:9000', []).items[0].input.host).toBe('2001:db8::2')
    const legacy = { proxies: [{ name: 'legacy', host: 'server.example', port: 1234, protocol: 'socks5h', username: 'name', password: 'pass', status: 'inactive', proxy_key: 'private' }] }
    const entry = parseProxyImport(JSON.stringify(legacy), []).items[0].input
    expect(entry.status).toBe('inactive')
    expect(entry).not.toHaveProperty('proxy_key')
  })

  it('round-trips explicit WS limits, rejects malformed limits and leaves legacy rows unset', () => {
    for (const limit of [0, 1, 1000]) {
      const data = exportProxyCatalog([{ ...saved, max_ws_connections: limit }])
      expect(parseProxyImport(data, []).items[0].input.max_ws_connections).toBe(limit)
    }
    for (const limit of [-1, 1001, 0.5, null, '5']) {
      expect(parseProxyImport(JSON.stringify([{ ...saved, max_ws_connections: limit }]), []).invalid).toEqual([1])
    }
    expect(parseProxyImport(exportProxyCatalog([saved]), []).items[0].input).not.toHaveProperty('max_ws_connections')
  })

  it('skips duplicate nodes and names but preserves distinct accounts at one address', () => {
    const batch = parseProxyImport('http://user:a@one.test:88\nhttp://user:a@one.test:88\nhttp://another:b@one.test:88\nsocks5://GATEWAY.example.com:1080', [saved])
    expect(batch.duplicate).toEqual([2,4])
    expect(batch.items.map(r => r.input.name)).toEqual(['http://one.test:88', 'http://one.test:88 #3'])
    expect(parseProxyImport(JSON.stringify([{...saved, name:'OFFICE', port: 1082}]), [saved]).duplicate).toEqual([1])
  })

  it('rejects invalid hosts, ports, arbitrary URLs and malformed authentication', () => {
    const bad = ['ftp://bad:90', 'foo:0', 'foo:65536', 'http://abc:90/path', 'http://user@host:80', 'http://u:bad%3@host:80',
      'http://user:bad%0a@host:80', 'http://bad host:80', '999.0.0.1:123', 'http://a:b@h:8080?url=x', 'a:abc', 'a:1#q']
    const parsed = parseProxyImport(bad.join('\n'), [])
    expect(parsed.invalid).toHaveLength(bad.length)
    expect(parsed.items).toHaveLength(0)
    expect(normalizeHost('[::1]:3128')).toBe('')
    expect(validAuth('alice', '')).toBe(false)
    expect(validAuth('bob', '测'.repeat(34))).toBe(false)
    expect(parseProxyImport('foo:1\n'.repeat(201), []).error).toBe('size')
    expect(parseProxyImport('{broken', []).error).toBe('json')
  })

  it('does not export credentials, foreign fields or bindings or silently drop authentication on re-import', () => {
    const node = { ...saved, has_auth: true, username: 'sensitive-user', password: 'private-password', origin: 'private' }
    const data = exportProxyCatalog([node])
    expect(data).not.toMatch(/password|username|sensitive|private|revision|account_count/)
    expect(parseProxyImport(data, []).invalid).toEqual([1])
    expect(parseProxyImport(exportProxyCatalog([saved]), []).items).toHaveLength(1)
  })
})
