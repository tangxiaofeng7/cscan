<template>
  <div class="el-message feedback-toast" :class="'el-message--' + item.type"
    @mouseenter="hovered = true" @mouseleave="hovered = false"
    @focusin="focused = true" @focusout="focused = false">
    <component :is="icons[item.type]" class="feedback-icon" :size="18" aria-hidden="true" />
    <span class="el-message__content" :role="item.urgent ? 'alert' : undefined">{{ item.message }}</span>
    <button v-if="item.urgent" type="button" :aria-label="$t('feedback.dismiss')" @click="feedback.dismiss(item)">
      <X :size="16" aria-hidden="true" />
    </button>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'
import { CircleCheck, CircleAlert, Info, TriangleAlert, X } from 'lucide-vue-next'
import { feedback } from '@/utils/feedback'

const props = defineProps({ item: { type: Object, required: true } })
const icons = { success: CircleCheck, info: Info, warning: TriangleAlert, error: CircleAlert }
const hovered = ref(false)
const focused = ref(false)
// 同一操作从错误变为成功会移除关闭按钮，浏览器不一定触发 focusout。
watch(() => props.item.urgent, urgent => {
  if (!urgent) focused.value = false
})

let remaining
watch([() => props.item, () => hovered.value || focused.value], ([item, paused], [previous], onCleanup) => {
  if (item !== previous) remaining = item.duration
  if (paused) return
  const start = performance.now()
  const timer = setTimeout(() => feedback.dismiss(item), remaining)
  onCleanup(() => {
    clearTimeout(timer)
    remaining = Math.max(0, remaining - (performance.now() - start))
  })
}, { immediate: true })
</script>

<style scoped>
.el-message.feedback-toast {
  position: relative;
  inset: auto;
  transform: none;
  width: fit-content;
  max-width: min(540px, calc(100vw - 32px));
  gap: 10px;
  pointer-events: auto;
  animation: feedback-enter .16s ease-out;
}
.feedback-icon {
  color: color-mix(in srgb, var(--el-message-text-color) 78%, var(--ui-text));
  flex: none;
}
.el-message__content {
  min-width: 0;
  max-height: 22dvh;
  overflow: auto;
  white-space: pre-line;
  overflow-wrap: anywhere;
}
button {
  display: grid;
  place-items: center;
  border: 0;
  padding: 0;
  background: transparent;
  color: var(--ui-muted);
  cursor: pointer;
  width: 28px;
  height: 28px;
  margin: -4px -6px -4px 0;
  border-radius: var(--style-radius-btn);
  flex: none;
}
button:hover, button:focus-visible { background: var(--ui-soft); color: var(--ui-text); }
@keyframes feedback-enter {
  from { opacity: 0; transform: translateY(-4px); }
}
@media (prefers-reduced-motion: reduce) {
  .el-message.feedback-toast { animation: none; }
}
</style>
