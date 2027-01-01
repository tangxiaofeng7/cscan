<template>
  <el-avatar :size="size" :src="localAvatarSrc(src)" :alt="name" class="account-avatar">
    <span v-if="name">{{ name.slice(0, 1).toUpperCase() }}</span>
    <el-icon v-else><User /></el-icon>
  </el-avatar>
</template>

<script setup>
import { User } from '@element-plus/icons-vue'
import { localAvatarSrc } from '@/utils/avatar'

defineProps({
  name: String,
  src: String,
  size: { type: Number, default: 80 }
})
</script>

<style scoped>
.account-avatar {
  background: var(--ui-soft);
  color: var(--ui-primary);
  font-weight: 600;
  font-size: calc(var(--el-avatar-size) * .4);
}
</style>
