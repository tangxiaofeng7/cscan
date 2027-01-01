import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { effectScope, nextTick, reactive, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import FeedbackHost from '@/components/common/FeedbackHost.vue'
import FeedbackBanner from '@/components/common/FeedbackBanner.vue'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { feedback, hasFeedbackError, clearFeedback, toasts, banner } from '@/utils/feedback'
import { useActionFeedback } from '@/composables/useActionFeedback'
import { useSaveStatus } from '@/composables/useSaveStatus'
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'

const stack = () => Array.from(document.querySelectorAll('.feedback-toast'))
const live = () => document.querySelector('.feedback-live')
let root, language

beforeEach(() => {
  vi.useFakeTimers()
  language = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  root = mount(FeedbackHost, { global: { plugins: [language] } })
})
afterEach(() => {
  root?.unmount()
  vi.useRealTimers()
  document.body.replaceChildren()
})

test('相同操作的批量结果原位覆盖，重新计时且不打断其他错误', async () => {
  feedback.error('请检查连接后重试', 'profile')
  feedback.info('准备导出', 'export')
  await nextTick()
  const result = stack()[1]
  for (let i = 1; i <= 100; i++) feedback.success('已导出 ' + i + ' 条', 'export')
  await nextTick()
  expect(stack()).toHaveLength(2)
  expect(stack()[1]).toBe(result)
  expect(result.textContent).toBe('已导出 100 条')
  expect(live().getAttribute('aria-live')).toBe('polite')
  expect(live().textContent).toBe(result.textContent)
  await vi.advanceTimersByTimeAsync(2300)
  feedback.success('已导出 101 条', 'export')
  await nextTick()
  await vi.advanceTimersByTimeAsync(2300)
  expect(stack()[1]).toBe(result)
  await vi.advanceTimersByTimeAsync(100)
  expect(stack()).toHaveLength(1)
  expect(hasFeedbackError('profile')).toBe(true)
  feedback.success('保存成功', 'profile')
  await nextTick()
  expect(hasFeedbackError('profile')).toBe(false)
  expect(stack()).toHaveLength(1)
  expect(stack()[0].textContent).toBe('保存成功')
})

test('同一设置重新保存时清除旧横幅，其他操作失败继续保留，成功后只替换对应的错误', async () => {
  feedback.banner('旧配置已保存', 'theme')
  feedback.error('请核对资料', 'profile')
  clearFeedback('other')
  expect(banner.value.message).toBe('旧配置已保存')
  clearFeedback('theme')
  expect(banner.value).toBeNull()
  feedback.info('正在更新', 'theme')
  await nextTick()
  expect(live().textContent).toBe('正在更新')
  feedback.error('失败', 'theme')
  await nextTick()
  expect(live().textContent).toBe('')
  expect(stack()).toHaveLength(2)
  feedback.banner('新配置已保存', 'theme')
  await nextTick()
  expect(stack()).toHaveLength(1)
  expect(stack()[0].textContent).toBe('请核对资料')
  expect(live().textContent).toBe('新配置已保存')
})

test('失败更长停留，接收键盘焦点或指针悬停时不会消失，允许手动关闭', async () => {
  feedback.error('无法确认，请核对')
  await nextTick()
  const item = stack()[0]
  expect(item.querySelector('[role=alert]').textContent).toBe('无法确认，请核对')
  const close = item.querySelector('button')
  expect(close.getAttribute('aria-label')).toBe(zh.feedback.dismiss)
  await vi.advanceTimersByTimeAsync(11999)
  item.dispatchEvent(new MouseEvent('mouseenter'))
  await vi.advanceTimersByTimeAsync(13000)
  expect(item.isConnected).toBe(true)
  close.focus()
  item.dispatchEvent(new MouseEvent('mouseleave'))
  await vi.advanceTimersByTimeAsync(13000)
  expect(item.isConnected).toBe(true)
  close.click()
  await nextTick()
  expect(stack()).toHaveLength(0)
  feedback.error('保存失败')
  await nextTick()
  await vi.advanceTimersByTimeAsync(12000)
  expect(stack()).toHaveLength(0)
})

test('同一错误只显示一次，队列有上限且超长消息按纯文本呈现', async () => {
  const text = '<img src=x onerror=bad>' + 'a'.repeat(500)
  feedback.error(text, 'first')
  feedback.error(text, 'second')
  await nextTick()
  expect(stack()).toHaveLength(1)
  expect(stack()[0].textContent).toBe(text)
  expect(stack()[0].querySelector('img')).toBeNull()
  for (let i = 0; i < 10; i++) {
    feedback.warning('部分失败 ' + i, 'w' + i)
    feedback.success('批量成功 ' + i, 's' + i)
  }
  await nextTick()
  expect(stack()).toHaveLength(3)
  expect(stack()[0].textContent).toBe(text)
  expect(stack()[1].textContent).toBe('部分失败 9')
  expect(stack().at(-1).textContent).toBe('批量成功 9')
  clearFeedback('s9')
  expect(toasts.value.some(item => item.id === 's9')).toBe(false)
  feedback.closeAll()
  await nextTick()
  expect(stack()).toHaveLength(0)
  expect(live().textContent).toBe('')
})

test('跳转后挂载点与回执保留，全站通知可关闭，切换登录时立即清理', async () => {
  root.unmount()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/edit', component: { template: '<form>编辑</form>' } },
      { path: '/list', component: { template: '<div>列表</div>' } }
    ]
  })
  await router.push('/edit')
  root = mount({
    components: { FeedbackHost, FeedbackBanner },
    template: '<FeedbackHost /><FeedbackBanner /><router-view />'
  }, { global: { plugins: [language, router] } })
  feedback.banner('全站配置已更新')
  feedback.success('已保存')
  await nextTick()
  const original = stack()[0]
  await router.push('/list')
  await nextTick()
  expect(root.text()).toContain('列表')
  expect(stack()[0]).toBe(original)
  await vi.advanceTimersByTimeAsync(15000)
  expect(stack()).toHaveLength(0)
  expect(root.get('.feedback-banner').text()).toContain('全站配置已更新')
  await root.get('.feedback-banner button').trigger('click')
  expect(root.find('.feedback-banner').exists()).toBe(false)
  feedback.banner('全站配置已更新')
  feedback.error('连接错误')
  feedback.closeAll()
  await nextTick()
  expect(root.find('.feedback-banner').exists()).toBe(false)
  expect(live().textContent).toBe('')
  expect(stack()).toHaveLength(0)
})

