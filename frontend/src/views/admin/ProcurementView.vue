<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { t } from '@/messages'
import { useRoute, useRouter } from 'vue-router'
import { findProduct, products, productUrl, type ProcurementProduct } from '@/utils/procurementProducts'
import type { ShopOffer } from './procurement'
import { purchaseDestination } from './purchaseDelivery'
import PurchaseBooks from './PurchaseBooks.vue'
import WriteRecovery from './WriteRecovery.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import ProcurementOffers from './ProcurementOffers.vue'
import PurchaseRecord from './PurchaseRecord.vue'

const sections = [
  ['market', 'procurement.quotes'],
  ['orders', 'procurement.orders'],
  ['quality', 'procurement.quality']
] as const
const route = useRoute()
const router = useRouter()
const section = computed(() => sections.find(item => item[0] === route.query.view)?.[0] ?? 'market')
const active = computed(() => findProduct(route.query.product) ?? products[0])
const selected = shallowRef<ShopOffer>()

function selectProduct(product: ProcurementProduct) {
  if (active.value.id !== product) void router.replace({ query: { product } })
}

function showOrder(id: number) {
  selected.value = undefined
  void router.replace(purchaseDestination(id))
}

watch(() => route.fullPath, () => { selected.value = undefined })
</script>

<template>
  <AppLayout>
    <nav class="mb-4 flex items-stretch gap-2 border-b border-gray-200 dark:border-dark-700 sm:gap-5"
      :aria-label="t('nav.procurement')">
      <button v-for="[key, label] in sections" :key="key" type="button" class="flex-1 border-b-2 px-1 pb-3 text-sm font-medium sm:flex-none"
        :class="section === key ? 'border-primary-600 text-primary-700 dark:text-primary-400' : 'border-transparent text-gray-600 dark:text-gray-300'"
        :aria-current="section === key ? 'page' : undefined" @click="router.replace({ query: { view: key } })">
        {{ t(label) }}
      </button>
    </nav>
    <WriteRecovery />
    <PurchaseBooks v-if="section !== 'market'" :key="section" :section="section" />
    <template v-else>
      <div role="group" :aria-label="t('procurement.products')"
        class="mb-4 grid grid-cols-2 gap-1 rounded-xl border border-gray-200 bg-white p-1 dark:border-dark-700 dark:bg-dark-800 sm:grid-cols-3 xl:flex">
        <button v-for="item in products" :key="item.id" type="button" :aria-pressed="active.id === item.id"
          :data-product="item.id"
          class="min-h-10 rounded-lg px-2 py-2 text-balance text-sm font-medium transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary-500 last:col-span-full xl:flex-auto xl:px-0.5 xl:text-[13px] xl:tracking-tight min-[1600px]:px-1.5 min-[1600px]:text-sm"
          :class="[
            { 'max-sm:col-span-full': item.id === 'gemini-pro-account' },
            active.id === item.id
              ? 'bg-primary-700 text-white shadow-sm'
              : 'text-gray-700 hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700'
          ]"
          @click="selectProduct(item.id)">
          {{ t(item.label) }}
        </button>
      </div>
      <KeepAlive>
        <ProcurementOffers :key="active.id" :product="active.id" :source-url="productUrl(active.id)"
          @register="selected = $event" />
      </KeepAlive>
      <PurchaseRecord v-if="selected && (active.kind === 'account' || active.kind === 'phone')" :offer="selected" :product="active.id"
        @close="selected = undefined" @saved="showOrder" />
    </template>
  </AppLayout>
</template>
