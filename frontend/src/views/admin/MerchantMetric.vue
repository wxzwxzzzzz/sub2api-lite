<template>
  <span :class="{ 'font-bold': typeof value === 'number' && value !== 0 }">
    {{ currency && typeof value === 'number' ? money(value, currency) : value }}
  </span>
</template>

<script setup lang="ts">
import { money } from '@/api/purchaseBook'

defineProps<{ value: number | string; currency?: string }>()
</script>
