<template>
  <el-select
    clearable
    :model-value="modelValue"
    :aria-label="$t('asset.targetView.allScopes')"
    :placeholder="$t('asset.targetView.allScopes')"
    class="target-filter-select"
    @update:model-value="handleChange"
  >
    <el-option
      v-for="opt in options"
      :key="opt.value"
      :label="opt.label"
      :value="opt.value"
    />
  </el-select>
</template>

<script setup>
import { useInventoryText } from '@/i18n/review-inventory'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps({
  modelValue: { type: String, default: '' },
})

const emit = defineEmits(['update:modelValue'])

const { t } = useI18n()

const label = useInventoryText()
const options = computed(() => [
  { value: '', label: t('asset.targetView.allScopes') },
  { value: 'unknown', label: label('unknown') },
  { value: 'internal', label: t('asset.targetView.internal') },
  { value: 'external', label: t('asset.targetView.external') },
])

function handleChange(val) {
  emit('update:modelValue', val || '')
}
</script>

<style scoped lang="scss">
.target-filter-select {
  width: 120px;
}
</style>
