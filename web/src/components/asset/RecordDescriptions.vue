<template>
  <el-descriptions class="record-descriptions" :column="compact ? 1 : columns"
    :direction="compact ? 'vertical' : 'horizontal'" border>
    <slot />
  </el-descriptions>
</template>

<script setup>
import { onBeforeUnmount, ref } from 'vue'

defineProps({ columns: { type: Number, default: 2 } })
const narrow = window.matchMedia?.('(max-width: 720px)')
const compact = ref(!!narrow?.matches)
function update(event) { compact.value = event.matches }
narrow?.addEventListener('change', update)
onBeforeUnmount(() => narrow?.removeEventListener('change', update))
</script>

<style scoped>
@media (max-width: 720px) {
  .record-descriptions :deep(.el-descriptions__label) {
    word-break: normal;
    overflow-wrap: normal;
    white-space: normal;
  }
  .record-descriptions :deep(.el-descriptions__content) { overflow-wrap: anywhere; }
}
</style>
