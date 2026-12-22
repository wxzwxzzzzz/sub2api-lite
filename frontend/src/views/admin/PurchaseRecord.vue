<template>
  <BaseDialog v-if="canRegister" show :title="t('procurement.register')" @close="close">
    <form id="purchase-record" autocomplete="off" class="space-y-4 text-sm" @submit.prevent="save">
      <div v-if="offer" class="space-y-1.5 rounded-xl bg-gray-50 p-3 dark:bg-dark-800">
        <div class="flex flex-wrap items-center gap-2">
          <MerchantName class="font-semibold" :shop="shop" :merchant="offer.merchant" />
          <span class="text-xs text-gray-500">{{ kindLabel }}</span>
        </div>
        <p class="break-words text-xs leading-5 text-gray-500">{{ offer.sourceTitle }}</p>
      </div>
      <div v-else class="relative grid grid-cols-[minmax(0,1fr)_6.5rem] items-start gap-3 sm:grid-cols-[minmax(0,1fr)_8rem]">
        <PurchaseMerchantInput v-model="shop" @match="merchant = $event" />
        <label>{{ zh ? '类别' : 'Type' }}<select v-model="kind" class="input">
          <option value="account">{{ zh ? names.account : 'Account' }}</option><option value="phone">{{ zh ? names.phone : 'SMS' }}</option>
        </select></label>
      </div>
      <div class="space-y-2">
        <div class="flex items-center justify-between gap-3">
          <label for="purchase-delivery">{{ zh ? '卡密' : 'Delivery codes' }}</label>
          <b class="text-xs tabular-nums text-primary-600 dark:text-primary-400" aria-live="polite">{{ zh ? `已识别 ${quantity} 份` : `${quantity} recognized` }}</b>
        </div>
        <textarea id="purchase-delivery" v-model="text" required rows="6" spellcheck="false"
          class="input resize-y font-mono text-sm"
          :placeholder="deliveryPlaceholder" />
        <p class="text-xs text-gray-500">{{ formatHint }}</p>
        <p v-if="invalidLines.length" class="text-xs text-amber-700 dark:text-amber-400">
          {{ zh ? '格式不符，将跳过以下行' : 'Skipping invalid lines' }} {{ invalidLines.slice(0, 6).join(zh ? '、' : ', ') }}{{ invalidLines.length > 6 ? '…' : '' }}
        </p>
      </div>
      <label>{{ zh ? `实付总额（${currency}）` : `Total paid (${currency})` }}
        <input v-model.trim="amount" required class="input" inputmode="decimal" :placeholder="zh ? '含手续费，免费填 0' : 'Include fees, enter 0 if free'" />
      </label>
      <div v-if="total != null && quantity > 0" class="flex justify-between text-xs text-gray-500" aria-live="polite">
        <span>{{ zh ? `共 ${quantity} 份 · 实付` : `${quantity} units · Paid` }} {{ money(total, currency) }}</span>
        <span>{{ zh ? '平均每份' : 'Per unit' }} {{ money(Math.round(total / quantity), currency) }}</span>
      </div>
      <p v-if="problem" role="alert" class="text-sm text-rose-600">{{ problem }}</p>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="saving" @click="close">{{ t('common.cancel') }}</button>
      <button type="submit" form="purchase-record" class="btn btn-primary" :disabled="saving">
        {{ saving ? (zh ? '保存中…' : 'Saving…') : (zh ? '记账并入库' : 'Record and stock') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import { findProduct } from '@/utils/procurementProducts'
import { parseDelivery } from './purchaseDelivery'
import PurchaseMerchantInput from './PurchaseMerchantInput.vue'
import MerchantName from '@/components/common/MerchantName.vue'
import type { ShopOffer } from './procurement'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { bookAPI, minor, money, names, type Product } from '@/api/purchaseBook'
import type { ProcurementMerchant, ProcurementProduct } from '@/api/workspace'

const props = defineProps<{
  offer?: ShopOffer
  product?: ProcurementProduct
}>()
const emit = defineEmits<{ close: []; saved: [id: number] }>()
const { offer } = props
const category = findProduct(props.product)
const canRegister = !props.product || category?.kind === 'account' || category?.kind === 'phone'
const kind = ref<Product>(category?.kind === 'phone' ? 'phone' : 'account')
const kindLabel = computed(() => category ? t(category.label) : (zh.value ? names[kind.value] : 'Account'))
const deliveryPlaceholder = computed(() => kind.value === 'phone'
  ? (zh.value ? '粘贴接码卡密，每行一份' : 'Paste SMS codes, one per line')
  : (zh.value ? '粘贴卡密，每行一份，自动跳过说明和空行' : 'Paste one account per line. Blank lines are skipped.'))
const shop = ref(offer?.sourceStoreName?.trim() || offer?.sourceName?.trim() || offer?.sourceId || '')
const merchant = shallowRef<ProcurementMerchant>()
const text = ref('')
const amount = ref('')
const currency = offer?.currency || 'CNY'
const formatHint = computed(() => kind.value === 'phone'
  ? (zh.value ? '自动跳过空行。如有「卡密内容」标题，从下一行开始识别。' : 'Blank lines are skipped. Parsing starts after the delivery header, if present.')
  : (zh.value ? '仅识别 帐号----密码----2fa 格式，三段均不能为空' : 'Use account----password----2fa with all three fields filled in.'))
const parsed = computed(() => parseDelivery(text.value, kind.value))
const items = computed(() => parsed.value.items)
const invalidLines = computed(() => parsed.value.invalidLines)
const quantity = computed(() => items.value.length)
const total = computed(() => {
  try { return minor(amount.value) } catch { return null }
})
const problem = ref('')
const saving = ref(false)
const request = crypto.randomUUID()

function close() {
  if (!saving.value) emit('close')
}

async function save() {
  if (saving.value || !canRegister) return
  saving.value = true
  problem.value = ''
  try {
    if (!shop.value.trim()) throw new Error(zh.value ? '请填写商家名称' : 'Enter the shop name')
    const paid = total.value
    if (paid == null) throw new Error(zh.value ? '请输入最多两位小数的金额' : 'Enter an amount with up to two decimal places')
    if (!quantity.value) throw new Error((zh.value ? '未识别到有效卡密。' : 'No valid entries. ') + formatHint.value)
    if (quantity.value > 10000)
      throw new Error(zh.value ? '每批请登记 1 至 10000 份' : 'Enter 1 to 10,000 units per batch')
    const seen = new Map<string, number>()
    for (const [i, line] of items.value.entries()) {
      if (seen.has(line)) throw new Error(zh.value ? '第 ' + (i + 1) + ' 份与第 ' + seen.get(line) + ' 份内容重复，请核对' : `Duplicate entries ${i + 1} and ${seen.get(line)}`)
      seen.set(line, i + 1)
    }
    const id = await bookAPI.save('record_purchase', {
      shop: merchant.value?.current ?? shop.value.trim(), source_id: offer?.sourceId ?? merchant.value?.sourceId,
      platform: merchant.value?.platform, url: offer?.url,
      product: kind.value, title: offer?.sourceTitle,
      unit_price: offer?.price != null && offer.currency === currency ? Math.round(offer.price * 100) : undefined,
      quantity: quantity.value, items: items.value, currency, amount: paid
    }, request)
    emit('saved', id)
  } catch (e) {
    problem.value = (e as Error).message || (zh.value ? '保存结果待核对，请先查看我的采购' : 'Check My purchases to confirm whether the record was saved.')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
label {
  @apply grid min-w-0 gap-1.5 text-[13px] font-medium text-gray-700 dark:text-gray-200;
}
</style>
