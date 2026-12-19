<template>
  <component :is="url ? 'a' : 'span'" :href="url || undefined" :target="url ? '_blank' : undefined"
    :rel="url ? 'noopener noreferrer' : undefined" :title="title" class="break-words"
    :class="{ 'text-primary-600 hover:underline dark:text-primary-400': url }">
    {{ merchantLabel(shop, merchant) }}<Icon v-if="url" name="externalLink" size="xs" class="ml-1 inline align-baseline opacity-70" />
  </component>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { merchantHomepage, merchantLabel, merchantNames, type ShopProfile } from '@/utils/merchant'

const props = defineProps<{ shop: string; merchant?: ShopProfile | null }>()
const url = computed(() => merchantHomepage(props.merchant))
const title = computed(() => {
  const { name, currentName, previousNames } = merchantNames(props.merchant, props.merchant?.current || props.shop)
  const otherNames = previousNames.filter(n => n !== props.shop)
  return [
    url.value && '打开商家主页',
    props.shop && props.shop !== name && props.shop !== currentName && '登记时 ' + props.shop,
    otherNames.length > 0 && '曾用名 ' + otherNames.join('、')
  ].filter(Boolean).join(' · ') || undefined
})
</script>
