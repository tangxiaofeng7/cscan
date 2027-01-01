<template>
  <el-autocomplete ref="widget" v-bind="$attrs" :aria-label="ariaLabel" :debounce="0">
    <template v-if="$slots.prefix" #prefix><slot name="prefix" /></template>
  </el-autocomplete>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue'

defineOptions({ inheritAttrs: false })
const props = defineProps({ ariaLabel: { type: String, required: true } })
const widget = ref(null)

// Element Plus assigns literal "id" and a placeholder option on mount.
// Follow the exposed selection through changes, including Escape and clear.
watch(() => [
  widget.value?.inputRef?.ref, widget.value?.activated,
  widget.value?.suggestions, widget.value?.highlightedIndex, props.ariaLabel,
], async ([input, open, suggestions, index, label]) => {
  await nextTick()
  if (!input || input !== widget.value?.inputRef?.ref) return
  const combo = input.closest('[role="combobox"]')
  // Element Plus forwards the label only to the nested textbox.
  combo?.setAttribute('aria-label', label)
  const list = input.ownerDocument.getElementById(combo?.getAttribute('aria-owns'))
  if (list) input.setAttribute('aria-controls', list.id)
  else input.removeAttribute('aria-controls')
  const active = open && suggestions?.length && index >= 0 && list?.querySelector('[role="option"][aria-selected="true"]')
  if (active?.id) input.setAttribute('aria-activedescendant', active.id)
  else input.removeAttribute('aria-activedescendant')
}, { flush: 'post' })
</script>
