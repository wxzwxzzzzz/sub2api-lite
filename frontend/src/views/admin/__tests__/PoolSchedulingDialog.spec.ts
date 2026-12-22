import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Channel } from '@/api/channels'
import type { SchedulingPolicy } from '@/api/poolScheduling'
import PoolSchedulingDialog from '../PoolSchedulingDialog.vue'

const client = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))

const channel: Channel = {
  id: 21, name: 'Pool A', revision: 7, enabled: true, is_default: false, all_accounts: false,
  account_ids: [71], models: [], last_used_at: null, masked_key: 'masked',
  allow_image_generation: false, force_openai_fast: false, force_openai_ultrafast: false
}
const policy: SchedulingPolicy = {
  generation: 0, mode: 'off', strategy: 'balanced', affinity: 'preferred',
  weights: { load: 1, quota: 0.8, health: 1, ttft: 0.5, reset: 0, queue: 0 },
  wait_ms: 1000, max_waiting: 10, daily_limit_pct: 0, spillover: false
}
const data = {
  revision: channel.revision, policy,
  stats: { evaluated: 30, changed: 7, waited: 2, spilled: 0, blocked: 1 }
}

async function open() {
  const view = mount(PoolSchedulingDialog, {
    props: { channel, accounts: [{ id: 71, name: 'Alpha', status: 'active', type: 'oauth', schedulable: true }] },
    global: { stubs: { BaseDialog: { template: '<section><slot /><slot name="footer" /></section>' } } }
  })
  await flushPromises()
  const field = (id: string) => view.get<HTMLInputElement>(`[data-testid="${id}"]`)
  const button = (label: string) => view.findAll('button').find(b => b.text() === label)!
  const submit = () => view.get('#pool-policy').trigger('submit')
  return { view, button, field, submit }
}

beforeEach(() => {
  vi.resetAllMocks()
  client.get.mockResolvedValue({ data })
})

