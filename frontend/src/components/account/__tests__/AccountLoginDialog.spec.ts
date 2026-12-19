import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { bookAPI, type Books, type Job } from '@/api/purchaseBook'
import { adminAPI } from '@/api/admin'
import { createPinia } from 'pinia'
import LoginHandoffHost from '../LoginHandoffHost.vue'
import AccountLoginDialog from '../AccountLoginDialog.vue'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { getById: vi.fn() } } }))
const account = { id: 7, name: '测试账号' }
const queued = { id: 19, account_id: 7, status: 'login', phase: 'login_queued', updated_at: '2026-12-19T00:00:00Z' } as Job
let books: Books
vi.mock('@/api/loginHandoff', () => ({ loginHandoffAPI: {
  pending: async () => books.jobs.filter(job => job.status === 'checking' && job.phase === 'login_manual')
    .map(job => ({ ...job, name: account.name, expires_at: Date.now() + 480000 }))
} }))
let host: VueWrapper
const mountDialog = (props = {}) => {
  const pinia = createPinia()
  const global = { plugins: [pinia], stubs: {
    BaseDialog: { template: '<section><slot/><footer><slot name="footer"/></footer></section>' },
    LoginHandoff: { props: ['job'], template: '<div data-testid="browser"><button @click="$emit(\'close\')">稍后处理</button></div>' }
  } }
  const dialog = mount(AccountLoginDialog, { props: { account, ...props }, global })
  host = mount(LoginHandoffHost, { global })
  return dialog
}
enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  vi.clearAllMocks()
  books = { stock: [], jobs: [], accounts: [], orders: [], holds: [], cash: [], receipts: [],
    account_login_material: { 7: true } } as unknown as Books
  vi.spyOn(bookAPI, 'read').mockImplementation(async () => structuredClone(books))
  vi.spyOn(bookAPI, 'save').mockImplementation(async () => { books.jobs = [queued]; return queued.id })
  vi.mocked(adminAPI.accounts.getById).mockResolvedValue({ ...account, status: 'active' } as never)
})
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers() })

