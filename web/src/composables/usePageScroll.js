import { computed, inject, provide } from 'vue'

const pageScroll = Symbol('pageScroll')

// 固定顶栏下正文独立滚动，静态或吸顶顶栏下整个工作区一起滚动。
export function providePageScroll(main, workspace, options) {
  provide(pageScroll, computed(() => ({
    element: (options.headerMode === 'fixed' ? main : workspace).value?.$el,
    sticky: options.headerMode === 'sticky'
  })))
}

export function usePageScroll(root) {
  return inject(pageScroll, computed(() => ({ element: root.value?.closest('.el-main'), sticky: false })))
}
