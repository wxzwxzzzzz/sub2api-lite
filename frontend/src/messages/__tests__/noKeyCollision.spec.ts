import { describe, expect, it } from 'vitest'

import adminAccounts from '../admin/accounts'
import adminOps from '../admin/ops'
import adminOverview from '../admin/overview'
import adminResources from '../admin/resources'
import adminSettings from '../admin/settings'
import common from '../common'
import dashboard from '../dashboard'
import misc from '../misc'

// 同名键在对象展开时会被覆盖，检查根目录和管理页的文案模块。
type Modules = Record<string, Record<string, unknown>>

function collisions(modules: Modules): string[] {
  const seen = new Map<string, string>()
  const out: string[] = []
  for (const [name, mod] of Object.entries(modules)) {
    for (const key of Object.keys(mod)) {
      const prev = seen.get(key)
      if (prev) {
        out.push(`"${key}" in both ${prev} and ${name}`)
      } else {
        seen.set(key, name)
      }
    }
  }
  return out
}

const roots = { common, dashboard, misc }
const admins = { adminOverview, adminAccounts, adminResources, adminOps, adminSettings }

describe('message modules', () => {
  it('root modules have no overlapping top-level keys', () => {
    expect(collisions(roots)).toEqual([])
  })

  it('root modules do not shadow the explicit "admin" namespace', () => {
    for (const [name, mod] of Object.entries(roots)) {
      expect(Object.keys(mod), `module ${name} must not define "admin"`).not.toContain('admin')
    }
  })

  it('admin modules have no overlapping top-level keys', () => {
    expect(collisions(admins)).toEqual([])
  })
})
