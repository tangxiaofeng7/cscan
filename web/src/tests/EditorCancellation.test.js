import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import { chat, extractYamlBlock } from '@/utils/aiClient'
import request from '@/api/request'
import Poc from '@/views/Poc.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/utils/aiClient', () => ({
  DEFAULT_AI_CONFIG: {}, loadAIConfig: vi.fn(), chat: vi.fn(), extractYamlBlock: vi.fn()
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ query: { tab: 'customPoc' } }),
  useRouter: () => ({ replace: vi.fn() })
}))

let page
beforeEach(async () => {
  vi.resetAllMocks()
  localStorage.setItem('userId', 'synthetic-user')
  localStorage.setItem('token', 'fixture')
  localStorage.setItem('cscan:login-session', 'first')
  request.post.mockResolvedValue({ code: 0, list: [], total: 0 })
  for (const kind of ['success', 'error', 'warning']) vi.spyOn(feedback, kind).mockImplementation(() => {})
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = shallowMount(Poc, { global: { plugins: [createPinia(), ElementPlus, i18n], stubs: { RouterLink: true } } })
  await flushPromises()
  request.post.mockClear()
  // The reply is blank. Even the first text conversion must not run after cancellation.
  extractYamlBlock.mockReturnValue('id:')
})
afterEach(() => {
  page?.unmount()
  vi.restoreAllMocks()
  localStorage.clear()
  sessionStorage.clear()
})

function begin(vm, reply) {
  vm.showAiAssistDialog()
  vm.aiConfig = { baseUrl: 'https://fixture.invalid' }
  vm.aiAssistForm.description = ' '
  chat.mockReturnValueOnce(reply.promise)
  return vm.generatePocWithAi()
}

test.each(['取消并切换记录', '重新打开', '关闭编辑框', '切换会话', '卸载'])(
  '过期回答不得改写草稿、缓存或提示成功 · %s', async reason => {
    const vm = page.vm
    vm.showCustomPocForm({ id: 'first', name: 'A', content: '' })
    const reply = Promise.withResolvers()
    const pending = begin(vm, reply)
    expect(chat).toHaveBeenCalledOnce()
    if (reason === '取消并切换记录') {
      vm.aiAssistDialogVisible = false
      vm.showCustomPocForm({ id: 'second', name: 'B', content: '' })
    }
    if (reason === '重新打开') {
      vm.aiAssistDialogVisible = false
      vm.showAiAssistDialog()
    }
    if (reason === '关闭编辑框') vm.customPocDialogVisible = false
    if (reason === '切换会话') localStorage.setItem('cscan:login-session', 'next')
    if (reason === '卸载') {
      page.unmount()
      page = null
    }
    const before = { ...vm.customPocForm }
    reply.resolve('')
    await pending
    expect(vm.customPocForm).toEqual(before)
    expect(extractYamlBlock).not.toHaveBeenCalled()
    expect(vm.aiGeneratedPocCache).toBe('')
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
    expect(request.post).not.toHaveBeenCalled()
    if (reason === '重新打开') expect(vm.aiAssistDialogVisible).toBe(true)
  })

test('取消后的错误不显示，旧请求结束不能解除新草稿的等待状态', async () => {
  const vm = page.vm
  vm.showCustomPocForm({ id: 'first', content: '' })
  const first = Promise.withResolvers()
  const older = begin(vm, first)
  vm.aiAssistDialogVisible = false
  const second = Promise.withResolvers()
  const newer = begin(vm, second)
  first.reject(new Error('private-fixture'))
  await older
  expect(feedback.error).not.toHaveBeenCalled()
  expect(vm.aiGenerating).toBe(true)
  vm.aiAssistDialogVisible = false
  second.resolve('')
  await newer
  expect(vm.aiGenerating).toBe(false)
  expect(extractYamlBlock).not.toHaveBeenCalled()
})
