import { expect, test, vi } from 'vitest'
import { h } from 'vue'
import { getActivePinia } from 'pinia'

const order = []
let app
const router = {
  install(instance) {
    app = instance
    order.push('router')
  }
}
const theme = {
  initTheme: () => order.push('theme'),
  watchSystemTheme: () => order.push('watch')
}
const branding = { initialize: vi.fn(() => order.push('branding')) }
vi.mock('@/router', () => ({ default: router }))
vi.mock('@/App.vue', () => ({
  default: { render: () => h('main', '已就绪') }
}))
vi.mock('@/stores/theme', () => ({ useThemeStore: () => theme }))
vi.mock('@/stores/branding', () => ({ useBrandingStore: () => branding }))
vi.mock('@/utils/performance', () => ({
  enablePerformanceMonitoring: () => {},
  setupRouterPerformance: () => {}
}))

test('启动时先应用主题及品牌，挂载完成后再通知入口移除占位', async () => {
  const root = document.createElement('div')
  root.id = 'app'
  document.body.appendChild(root)
  const mounted = vi.fn(() => order.push(root.textContent))
  window.addEventListener('cscan:mounted', mounted)
  localStorage.setItem('locale', 'en-US')
  try {
    await import('@/main')
    expect(getActivePinia()).toBeDefined()
    expect(branding.initialize).toHaveBeenCalledExactlyOnceWith(router)
    expect(document.documentElement.lang).toBe('en-US')
    expect(mounted).toHaveBeenCalledOnce()
    expect(order).toEqual(['router', 'theme', 'watch', 'branding', '已就绪'])
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    app.config.warnHandler('onMounted is called when there is no active component instance to be associated with')
    app.config.warnHandler('other warning')
    expect(warn).toHaveBeenCalledExactlyOnceWith('other warning')
  } finally {
    window.removeEventListener('cscan:mounted', mounted)
    app?.unmount()
    root.remove()
    localStorage.removeItem('locale')
    document.documentElement.removeAttribute('lang')
  }
})
