import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { bookAPI } from '@/api/purchaseBook'
import { workspaceAPI, type ProcurementOffer } from '@/api/workspace'
import BookAction from '../BookAction.vue'
import PurchaseRecord from '../PurchaseRecord.vue'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { template: '<div><slot/><slot name="footer"/></div>' } }))
afterEach(() => vi.restoreAllMocks())

const offer = { sourceId: 'ldxp-demo', sourceStoreName: '测试店', sourceTitle: '示例',
  url: 'https://wzyp.cn/item/demo', price: 6.7, currency: 'CNY', stockCount: 0 } as ProcurementOffer

const directory = [
  { sourceId: '手填店', platform: 'manual', names: ['手填店'], current: '手填店' },
  { sourceId: '16688-s123', platform: '16688', names: ['凌创-ai', '中间店名', 'Lc天才交易员'], current: 'Lc天才交易员' },
  { sourceId: 'ldxp-1', platform: 'wzyp', names: ['同名店'], current: '同名店' },
  { sourceId: 'ldxp-2', platform: 'wzyp', names: ['同名店', '改过一次'], current: '同名店' }
]

async function manualForm(fail = false) {
  const load = vi.spyOn(workspaceAPI, 'procurementMerchants')
  if (fail) load.mockRejectedValue(new Error('offline'))
  else load.mockResolvedValue(directory)
  const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(12)
  const w = mount(PurchaseRecord)
  await flushPromises()
  await w.get('textarea').setValue('a----b----c')
  await w.get('input[inputmode=decimal]').setValue('1')
  const input = w.get<HTMLInputElement>('[role=combobox]')
  await input.trigger('focus')
  return { w, input, save, load }
}

describe('手动登记的商家名称', () => {
  it('按最早店名展示，支持跨名称、拼音、首字母搜索，按现名和原编号登记', async () => {
    const { w, input, save, load } = await manualForm()
    expect(w.findAll('[role=option]')).toHaveLength(4)
    await w.get('[aria-label="收起商家名单"]').trigger('click')
    expect(w.find('[role=listbox]').exists()).toBe(false)
    await w.get('[aria-label="展开商家名单"]').trigger('click')
    expect(w.findAll('[role=option]')).toHaveLength(4)
    for (const query of ['凌创', 'LINGCHUANG', 'lc-ai', '中间店名', 'tcjyy', '天才 zjdM']) {
      await input.setValue(query)
      expect(w.findAll('[role=option]'), query).toHaveLength(1)
      expect(w.get('[role=option] b').text()).toBe('凌创-ai（Lc天才交易员）')
      expect(w.get('[role=option]').text()).toContain('曾用名 中间店名')
    }
    expect(load).toHaveBeenCalledOnce()
    await w.get('[role=option]').trigger('click')
    expect(input.element.value).toBe('凌创-ai')
    expect(w.get('#purchase-shop-hint').text()).toContain('凌创-ai（Lc天才交易员）')
    expect(input.attributes('aria-expanded')).toBe('false')
    expect(w.get('#purchase-shop-hint a').attributes('href')).toBe('https://www.16688.com.cn/shop/S123')
    await w.get('form').trigger('submit')
    expect(save).toHaveBeenCalledWith('record_purchase', expect.objectContaining({
      shop: 'Lc天才交易员', platform: '16688', source_id: '16688-s123', url: undefined
    }), expect.any(String))
  })

  it.each(['  lc天才交易员  ', '凌创-ai', '中间店名'])('唯一完整名称「%s」直接输入也能关联', async name => {
    const { w, input, save } = await manualForm()
    await input.setValue(name)
    await input.trigger('blur')
    expect(w.text()).toContain('已匹配 16688-s123')
    expect(w.get('#purchase-shop-hint a').attributes('target')).toBe('_blank')
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: 'Lc天才交易员', source_id: '16688-s123', platform: '16688' })
  })

  it('可以取消自动关联，保留自己输入的名字', async () => {
    const { w, input, save } = await manualForm()
    await input.setValue('中间店名')
    await w.get('#purchase-shop-hint button').trigger('click')
    expect(w.find('#purchase-shop-hint a').exists()).toBe(false)
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: '中间店名', source_id: undefined, platform: undefined })
  })

  it.each(['同名店', 'lingchuang', '天才'])('「%s」重名或模糊匹配不擅自关联', async name => {
    const { w, input, save } = await manualForm()
    await input.setValue(name)
    await input.trigger('keydown', { key: 'Enter' })
    expect(save).not.toHaveBeenCalled()
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: name, source_id: undefined, platform: undefined })
  })

  it('重名店可用键盘按编号选择，中文输入法确认和 Esc 不会误选', async () => {
    const { w, input, save } = await manualForm()
    await input.setValue('同名店')
    expect(w.text()).toContain('有多家同名商家')
    await input.trigger('keydown', { key: 'ArrowDown' })
    await input.trigger('keydown', { key: 'Enter', isComposing: true })
    expect(input.attributes('aria-expanded')).toBe('true')
    await input.trigger('keydown', { key: 'Escape' })
    expect(input.attributes('aria-expanded')).toBe('false')
    expect(w.emitted('close')).toBeUndefined()
    await input.trigger('keydown', { key: 'ArrowUp' })
    expect(input.attributes('aria-activedescendant')).toBe('purchase-shop-1')
    await input.trigger('keydown', { key: 'Enter' })
    expect(w.text()).toContain('已选 ldxp-2')
    expect(save).not.toHaveBeenCalled()
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: '同名店', source_id: 'ldxp-2', platform: 'wzyp' })
  })

  it('以前手填的也能选，选后修改名称会清除原编号', async () => {
    const { w, input, save } = await manualForm()
    await input.setValue('std')
    await w.get('[role=option]').trigger('click')
    expect(input.element.value).toBe('手填店')
    expect(w.text()).toContain('已选 手动登记')
    expect(w.find('#purchase-shop-hint a').exists()).toBe(false)
    await input.setValue('   ')
    await w.get('form').trigger('submit')
    expect(save).not.toHaveBeenCalled()
    await input.setValue('  新商家  ')
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: '新商家', source_id: undefined, platform: undefined })
  })

  it('读取名单失败时仍可直接手填', async () => {
    const { w, input, save } = await manualForm(true)
    expect(w.text()).toContain('名单加载失败')
    await input.setValue('新商家')
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: '新商家', source_id: undefined })
  })

  it('只在打开表单时读取已登记的名单，取消输入不会保存搜索词', async () => {
    const { w, input, load, save } = await manualForm()
    await input.setValue('临时搜索')
    expect(w.text()).toContain('未找到商家')
    w.unmount()
    expect(save).not.toHaveBeenCalled()
    load.mockResolvedValue([{ platform: 'manual', sourceId: '新商家', names: ['新商家'], current: '新商家' }])
    const next = mount(PurchaseRecord)
    await flushPromises()
    await next.get('[role=combobox]').trigger('focus')
    expect(load).toHaveBeenCalledTimes(2)
    expect(next.get('[role=option]').text()).toContain('新商家')
    expect(next.text()).not.toContain('临时搜索')
    await next.get('[role=option]').trigger('click')
    await next.get('textarea').setValue('a----b----c')
    await next.get('input[inputmode=decimal]').setValue('1')
    await next.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: '新商家', source_id: '新商家', platform: 'manual' })
  })
})

