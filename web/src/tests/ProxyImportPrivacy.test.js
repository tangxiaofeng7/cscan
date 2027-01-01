import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import { importProxies } from '@/api/proxy'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import messages from '@/views/settings/proxyMessages'
import ProxyImportDrawer from '@/views/settings/ProxyImportDrawer.vue'

vi.mock('@/api/proxy', () => ({ importProxies: vi.fn() }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn() }))

const issue = line => ({ line, reason: 'invalidCredentials' })
const response = (invalidLines = [], extra = {}) => ({ code: 0, data: {
  imported: 1, existed: 0, updated: 0, invalid: invalidLines.length, invalidLines, config: { revision: 3 }, ...extra
} })
let drawer, access, accept
async function open(content, locale = 'zh-CN') {
  const denied = ref(false)
  const active = () => !denied.value
  access = { denied, active, capture: () => active, revoke: vi.fn(() => { denied.value = true }), confirm: vi.fn() }
  accept = vi.fn()
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  drawer = mount(ProxyImportDrawer, {
    props: { access, accept, config: { revision: 2 } },
    global: {
      plugins: [i18n, ElementPlus],
      stubs: { AppDrawer: { template: '<section><slot /><slot name="footer" /></section>' } }
    }
  })
  await drawer.get('textarea').setValue(content)
  return drawer.vm
}

beforeEach(() => {
  vi.resetAllMocks()
  for (const method of ['success', 'warning', 'error']) vi.spyOn(feedback, method).mockImplementation(() => {})
})
afterEach(() => {
  drawer?.unmount()
  drawer = null
  vi.restoreAllMocks()
})

test('部分成功仅保留明确拒绝的行，错误定位与原行号一致，再次确认不重发已处理内容', async () => {
  const original = '# private-comment\naccepted-first\naccepted-existing\nrejected\n'
  const vm = await open(original)
  const previous = drawer.get('textarea').element
  importProxies.mockResolvedValueOnce(response([{ ...issue(4), extra: 'private-source' }], {
    existed: 1, updated: 1, detail: 'private-note'
  }))
  await vm.submit()
  await flushPromises()
  const editor = drawer.get('textarea')
  expect(editor.element).not.toBe(previous)
  expect(previous.value).toBe('')
  expect(editor.element.value).toBe('\n\n\nrejected\n')
  expect(vm.count).toBe(1)
  expect(vm.receipt.invalidLines).toEqual([issue(4)])
  expect(JSON.stringify([vm.receipt, accept.mock.calls])).not.toContain('private-')
  expect(vm.dirty).toBe(true)
  await drawer.get('.issue').trigger('click')
  expect(editor.element.value.slice(editor.element.selectionStart, editor.element.selectionEnd)).toBe('rejected')
  access.confirm.mockResolvedValueOnce(false)
  await vm.close()
  expect(access.confirm).toHaveBeenCalledOnce()
  expect(drawer.emitted('close')).toBeUndefined()
  await vm.submit()
  expect(importProxies).toHaveBeenCalledOnce()
  await drawer.setProps({ config: { revision: 3 } })
  await editor.setValue('\n\n\ncorrected\n')
  importProxies.mockResolvedValueOnce(response())
  await vm.submit()
  expect(importProxies.mock.calls).toEqual([[2, original], [3, '\n\n\ncorrected\n']])
  expect(vm.content).toBe('')
  expect(vm.dirty).toBe(false)
  expect(drawer.emitted('close')).toHaveLength(1)
})

test.each(['zh-CN', 'en-US'])('截断回执只保留标明的 100 行并提示核对原文 %s', async locale => {
  const markers = Array.from({ length: 102 }, (_, i) => 'fixture-' + i)
  const vm = await open(markers.join('\n'), locale)
  importProxies.mockResolvedValueOnce(response(Array.from({ length: 100 }, (_, i) => issue(i + 2)), { invalid: 101 }))
  await vm.submit()
  await flushPromises()
  expect(vm.content.split('\n')).toEqual(['', ...markers.slice(1, 101), ''])
  expect(drawer.text()).toContain(messages[locale].limited)
  expect(vm.count).toBe(100)
  access.confirm.mockResolvedValueOnce(true)
  await vm.close()
  expect(vm.content).toBe('')
  expect(vm.receipt).toBeNull()
  expect(drawer.emitted('close')).toHaveLength(1)
})

test.each([
  [issue(3), issue(3)], [issue(1), issue(3)], [issue(2), issue(3)], [issue(6), issue(3)],
  [issue('4'), issue(3)], [issue(4), { line: 5, reason: 'private-reason' }]
])('损坏的错误行号或原因不恢复已提交的输入 %#', async (first, second) => {
  const vm = await open(' # ignored\n   \nfirst\nsecond\nthird')
  importProxies.mockResolvedValueOnce(response([first, second]))
  await vm.submit()
  expect(accept).not.toHaveBeenCalled()
  expect(vm.receipt).toBeNull()
  expect(vm.content).toBe('')
  expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(messages['zh-CN'].invalidReceipt)
  await vm.submit()
  expect(importProxies).toHaveBeenCalledOnce()
})

test.each([401, 403, 409])('拒绝或版本冲突立刻清除输入，错误正文不进入提示 %i', async code => {
  const vm = await open('private-draft')
  importProxies.mockResolvedValueOnce({ code: 0, data: { code, msg: 'private-notice' } })
  await vm.submit()
  expect(vm.content).toBe('')
  expect(vm.dirty).toBe(false)
  if (code === 409) expect(drawer.emitted('conflict')).toHaveLength(1)
  else expect(access.revoke).toHaveBeenCalledOnce()
  expect(JSON.stringify(feedback.warning.mock.calls)).not.toContain('private-')
  expect(accept).not.toHaveBeenCalled()
})

test.each(['撤权', '卸载'])('等待期间%s立即清空草稿并忽略迟到的部分成功回执', async kind => {
  const vm = await open('private-one\nprivate-two')
  const previous = drawer.get('textarea').element
  const late = Promise.withResolvers()
  importProxies.mockReturnValueOnce(late.promise)
  const pending = vm.submit()
  if (kind === '撤权') access.revoke()
  else {
    drawer.unmount()
    drawer = null
  }
  expect(previous.value).toBe('')
  expect(vm.content).toBe('')
  late.resolve(response([issue(2)]))
  await pending
  expect(accept).not.toHaveBeenCalled()
  expect(vm.receipt).toBeNull()
  expect(vm.content).toBe('')
})
