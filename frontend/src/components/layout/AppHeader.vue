<template>
  <header class="glass sticky top-0 z-30 border-b border-gray-200/50 dark:border-dark-700/50">
    <div class="flex h-16 items-center gap-3 px-4 md:px-6 lg:px-8">
      <button type="button" class="btn-ghost btn-icon lg:hidden" :aria-label="t('common.toggleMenu')" @click="app.toggleMobileSidebar">
        <Icon name="menu" size="md" />
      </button>
      <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t(String(route.meta.titleKey || 'nav.dashboard')) }}</h1>
    </div>
  </header>
</template>

<script setup lang="ts">
import { useRoute } from 'vue-router'
import { t } from '@/messages'
import { useAppStore } from '@/stores/app'
import Icon from '@/components/icons/Icon.vue'

const app = useAppStore()
const route = useRoute()
</script>
