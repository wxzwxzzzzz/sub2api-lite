<script setup lang="ts">
import { onMounted, watchEffect } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import { t } from '@/messages'
import { useAppStore } from '@/stores/app'
import Toast from '@/components/common/Toast.vue'
import LoginHandoffHost from '@/components/account/LoginHandoffHost.vue'

const route = useRoute()
const appStore = useAppStore()

watchEffect(() => {
  document.title = t(String(route.meta.titleKey || 'nav.dashboard')) + ' · Sub2API Lite'
})

onMounted(() => {
  void appStore.fetchPublicSettings()
})
</script>

<template>
  <RouterView />
  <LoginHandoffHost />
  <Toast />
</template>
