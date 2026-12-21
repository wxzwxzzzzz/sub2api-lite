<script setup lang="ts">
import { computed, shallowRef } from 'vue'
import { onClickOutside } from '@vueuse/core'
import Icon from '@/components/icons/Icon.vue'
import { availableLocales, locale as currentCode, setLocale, zh, type Locale } from '@/messages/locale'
import { useAppStore } from '@/stores/app'

const app = useAppStore()
const isOpen = shallowRef(false)
const dropdownRef = shallowRef<HTMLElement>()
const currentLocale = computed(() => availableLocales.find(item => item.code === currentCode.value))
onClickOutside(dropdownRef, () => { isOpen.value = false })

function selectLocale(code: Locale) {
  isOpen.value = false
  try {
    setLocale(code)
  } catch {
    app.showError(zh.value ? '无法保存语言偏好，请检查浏览器存储设置。' : 'Cannot save language. Check browser storage settings.')
  }
}
</script>

<template>
  <div ref="dropdownRef" class="relative" @keydown.esc="isOpen = false">
    <button
      type="button"
      :aria-expanded="isOpen"
      :aria-label="zh ? '切换语言' : 'Switch language'"
      @click="isOpen = !isOpen"
      class="flex items-center gap-1.5 rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700"
      :title="currentLocale?.name"
    >
      <span class="text-base">{{ currentLocale?.flag }}</span>
      <span class="hidden sm:inline">{{ currentCode.toUpperCase() }}</span>
      <Icon
        name="chevronDown"
        size="xs"
        class="text-gray-400 transition-transform duration-200"
        :class="{ 'rotate-180': isOpen }"
      />
    </button>

    <transition name="dropdown">
      <div
        v-if="isOpen"
        class="absolute right-0 z-50 mt-1 w-32 overflow-hidden rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-700 dark:bg-dark-800"
      >
        <button
          v-for="locale in availableLocales"
          :key="locale.code"
          type="button"
          @click="selectLocale(locale.code)"
          class="flex w-full items-center gap-2 px-3 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
          :class="{
            'bg-primary-50 text-primary-600 dark:bg-primary-900/20 dark:text-primary-400':
              locale.code === currentCode
          }"
        >
          <span class="text-base">{{ locale.flag }}</span>
          <span>{{ locale.name }}</span>
          <Icon v-if="locale.code === currentCode" name="check" size="sm" class="ml-auto text-primary-500" />
        </button>
      </div>
    </transition>
  </div>
</template>

<style scoped>
.dropdown-enter-active,
.dropdown-leave-active {
  transition: all 0.15s ease;
}

.dropdown-enter-from,
.dropdown-leave-to {
  opacity: 0;
  transform: scale(0.95) translateY(-4px);
}
</style>
