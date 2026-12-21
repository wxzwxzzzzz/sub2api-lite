import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Channel, ChannelAccount } from '@/api/channels'
import type { ObservationConfig } from '@/api/poolObservation'
import PoolObservationDialog from '../PoolObservationDialog.vue'

const api = vi.hoisted(() => ({ report: vi.fn(), configure: vi.fn(), preview: vi.fn() }))
vi.mock('@/api/poolObservation', () => ({ poolObservationAPI: api }))
vi.mock('@/api/channels', () => ({ channelsAPI: api }))
const channel: Channel = { id: 1, name: '池 A', revision: 3, account_ids: [11], all_accounts: false, enabled: true,
  is_default: false, masked_key: '••••1234', last_used_at: null, models: [], allow_image_generation: true,
  force_openai_fast: false, force_openai_ultrafast: false }
const accounts: ChannelAccount[] = [11, 22].map(id => ({ id, name: `成员 ${id}`, type: 'apikey', status: 'active', schedulable: true }))
const initial: ObservationConfig = { mode: 'off', template: 'stable', minimum_ready: 1, generation: 0 }
const report = { config: initial, count: 0, dropped: 0, recent: [], metrics: [] }

async function open() {
  const view = mount(PoolObservationDialog, {
    props: { channel, accounts, channels: [channel] },
    global: { stubs: { BaseDialog: { template: '<section><slot /></section>' } } }
  })
  await flushPromises()
  return view
}

beforeEach(() => {
  vi.resetAllMocks()
  api.report.mockResolvedValue(report)
  api.preview.mockResolvedValue({
    members: [{ id: 11, action: 'exit', reason: 'ready', load: 1, waiting: 0, limit: 0, local_bindings: 1,
      recent_turns: 3, recent_known_reads: 0, recent_reads: 0, exit_risk: 'busy' }],
    load_known: true, in_flight: 1, waiting: 0, ready_before: 1, ready_after: 0, ready_additions: 0,
    remaining_ready: 0, below_floor: true, following: [], trial_batch: 0, repeated: []
  })
})

describe('Lite pool observations', () => {
  it('only enables observation explicitly, showing simulation independently of unverified ownership', async () => {
    const view = await open()
    expect(api.configure).not.toHaveBeenCalled()
    expect(view.text()).toContain('观察已关闭')
    const mode = view.get('[data-testid="observation-mode"]')
    expect(mode.findAll('option').map(x => x.attributes('value'))).toEqual(['off', 'observe'])
    await mode.setValue('observe')
    await view.get('[data-testid="observation-template"]').setValue('rotation')
    api.configure.mockResolvedValue({ ...report, config: { ...initial, generation: 1, mode: 'observe', template: 'rotation' },
      count: 1, recent: [{ at: '2026-12-21T00:00:00Z', endpoint: 'responses', model: 'demo', actual: 11,
        if_new: 22, suggested: null, outcome: 'success', reason: 'unverified' }] })
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.configure).toHaveBeenCalledWith(1, 3, { ...initial, mode: 'observe', template: 'rotation' })
    expect(view.text()).toContain('实测原结果')
    expect(view.text()).toContain('若为新会话的模拟候选')
    expect(view.text()).toContain('客户归属未核实')
    expect(view.text()).toContain('暂无法评估')
    expect(view.text()).toContain('成员 11')
    expect(view.text()).toContain('成员 22')
    expect(view.text()).not.toContain(channel.masked_key)
    view.unmount()
  })

  it('shows reported zero, unknown, latency and failure metrics and passes saved settings into the preview', async () => {
    api.report.mockResolvedValue({
      ...report, config: { ...initial, mode: 'observe', template: 'rotation', minimum_ready: 3, generation: 7 },
      count: 5, metrics: [{ model: 'demo', endpoint: 'responses', tier: 'default', size: 'medium', interval: 'unknown',
        count: 5, success: 4, failures: 1, canceled: 0, known_cache: 2, zero_cache: 1,
        input: 20000, cached: 7000, first_p95: 321, bound_same: 1, bound_other: 1, bound_one_busier: 0 }]
    })
    const view = await open()
    expect(view.text()).toContain('35.0% / 2')
    expect(view.text()).toContain('明确为零 / 未知')
    expect(view.text()).toContain('1 / 2')
    expect(view.text()).toContain('321 ms')
    expect(view.text()).toContain('20.0% / 0')
    await view.findAll('button').find(b => b.text().includes('批次与退出'))!.trigger('click')
    await flushPromises()
    expect(api.preview).toHaveBeenCalledWith(1, expect.objectContaining({ template: 'rotation', minimum_ready: 3 }))
    expect(api.configure).not.toHaveBeenCalled()
    view.unmount()
  })

  it('can preview an empty proposal and exit impact with the observer off, without changing the roster', async () => {
    const view = await open()
    await view.findAll('button').find(b => b.text().includes('批次与退出'))!.trigger('click')
    await flushPromises()
    await view.get('input[type="checkbox"]').setValue(false)
    expect(view.text()).not.toContain('退出影响清单')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.preview).toHaveBeenLastCalledWith(1, {
      revision: 3, template: 'stable', members: [], model: '', minimum_ready: 1
    })
    expect(api.configure).not.toHaveBeenCalled()
    expect(channel.account_ids).toEqual([11])
    expect(view.text()).toContain('退出影响清单')
    expect(view.text()).toContain('等待在途和排队结束')
    expect(view.text()).toContain('已知缓存读量 —')
    expect(view.text()).toContain('暂缓移出')
    view.unmount()
  })
})
