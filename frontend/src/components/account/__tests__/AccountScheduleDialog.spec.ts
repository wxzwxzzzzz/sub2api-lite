import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { scheduleDays, type AccountListItem, type AccountSchedule } from '@/types'
import AccountScheduleDialog from '../AccountScheduleDialog.vue'

const { bulkUpdate, showSuccess } = vi.hoisted(() => ({ bulkUpdate: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { bulkUpdate } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)

function openDialog(rule?: AccountSchedule) {
  return mount(AccountScheduleDialog, {
    props: { account: { id: 23, name: 'Demo', schedulable: false, extra: { account_schedule: rule, concurrency_mode: 'fixed' } } as AccountListItem },
    global: { stubs: { Icon: true, teleport: true, transition: true } },
  })
}

describe('account schedule editor', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    bulkUpdate.mockResolvedValue({ success: 1, failed: 0 })
  })

  it('starts disabled and saves a weekday overnight rule for only the chosen account', async () => {
    const dialog = openDialog()
    expect(dialog.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    await dialog.get('[role="switch"]').trigger('click')
    expect(dialog.findAll('input:checked')).toHaveLength(7)
    await dialog.findAll('input[type="time"]')[0].setValue('22:15')
    await dialog.findAll('input[type="time"]')[1].setValue('04:30')
    await dialog.findAll('button').find(b => b.text() === 'admin.accounts.schedule.weekdays')!.trigger('click')
    expect(dialog.text()).toContain('admin.accounts.schedule.tomorrow')
    expect(dialog.text()).toContain('admin.accounts.schedule.manualPause')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(bulkUpdate).toHaveBeenCalledWith([23], { extra: { account_schedule: {
      enabled: true, days: scheduleDays.slice(0, 5), start: '22:15', end: '04:30',
    } } })
    expect(dialog.emitted('saved')).toHaveLength(1)
  })

  it('blocks invalid edits and retains the last saved hours when switching off', async () => {
    const rule: AccountSchedule = { enabled: true, days: ['mon'], start: '09:00', end: '17:00' }
    const dialog = openDialog(rule)
    await dialog.get('input[value="mon"]').setValue(false)
    expect(dialog.get('[role="alert"]').text()).toContain('chooseDay')
    await dialog.get('form').trigger('submit')
    await dialog.get('input[value="sat"]').setValue(true)
    await dialog.findAll('input[type="time"]')[1].setValue('09:00')
    expect(dialog.get('[role="alert"]').text()).toContain('chooseTime')
    await dialog.get('form').trigger('submit')
    expect(bulkUpdate).not.toHaveBeenCalled()
    await dialog.get('[role="switch"]').trigger('click')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(bulkUpdate).toHaveBeenCalledWith([23], { extra: { account_schedule: { ...rule, enabled: false } } })
  })

  it('keeps the draft open when a rejected update comes back in a successful response', async () => {
    const dialog = openDialog()
    await dialog.get('[role="switch"]').trigger('click')
    bulkUpdate.mockResolvedValueOnce({ success: 0, failed: 1, results: [{ error: 'Access required' }] })
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(dialog.get('[role="alert"]').text()).toBe('Access required')
    expect(dialog.emitted('saved')).toBeUndefined()
    expect(showSuccess).not.toHaveBeenCalled()
  })
})
