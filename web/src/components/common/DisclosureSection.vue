<template>
  <div class="disclosure">
    <div class="disclosure-bar">
      <h3>
        <button
          :id="buttonId"
          class="disclosure-button"
          type="button"
          :aria-expanded="expanded"
          :aria-controls="panelId"
          :aria-describedby="summary ? descriptionId : undefined"
          @click="toggle"
        >
          <span>{{ label }}</span>
          <ChevronRight :size="16" aria-hidden="true" />
        </button>
      </h3>
      <span v-if="summary" :id="descriptionId" class="disclosure-summary">{{ summary }}</span>
      <span v-if="$slots.control" class="disclosure-control" @keydown="onControlKey">
        <slot name="control" :label="label" />
      </span>
    </div>
    <el-collapse-transition>
      <div v-show="expanded" :id="panelId" role="group" :aria-labelledby="buttonId" :inert="!expanded">
        <div class="disclosure-body"><slot /></div>
      </div>
    </el-collapse-transition>
  </div>
</template>

<script setup>
import { computed, useId } from 'vue'
import { ElCollapseTransition } from 'element-plus'
import { ChevronRight } from 'lucide-vue-next'

const props = defineProps({
  name: { type: String, required: true },
  label: { type: String, required: true },
  summary: { type: String, default: '' }
})
const open = defineModel({ type: Array, required: true })
const id = useId()
const buttonId = id + '-button'
const panelId = id + '-panel'
const descriptionId = id + '-description'
const expanded = computed(() => open.value.includes(props.name))

function onControlKey(event) {
  const input = event.target
  if (!input.matches('input[type=checkbox][role=switch]')) return
  // ElSwitch already handles Enter, but Firefox may also submit the form.
  if (event.key === 'Enter') event.preventDefault()
  // Activate inside the key event. The default Space click is cancelled by
  // ElSwitch and can otherwise revert the native checked state after Vue renders.
  if (event.key === ' ') {
    event.preventDefault()
    if (!event.repeat) input.click()
  }
}

function toggle() {
  open.value = expanded.value
    ? open.value.filter(name => name !== props.name)
    : [...open.value, props.name]
}
</script>

<style scoped>
.disclosure {
  container-type: inline-size;
  margin-bottom: 10px;
  border: 1px solid var(--ui-border);
  border-radius: 9px;
  overflow: hidden;
}
.disclosure-bar {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px 10px;
  padding-inline: 12px;
  background: var(--el-fill-color-lighter);
}
.disclosure-bar h3 {
  margin: 0;
  font: 500 14px/1.45 var(--style-font-sans, sans-serif);
}
.disclosure-button {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 46px;
  padding: 6px 0;
  background: none;
  border: 0;
  color: var(--ui-text);
  font: inherit;
  text-align: start;
  overflow-wrap: anywhere;
  cursor: pointer;
}
.disclosure-button svg { flex: none; order: -1; }
.disclosure-button[aria-expanded=true] svg { transform: rotate(90deg); }
.disclosure-button:hover, .disclosure-button[aria-expanded=true] { color: var(--ui-ink); }
.disclosure-bar .disclosure-button:focus-visible { outline-offset: -2px; }
.disclosure-control { display: inline-flex; align-items: center; min-height: 32px; }
.disclosure-summary {
  grid-column: 1 / -1;
  grid-row: 2;
  min-width: 0;
  padding-bottom: 8px;
  color: var(--ui-muted);
  font-size: 12px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.disclosure-body { padding: var(--ui-gap) var(--ui-gap) 4px; }
@container (min-width: 640px) {
  .disclosure-bar { grid-template-columns: minmax(0, 1fr) minmax(0, auto) auto; }
  .disclosure-summary {
    grid-column: 2;
    grid-row: 1;
    padding: 0;
    max-width: 55cqi;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
}
</style>
