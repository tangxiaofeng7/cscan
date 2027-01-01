import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import SystemResources from '@/components/dashboard/SystemResources.vue'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

let wrapper
const node = (name, cpuPercent = 0) => ({
  name, online: true, sampledAt: new Date().toISOString(),
  resources: { cpuPercent, cpuCores: 4, memoryPercent: 75, diskPercent: 90, diskTotal: 2 ** 30, diskFree: 0 }
})
const result = (workers = []) => ({ code: 0, data: { host: node('host'), workers } })

async function open(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(SystemResources, { global: { plugins: [i18n], stubs: { ElSkeleton: true } } })
  await flushPromises()
}
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
  request.post.mockReset()
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.useRealTimers()
})

test('轮询只记录新样本，按节点名保留趋势，隐藏和卸载后停止轮询', async () => {
  const worker = node('remote', 20)
  request.post.mockResolvedValueOnce(result([worker])).mockResolvedValueOnce(result([worker]))
  await open()
  expect(request.post).toHaveBeenCalledWith('/dashboard/resources', {}, expect.objectContaining({ silentError: true }))
  await wrapper.get('.worker-row').trigger('click')
  await vi.advanceTimersByTimeAsync(10000)
  expect(wrapper.findAll('.worker-detail .sparkline')).toHaveLength(0)
  request.post.mockResolvedValue(result([node('other'), node('remote', 30)]))
  await vi.advanceTimersByTimeAsync(10000)
  expect(wrapper.findAll('.resource-worker')[1].findAll('.sparkline')).toHaveLength(3)
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
  document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(30000)
  expect(request.post).toHaveBeenCalledTimes(3)
  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(request.post).toHaveBeenCalledTimes(4)
  wrapper.unmount()
  wrapper = null
  document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(20000)
  expect(request.post).toHaveBeenCalledTimes(4)
})

test('区分零值、缺失和离线状态，支持展开更多 Worker', async () => {
  const offline = { ...node('offline'), online: false }
  const invalid = node('invalid', -1)
  invalid.resources.memoryPercent = 101
  invalid.resources.diskPercent = null
  request.post.mockResolvedValue(result([offline, invalid, node('third'), node('fourth')]))
  await open('en-US')
  const gauges = wrapper.findAll('.resource-gauge')
  expect(gauges[0].text()).toContain('0%')
  expect(gauges[0].text()).toContain('4 cores')
  expect(gauges[2].text()).toContain('0 B free / 1 GB')
  expect(wrapper.get('.worker-row').element.disabled).toBe(true)
  expect(wrapper.findAll('.worker-row')[1].findAll('b').map(el => el.text())).toEqual(['—', '—', '—'])
  expect(wrapper.findAll('.worker-row')).toHaveLength(3)
  await wrapper.get('.toggle-workers').trigger('click')
  expect(wrapper.findAll('.worker-row')).toHaveLength(4)
  await wrapper.findAll('.worker-row')[3].trigger('click')
  expect(wrapper.get('.worker-detail').text()).toContain('Last heartbeat')
  await wrapper.get('.toggle-workers').trigger('click')
  expect(wrapper.find('.worker-detail').exists()).toBe(false)
})

test('部分节点不可用时主机正常显示，失权清空旧读数，重试可恢复', async () => {
  const response = result([node('worker')])
  response.data.workersUnavailable = true
  request.post.mockResolvedValueOnce(response)
    .mockResolvedValueOnce({ code: 0, data: { ...response.data, code: 403 } })
    .mockResolvedValueOnce(result())
  await open()
  expect(wrapper.findAll('.resource-gauge')).toHaveLength(3)
  expect(wrapper.get('.notice').text()).toContain('部分 Worker')
  await vi.advanceTimersByTimeAsync(10000)
  expect(wrapper.find('.resource-gauge').exists()).toBe(false)
  expect(wrapper.find('.worker-row').exists()).toBe(false)
  await wrapper.get('.notice button').trigger('click')
  await flushPromises()
  expect(wrapper.get('.no-workers').text()).toContain('暂无 Worker')
})
