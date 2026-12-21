<template>
  <header class="glass sticky top-0 z-30 border-b border-gray-200/50 dark:border-dark-700/50">
    <div class="flex h-16 items-center justify-between gap-1 px-3 sm:gap-3 sm:px-4 md:px-6 lg:px-8">
      <div class="flex min-w-0 items-center gap-1 sm:gap-3">
        <button type="button" class="btn-ghost btn-icon lg:hidden" :aria-label="t('common.toggleMenu')" @click="app.toggleMobileSidebar">
          <Icon name="menu" size="md" />
        </button>
        <h1 class="text-base font-semibold sm:text-lg text-gray-900 dark:text-white">{{ t(String(route.meta.titleKey || 'nav.dashboard')) }}</h1>
      </div>
      <div class="flex shrink-0 items-center gap-1 sm:gap-3">
        <LocaleSwitcher />
        <button v-if="siteConsole" class="btn-ghost px-2 py-2 text-sm sm:px-3" type="button" @click="leaveConsole">
          {{ zh ? '退出登录' : 'Sign out' }}
        </button>
      </div>
    </div>
  </header>
</template>

<script setup lang="ts">
import { useRoute } from 'vue-router'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import { useAppStore } from '@/stores/app'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import { siteConsole } from '@/api/url'
import { leaveConsole } from '@/siteOwner'

const app = useAppStore()
const route = useRoute()
</script>