describe('Channel scheduling policy', () => {
  it('loads server settings, shows zero counts, and saves observation without changing the channel', async () => {
    const { view, button, field, submit } = await open()
    expect(field('policy-mode').element.value).toBe('off')
    expect(field('weight-quota').element.value).toBe('0.8')
    expect(field('scheduling-stats').findAll('dd').map(n => n.text())).toEqual(['30', '7', '2', '0', '1'])
    expect(button('保存策略').attributes('disabled')).toBeDefined()
    await field('policy-mode').setValue('observe')
    await field('policy-affinity').setValue('strict')
    await field('policy-strategy').setValue('stable')
    await field('weight-reset').setValue('0.25')
    const modified = { ...policy, mode: 'observe', affinity: 'strict', strategy: 'stable', weights: { ...policy.weights, reset: 0.25 } }
    client.put.mockResolvedValue({ data: { ...data, policy: { ...modified, generation: 1 } } })
    await submit()
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith('/admin/channels/21/scheduling', { revision: 7, policy: modified },
      { headers: { 'Cache-Control': 'no-store' } })
    expect(button('保存策略').attributes('disabled')).toBeDefined()
    expect(view.text()).toContain('当前模式 · 仅观察')
    expect(data.policy.weights.reset).toBe(0)
    await field('policy-mode').setValue('off')
    await submit()
    expect(client.put.mock.calls[1][1].policy.generation).toBe(1)
    view.unmount()
  })

  it('checks weights and integer limits even when a form is submitted programmatically', async () => {
    const { view, field, submit } = await open()
    for (const [id, bad, good] of [
      ['weight-load', '10.1', '10'], ['weight-health', '-0.1', '0'], ['weight-ttft', '', '0.5'],
      ['policy-wait', '30001', '30000'], ['policy-wait', '0.5', '0'], ['policy-queue', '101', '100'],
      ['policy-queue', '-1', '0'], ['policy-daily', '1.1', '100'], ['policy-daily', '101', '0']
    ]) {
      await field(id).setValue(bad)
      await submit()
      expect(view.get('[role=alert]').text()).toBeTruthy()
      expect(client.put).not.toHaveBeenCalled()
      await field(id).setValue(good)
      expect(view.find('[role=alert]').exists()).toBe(false)
    }
    for (const key of Object.keys(policy.weights)) await field('weight-' + key).setValue('0')
    await submit()
    expect(client.put).not.toHaveBeenCalled()
    expect(view.get('[role=alert]').text()).toContain('不能全部为 0')
    view.unmount()
  })

  it('requires explicit confirmation to enforce and locks duplicate writes during the request', async () => {
    const { view, field, button, submit } = await open()
    await field('policy-mode').setValue('enforce')
    await field('policy-strategy').setValue('rotation')
    await field('policy-spillover').setValue(true)
    await field('policy-daily').setValue('25')
    await submit()
    await button('取消').trigger('click')
    expect(client.put).not.toHaveBeenCalled()
    let finish!: () => void
    client.put.mockImplementation(() => new Promise(resolve => { finish = () => resolve({ data }) }))
    await submit()
    await button('确认执行').trigger('click')
    await submit()
    expect(client.put).toHaveBeenCalledTimes(1)
    expect(client.put.mock.calls[0][1].policy).toMatchObject({
      generation: 0, mode: 'enforce', strategy: 'rotation', spillover: true, daily_limit_pct: 25
    })
    finish()
    await flushPromises()
    view.unmount()
  })

  it('blocks a stale policy until the operator reloads and uses the new generation', async () => {
    const { view, button, field, submit } = await open()
    client.put.mockRejectedValueOnce({ status: 409, message: 'private detail' })
    await field('policy-wait').setValue('2000')
    await submit()
    await flushPromises()
    expect(view.get('[role=alert]').text()).toContain('版本已变更')
    expect(view.text()).not.toContain('private detail')
    await submit()
    expect(client.put).toHaveBeenCalledTimes(1)
    client.get.mockResolvedValue({ data: { ...data, policy: { ...policy, generation: 3 } } })
    await button('放弃修改并重读').trigger('click')
    await flushPromises()
    expect(field('policy-wait').element.value).toBe('1000')
    await field('policy-wait').setValue('1')
    client.put.mockResolvedValue({ data })
    await submit()
    expect(client.put.mock.calls[1][1].policy.generation).toBe(3)
    view.unmount()
  })

  it('requires a fresh channel list after a channel revision change', async () => {
    client.get.mockResolvedValue({ data: { ...data, revision: 9 } })
    const { view, button } = await open()
    expect(view.find('form').exists()).toBe(false)
    await button('刷新渠道').trigger('click')
    expect(view.emitted('refresh')).toHaveLength(1)
    expect(client.put).not.toHaveBeenCalled()
    view.unmount()
  })

  it('does not create a policy from an incomplete or unsupported response', async () => {
    client.get.mockResolvedValue({ data: { ...data, policy: { ...policy, weights: {} } } })
    const { view } = await open()
    expect(view.get('[role=alert]').text()).toContain('无法读取')
    expect(view.find('form').exists()).toBe(false)
    view.unmount()
  })

  it('uses only forecast rows, keeps unknown distinct from zero and preserves the unsaved draft', async () => {
    const { view, button, field } = await open()
    await field('policy-daily').setValue('17')
    client.get.mockRejectedValueOnce({ status: 503 })
    await button('额度预测').trigger('click')
    await flushPromises()
    expect(client.get).toHaveBeenLastCalledWith('/admin/channels/21/quota-forecast',
      expect.objectContaining({ headers: { 'Cache-Control': 'no-store' } }))
    expect(view.get('[role=alert]').text()).toContain('无法读取额度预测')
    client.get.mockResolvedValueOnce({ data: { items: [{
      account_id: 71, week_used_pct: 0, daily_used_pct: null, projected_week_pct: 105.25, projected_month_pct: 450,
      exhaust_at: null, reset_at: '2026-12-22T16:00:00Z', samples: 0
    }] } })
    await button('刷新').trigger('click')
    await flushPromises()
    expect(view.get('tbody th').text()).toBe('Alpha')
    expect(view.findAll('tbody td').map(td => td.text())).toEqual(['0', '未知', '105.25', '450', '未知', '2026/12/23 00:00', '0'])
    await button('策略设置').trigger('click')
    expect(field('policy-daily').element.value).toBe('17')
    expect(client.put).not.toHaveBeenCalled()
    view.unmount()
  })
})
