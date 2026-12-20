import { describe, expect, it } from 'vitest'

import { messages } from '..'

describe('usage service tier messages', () => {
  it('contains Chinese labels for service tier tooltip', () => {
    expect(messages.usage.serviceTier).toBe('服务档位')
    expect(messages.usage.serviceTierPriority).toBe('Fast')
    expect(messages.usage.serviceTierUltrafast).toBe('Ultrafast')
    expect(messages.usage.serviceTierFlex).toBe('Flex')
    expect(messages.usage.serviceTierStandard).toBe('Standard')
  })
})
