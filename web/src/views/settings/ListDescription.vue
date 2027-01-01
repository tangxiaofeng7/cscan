<template>
  <el-tooltip v-if="text" ref="tooltip" :content="text" :trigger="['focus', 'hover']" :trigger-keys="[]" popper-class="full-text-tip">
    <span class="list-description" tabindex="0" @keydown.esc="tooltip?.hide()">{{ text }}</span>
  </el-tooltip>
  <span v-else>—</span>
</template>

<script setup>
import { ref } from 'vue'

const tooltip = ref()
defineProps({ text: String })
</script>

<style scoped>
.list-description {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
@media (max-width: 767px) {
  .list-description {
    white-space: normal;
    word-break: normal;
    overflow-wrap: anywhere;
  }
}
</style>
