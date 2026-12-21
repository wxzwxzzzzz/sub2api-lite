import { describe, expect, it } from 'vitest'

import { messages } from '..'

describe('OpenAI WS mode descriptions', () => {
  it('documents the global v2 router requirement for account WS modes', () => {
    expect(messages.admin.accounts.openai.wsModeDesc).toContain('mode_router_v2_enabled=true')
  })
})