describe('购后登记', () => {
  it.each(['chatgpt-pro-5x-account', 'chatgpt-pro-20x-account'] as const)('uses account registration for %s', async product => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(12)
    const w = mount(PurchaseRecord, { props: { offer, product } })
    await w.get('input[inputmode=decimal]').setValue('5')
    await w.get('textarea').setValue('one-line-sms')
    await w.get('form').trigger('submit')
    expect(save).not.toHaveBeenCalled()
    await w.get('textarea').setValue('sample----demo----example')
    await w.get('form').trigger('submit')
    expect(save).toHaveBeenCalledWith('record_purchase', expect.objectContaining({
      product: 'account', quantity: 1, url: offer.url, source_id: offer.sourceId
    }), expect.any(String))
    w.unmount()
  })

  it.each([
    'chatgpt-plus-recharge', 'chatgpt-pro-5x', 'chatgpt-pro-20x',
    'gemini-pro-account', 'gemini-ultra-5x-account', 'gemini-ultra-20x-account'
  ] as const)('omits the registration form for %s', product => {
    const w = mount(PurchaseRecord, { props: { offer, product } })
    expect(w.find('form').exists()).toBe(false)
    w.unmount()
  })

  it('显示最早店名、现名和主页，仍按现名及商品地址记账', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(12)
    const merchant = { current: '测试店', names: ['老店', '测试店'], shopUrl: 'https://wzyp.cn/shop/test' }
    const w = mount(PurchaseRecord, { props: { offer: { ...offer, merchant } } })
    expect(w.get('form a').attributes('href')).toBe(merchant.shopUrl)
    expect(w.get('form a').text()).toBe('老店（测试店）')
    await w.get('textarea').setValue('a----b----c')
    await w.get('input[inputmode=decimal]').setValue('1')
    await w.get('form').trigger('submit')
    expect(save.mock.calls[0][1]).toMatchObject({ shop: merchant.current, url: offer.url })
  })

  it('按粘贴行数记账，已下架商品也可按实付入库，不再询价', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(12)
    const open = vi.spyOn(window, 'open')
    const load = vi.spyOn(workspaceAPI, 'procurementMerchants')
    const w = mount(PurchaseRecord, { props: { offer, product: 'openai-phone-verification' } })
    await w.get('textarea').setValue(' first \r\n\r\nsecond\n')
    await w.get('input[inputmode=decimal]').setValue('12.93')
    expect(w.find('details').exists()).toBe(false)
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(save).toHaveBeenCalledWith('record_purchase', expect.objectContaining({
      shop: '测试店', source_id: 'ldxp-demo', product: 'phone', quantity: 2, amount: 1293,
      unit_price: 670, items: ['first', 'second']
    }), expect.any(String))
    expect(open).not.toHaveBeenCalled()
    expect(load).not.toHaveBeenCalled()
    expect(w.emitted('saved')).toEqual([[12]])
    for (const field of ['merchant_order', 'transaction_no', 'method', 'at', 'operator_name', 'payment_fee', 'project', 'payer']) {
      expect(save.mock.calls[0][1]).not.toHaveProperty(field)
    }
  })
  it('明确填零时显示零元并可入库，空白与负数均不提交', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(12)
    const w = mount(PurchaseRecord, { props: { offer } })
    await w.get('textarea').setValue('a----b----c')
    for (const value of ['', '-1']) {
      await w.get('input[inputmode=decimal]').setValue(value)
      await w.get('form').trigger('submit')
      expect(save).not.toHaveBeenCalled()
    }
    await w.get('input[inputmode=decimal]').setValue('0')
    expect(w.text()).toContain('实付 ¥0.00')
    expect(w.text()).toContain('平均每份 ¥0.00')
    await w.get('form').trigger('submit')
    expect(save).toHaveBeenCalledWith('record_purchase', expect.objectContaining({ amount: 0, quantity: 1 }), expect.any(String))
  })
  it('更正历史实付只提交原金额和新金额，不显示虚构的入库进度', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(5)
    const w = mount(BookAction, { props: { edit: { action: 'correct',
      order: { id: 7, status: 'recorded', product: 'account', paid: 123, currency: 'CNY', shop: '示例' },
      cash: { id: 5, amount: 123 }
    } as any } })
    expect(w.text()).not.toContain('已入库')
    const amount = w.get<HTMLInputElement>('input[inputmode=decimal]')
    expect(amount.element.value).toBe('1.23')
    await amount.setValue('1.29')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(save).toHaveBeenCalledWith('correct', { order_id: 7, cash_id: 5, previous: 123, amount: 129 }, expect.any(String))
  })
  it('拒绝重复行和缺少实付的批次，保留输入便于修改', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(11)
    const w = mount(PurchaseRecord, { props: { offer } })
    await w.get('textarea').setValue('a----b----c\na----b----c')
    await w.get('form').trigger('submit')
    expect(save).not.toHaveBeenCalled()
    await w.get('input[inputmode=decimal]').setValue('1')
    await w.get('form').trigger('submit')
    expect(w.text()).toContain('内容重复')
    expect(save).not.toHaveBeenCalled()
    await w.get('textarea').setValue('')
    expect(w.find('input[type=number]').exists()).toBe(false)
    await w.get('form').trigger('submit')
    expect(save).not.toHaveBeenCalled()
    expect(w.text()).toContain('未识别到有效卡密')
    await w.get('textarea').setValue('a----b----c')
    await w.get('form').trigger('submit')
    expect(save).toHaveBeenCalledWith('record_purchase', expect.objectContaining({
      product: 'account', quantity: 1, amount: 100, items: ['a----b----c']
    }), expect.any(String))
  })
  it('已扣费仍可单独标记未收到卡密，带上前次核对版本和服务流水号', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(11)
    const w = mount(BookAction, { props: {
      edit: { action: 'spent_phone', job: { id: 3 }, hold: { id: 11, unit_id: 20 } } as any,
      books: { orders: [], receipts: [], phone_reviews: [
        { id: 12, hold_id: 11, service_ref: 'TEST-REF', reason: 'timeout', delivery: 'unknown' }
      ] } as any
    } })
    await w.findAll('select')[0].setValue('missing')
    expect(w.text()).toContain('卡密异常单独保留')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(save).toHaveBeenCalledWith('spent_phone', expect.objectContaining({
      job_id: 3, hold_id: 11, previous_review: 12, review_reason: 'timeout',
      service_ref: 'TEST-REF', delivery_result: 'missing'
    }), expect.any(String))
    save.mockRestore()
  })
  it('任务结束后补记延迟收到的卡密，锁定原扣费流水，不再提交消耗操作', async () => {
    const save = vi.spyOn(bookAPI, 'save').mockResolvedValue(11)
    const w = mount(BookAction, { props: {
      edit: { action: 'review_phone', job: { id: 3, status: 'done' }, hold: { id: 11, unit_id: 20, state: 'used' } } as any,
      books: { orders: [], receipts: [], phone_reviews: [
        { id: 13, hold_id: 11, billing: 'used', service_ref: 'TEST-REF', reason: 'timeout', delivery: 'missing' }
      ] } as any
    } })
    expect(w.text()).toContain('库存和费用不变')
    expect(w.get('input[maxlength="128"]').attributes('readonly')).toBeDefined()
    expect(w.get('option[value="unknown"]').attributes('disabled')).toBeDefined()
    await w.findAll('select')[0].setValue('received')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(save).toHaveBeenCalledOnce()
    expect(save).toHaveBeenCalledWith('review_phone', expect.objectContaining({
      job_id: 3, hold_id: 11, previous_review: 13, review_reason: 'manual_review',
      service_ref: 'TEST-REF', delivery_result: 'received'
    }), expect.any(String))
    save.mockRestore()
  })
})
