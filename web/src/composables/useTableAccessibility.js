import { onBeforeUnmount, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'

// Element Plus creates these inside its pagination and table components. There
// is no slot for the page-size input or for the inner scrolling viewport.
const sizeField = '.el-pagination__sizes input[role="combobox"]'
const viewport = '.el-table__body-wrapper > .el-scrollbar > .el-scrollbar__wrap'
const controls = `${sizeField}, ${viewport}`

function updateViewport(wrap, t) {
  const scrolls = wrap.clientWidth > 0 && wrap.clientHeight > 0 &&
    (wrap.scrollWidth > wrap.clientWidth || wrap.scrollHeight > wrap.clientHeight)
  if (scrolls) {
    wrap.tabIndex = 0
    wrap.setAttribute('role', 'region')
    wrap.setAttribute('aria-label', t('common.scrollableRows'))
  } else {
    wrap.removeAttribute('tabindex')
    wrap.removeAttribute('role')
    wrap.removeAttribute('aria-label')
  }
}

export function useTableAccessibility() {
  const { t, locale } = useI18n()
  const tracked = new Map()
  let sizes, changes

  function track(element) {
    if (element.matches(sizeField)) {
      element.setAttribute('aria-label', t('common.rowsPerPage'))
      return
    }
    if (!tracked.has(element)) sizes.observe(element)
    const previous = tracked.get(element)
    const view = element.querySelector(':scope > .el-scrollbar__view')
    if (previous !== view) {
      if (previous) sizes.unobserve(previous)
      tracked.set(element, view)
      if (view) sizes.observe(view)
    }
    updateViewport(element, t)
  }

  function inspect(root) {
    if (root.nodeType !== 1 || !root.isConnected) return
    if (root.matches(controls)) track(root)
    if (root.childElementCount) root.querySelectorAll(controls).forEach(track)
  }

  onMounted(() => {
    sizes = new ResizeObserver(entries => {
      for (const { target } of entries) {
        const wrap = target.closest(viewport)
        if (wrap && tracked.has(wrap)) updateViewport(wrap, t)
      }
    })
    changes = new MutationObserver(records => {
      // Release moved views before observing them under their new wrappers.
      for (const [wrap, view] of tracked) {
        if (!wrap.isConnected) {
          sizes.unobserve(wrap)
          if (view) sizes.unobserve(view)
          tracked.delete(wrap)
        } else if (view && view.parentElement !== wrap) {
          sizes.unobserve(view)
          tracked.set(wrap, null)
        }
      }
      // A view can be mounted or replaced without resizing its wrapper.
      const changed = new Set()
      for (const record of records) {
        record.addedNodes.forEach(inspect)
        if (tracked.has(record.target)) changed.add(record.target)
      }
      changed.forEach(track)
    })
    changes.observe(document.body, { childList: true, subtree: true })
    inspect(document.body)
  })
  watch(locale, () => inspect(document.body), { flush: 'post' })
  onBeforeUnmount(() => {
    changes?.disconnect()
    sizes?.disconnect()
    tracked.clear()
  })
}
