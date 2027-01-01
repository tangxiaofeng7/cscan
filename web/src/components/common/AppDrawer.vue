<template>
  <Teleport to="body" :disabled="!appendToBody">
    <div ref="host" class="drawer-host">
      <el-drawer
        v-bind="$attrs"
        class="app-drawer"
        modal-class="app-drawer-mask"
        :model-value="modelValue"
        :size="size"
        :before-close="requestClose"
        :close-on-click-modal="!locked"
        :close-on-press-escape="!locked && closeOnPressEscape"
        :show-close="!locked && showClose"
      >
        <template v-if="$slots.header" #header="scope"><slot name="header" v-bind="scope" /></template>
        <slot />
        <template v-if="$slots.footer" #footer><slot name="footer" /></template>
      </el-drawer>
    </div>
  </Teleport>
  <el-dialog
    v-if="pendingClose"
    :model-value="true"
    :title="$t('drawer.closeTitle')"
    width="400px"
    class="drawer-close-confirm"
    append-to-body
    align-center
    :show-close="false"
    :close-on-click-modal="false"
    @opened="focusContinue"
    @close="keepOpen"
  >
    {{ $t(readOnly ? 'drawer.closeView' : 'drawer.closeForm') }}
    <template #footer>
      <el-button ref="continueButton" @click="keepOpen">{{ $t(readOnly ? 'drawer.keepViewing' : 'drawer.keepEditing') }}</el-button>
      <el-button type="primary" @click="confirmClose">{{ $t('drawer.closeAction') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { nextTick, onBeforeUnmount, onMounted, shallowRef, watch } from 'vue'

defineOptions({ inheritAttrs: false })
const props = defineProps({
  modelValue: Boolean,
  size: { type: [String, Number], default: '600px' },
  appendToBody: Boolean,
  readOnly: Boolean,
  locked: Boolean,
  showClose: { type: Boolean, default: true },
  closeOnPressEscape: { type: Boolean, default: true },
  beforeClose: Function,
  hasDiscardGuard: Boolean
})

// 遮罩、关闭按钮和 Escape 共用 before-close。用原生监听区分当前层遮罩，
// 避免 Vue 捕获监听提前标记内部控件的点击。按下、松开位置仍由 Element Plus 校验。
const host = shallowRef(null)
let fromMask = false
function isOwnMask(target) {
  return target.classList?.contains('app-drawer-mask') && target.closest('.drawer-host') === host.value
}
function preserveFocus(event) {
  // 遮罩不抢走输入焦点，确认框取消后可回到原控件。
  if (event.button === 0 && isOwnMask(event.target)) event.preventDefault()
}
function rememberSource({ target }) {
  fromMask = isOwnMask(target)
}
function clearSource() {
  fromMask = false
}
onMounted(() => {
  host.value.addEventListener('mousedown', preserveFocus, true)
  host.value.addEventListener('click', rememberSource, true)
  host.value.addEventListener('click', clearSource)
})
onBeforeUnmount(() => {
  closeVersion++
  host.value.removeEventListener('mousedown', preserveFocus, true)
  host.value.removeEventListener('click', rememberSource, true)
  host.value.removeEventListener('click', clearSource)
})

const pendingClose = shallowRef(null)
let closeVersion = 0
const continueButton = shallowRef(null)
function focusContinue() {
  const button = continueButton.value?.$el
  if (button?.closest('.drawer-close-confirm') === document.activeElement) button.focus({ preventScroll: true })
}
function finish(done) {
  if (props.beforeClose) props.beforeClose(done)
  else done()
}
function requestClose(done) {
  if (props.locked || !props.modelValue || pendingClose.value) return
  if (!fromMask || (props.hasDiscardGuard && props.beforeClose)) return finish(done)
  closeVersion++
  pendingClose.value = done
}
function keepOpen() {
  pendingClose.value = null
}
async function confirmClose() {
  const done = pendingClose.value
  if (!done) return
  const version = closeVersion
  keepOpen()
  // Let the confirmation release the drawer's focus trap before closing it.
  // Otherwise the same drawer remains paused when it opens again.
  await nextTick()
  if (version === closeVersion && props.modelValue && !props.locked) finish(done)
}

// 开始保存或父组件关闭时，作废未确认的关闭操作。
watch([() => props.modelValue, () => props.locked], () => {
  closeVersion++
  keepOpen()
}, { flush: 'sync' })
</script>

<style scoped>
.drawer-host { display: contents; }
</style>
