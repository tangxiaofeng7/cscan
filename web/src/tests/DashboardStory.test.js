import { afterEach, expect, test, vi } from 'vitest'
import { h, nextTick, onMounted, reactive, ref, shallowRef } from 'vue'
import { mount } from '@vue/test-utils'
import { providePageScroll } from '@/composables/usePageScroll'
import { useDashboardStory } from '@/components/dashboard/useDashboardStory'

let wrapper
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.unstubAllGlobals()
})

function container(top, height) {
  const element = document.createElement('div')
  Object.defineProperties(element, { clientHeight: { value: height }, scrollHeight: { value: 2400 } })
  element.getBoundingClientRect = () => ({ top })
  element.scrollTo = vi.fn((options, y) => { element.scrollTop = y ?? options.top })
  return element
}

test('切换顶栏模式后在实际滚动容器中跳转章节、跟踪进度和回顶', async () => {
  const main = container(96, 584)
  const workspace = container(0, 680)
  const header = document.createElement('header')
  header.className = 'workspace-header'
  Object.defineProperty(header, 'offsetHeight', { value: 96 })
  workspace.append(header)
  const options = reactive({ headerMode: 'fixed' })
  const observers = []
  vi.stubGlobal('IntersectionObserver', class {
    constructor(_, settings) { this.root = settings.root; observers.push(this) }
    observe() {}
    disconnect = vi.fn()
  })
  vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: false })
  vi.stubGlobal('getComputedStyle', () => ({ scrollMarginTop: '80px' }))
  const frames = new Set()
  vi.stubGlobal('requestAnimationFrame', cb => { frames.add(cb); return cb })
  vi.stubGlobal('cancelAnimationFrame', cb => frames.delete(cb))
  function renderFrame() {
    for (const cb of [...frames]) { frames.delete(cb); cb() }
  }
  let story
  const Dashboard = {
    setup() {
      const root = ref()
      story = useDashboardStory(root)
      onMounted(() => {
        root.value.querySelectorAll('.story').forEach((section, index) => {
          section.getBoundingClientRect = () => ({ top: 96 + index * 700 - main.scrollTop - workspace.scrollTop })
        })
        story.observeSections()
      })
      return () => h('div', { ref: root }, [0, 1, 2].map(() => h('section', { class: 'story' })))
    }
  }
  wrapper = mount({
    setup() {
      providePageScroll(shallowRef({ $el: main }), shallowRef({ $el: workspace }), options)
      return () => h(Dashboard)
    }
  })
  for (const mode of ['fixed', 'static', 'sticky', 'fixed']) {
    const previous = observers.at(-1)
    options.headerMode = mode
    await nextTick()
    const scroller = mode === 'fixed' ? main : workspace
    const other = mode === 'fixed' ? workspace : main
    expect(observers.at(-1).root).toBe(scroller)
    if (previous !== observers.at(-1)) expect(previous.disconnect).toHaveBeenCalledOnce()
    story.jumpTo(1)
    renderFrame()
    expect(scroller.scrollTop).toBe(mode === 'static' ? 716 : 620)
    expect(story.active.value).toBe(1)
    other.dispatchEvent(new Event('scroll'))
    expect(frames.size).toBe(0)
    scroller.scrollTop = scroller.scrollHeight - scroller.clientHeight
    scroller.dispatchEvent(new Event('scroll'))
    renderFrame()
    expect(story.progress.value).toBe(1)
    expect(story.active.value).toBe(2)
    story.scrollToStart()
    expect(scroller.scrollTop).toBe(0)
  }
  wrapper.unmount()
  wrapper = null
  main.dispatchEvent(new Event('scroll'))
  expect(frames.size).toBe(0)
  expect(observers.at(-1).disconnect).toHaveBeenCalledOnce()
})
