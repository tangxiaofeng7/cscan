<template>
  <el-select
    clearable
    :model-value="modelValue"
    :aria-label="$t('asset.targetView.allStatuses')"
    :placeholder="$t('asset.targetView.allStatuses')"
    class="target-filter-select"
    @update:model-value="handleChange"
  >
    <el-option
      v-for="opt in options"
      :key="opt.value"
      :label="opt.label"
      :value="opt.value"
    >
      <div class="filter-option">
        <span class="color-dot" :style="{ background: opt.color }" />
        <span>{{ opt.label }}</span>
      </div>
    </el-option>
  </el-select>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps({
  modelValue: { type: String, default: '' },
})

const emit = defineEmits(['update:modelValue'])

const { t } = useI18n()

// 对齐 open-asm 色板：Pending 黄 / In Progress 紫 / Completed 绿 / Failed 红 / Cancelled 灰
const options = computed(() => [
  { value: 'partial', label: t('task.partial'), color: '#d99016' },
  { value: 'unknown', label: t('task.unknown'), color: '#9ca3af' },
  { value: 'pending', label: t('asset.targetView.statusPending'), color: '#eab308' },
  { value: 'in_progress', label: t('asset.targetView.statusInProgress'), color: '#a855f7' },
  { value: 'completed', label: t('asset.targetView.statusCompleted'), color: '#22c55e' },
  { value: 'failed', label: t('asset.targetView.statusFailed'), color: '#ef4444' },
  { value: 'cancelled', label: t('asset.targetView.statusCancelled'), color: '#6b7280' },
])

function handleChange(val) {
  emit('update:modelValue', val || '')
}
</script>

<style scoped lang="scss">
.target-filter-select {
  width: 130px;
}

.filter-option {
  display: flex;
  align-items: center;
  gap: 8px;

  .color-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;
  }
}
</style>
