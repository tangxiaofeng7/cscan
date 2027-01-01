import { afterEach, expect, test, vi } from 'vitest'
import {
  enablePerformanceMonitoring, getWebVitals, logPagePerformance, measureComponentLoad,
  setupRouterPerformance, trackLazyComponent
} from '@/utils/performance'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  delete window.__routeStartTime
})

function simulateLoad(performance) {
  vi.useFakeTimers({ toFake: ['setTimeout'] })
  const events = new EventTarget()
  vi.stubGlobal('window', Object.assign(events, { performance }))
  logPagePerformance()
  events.dispatchEvent(new Event('load'))
  vi.runOnlyPendingTimers()
}

test('浏览器缺少旧版计时接口时静默退出，不影响首屏', () => {
  expect(() => simulateLoad({})).not.toThrow()
})

test('性能统计不向开发控制台输出资源路径或组件名称', () => {
  const log = vi.spyOn(console, 'log')
  const group = vi.spyOn(console, 'group')
  const getEntriesByType = vi.fn(() => [
    { name: '/private/chart.js', duration: 4, transferSize: 20 },
    { name: '/private/vendor.js', duration: 6, transferSize: 80 },
    { name: '/private/layout.css', duration: 2, transferSize: 15 }
  ])
  simulateLoad({ timing: { navigationStart: 0, loadEventEnd: 10 }, getEntriesByType })
  measureComponentLoad('private')()
  expect(getEntriesByType).toHaveBeenCalledWith('resource')
  expect(log).not.toHaveBeenCalled()
  expect(group).not.toHaveBeenCalled()
})

test('各类性能观察互相独立，浏览器忽略某一指标时其他指标仍能采样', () => {
  const callbacks = new Map()
  class Observer {
    constructor(callback) { this.callback = callback }
    observe({ entryTypes: [name] }) {
      if (name === 'first-input') throw new Error('unsupported')
      callbacks.set(name, this.callback)
    }
  }
  vi.stubGlobal('PerformanceObserver', Observer)
  getWebVitals()
  expect([...callbacks.keys()]).toEqual(['largest-contentful-paint', 'layout-shift'])
  const paint = callbacks.get('largest-contentful-paint')
  const shift = callbacks.get('layout-shift')
  expect(() => paint({ getEntries: () => [] })).not.toThrow()
  expect(() => paint({ getEntries: () => [{ loadTime: 10 }] })).not.toThrow()
  expect(() => shift({ getEntries: () => [{ value: 0.1 }, { hadRecentInput: true, value: 0.2 }] })).not.toThrow()
})

test('开发环境不支持观察器时仍可初始化', () => {
  vi.stubGlobal('window', {})
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
  enablePerformanceMonitoring()
  expect(warn).toHaveBeenCalledWith('浏览器不支持 PerformanceObserver')
})

test.each([0, 42])('路由计时起点为 %d 时仍放行导航、销毁标记并保持日志静默', start => {
  const router = { beforeEach: vi.fn(), afterEach: vi.fn() }
  const log = vi.spyOn(console, 'log')
  const next = vi.fn()
  vi.spyOn(performance, 'now').mockReturnValueOnce(start)
  setupRouterPerformance(router)
  const to = { path: '/private/1' }
  const from = { path: '/private/2' }
  router.beforeEach.mock.calls[0][0](to, from, next)
  expect(next).toHaveBeenCalledOnce()
  expect(window.__routeStartTime).toBe(start)
  router.afterEach.mock.calls[0][0](to, from)
  expect(window.__routeStartTime).toBeUndefined()
  expect(log).not.toHaveBeenCalled()
})

test('懒加载计时后清除组件名称及耗时记录', () => {
  const timing = {
    mark: vi.fn(), measure: vi.fn(), clearMarks: vi.fn(), clearMeasures: vi.fn(),
    getEntriesByName: vi.fn(() => [{ duration: 80 }])
  }
  vi.stubGlobal('performance', timing)
  trackLazyComponent('private')()
  expect(timing.measure).toHaveBeenCalledWith('private-load', 'private-start', 'private-end')
  expect(timing.clearMarks.mock.calls).toEqual([['private-start'], ['private-end']])
  expect(timing.clearMeasures).toHaveBeenCalledWith('private-load')
})
