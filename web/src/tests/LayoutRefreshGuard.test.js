import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { defineComponent, h, reactive, ref, shallowRef } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { getOnboardingStatus } from '@/api/auth'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import MainLayout from '@/layouts/MainLayout.vue'
import { useAppearanceStore } from '@/stores/appearance'
import { useUnsavedForm } from '@/composables/useUnsavedForm'
import { usePageRefresh } from '@/composables/usePageRefresh'
import zhCN from '@/i18n/locales/zh-CN.json'

vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({}),
  onBeforeRouteLeave: vi.fn(),
  onBeforeRouteUpdate: vi.fn()
}))
vi.mock('@/stores/user', () => ({
  useUserStore: () => ({ username: 'test', canAccess: () => true, refreshProfile: vi.fn() })
}))
vi.mock('@/stores/branding', () => ({ useBrandingStore: () => ({ displayTitle: 'test' }) }))
vi.mock('@/layouts/useConsoleNavigation', () => ({
  useConsoleNavigation: () => ({ tabs: ref([]), current: ref(null), activePath: ref('/sample'), visibleSections: ref([]) })
}))
vi.mock('@/api/auth', () => ({ getOnboardingStatus: vi.fn() }))
vi.mock('@/components/OnboardingGuide.vue', () => ({ default: {} }))
vi.mock('@/components/ThemeSwitcher.vue', () => ({ default: {} }))
vi.mock('@/components/LanguageSwitcher.vue', () => ({ default: {} }))
vi.mock('@/layouts/MenuSearch.vue', () => ({ default: {} }))

let editor, route
const GuardedView = defineComponent({
  name: 'GuardedView',
  setup() {
    const name = ref('')
    const enabled = ref(true)
    const guard = useUnsavedForm({
      snapshot: () => ({ name: name.value }),
      enabled: () => enabled.value,
      normalizeName: true
    })
    guard.markClean()
    editor = { name, enabled, ...guard }
    return () => h('input', { value: name.value, onInput: event => { name.value = event.target.value } })
  }
})
const PlainView = defineComponent({ name: 'PlainView', render: () => h('p', '无表单') })
const readRows = vi.fn()
const readOptions = vi.fn()
const ListView = defineComponent({
  name: 'ListView',
  setup() {
    usePageRefresh(readRows)
    usePageRefresh(readOptions)
    return () => h('input')
  }
})
const page = shallowRef(GuardedView)
const shell = { template: '<div><slot /></div>' }
let wrapper
function refreshButton() {
  return wrapper.get('button[title="' + zhCN.navigation.refreshPage + '"]')
}
function deferConfirmation() {
  let finish
  ElMessageBox.confirm.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  return finish
}
function leave(name = 'List') {
  return onBeforeRouteLeave.mock.lastCall[0]({ name })
}

beforeEach(() => {
  vi.clearAllMocks()
  route = reactive({ path: '/sample', fullPath: '/sample', query: {}, hash: '', meta: { title: 'menu.TaskEdit' } })
  page.value = GuardedView
  vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  wrapper = shallowMount(MainLayout, {
    global: {
      plugins: [createPinia(), i18n, ElementPlus],
      stubs: {
        ElContainer: shell, ElMain: shell, ElHeader: shell, RouterLink: true, teleport: true,
        RouterView: { render() { return this.$slots.default({ Component: page.value }) } },
        GuardedView: false, PlainView: false, ListView: false
      }
    }
  })
})
afterEach(() => wrapper.unmount())

test('只改查询参数或锚点保留当前草稿，切换页面才重建表单', async () => {
  const original = editor
  await wrapper.get('input').setValue('编辑中的内容')
  for (const change of [
    { query: { page: '2' }, fullPath: '/sample?page=2' },
    { hash: '#notes', fullPath: '/sample?page=2#notes' }
  ]) {
    Object.assign(route, change)
    await flushPromises()
    expect(editor).toBe(original)
    expect(wrapper.get('input').element.value).toBe('编辑中的内容')
  }
  Object.assign(route, { path: '/other', fullPath: '/other', query: {}, hash: '' })
  await flushPromises()
  expect(editor).not.toBe(original)
  expect(wrapper.get('input').element.value).toBe('')
})

test('刷新请求当前页的列表和选项，加载中合并重复点击，离开页面后取消注册', async () => {
  page.value = ListView
  await flushPromises()
  await wrapper.get('input').setValue('筛选')
  let finish
  readRows.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await refreshButton().trigger('click')
  await flushPromises()
  expect(refreshButton().attributes('aria-busy')).toBe('true')
  expect(readRows).toHaveBeenCalledOnce()
  expect(readOptions).toHaveBeenCalledOnce()
  await wrapper.vm.refreshPage()
  expect(readOptions).toHaveBeenCalledOnce()
  finish()
  await flushPromises()
  expect(refreshButton().attributes('aria-busy')).toBe('false')
  expect(wrapper.vm.viewKey).toBe(0)
  expect(wrapper.get('input').element.value).toBe('筛选')
  page.value = PlainView
  await flushPromises()
  await refreshButton().trigger('click')
  await flushPromises()
  expect(readRows).toHaveBeenCalledOnce()
  expect(readOptions).toHaveBeenCalledOnce()
  expect(wrapper.vm.viewKey).toBe(1)
})

