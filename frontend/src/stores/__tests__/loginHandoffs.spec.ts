import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { loginHandoffAPI, type PendingLogin } from '@/api/loginHandoff'
import { useLoginHandoffs } from '../loginHandoffs'

vi.mock('@/api/client', () => ({ apiClient: {} }))

function job(id: number, round = 'first'): PendingLogin {
  return {
    id, attempts: 2, handoff_id: round, account_id: id, updated_at: new Date().toISOString(),
    name: '示例账号' + id, email: id + '@example.invalid', reason: 'email_verification_required',
    expires_at: Date.now() + 480000, busy: false
  }
}

describe('全局登录验证队列', () => {
  let jobs: PendingLogin[]
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    jobs = [job(1), job(2)]
    vi.spyOn(loginHandoffAPI, 'pending').mockImplementation(async () => jobs)
  })
  afterEach(() => {
    document.body.replaceChildren()
    vi.restoreAllMocks()
  })

  it('只等待正在显示的模态窗口，当前账号的登录窗口可以直接接管', async () => {
    const queue = useLoginHandoffs()
    const modal = document.createElement('section')
    modal.setAttribute('role', 'dialog')
    modal.setAttribute('aria-modal', 'true')
    document.body.append(modal)
    await queue.refresh()
    expect(queue.active).toBeUndefined()
    expect(queue.pending).toHaveLength(2)
    modal.innerHTML = '<div data-login-job="2"></div>'
    await queue.refresh()
    expect(queue.active?.id).toBe(2)
    modal.hidden = true
    jobs = [jobs[0]]
    queue.close(true)
    await flushPromises()
    expect(queue.active?.id).toBe(1)
  })

  it('跳过失效或已被接管的任务，稍后处理后依次弹出下一个账号', async () => {
    jobs = [{ ...job(3), expires_at: Date.now() - 1 }, { ...job(4), busy: true }, ...jobs]
    const queue = useLoginHandoffs()
    await queue.refresh()
    expect(queue.pending.map(j => j.id)).toEqual([4, 1, 2])
    expect(queue.active?.id).toBe(1)
    queue.close()
    await flushPromises()
    expect(queue.active?.id).toBe(2)
    queue.close()
    await flushPromises()
    expect(queue.active).toBeUndefined()
    await queue.open(jobs[2])
    expect(queue.active?.id).toBe(1)
  })

  it('刷新后仍暂缓同一轮，仅保存轮次标识，新一轮重新弹出', async () => {
    jobs = [job(1)]
    const queue = useLoginHandoffs()
    await queue.refresh()
    queue.close()
    await flushPromises()
    expect(JSON.parse(localStorage.getItem('lite.login.deferred')!)).toEqual(['1:2:first'])
    queue.$dispose()
    setActivePinia(createPinia())
    const reloaded = useLoginHandoffs()
    await reloaded.refresh()
    expect(reloaded.active).toBeUndefined()
    jobs = [job(1, 'second')]
    await reloaded.refresh()
    expect(reloaded.active?.handoff_id).toBe('second')
  })

  it('轮询暂时失败和本窗口占用时都保持现有连接', async () => {
    const queue = useLoginHandoffs()
    await queue.refresh()
    const original = queue.active
    vi.mocked(loginHandoffAPI.pending).mockRejectedValueOnce(new Error('offline'))
    await queue.refresh()
    expect(queue.active).toBe(original)
    jobs = [job(2), { ...job(1), busy: true }]
    await queue.refresh()
    expect(queue.active).toBe(original)
  })

  it('主动打开时优先选择指定账号，忽略已取消的旧请求', async () => {
    const queue = useLoginHandoffs()
    let resolve!: (value: PendingLogin[]) => void
    vi.mocked(loginHandoffAPI.pending).mockReturnValueOnce(new Promise(done => { resolve = done }))
    const old = queue.refresh()
    await queue.open(jobs[1])
    resolve([])
    await old
    expect(queue.active?.id).toBe(2)
    expect(queue.pending).toHaveLength(2)
  })
})
