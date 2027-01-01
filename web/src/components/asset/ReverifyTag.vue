<template>
  <el-tag class="reverify-tag" :type="result.type" size="small" :title="result.note">
    <el-icon v-if="result.loading" class="is-loading"><Loading /></el-icon>
    {{ result.label }}
  </el-tag>
</template>

<script setup>
import { Loading } from '@element-plus/icons-vue'

defineProps({ result: { type: Object, required: true } })
</script>

<style scoped>
.reverify-tag :deep(.el-tag__content) {
  display: flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
}
</style>