test('顶部刷新取消时保留输入，确认后再重建表单', async () => {
  await wrapper.get('input').setValue('未保存的名称')
  await refreshButton().trigger('click')
  await flushPromises()
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  expect(wrapper.get('input').element.value).toBe('未保存的名称')
  ElMessageBox.confirm.mockResolvedValueOnce('confirm')
  await refreshButton().trigger('click')
  await flushPromises()
  expect(wrapper.get('input').element.value).toBe('')
  expect(wrapper.vm.viewKey).toBe(1)
})

test('页面刷新快捷键受应用配置控制，并共用未保存表单保护', async () => {
  const { options } = useAppearanceStore()
  const shortcut = () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'r', altKey: true, cancelable: true }))
  await wrapper.get('input').setValue('未保存的名称')
  options.pageShortcut = false
  expect(shortcut()).toBe(true)
  expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  options.pageShortcut = true
  expect(shortcut()).toBe(false)
  await flushPromises()
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  expect(wrapper.get('input').element.value).toBe('未保存的名称')
  ElMessageBox.confirm.mockResolvedValueOnce('confirm')
  shortcut()
  await flushPromises()
  expect(wrapper.vm.viewKey).toBe(1)
})

test('干净的表单与卸载后的普通页面直接刷新', async () => {
  await refreshButton().trigger('click')
  await flushPromises()
  expect(wrapper.vm.viewKey).toBe(1)
  await wrapper.get('input').setValue('旧页面内容')
  page.value = PlainView
  await flushPromises()
  await refreshButton().trigger('click')
  await flushPromises()
  expect(wrapper.vm.viewKey).toBe(2)
  expect(ElMessageBox.confirm).not.toHaveBeenCalled()
})

test('连续点击只确认一次，旧确认不能刷新替换后的页面', async () => {
  const resolve = deferConfirmation()
  await wrapper.get('input').setValue('旧页面内容')
  await refreshButton().trigger('click')
  await refreshButton().trigger('click')
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  page.value = PlainView
  await flushPromises()
  resolve('confirm')
  await flushPromises()
  expect(wrapper.vm.viewKey).toBe(0)
})

test.each([undefined, '', 'cancel', 'close', true])('非明确确认的已完成弹窗结果不丢弃表单 %#', async action => {
  editor.name.value = '正在编辑'
  ElMessageBox.confirm.mockResolvedValueOnce(action)
  expect(await leave()).toBe(false)
  expect(editor.leavePending.value).toBe(false)
  expect(editor.dirty.value).toBe(true)
})

test.each(['新输入', '修改后恢复', '重新回填', '其他回执'])('等待刷新确认期间发生%s，旧许可不能重建当前页面', async kind => {
  const initial = editor.captureForm()
  editor.name.value = '原输入'
  const finish = deferConfirmation()
  await refreshButton().trigger('click')
  expect(editor.leavePending.value).toBe(true)
  if (kind === '其他回执') initial.markSaved()
  else {
    editor.name.value = '新输入'
    if (kind === '重新回填') editor.markClean()
    if (kind !== '新输入') editor.name.value = '原输入'
  }
  finish('confirm')
  await flushPromises()
  expect(editor.leavePending.value).toBe(false)
  expect(wrapper.vm.viewKey).toBe(0)
  expect(wrapper.get('input').element.value).toBe(kind === '新输入' ? '新输入' : '原输入')
  expect(editor.dirty.value).toBe(true)
})

test('离开确认只打开一次，等待期间无法重新勾选；取消后需要新授权', async () => {
  const finish = deferConfirmation()
  editor.name.value = '未保存'
  editor.overwriteApproved.value = true
  const previous = editor.captureForm()
  const first = leave()
  expect(leave()).toBe(first)
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  expect(editor.leavePending.value).toBe(true)
  expect(editor.overwriteApproved.value).toBe(false)
  editor.overwriteApproved.value = true
  expect(editor.overwriteApproved.value).toBe(false)
  finish('cancel')
  expect(await first).toBe(false)
  expect(editor.leavePending.value).toBe(false)
  editor.overwriteApproved.value = true
  expect(editor.captureForm().overwriteValid()).toBe(true)
  expect(previous.overwriteValid()).toBe(false)
})

test.each(['已保存', '停用'])('等待放弃确认时表单已%s，不再阻止离开', async kind => {
  editor.name.value = '待处理'
  const finish = deferConfirmation()
  const pending = leave()
  if (kind === '已保存') editor.captureForm().markSaved()
  else editor.enabled.value = false
  finish('cancel')
  expect(await pending).toBe(true)
  expect(editor.leavePending.value).toBe(false)
})

