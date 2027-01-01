<template>
  <div v-if="banner" class="feedback-banner">
    <CircleCheck :size="18" aria-hidden="true" />
    <span>{{ banner.message }}</span>
    <button type="button" :aria-label="$t('feedback.dismiss')" @click="feedback.dismiss(banner)">
      <X :size="16" aria-hidden="true" />
    </button>
  </div>
</template>

<script setup>
import { CircleCheck, X } from 'lucide-vue-next'
import { banner, feedback } from '@/utils/feedback'
</script>

<style scoped>
.feedback-banner {
  display: flex;
  gap: 10px;
  align-items: center;
  padding: 8px var(--ui-gap);
  color: var(--ui-text);
  border-bottom: 1px solid var(--ui-border);
  background: color-mix(in srgb, var(--el-color-success) 9%, var(--ui-surface));
  font-size: 14px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.feedback-banner > svg { color: color-mix(in srgb, var(--el-color-success) 75%, var(--ui-text)); flex: none; }
button {
  display: grid;
  place-items: center;
  margin-left: auto;
  width: 32px;
  height: 32px;
  color: inherit;
  flex: none;
  cursor: pointer;
  background: none;
  border: 0;
  border-radius: var(--style-radius-btn);
}
button:hover, button:focus-visible { background: var(--ui-soft); }
</style>
