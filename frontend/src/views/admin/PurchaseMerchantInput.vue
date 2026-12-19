<template>
  <div class="min-w-0">
    <label for="purchase-shop" class="input-label">商家名称</label>
    <div class="relative">
      <input id="purchase-shop" ref="input" v-model="query" required autocomplete="off" class="input pr-10"
        placeholder="输入或选择商家" role="combobox" aria-autocomplete="list"
        :aria-controls="expanded ? 'purchase-shops' : undefined" :aria-expanded="expanded" aria-describedby="purchase-shop-hint"
        :aria-activedescendant="active >= 0 ? 'purchase-shop-' + active : undefined"
        @focus="open = true" @click="open = true" @blur="close" @keydown="onKeydown" />
      <button v-if="options.length" type="button" tabindex="-1" :aria-label="expanded ? '收起商家名单' : '展开商家名单'"
        class="absolute inset-y-0 right-0 flex items-center px-3 text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
        @mousedown.prevent @click="toggle">
        <Icon name="chevronDown" size="sm" :class="{ 'rotate-180': expanded }" />
      </button>
    </div>
    <div id="purchase-shop-hint" aria-live="polite" class="mt-1.5 break-words text-xs leading-5 text-gray-500 dark:text-gray-400">
      <template v-if="linked">
        <span class="text-primary-700 dark:text-primary-400">{{ picked ? '已选' : '已匹配' }} {{ source(linked) }}</span>
        <span v-if="linked.label !== text.trim()"> · {{ linked.label }}</span>
        <a v-if="homepage" :href="homepage" target="_blank" rel="noopener noreferrer"
          class="ml-2 text-primary-600 hover:underline dark:text-primary-400">商家主页 ↗</a>
        <button v-if="linked.platform !== 'manual'" type="button" class="ml-2 underline" @click="useText">取消关联</button>
      </template>
      <template v-else-if="failed">名单加载失败，可直接输入商家名称</template>
      <template v-else-if="loading">正在读取商家名单…</template>
      <template v-else-if="exact.length > 1 && !manual">有多家同名商家，点选可关联，直接登记按手填处理</template>
      <template v-else-if="manual">按手填名称登记</template>
      <template v-else-if="!options.length">{{ text.trim() ? '未找到商家，可直接用输入的名称登记' : '登记过的商家会出现在这里' }}</template>
      <template v-else>支持现名、曾用名、拼音和首字母</template>
    </div>
    <div v-if="expanded" id="purchase-shops" ref="list" role="listbox" aria-label="商家名单"
      class="absolute inset-x-0 top-full z-20 mt-1 max-h-56 overflow-y-auto overscroll-contain rounded-xl border border-gray-200 bg-white p-1 shadow-lg dark:border-dark-600 dark:bg-dark-800"
      @mousedown.prevent>
      <div v-for="(shop, index) in options" :id="'purchase-shop-' + index" :key="shop.platform + ':' + shop.sourceId"
        role="option" :aria-selected="shop === linked" class="cursor-pointer rounded-lg px-3 py-2 text-sm hover:bg-gray-50 dark:hover:bg-dark-700"
        :class="{ 'bg-primary-50 dark:bg-primary-900/30': index === active }" @click="choose(shop)">
        <div class="flex items-center gap-2">
          <b class="min-w-0 flex-1 break-words font-medium text-gray-900 dark:text-gray-100">{{ shop.label }}</b>
          <span class="max-w-[45%] break-all text-right text-xs text-gray-500 dark:text-gray-400">{{ source(shop) }}</span>
          <Icon v-if="shop === linked" name="check" size="sm" class="shrink-0 text-primary-600" />
        </div>
        <div v-if="shop.previousNames.length" class="break-words text-xs leading-5 text-gray-500 dark:text-gray-400">
          曾用名 {{ shop.previousNames.join('、') }}
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { workspaceAPI, type ProcurementMerchant } from '@/api/workspace'
import Icon from '@/components/icons/Icon.vue'
import { nameMatcher } from '@/utils/nameSearch'
import { merchantHomepage, merchantLabel, merchantNames } from '@/utils/merchant'

const text = defineModel<string>({ required: true })
const emit = defineEmits<{ match: [merchant: ProcurementMerchant | undefined] }>()
const shops = shallowRef<ProcurementMerchant[]>([])
const loading = ref(true)
const failed = ref(false)
const open = ref(false)
const active = ref(-1)
const input = ref<HTMLInputElement>()
const list = ref<HTMLElement>()
const picked = shallowRef<DirectoryEntry>()
const manual = ref(false)
const directory = computed(() => shops.value.map(shop => ({
  ...shop, label: merchantLabel(shop.current, shop), previousNames: merchantNames(shop).previousNames
})))
type DirectoryEntry = typeof directory.value[number]

// Pinyin and substring matches are suggestions only. A name shared by
// multiple identities always needs an explicit choice to link a market shop.
const normalize = (name: string) => name.normalize('NFKC').trim().toLowerCase()
const exact = computed(() => {
  const key = normalize(text.value)
  return key ? directory.value.filter(shop => shop.names.some(name => normalize(name) === key)) : []
})
const options = computed(() => {
  if (picked.value || !text.value.trim()) return directory.value
  const matches = nameMatcher(text.value)
  const others = directory.value.filter(shop => !exact.value.includes(shop) && matches(...shop.names))
  return [...exact.value, ...others]
})
const expanded = computed(() => open.value && options.value.length > 0)
const linked = computed(() => picked.value ?? (!manual.value && exact.value.length === 1 ? exact.value[0] : undefined))
const homepage = computed(() => merchantHomepage(linked.value))
watch(linked, shop => emit('match', shop))

const query = computed({
  get: () => text.value,
  set(value: string) {
    text.value = value
    picked.value = undefined
    manual.value = false
    active.value = -1
    open.value = true
    if (list.value) list.value.scrollTop = 0
  }
})

onMounted(async () => {
  try {
    shops.value = await workspaceAPI.procurementMerchants()
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
})

function source(shop: ProcurementMerchant) {
  return shop.platform === 'manual' ? '手动登记' : shop.sourceId
}

function close() {
  open.value = false
  active.value = -1
}

function toggle() {
  if (expanded.value) return close()
  input.value?.focus()
  open.value = true
}

function choose(shop: DirectoryEntry) {
  picked.value = shop
  manual.value = false
  text.value = shop.names[0]
  close()
}

function useText() {
  picked.value = undefined
  manual.value = true
  close()
}

function onKeydown(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) {
    event.stopPropagation()
    return
  }
  if (event.key === 'Escape' && expanded.value) {
    event.stopPropagation()
    event.preventDefault()
    close()
  } else if (event.key === 'Enter') {
    event.preventDefault()
    const shop = options.value[active.value]
    if (shop) choose(shop)
    else close()
  } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    open.value = true
    const count = options.value.length
    if (!count) return
    const step = event.key === 'ArrowDown' ? 1 : -1
    active.value = active.value < 0 ? (step > 0 ? 0 : count - 1) : (active.value + step + count) % count
    nextTick(() => list.value?.children[active.value]?.scrollIntoView?.({ block: 'nearest' }))
  }
}
</script>
