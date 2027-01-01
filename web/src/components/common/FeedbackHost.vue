<template>
  <Teleport to="body">
    <div class="feedback-live" aria-live="polite" aria-atomic="true">
      <span v-if="announcement" :key="announcement.version">{{ announcement.message }}</span>
    </div>
    <div class="feedback-stack">
      <FeedbackToast v-for="item in toasts" :key="item.id" :item="item" />
    </div>
  </Teleport>
</template>

<script setup>
import { onBeforeUnmount, watch } from 'vue'
import { announcement, feedback, toasts } from '@/utils/feedback'
import FeedbackToast from './FeedbackToast.vue'

watch(announcement, (entry, _, onCleanup) => {
  if (!entry) return
  const timer = setTimeout(() => {
    if (announcement.value === entry) announcement.value = null
  }, 3200)
  onCleanup(() => clearTimeout(timer))
}, { immediate: true })
onBeforeUnmount(feedback.closeAll)
</script>

<style scoped>
.feedback-live {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
.feedback-stack {
  position: fixed;
  inset: max(16px, env(safe-area-inset-top)) 0 auto;
  display: grid;
  justify-items: center;
  gap: 8px;
  z-index: 10000;
  pointer-events: none;
}
</style>
