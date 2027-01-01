<template>
  <el-input ref="input" :model-value="value" :type="visible ? 'text' : 'password'" readonly autocomplete="off" spellcheck="false">
    <template #suffix>
      <el-button link :icon="visible ? Hide : View" :aria-label="toggleLabel" :title="toggleLabel"
        @click="visible = !visible" />
    </template>
    <template #append><slot /></template>
  </el-input>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Hide, View } from '@element-plus/icons-vue'

const props = defineProps({ value: { type: String, required: true } })
const { t } = useI18n({ useScope: 'global' })
const visible = ref(false)
const input = ref()
const toggleLabel = computed(() => t(visible.value ? 'apiTokens.hideSecret' : 'apiTokens.showSecret'))
watch(() => props.value, () => { visible.value = false }, { flush: 'sync' })

// Browsers prevent manual copying from password fields.
async function select() {
  visible.value = true
  await nextTick()
  if (visible.value) input.value?.select()
}

defineExpose({ select })
</script>
