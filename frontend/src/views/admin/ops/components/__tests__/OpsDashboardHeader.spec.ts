import { describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import OpsDiagnosticDetails from '../OpsDiagnosticDetails.vue'
import type { OpsDashboardOverview, OpsDashboardSnapshotV2Response } from '@/api/admin/ops'

vi.mock('@/api/admin/ops', () => ({ opsAPI: {} }))
const overview = { tps: { avg: 242.7 } } as OpsDashboardOverview
function snapshot(value: OpsDashboardOverview) {
  return { overview: value } as OpsDashboardSnapshotV2Response
}
function mountDetails(value = overview) {
  return shallowMount(OpsDiagnosticDetails, {
    props: {
      snapshot: snapshot(value), timeRange: '1h', refreshToken: 0, showTokens: false,
      scope: { platform: 'openai', start_time: '', end_time: '' }
    }
  })
}

describe('OpsDiagnosticDetails output TPS', () => {

  it('shows per-request P50, slower-tail percentiles and sample count separately from traffic TPS', async () => {
    const wrapper = mountDetails({ ...overview, output_tps: { p5: 2.35, p10: 3.7, p50: 55, avg: 277.75, sample_count: 4 } })
    await flushPromises()
    const card = wrapper.get('[data-testid="output-tps-card"]')
    expect(card.get('[data-testid="output-tps-p50"]').text()).toBe('55.0')
    expect(card.get('[data-testid="output-tps-p5"]').text()).toBe('2.4')
    expect(card.get('[data-testid="output-tps-p10"]').text()).toBe('3.7')
    expect(card.get('[data-testid="output-tps-avg"]').text()).toBe('277.8')
    expect(card.get('[data-testid="output-tps-samples"]').text()).toContain('4')
    expect(card.text()).toContain('tok/s')
    expect(card.text()).not.toContain('242.7')
    await wrapper.setProps({ snapshot: snapshot({ ...overview, output_tps: { p5: 0.01, p10: 0.02, p50: 0.04, avg: 0.05, sample_count: 1 } }) })
    expect(card.get('[data-testid="output-tps-p50"]').text()).toBe('0.0')
    expect(card.get('[data-testid="output-tps-samples"]').text()).toContain('1')
    wrapper.unmount()
  })

  it.each([undefined, null, { p5: null, p10: null, p50: null, avg: null, sample_count: 0 }])('shows missing output TPS as unavailable, not zero: %s', async (output_tps) => {
    const wrapper = mountDetails({ ...overview, output_tps })
    await flushPromises()
    for (const metric of ['p5', 'p10', 'p50', 'avg']) {
      expect(wrapper.get(`[data-testid="output-tps-${metric}"]`).text()).toBe('—')
    }
    expect(wrapper.get('[data-testid="output-tps-samples"]').text()).toContain(output_tps == null ? '—' : '0')
    wrapper.unmount()
  })

})
