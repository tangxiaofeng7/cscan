<template>
  <button ref="trigger" type="button" class="row-menu" aria-haspopup="menu" :aria-expanded="open"
    @click="prepare" @keydown.down.prevent="prepare">
    {{ label }}
  </button>
  <el-dropdown v-if="prepared" ref="menu" trigger="click" placement="bottom-end" :persistent="false"
    virtual-triggering :virtual-ref="trigger" @visible-change="visibilityChanged">
    <template #dropdown><slot :trigger="trigger" /></template>
  </el-dropdown>
</template>

<script setup>
import { nextTick, onBeforeUnmount, ref } from 'vue'

defineProps({ label: { type: String, required: true } })
const trigger = ref(null)
const menu = ref(null)
const prepared = ref(false)
const open = ref(false)

function visibilityChanged(visible) {
  open.value = visible
  if (visible) document.addEventListener('keydown', cancelMenu, true)
  else document.removeEventListener('keydown', cancelMenu, true)
}

// On WebKit a pointer press can leave focus on the table while the popup opens.
// Only a pending/open row listens for Escape, including during the transition.
function cancelMenu(event) {
  if (event.key !== 'Escape' || event.isComposing) return
  event.preventDefault()
  event.stopPropagation()
  visibilityChanged(false)
  prepared.value = false
  nextTick(() => trigger.value?.focus({ preventScroll: true }))
}
onBeforeUnmount(() => document.removeEventListener('keydown', cancelMenu, true))

// 未使用的行只渲染原生按钮。首次展开后由 Element Plus 管理同一按钮的交互。
async function prepare() {
  trigger.value?.focus({ preventScroll: true })
  if (!open.value) document.addEventListener('keydown', cancelMenu, true)
  if (prepared.value) return
  prepared.value = true
  await nextTick()
  if (prepared.value) menu.value?.handleOpen()
}
</script>

<style scoped>
.row-menu {
  display: inline-flex;
  align-items: center;
  padding: 0;
  border: 0;
  background: none;
  font: inherit;
  font-size: 13px;
  line-height: 1.6;
  color: var(--ui-text);
  cursor: pointer;
}
.row-menu:hover { color: var(--ui-ink); }
.row-menu:focus-visible { outline: 2px solid currentColor; }
.row-menu::after {
  content: '';
  width: 5px;
  height: 5px;
  border: solid currentColor;
  border-width: 0 1px 1px 0;
  margin: 0 3px 3px 6px;
  transform: rotate(45deg);
}
</style>
