<template>
  <span class="action-mark" aria-hidden="true">
    <CircleCheck v-if="show" :size="16" />
  </span>
</template>

<script setup>
import { CircleCheck } from 'lucide-vue-next'
defineProps({ show: Boolean })
</script>

<style scoped>
.action-mark {
  display: inline-grid;
  place-items: center;
  margin-inline-start: 5px;
  width: 16px;
  height: 16px;
  flex: none;
  vertical-align: middle;
  color: color-mix(in srgb, var(--el-color-success) 75%, var(--ui-text));
}
@media (prefers-reduced-motion: no-preference) {
  svg { animation: appear .14s ease-out; }
  @keyframes appear { from { opacity: 0; transform: scale(.8); } }
}
</style>
