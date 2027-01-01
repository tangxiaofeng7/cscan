import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { effectScope, reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { useConsoleNavigation } from '@/layouts/useConsoleNavigation'
import { deleteScanTemplate, getScanTemplateList, getTaskDetail } from '@/api/task'
import TaskDetail from '@/views/TaskDetail.vue'
import zh from '@/i18n/locales/zh-CN.json'
import ScanTemplate from '@/views/ScanTemplate.vue'

vi.mock('vue-router', () => ({ useRoute: vi.fn(), useRouter: () => ({}) }))
vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal(), useI18n: () => ({ t: key => key, locale: { value: 'zh-CN' } })
}))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ userId: 'fixture', canAccess: () => true }) }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/task', () => ({ deleteScanTemplate: vi.fn(), getScanTemplateList: vi.fn(), getTaskDetail: vi.fn() }))

let scope, wrapper
beforeEach(() => {
  scope = effectScope()
  setActivePinia(createPinia())
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  scope.stop()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  localStorage.clear()
})

test.each([true, false])('两个已打开的标签分别收藏和取消收藏，不丢失他人修改，有浏览器锁 %s', async supported => {
  const key = 'cscan:stars:fixture'
  const locks = { request: vi.fn(async (_, cb) => cb()) }
  vi.stubGlobal('navigator', supported ? { locks } : {})
  function open(path) {
    useRoute.mockReturnValue(reactive({ fullPath: path, path, matched: [], meta: {}, query: {} }))
    return scope.run(useConsoleNavigation)
  }
  const a = open('/dashboard'), b = open('/report')
  await a.toggleFavorite()
  await b.toggleFavorite()
  expect(JSON.parse(localStorage.getItem(key))).toEqual(['/dashboard', '/report'])
  if (supported) expect(locks.request).toHaveBeenCalledTimes(2)
  await a.toggleFavorite()
  expect(JSON.parse(localStorage.getItem(key))).toEqual(['/report'])
  window.dispatchEvent(new StorageEvent('storage', { key }))
  expect(b.entries.value.find(item => item.index === '/dashboard').starred).toBe(false)
  expect(b.starred.value).toBe(true)
})

test.each(['离开', '重读', '保留'])('删除确认期间%s模板页，只能删除当前页面当前版本的记录', async action => {
  const confirm = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValue(confirm.promise)
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  getScanTemplateList.mockImplementation(async () => ({ code: 0, total: 1, list: [{ id: 'one', name: 'fixture' }] }))
  deleteScanTemplate.mockResolvedValue({ code: 0 })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = shallowMount(ScanTemplate, { global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  const view = wrapper.vm
  const pending = view.handleDelete(view.templateList[0])
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  if (action === '离开') {
    wrapper.unmount()
    wrapper = undefined
  }
  if (action === '重读') await view.loadTemplates()
  confirm.resolve('confirm')
  await pending
  if (action === '保留') expect(deleteScanTemplate).toHaveBeenCalledExactlyOnceWith({ id: 'one' })
  else expect(deleteScanTemplate).not.toHaveBeenCalled()
})

test('无效的详情编号提供返回入口，不建议重复请求', async () => {
  useRoute.mockReturnValue({ query: { id: 'invalid' } })
  getTaskDetail.mockResolvedValueOnce({ code: 400 })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = mount(TaskDetail, { global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  expect(wrapper.text()).toContain('task.invalidTaskId')
  expect(wrapper.text()).not.toContain('task.reloadDetail')
  expect(wrapper.text()).toContain(zh.task.backToList)
})
