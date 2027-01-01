import { afterEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import VersionStatus from '@/components/dashboard/VersionStatus.vue'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const releaseVersion = readFileSync(resolve(import.meta.dirname, '../../../VERSION'), 'utf8').trim()

let wrapper
function setup(locale = 'zh-CN') {
  const fetch = vi.fn()
  vi.stubGlobal('fetch', fetch)
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(VersionStatus, { global: { plugins: [i18n], stubs: { ElTag: { template: '<span><slot /></span>' } } } })
  return fetch
}
afterEach(() => {
  wrapper?.unmount()
  vi.unstubAllGlobals()
})
const build = (conclusion = 'success') => ({ ok: true, json: async () => ({ workflow_runs: [
  { conclusion, event: 'push', head_branch: 'main', head_sha: 'a'.repeat(40) }
] }) })
const reply = value => ({ok: true, text: async () => value})

test('工作台初次显示只读取本地版本，点击才访问版本源，不携带凭据或来源', async () => {
  const fetch = setup()
  await flushPromises()
  expect(fetch).not.toHaveBeenCalled()
  expect(wrapper.text()).toContain(__APP_VERSION__)
  expect(wrapper.text()).not.toContain('获取失败')
  const button = wrapper.get('button')
  expect(button.text()).toContain('联网检查更新')
  fetch.mockResolvedValueOnce(build()).mockResolvedValueOnce(reply('V999.0\n'))
  await button.trigger('click')
  await flushPromises()
  expect(fetch).toHaveBeenCalledTimes(2)
  expect(fetch.mock.calls[1][0]).toContain('/' + 'a'.repeat(40) + '/VERSION')
  expect(fetch.mock.calls[0][1]).toMatchObject({ credentials:'omit', referrerPolicy:'no-referrer' })
  expect(wrapper.text()).toContain('发现新版本')
})

test('拒绝版本源异常正文，备用源也失败时可手动重试，旧状态不残留', async () => {
  const fetch = setup('en-US')
  const button = wrapper.get('button')
  expect(button.text()).toContain('Check online')
  fetch.mockResolvedValueOnce(build()).mockResolvedValueOnce(reply('<html>unavailable</html>')).mockRejectedValueOnce(new Error('offline'))
  await button.trigger('click')
  await flushPromises()
  expect(fetch).toHaveBeenCalledTimes(3)
  expect(wrapper.text()).toContain('Unavailable')
  expect(wrapper.text()).not.toContain('html')
  fetch.mockResolvedValueOnce(build()).mockResolvedValueOnce(reply(__APP_VERSION__))
  await button.trigger('click')
  await flushPromises()
  expect(fetch).toHaveBeenCalledTimes(5)
  expect(wrapper.text()).toContain('Up to date')
  expect(wrapper.text()).not.toContain('Unavailable')
})

test('联网查询期间禁止重复操作，离开工作台立即取消且不继续访问备用源', async () => {
  const fetch = setup()
  const gate = Promise.withResolvers()
  fetch.mockReturnValueOnce(gate.promise)
  const button = wrapper.get('button')
  await button.trigger('click')
  expect(button.element.disabled).toBe(true)
  const signal = fetch.mock.calls[0][1].signal
  wrapper.unmount()
  wrapper = null
  expect(signal.aborted).toBe(true)
  gate.reject(new Error('aborted'))
  await flushPromises()
  expect(fetch).toHaveBeenCalledTimes(1)
})

test.each(['failure', 'cancelled', 'pending'])('构建 %s 时不读取分支版本或宣称有更新', async status => {
  const fetch = setup()
  fetch.mockResolvedValueOnce(build(status))
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(fetch).toHaveBeenCalledOnce()
  expect(wrapper.text()).toContain('获取失败')
  expect(wrapper.text()).not.toContain('发现新版本')
})

test('页面版本与仓库 VERSION 一致，不只与编译常量相同', () => {
  setup()
  expect(wrapper.get('strong').text()).toBe(releaseVersion)
})

test.each([
  ['zh-CN', '本地版本较新', '已是最新版本', '发现新版本'],
  ['en-US', 'Local version is newer', 'Up to date', 'Update available']
])('%s 区分本地版本领先与版本相同，重新检查清除原判定', async (locale, ahead, equal, update) => {
  const fetch = setup(locale)
  const button = wrapper.get('button')
  const status = wrapper.get('[role="status"]')
  fetch.mockResolvedValueOnce(build()).mockResolvedValueOnce(reply('V0.0'))
  await button.trigger('click')
  await flushPromises()
  expect(status.text()).toContain(ahead)
  expect(status.text()).not.toContain(equal)
  expect(status.text()).not.toContain(update)
  fetch.mockResolvedValueOnce(build()).mockResolvedValueOnce(reply(releaseVersion))
  await button.trigger('click')
  await flushPromises()
  expect(status.text()).toContain(equal)
  expect(status.text()).not.toContain(ahead)
  expect(fetch).toHaveBeenCalledTimes(4)
})

test.each(['unknown', '', 'V6.0-preview.1', 'build-2026', '6', '6.0.1.2.3', '1234567890.0'])(
  '本地版本 %j 不支持比较，不能产生升级或相同结论', version => {
    setup()
    expect(wrapper.vm.compareVersions('V6.0', version)).toBeNull()
  }
)

test.each([
  ['6.0', 'v6.0.0', 0],
  ['V6.10', 'V6.9', 1],
  ['v6.1.2', 'V6.1.2.1', -1]
])('版本分段按数字对比 %s 和 %s', (left, right, sign) => {
  setup()
  expect(Math.sign(wrapper.vm.compareVersions(left, right))).toBe(sign)
})
