<template>
  <BaseDialog
    v-if="mobile" :show="!!anchor" :title="title" width="narrow" close-on-click-outside
    @close="emit('close')"
  >
    <slot />
  </BaseDialog>
  <Teleport v-else to="body">
    <div
      v-if="anchor"
      ref="panel"
      role="tooltip"
      :aria-label="title"
      class="fixed z-[9999] max-h-[calc(100dvh-1rem)] w-max max-w-[calc(100vw-1rem)] overflow-auto overscroll-contain rounded-lg shadow-xl"
      :style="{ left: `${position.left}px`, top: `${position.top}px` }"
      @mouseenter="emit('enter')"
      @mouseleave="emit('leave')"
    >
      <slot />
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { ref, watchPostEffect } from 'vue'
import { onClickOutside, onKeyStroke, useEventListener, useResizeObserver } from '@vueuse/core'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { getTooltipPosition } from '@/utils/floatingPanel'

const props = defineProps<{ anchor: HTMLElement | null; title: string; mobile: boolean }>()
const emit = defineEmits<{ close: []; enter: []; leave: [] }>()
const panel = ref<HTMLElement | null>(null)
const position = ref({ left: 0, top: 0 })

function reposition() {
  if (!props.anchor || !panel.value) return
  position.value = getTooltipPosition(
    props.anchor.getBoundingClientRect(),
    panel.value.getBoundingClientRect(),
    document.documentElement.clientWidth || window.innerWidth,
    window.innerHeight,
    'right',
  )
}

watchPostEffect(reposition)
useResizeObserver(panel, reposition)
useEventListener('resize', reposition)
onKeyStroke('Escape', () => {
  if (panel.value) emit('close')
})
onClickOutside(panel, event => {
  if (panel.value && !props.anchor?.contains(event.target as Node)) emit('close')
})
useEventListener('scroll', event => {
  if (panel.value && !panel.value.contains(event.target as Node)) emit('close')
}, { capture: true, passive: true })
</script>
