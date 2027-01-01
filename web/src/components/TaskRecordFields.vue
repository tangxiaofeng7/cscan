<template>
  <section class="record-fields" :aria-label="t('task.basicInfo')">
    <div class="record-fields-heading">
      <h2>{{ t('task.basicInfo') }}</h2>
      <span v-if="dirty" role="status">{{ t('task.unsaved') }}</span>
    </div>
    <div class="record-identity" :class="{ paired: !!$slots.organization }">
      <el-form-item :label="label" prop="name" label-position="top">
        <el-input :model-value="modelValue" :placeholder="placeholder" @update:model-value="emit('update:modelValue', $event)" />
      </el-form-item>
      <slot name="organization" />
    </div>
    <slot />
  </section>
</template>

<script setup>
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
defineProps({ modelValue: String, label: String, placeholder: String, dirty: Boolean })
const emit = defineEmits(['update:modelValue'])
</script>

<style scoped>
.record-fields { container-type: inline-size; margin-bottom: var(--ui-gap); border-bottom: 1px solid var(--ui-border); }
.record-fields-heading { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 12px; }
.record-fields-heading h2 { color: var(--ui-text); font-size: 16px; font-weight: 550; margin: 0; }
.record-fields-heading span { color: var(--ui-muted); font-size: 13px; }
.record-identity { display: grid; grid-template-columns: minmax(0, 1fr); }
@container (min-width: 640px) {
  .record-identity.paired { grid-template-columns: minmax(0, 3fr) minmax(0, 2fr); gap: 16px; }
}
</style>
