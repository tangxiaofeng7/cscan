<template>
  <div class="log-filters">
    <el-input ref="search" v-model="keyword" :aria-label="$t('container.searchLogs')" :placeholder="placeholder || $t('container.searchLogs')"
      :maxlength="maxlength"
      clearable @keyup.enter="$emit('submit')">
      <template #prefix><Search :size="16" aria-hidden="true" /></template>
    </el-input>
    <slot />
    <el-select v-model="level" class="log-level-select" :aria-label="$t('container.levelFilter')"
      @change="$emit('level-change')">
      <template #prefix><ListFilter :size="16" aria-hidden="true" /></template>
      <el-option :label="$t('container.allLevels')" value="all" />
      <el-option :label="$t('container.allWithDebug')" value="all_debug" />
      <el-option :label="groupErrors ? $t('container.errorAndAbove') : 'ERROR'" value="ERROR" />
      <el-option v-for="name in ['WARN', 'INFO', 'DEBUG']" :key="name" :label="name" :value="name" />
    </el-select>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { ListFilter, Search } from 'lucide-vue-next'

defineProps({ groupErrors: Boolean, placeholder: String, maxlength: Number })
defineEmits(['submit', 'level-change'])
const keyword = defineModel('keyword', { type: String, required: true })
const level = defineModel('level', { type: String, required: true })
const search = ref(null)
defineExpose({ focusSearch: () => search.value?.focus() })
</script>

<style scoped lang="scss">
.log-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  min-width: 0;
  > .el-input { flex: 2 1 185px; min-width: 0; }
  > :slotted(.el-select) { flex: 1 1 145px; min-width: 0; }
  .log-level-select { flex: 1 1 184px; min-width: 0; }
}
</style>
