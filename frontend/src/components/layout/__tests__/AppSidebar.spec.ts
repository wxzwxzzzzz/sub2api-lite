import { createPinia } from 'pinia'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import AppSidebar from '../AppSidebar.vue'
import { useLoginHandoffs } from '@/stores/loginHandoffs'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('vue-router', () => ({ useRoute: () => ({ path: '/' }) }))
const app = vi.hoisted(() => ({ sidebarCollapsed: false, mobileOpen: false, siteVersion: '' }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))

function mountSidebar(version = '', collapsed = false) {
  app.siteVersion = version
  app.sidebarCollapsed = collapsed
  return mount(AppSidebar, { global: {
    plugins: [createPinia()],
    stubs: { Icon: true, RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } }
  } })
}

describe('personal navigation', () => {
  it('shows the running version under the brand and keeps one prefix in the collapsed sidebar', () => {
    expect(mountSidebar('1.2.3').get('.sidebar-brand-title + .sidebar-version').text()).toBe('v1.2.3')
    expect(mountSidebar('v2.4.0', true).get('.sidebar-header-collapsed .sidebar-version').text()).toBe('v2.4.0')
    expect(mountSidebar().find('.sidebar-version').exists()).toBe(false)
  })

  it('leads with home and shows pending verification on the login link', async () => {
    const view = mountSidebar()
    const links = view.findAll('nav a')
    expect(view.findAll('nav > a')).toHaveLength(11)
    expect(links.map(link => link.attributes('href'))).toEqual([
      '/', '/admin/accounts', '/admin/channels', '/admin/proxies', '/admin/procurement', '/admin/auto-login', '/usage', '/degradation', '/operations',
      '/admin/ops', '/admin/settings'
    ])
    expect(links[0].text()).toContain('主页')
    expect(links[2].text()).toContain('渠道管理')
    expect(links[3].text()).toContain('代理管理')
    expect(links[4].text()).toContain('采购管理')
    expect(links[6].text()).toContain('使用记录')
    expect(links[0].classes()).toContain('sidebar-link-active')
    const handoffs = useLoginHandoffs()
    handoffs.pending = [{ id: 1 } as never, { id: 2 } as never]
    await view.vm.$nextTick()
    expect(links[5].attributes('aria-label')).toContain('2 个账号等待验证')
    expect(links[5].text()).toContain('2')
  })
})
