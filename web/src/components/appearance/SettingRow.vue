<template>
  <div class="setting-row" :class="{ nested, disabled }">
    <span class="setting-label">
      <component v-if="icon" :is="icon" :size="15" aria-hidden="true" />
      {{ label }}
      <el-tooltip v-if="hint" :content="hint" placement="top" :popper-style="{ maxWidth: '250px' }">
        <button type="button" class="setting-help" :aria-label="hint">
          <CircleHelp :size="14" aria-hidden="true" />
        </button>
      </el-tooltip>
    </span>
    <slot>
      <div v-if="choices" class="segments" role="group" :aria-label="label">
        <button v-for="choice in choices" :key="choice" type="button" :aria-pressed="model === choice"
          :title="t('appearance.' + choice)" :aria-label="t('appearance.' + choice)"
          :disabled="disabled" @click="model = choice">
          <slot name="choice" :choice="choice">{{ t('appearance.' + choice) }}</slot>
        </button>
      </div>
      <el-switch v-else v-model="model" :aria-label="label" :disabled="disabled" />
    </slot>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { CircleHelp } from 'lucide-vue-next'

defineProps({
  label: { type: String, required: true },
  hint: String,
  icon: [Object, Function],
  choices: Array,
  nested: Boolean,
  disabled: Boolean
})
const model = defineModel()
const { t } = useI18n()
</script>
