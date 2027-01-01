<template>
  <div class="inline-feedback" :class="type" :role="urgent ? 'alert' : 'status'"
    :aria-live="urgent ? undefined : 'polite'" aria-atomic="true">
    <template v-if="message">
      <component :is="icons[type]" :size="16" aria-hidden="true" />
      <span>{{ message }}</span>
      <button v-if="dismissible" type="button" :aria-label="$t('feedback.dismiss')" @click="$emit('dismiss')">
        <X :size="16" aria-hidden="true" />
      </button>
    </template>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { CircleCheck, CircleAlert, Clock3, TriangleAlert, X } from 'lucide-vue-next'
const icons = { success: CircleCheck, info: Clock3, warning: TriangleAlert, error: CircleAlert }
const props = defineProps({
  message: String,
  type: { type: String, default: 'success' },
  dismissible: Boolean
})
defineEmits(['dismiss'])
const urgent = computed(() => ['error', 'warning'].includes(props.type))
</script>

<style scoped>
.inline-feedback {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  max-width: 100%;
  font-size: 13px;
  line-height: 1.6;
  text-align: start;
  overflow-wrap: anywhere;
  white-space: pre-line;
  color: var(--ui-text);
}
.inline-feedback:empty { position: absolute; width: 1px; height: 1px; overflow: hidden; }
.inline-feedback > svg { flex: none; color: color-mix(in srgb, var(--el-color-success) 75%, var(--ui-text)); }
.info, .info > svg { color: var(--ui-muted); }
.error > svg { color: var(--el-color-danger); }
.warning > svg { color: var(--el-color-warning); }
button {
  display: grid;
  place-items: center;
  border: 0;
  padding: 4px;
  background: transparent;
  color: var(--ui-muted);
  cursor: pointer;
  border-radius: var(--style-radius-btn);
}
button:hover, button:focus-visible { color: var(--ui-text); background: var(--ui-soft); }
</style>
