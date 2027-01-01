import { onBeforeUnmount, ref, watch } from 'vue'
import { usePageScroll } from '@/composables/usePageScroll'

export function useDashboardStory(root) {
  const chapters = ['overviewTitle', 'assetsRisk', 'services']
  const active = ref(0)
  const progress = ref(0)
  const scroll = usePageScroll(root)
  let scroller, observer, resize, frame
  let sections = []
  let endChapter

  function stickyHeight() {
    if (!scroll.value.sticky) return 0
    return scroller.querySelector('.workspace-header')?.offsetHeight || 0
  }
  function scrollToStart() {
    scroll.value.element?.scrollTo(0, 0)
  }
  function jumpTo(index) {
    if (!scroller || !sections[index]) return
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
    const section = sections[index]
    const margin = parseFloat(getComputedStyle(section).scrollMarginTop) || 0
    const top = scroller.scrollTop + section.getBoundingClientRect().top - scroller.getBoundingClientRect().top - margin - stickyHeight()
    const end = scroller.scrollHeight - scroller.clientHeight
    // 在高屏上多个章节可能共享相同的滚动终点，优先保留用户选择。
    endChapter = top >= end - 1 || end === 0 ? index : undefined
    scroller.scrollTo({ top: index ? top : 0, behavior: reduced ? 'instant' : 'smooth' })
    schedule()
  }
  function update() {
    const total = scroller.scrollHeight - scroller.clientHeight
    const wasAtEnd = progress.value === 1
    progress.value = total > 0 ? Math.min(1, Math.max(0, scroller.scrollTop / total)) : 0
    const top = scroller.getBoundingClientRect().top
    const anchor = top + Math.max(scroller.clientHeight * .25, stickyHeight() + 96)
    const index = sections.findLastIndex(section => section.getBoundingClientRect().top <= anchor)
    if (scroller.scrollTop >= total - 1) {
      active.value = endChapter ?? (total > 0 ? sections.length - 1 : 0)
    } else {
      if (wasAtEnd) endChapter = undefined
      active.value = Math.max(0, index)
    }
  }
  function schedule() {
    cancelAnimationFrame(frame)
    frame = requestAnimationFrame(update)
  }
  function disconnect() {
    cancelAnimationFrame(frame)
    scroller?.removeEventListener('scroll', schedule)
    observer?.disconnect()
    resize?.disconnect()
  }
  function observeSections() {
    disconnect()
    endChapter = undefined
    active.value = 0
    progress.value = 0
    scroller = scroll.value.element
    if (!scroller || !root.value) return
    sections = Array.from(root.value.querySelectorAll('.story'))
    scroller.addEventListener('scroll', schedule, { passive: true })
    resize = new ResizeObserver(schedule)
    resize.observe(root.value)
    resize.observe(scroller)
    schedule()
    // 只在首度进入视口时揭示后续内容，不劫持滚轮与键盘滚动。
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    observer = new IntersectionObserver(entries => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue
        entry.target.classList.add('revealed')
        observer.unobserve(entry.target)
      }
    }, { root: scroller })
    sections.forEach(section => observer.observe(section))
  }
  watch(scroll, () => {
    if (root.value && sections.length) observeSections()
  }, { flush: 'post' })
  onBeforeUnmount(disconnect)
  return { chapters, active, progress, jumpTo, scrollToStart, observeSections }
}
