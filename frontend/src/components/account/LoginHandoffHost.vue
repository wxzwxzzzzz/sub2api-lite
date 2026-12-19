<template>
  <LoginHandoff v-if="handoffs.active" :key="manualAttempt(handoffs.active)" :job="handoffs.active"
    @close="handoffs.close()" @ended="handoffs.close(true)" />
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { useEventListener, useIntervalFn } from '@vueuse/core'
import { manualAttempt } from '@/api/purchaseBook'
import { useLoginHandoffs } from '@/stores/loginHandoffs'
import LoginHandoff from './LoginHandoff.vue'

const handoffs = useLoginHandoffs()
onMounted(handoffs.refresh)
useIntervalFn(handoffs.refresh, 3000)
useEventListener(document, 'visibilitychange', handoffs.refresh)
onBeforeUnmount(handoffs.stop)
</script>