test('只有启用且有更改时可授权，取消再勾选不会恢复旧请求', () => {
  editor.overwriteApproved.value = true
  expect(editor.overwriteApproved.value).toBe(false)
  editor.name.value = '旧输入'
  const unapproved = editor.captureForm()
  editor.overwriteApproved.value = true
  expect(unapproved.overwriteValid()).toBe(false)
  const approved = editor.captureForm()
  expect(approved.overwriteValid()).toBe(true)
  editor.overwriteApproved.value = false
  editor.overwriteApproved.value = true
  expect(approved.unchanged()).toBe(true)
  expect(approved.overwriteValid()).toBe(false)
  expect(editor.captureForm().overwriteValid()).toBe(true)
  editor.enabled.value = false
  expect(editor.overwriteApproved.value).toBe(false)
  editor.overwriteApproved.value = true
  editor.enabled.value = true
  expect(editor.overwriteApproved.value).toBe(false)
})

test('同一轮里仅增加空格再恢复原文，也同步撤销许可与旧校验', () => {
  editor.name.value = '示例名称'
  editor.overwriteApproved.value = true
  const pending = editor.captureForm()
  editor.name.value = '  示例名称　'
  expect(editor.overwriteApproved.value).toBe(false)
  editor.name.value = '示例名称'
  expect(editor.overwriteApproved.value).toBe(false)
  editor.overwriteApproved.value = true
  expect(pending.overwriteValid()).toBe(false)
  expect(pending.unchanged()).toBe(false)
})

test.each(['markClean', 'markSaved'])('%s 刷新同值基线后其他快照过期，旧回执不影响新许可', kind => {
  editor.name.value = '原名'
  editor.markClean()
  const old = editor.captureForm()
  const current = editor.captureForm()
  if (kind === 'markClean') editor.markClean()
  else {
    expect(current.markSaved()).toBe(true)
    expect(current.unchanged()).toBe(true)
  }
  expect(old.unchanged()).toBe(false)
  editor.name.value = '再次编辑'
  editor.overwriteApproved.value = true
  const next = editor.captureForm()
  expect(old.markSaved()).toBe(false)
  expect(next.overwriteValid()).toBe(true)
  expect(next.markSaved()).toBe(true)
  expect(next.unchanged()).toBe(true)
  expect(next.overwriteValid()).toBe(false)
  expect(editor.overwriteApproved.value).toBe(false)
  expect(editor.dirty.value).toBe(false)
})

test.each(['顶部刷新', '更换记录', '关闭标签', '转到登录页'])('%s立即撤销授权，即使仍留在当前表单', async kind => {
  editor.name.value = '未保存'
  editor.overwriteApproved.value = true
  const previous = editor.captureForm()
  if (kind === '顶部刷新') await refreshButton().trigger('click')
  else if (kind === '更换记录') {
    const update = onBeforeRouteUpdate.mock.lastCall[0]
    expect(await update({ path: '/next' }, { path: '/sample' })).toBe(false)
  } else if (kind === '关闭标签') {
    expect(window.dispatchEvent(new Event('beforeunload', { cancelable: true }))).toBe(false)
  } else {
    expect(await leave('Login')).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  }
  await flushPromises()
  expect(editor.overwriteApproved.value).toBe(false)
  expect(previous.overwriteValid()).toBe(false)
})

test.each([
  ['HTTP 拒绝', { response: { status: 403 } }, true],
  ['业务拒绝', { code: 403 }, false],
  ['内层拒绝', { code: 0, data: { code: 403 } }, false]
])('%s 后不把无权访问当作可重试的普通故障', async (_, result, rejected) => {
  await flushPromises()
  const warn = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  const info = vi.spyOn(feedback, 'info').mockImplementation(() => {})
  try {
    if (rejected) getOnboardingStatus.mockRejectedValueOnce(result)
    else getOnboardingStatus.mockResolvedValueOnce(result)
    await wrapper.vm.checkOnboarding(true)
    expect(wrapper.vm.guideHint).toBe(zhCN.error.forbidden)
    expect(warn).toHaveBeenCalledExactlyOnceWith(zhCN.error.forbidden)
    expect(wrapper.vm.showOnboarding).toBe(false)
    const calls = getOnboardingStatus.mock.calls.length
    wrapper.vm.openGuide()
    expect(getOnboardingStatus).toHaveBeenCalledTimes(calls)
    expect(info).toHaveBeenCalledExactlyOnceWith(zhCN.error.forbidden)
  } finally {
    warn.mockRestore()
    info.mockRestore()
  }
})

test.each([{ code: 401 }, { response: { status: 401 } }])('会话失效时不追加状态重试提示 %#', async error => {
  await flushPromises()
  const warn = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  try {
    getOnboardingStatus.mockRejectedValueOnce(error)
    await wrapper.vm.checkOnboarding(true)
    expect(warn).not.toHaveBeenCalled()
    expect(wrapper.vm.showOnboarding).toBe(false)
  } finally {
    warn.mockRestore()
  }
})

test('布局退出后迟到的状态请求不弹错误提示', async () => {
  await flushPromises()
  const warn = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  try {
    const pending = Promise.withResolvers()
    getOnboardingStatus.mockReturnValueOnce(pending.promise)
    const read = wrapper.vm.checkOnboarding(true)
    wrapper.unmount()
    pending.reject({ response: { status: 503 } })
    await read
    expect(warn).not.toHaveBeenCalled()
  } finally {
    warn.mockRestore()
  }
})
