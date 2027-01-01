// Keep the filters and pager in view even when they wrap. Element Plus uses
// the same max-height expression for the table and its inner scroll area.
const observers = new WeakMap()

export const vFitTable = {
  mounted(table) {
    const main = table.closest('.el-main')
    const card = table.closest('.el-card')
    if (!main || !card || typeof ResizeObserver === 'undefined') return

    let frame
    function measure() {
      if (!table.getClientRects().length) return
      const bottom = main.getBoundingClientRect().bottom - parseFloat(getComputedStyle(main).paddingBottom)
      const cardEnd = card.getBoundingClientRect().bottom + main.scrollTop
      const available = table.getBoundingClientRect().height + bottom - cardEnd
      const height = Math.max(280, Math.floor(available)) + 'px'
      if (table.style.getPropertyValue('--list-height') !== height) {
        table.style.setProperty('--list-height', height)
      }
    }
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(measure)
    })
    for (let node = table; node; node = node.parentElement) {
      observer.observe(node)
      if (node === main) break
    }
    observers.set(table, () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
    })
  },
  unmounted(table) {
    observers.get(table)?.()
    observers.delete(table)
  }
}
