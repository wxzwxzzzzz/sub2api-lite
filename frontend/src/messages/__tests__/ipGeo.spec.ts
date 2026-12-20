import { describe, expect, it } from 'vitest'

import { messages } from '..'

describe('usage ipGeo messages', () => {
  it('contains Chinese labels for IP geolocation UI', () => {
    expect(messages.usage.ipGeo.fetch).toBe('获取地区')
    expect(messages.usage.ipGeo.fetching).toBe('获取中...')
    expect(messages.usage.ipGeo.failed).toBe('获取失败')
    expect(messages.usage.ipGeo.private).toBe('内网地址')
    expect(messages.usage.ipGeo.batchFetch).toBe('批量获取地区')
    expect(messages.usage.ipGeo.pending).toBe('{count} 个 IP 待获取地区')
  })
})
