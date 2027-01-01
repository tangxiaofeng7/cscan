<template>
  <el-alert class="read-failure" type="error" show-icon :closable="false">
    <template #title>
      <span>{{ message || t('readState.failed') }}</span>
      <el-button type="primary" link @click="$emit('retry')">{{ t('readState.retry') }}</el-button>
    </template>
  </el-alert>
</template>

<script setup>
import { useI18n } from 'vue-i18n'

defineProps({ message: String })
defineEmits(['retry'])
const { t } = useI18n()
</script>

<style scoped>
.read-failure { margin-block: 8px 14px; overflow-wrap: anywhere; }
.read-failure .el-button { margin-inline-start: 8px; }
</style>
