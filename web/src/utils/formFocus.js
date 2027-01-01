import { nextTick } from 'vue'

// 只在整表提交校验失败后移动焦点，单项失焦校验不打断用户。
export async function focusFirstInvalidField(form) {
  await nextTick()
  const item = form?.$el?.querySelector('.el-form-item.is-error')
  if (!item?.isConnected) return
  // 外层展开后再处理内层，避免隐藏的字段无法接收焦点。
  const panels = []
  for (let node = item.parentElement; node; node = node.parentElement) {
    if (node.matches('[role="group"][inert][aria-labelledby], .el-collapse-item__wrap[aria-hidden="true"]')) {
      panels.push(node)
    }
  }
  for (const panel of panels.reverse()) {
    if (!item.isConnected) return
    if (panel.matches('.el-collapse-item__wrap')) {
      if (panel.getAttribute('aria-hidden') !== 'true') continue
      panel.closest('.el-collapse-item')?.querySelector('.el-collapse-item__header')?.click()
    } else {
      const button = panel.ownerDocument.getElementById(panel.getAttribute('aria-labelledby'))
      if (!button?.matches('button.disclosure-button[aria-expanded="false"]')) continue
      if (button.getAttribute('aria-controls') !== panel.id) continue
      button.click()
    }
    await nextTick()
  }
  if (!item.isConnected) return
  const control = item.querySelector('input:not([disabled]):not([type="hidden"]), textarea:not([disabled]), button:not([disabled]), [tabindex="0"]')
  if (!control) item.setAttribute('tabindex', '-1')
  const target = control || item
  target.focus({ preventScroll: true })
  item.scrollIntoView?.({ block: 'center' })
}