describe('账号自动重新登录', () => {
  it('添加账号先保存登录任务，成功后才返回账号', async () => {
    books.account_login_material = {}
    vi.mocked(bookAPI.save).mockImplementation(async (action, data) => {
      expect(action).toBe('add_login')
      expect(data).toEqual({ name: '我的账号', content: 'new@example.invalid----password----' })
      books.jobs = [{ ...queued, account_id: 0, unit_id: 0, proposed_name: '我的账号' }]
      return queued.id
    })
    const view = mountDialog({ account: { id: 0, name: '' } })
    await flushPromises()
    expect(bookAPI.save).not.toHaveBeenCalled()
    expect(view.text()).toContain('成功后加入账号池')
    await view.get('input[aria-label="账号名称"]').setValue('我的账号')
    await view.get('textarea').setValue('new@example.invalid----password----')
    await view.findAll('button').find(b => b.text() === '开始自动登录')!.trigger('click')
    await flushPromises()
    expect(view.emitted('complete')).toBeUndefined()
    expect(view.text()).toContain('排队登录')
    books.jobs = [{ ...queued, account_id: 7, status: 'done', phase: 'login_complete' }]
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(view.emitted('complete')?.[0]?.[0]).toMatchObject({ id: 7, status: 'active' })
    expect(bookAPI.save).toHaveBeenCalledTimes(1)
  })

  it('直接添加账号不接管其他来源的任务，并保留手动添加入口', async () => {
    books.jobs = [{ ...queued, account_id: 0, unit_id: undefined } as unknown as Job]
    const view = mountDialog({ account: { id: 0, name: '' } })
    await flushPromises()
    expect(bookAPI.save).not.toHaveBeenCalled()
    expect(view.find('[role="status"]').exists()).toBe(false)
    await view.findAll('button').find(b => b.text() === '手动授权 / API Key')!.trigger('click')
    expect(view.emitted('manual')).toHaveLength(1)
  })

  it.each([
    { status: 'login', phase: 'login_queued' },
    { status: 'login', phase: 'login_retry' },
    { status: 'checking', phase: 'login_password' },
    { status: 'checking', phase: 'login_manual' }
  ])('可取消 $phase 并由服务端状态停止后续重试', async state => {
    books.jobs = [{ ...queued, ...state, attempts: 2 }]
    vi.mocked(bookAPI.save).mockImplementation(async action => {
      expect(action).toBe('cancel_login')
      books.jobs = [{ ...queued, status: 'failed', phase: 'login_cancelled', reason: 'login_cancelled' }]
      return queued.id
    })
    const view = mountDialog()
    await flushPromises()
    if (state.phase === 'login_manual') await host.get('[data-testid="browser"] button').trigger('click')
    await view.findAll('button').find(b => b.text() === '取消登录')!.trigger('click')
    await flushPromises()
    expect(bookAPI.save).toHaveBeenCalledWith('cancel_login', { job_id: queued.id, attempt: 2, updated_at: queued.updated_at })
    expect(view.text()).toContain('已取消登录')
    expect(view.findAll('button').some(b => b.text() === '取消登录')).toBe(false)
    await vi.advanceTimersByTimeAsync(30000)
    await flushPromises()
    expect(bookAPI.save).toHaveBeenCalledTimes(1)
    expect(view.emitted('complete')).toBeUndefined()
  })

  it('取消失败显示原因并保留任务状态', async () => {
    books.jobs = [queued]
    vi.mocked(bookAPI.save).mockRejectedValueOnce(new Error('暂时无法取消'))
    const view = mountDialog()
    await flushPromises()
    await view.findAll('button').find(b => b.text() === '取消登录')!.trigger('click')
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toContain('暂时无法取消')
    expect(view.text()).toContain('排队登录')
    expect(view.findAll('button').some(b => b.text() === '取消登录')).toBe(true)
  })

  it('默认使用已存资料启动现有登录队列', async () => {
    const view = mountDialog()
    await flushPromises()
    expect(bookAPI.save).toHaveBeenCalledTimes(1)
    expect(bookAPI.save).toHaveBeenCalledWith('relogin', { account_id: 7 })
    expect(view.text()).toContain('排队登录')
    expect(view.find('textarea').exists()).toBe(false)
    expect(view.text()).not.toMatch(/授权链接|授权码/)
    expect(view.emitted('complete')).toBeUndefined()
  })

  it('没有采购来源的账号补充资料后也使用自动登录', async () => {
    books.account_login_material = {}
    const view = mountDialog()
    await flushPromises()
    expect(bookAPI.save).not.toHaveBeenCalled()
    await view.get('textarea').setValue('test@example.invalid----password----')
    await view.findAll('button').find(b => b.text() === '开始自动登录')!.trigger('click')
    await flushPromises()
    expect(bookAPI.save).toHaveBeenCalledTimes(1)
    expect(bookAPI.save).toHaveBeenCalledWith('relogin', { account_id: 7, content: 'test@example.invalid----password----' })
    expect(view.find('textarea').exists()).toBe(false)
  })

  it('接管同一登录任务，关闭浏览器后不重复排队或反复弹出', async () => {
    books.jobs = [{ ...queued, status: 'checking', phase: 'login_manual', attempts: 2, reason: 'phone_verification_required' }]
    const view = mountDialog()
    await flushPromises()
    expect(bookAPI.save).not.toHaveBeenCalled()
    expect(host.get('[data-testid="browser"]').exists()).toBe(true)
    await host.get('[data-testid="browser"] button').trigger('click')
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(host.find('[data-testid="browser"]').exists()).toBe(false)
    expect(view.text()).toContain('等待用户操作')
    await view.findAll('button').find(b => b.text() === '打开浏览器')!.trigger('click')
    expect(host.get('[data-testid="browser"]').exists()).toBe(true)
    expect(bookAPI.save).not.toHaveBeenCalled()
  })

  it('同一次登录再次等待验证时打开新一轮接管', async () => {
    books.jobs = [{ ...queued, status: 'checking', phase: 'login_manual', attempts: 2, handoff_id: 'first' }]
    mountDialog()
    await flushPromises()
    await host.get('[data-testid="browser"] button').trigger('click')
    books.jobs[0].handoff_id = 'second'
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(host.find('[data-testid="browser"]').exists()).toBe(true)
  })

  it('不会把关联的接码卡密当作账号登录资料', async () => {
    books.account_login_material = {}
    books.delivery_units = { 3: true }
    books.stock = [{ id: 3, product: 'phone', account_id: 7, state: 'used' }] as Books['stock']
    const view = mountDialog()
    await flushPromises()
    expect(bookAPI.save).not.toHaveBeenCalled()
    expect(view.find('textarea').exists()).toBe(true)
  })

  it('接管中的任务被移除时恢复登录窗口', async () => {
    books.jobs = [{ ...queued, status: 'checking', phase: 'login_manual' }]
    const view = mountDialog()
    await flushPromises()
    expect(host.find('[data-testid="browser"]').exists()).toBe(true)
    books.jobs = []
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(host.find('[data-testid="browser"]').exists()).toBe(false)
    expect(view.text()).toContain('已找到保存的登录资料')
    expect(bookAPI.save).not.toHaveBeenCalled()
  })

  it('二验重登失败不会由界面自行重试，成功后才回传最新账号', async () => {
    const view = mountDialog()
    await flushPromises()
    books.jobs = [{ ...queued, status: 'failed', phase: 'login_failed', reason: 'network', verification_reason: 'phone_verification_required' }]
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(bookAPI.save).toHaveBeenCalledTimes(1)
    expect(view.emitted('complete')).toBeUndefined()
    books.jobs = [{ ...queued, status: 'done', phase: 'login_complete', reason: 'verified' }]
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(adminAPI.accounts.getById).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.getById).toHaveBeenCalledWith(7)
    expect(view.emitted('complete')?.[0]?.[0]).toMatchObject({ id: 7, status: 'active' })
  })

  it('首次登录遇到二验的库存可单独重新登录并手动接管', async () => {
    books.account_login_material = {}
    books.delivery_units = { 3: true }
    books.jobs = [{ ...queued, account_id: 0, unit_id: 3, status: 'failed', reason: 'email_verification_required' }]
    vi.mocked(bookAPI.save).mockImplementation(async () => {
      books.jobs = [{ ...queued, account_id: 0, unit_id: 3, status: 'checking', phase: 'login_manual' }]
      return 1
    })
    const view = mountDialog({ account: { id: 0, name: '待登录账号' }, unit: 3 })
    await flushPromises()
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(bookAPI.save).toHaveBeenCalledTimes(1)
    expect(bookAPI.save).toHaveBeenCalledWith('login', { unit_ids: [3] })
    expect(host.get('[data-testid="browser"]').exists()).toBe(true)
    expect(view.findAll('button').some(b => b.text() === '手动授权')).toBe(false)
  })

  it('初始请求失败或窗口已关闭时不启动登录', async () => {
    vi.mocked(bookAPI.read).mockRejectedValueOnce(new Error('读取失败'))
    const view = mountDialog()
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toBe('读取失败')
    expect(bookAPI.save).not.toHaveBeenCalled()
    let resolve!: (data: Books) => void
    vi.mocked(bookAPI.read).mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const closed = mountDialog()
    closed.unmount()
    resolve(books)
    await flushPromises()
    expect(bookAPI.save).not.toHaveBeenCalled()
  })
})
