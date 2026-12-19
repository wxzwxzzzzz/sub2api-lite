import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import type { Account } from '@/types'
import AdminReAuth from '../ReAuthAccountModal.vue'
import AccountReAuth from '@/components/account/ReAuthAccountModal.vue'
import AccountLoginDialog from '@/components/account/AccountLoginDialog.vue'

function oauthState() {
  return { authUrl: ref(''), sessionId: ref(''), loading: ref(false), error: ref(''), resetState: vi.fn() }
}
vi.mock('@/composables/useAccountOAuth', () => ({ useAccountOAuth: () => oauthState() }))
vi.mock('@/composables/useOpenAIOAuth', () => ({ useOpenAIOAuth: () => oauthState() }))
vi.mock('@/composables/useGeminiOAuth', () => ({ useGeminiOAuth: () => oauthState() }))
vi.mock('@/composables/useAntigravityOAuth', () => ({ useAntigravityOAuth: () => oauthState() }))
vi.mock('@/composables/useGrokOAuth', () => ({ useGrokOAuth: () => oauthState() }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

const account = { id: 7, name: '需二验账号', platform: 'openai', type: 'oauth' } as Account
const global = { stubs: {
  AccountLoginDialog: true,
  BaseDialog: { props: ['show'], template: '<section v-if="show"><slot/><slot name="footer"/></section>' },
  OAuthAuthorizationFlow: { template: '<div data-testid="manual-oauth"/>', methods: { reset() {} } },
  Icon: true
} }
enableAutoUnmount(afterEach)

describe.each([{ name: '管理员', component: AdminReAuth }, { name: '账号', component: AccountReAuth }])('$name重新登录入口', ({ component }) => {
  it('默认进入自动登录，成功后完成原入口的回调', async () => {
    const view = mount(component, { props: { show: true, account }, global })
    const dialog = view.getComponent(AccountLoginDialog)
    expect(dialog.props('account')).toEqual(account)
    dialog.vm.$emit('complete', account)
    await flushPromises()
    expect(view.emitted('reauthorized')).toHaveLength(1)
    expect(view.emitted('close')).toHaveLength(1)
  })

  it('可主动切换手动授权，重新打开时恢复自动登录', async () => {
    const view = mount(component, { props: { show: true, account }, global })
    view.getComponent(AccountLoginDialog).vm.$emit('manual')
    await flushPromises()
    expect(view.findComponent(AccountLoginDialog).exists()).toBe(false)
    expect(view.find('[data-testid="manual-oauth"]').exists()).toBe(true)
    await view.setProps({ show: false })
    await view.setProps({ show: true })
    expect(view.findComponent(AccountLoginDialog).exists()).toBe(true)
  })
})

it('从自动登录窗口切换手动授权时可直接打开授权页', () => {
  const view = mount(AdminReAuth, { props: { show: true, account, preferManual: true }, global })
  expect(view.findComponent(AccountLoginDialog).exists()).toBe(false)
  expect(view.find('[data-testid="manual-oauth"]').exists()).toBe(true)
})