test('各行独立回退，重复操作刷新 1.6 秒计时与读屏内容，卸载后忽略旧结果', async () => {
  const scope = effectScope()
  const action = scope.run(useActionFeedback)
  action.done('row1', '已保存')
  action.done('row2', '已保存')
  await nextTick()
  const first = live().firstElementChild
  await vi.advanceTimersByTimeAsync(1200)
  action.done('row1', '已保存')
  await nextTick()
  expect(live().firstElementChild).not.toBe(first)
  expect(live().textContent).toBe('已保存')
  expect(stack()).toHaveLength(0)
  await vi.advanceTimersByTimeAsync(400)
  expect(action.has('row1')).toBe(true)
  expect(action.has('row2')).toBe(false)
  await vi.advanceTimersByTimeAsync(1200)
  expect(action.has('row1')).toBe(false)
  action.done('row2', '已复制')
  scope.stop()
  action.done('row2', '过期回执')
  expect(action.has('row2')).toBe(false)
  await vi.advanceTimersByTimeAsync(3300)
  expect(live().textContent).toBe('')
})

test('编辑器区分处理中、确认时间、修改、还原和失败，支持中英文', async () => {
  const draft = reactive({ enabled: true, text: 'a' })
  const saving = ref(false)
  const editor = mount({
    components: { InlineFeedback },
    setup: () => useSaveStatus(draft, saving),
    template: '<InlineFeedback v-bind="status" />'
  }, { global: { plugins: [language] } })
  try {
    expect(editor.text()).toBe('')
    draft.text = 'b'
    await nextTick()
    expect(editor.text()).toBe(zh.feedback.unsaved)
    saving.value = true
    await nextTick()
    expect(editor.text()).toBe(zh.feedback.saving)
    editor.vm.confirm()
    saving.value = false
    await nextTick()
    const saved = editor.text()
    expect(saved).toMatch(/^已保存于 \d+:\d+:\d+$/)
    draft.enabled = false
    await nextTick()
    expect(editor.text()).toBe(zh.feedback.unsaved)
    draft.enabled = true
    await nextTick()
    expect(editor.text()).toBe(saved)
    language.global.locale.value = 'en-US'
    await nextTick()
    expect(editor.text()).toMatch(/^Saved at /)
    editor.vm.error = en.feedback.failed
    await nextTick()
    expect(editor.get('[role=alert]').text()).toBe(en.feedback.failed)
    draft.text = 'c'
    await nextTick()
    expect(editor.text()).toBe(en.feedback.unsaved)
    expect(stack()).toHaveLength(0)
  } finally {
    editor.unmount()
  }
})

test('晚到的复制回执不能覆盖最近操作或在卸载后重现', async () => {
  const gate = Promise.withResolvers()
  const clipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
  const writeText = vi.fn().mockReturnValueOnce(gate.promise).mockResolvedValueOnce()
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
  const view = mount({ setup: () => useCopyFeedback(), template: '<div />' }, { global: { plugins: [language] } })
  try {
    const first = view.vm.copy('first', 'a')
    await view.vm.copy('second', 'b')
    gate.reject(new Error('private'))
    await first
    expect(view.vm.has('a')).toBe(false)
    expect(view.vm.has('b')).toBe(true)
    expect(live().textContent).toBe(zh.feedback.copied)
    expect(stack()).toHaveLength(0)
    feedback.error('请核对资料', 'profile')
    writeText.mockRejectedValueOnce(new DOMException('private', 'NotAllowedError'))
    await view.vm.copy('blocked', 'b')
    expect(view.vm.has('b')).toBe(false)
    expect(hasFeedbackError('clipboard')).toBe(true)
    writeText.mockResolvedValueOnce()
    await view.vm.copy('retry', 'b')
    expect(hasFeedbackError('clipboard')).toBe(false)
    expect(hasFeedbackError('profile')).toBe(true)
    expect(view.vm.has('b')).toBe(true)
    const pending = Promise.withResolvers()
    writeText.mockReturnValueOnce(pending.promise)
    const last = view.vm.copy('private', 'c')
    view.unmount()
    pending.resolve()
    await last
    expect(view.vm.has('c')).toBe(false)
    expect(document.body.textContent).not.toContain('private')
  } finally {
    if (view.exists()) view.unmount()
    if (clipboard) Object.defineProperty(navigator, 'clipboard', clipboard)
    else delete navigator.clipboard
  }
})
