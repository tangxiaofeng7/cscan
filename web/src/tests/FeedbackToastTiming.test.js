import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import FeedbackHost from '@/components/common/FeedbackHost.vue'
import { feedback } from '@/utils/feedback'

let host
const toast = () => document.querySelector('.feedback-toast')

beforeEach(() => {
  vi.useFakeTimers()
  host = mount(FeedbackHost, { global: { mocks: { $t: key => key } } })
})

afterEach(() => {
  host.unmount()
  vi.useRealTimers()
})

test('悬停和键盘焦点重叠时只暂停一次，离开后按剩余时长关闭', async () => {
  feedback.warning('请确认修改', 'profile')
  await nextTick()
  const warning = toast()
  const button = warning.querySelector('button')
  await vi.advanceTimersByTimeAsync(6500)
  warning.dispatchEvent(new MouseEvent('mouseenter'))
  await vi.advanceTimersByTimeAsync(3000)
  button.focus()
  warning.dispatchEvent(new MouseEvent('mouseleave'))
  await vi.advanceTimersByTimeAsync(9000)
  expect(toast()).toBe(warning)
  button.blur()
  await vi.advanceTimersByTimeAsync(1499)
  expect(toast()).toBe(warning)
  await vi.advanceTimersByTimeAsync(1)
  expect(toast()).toBeNull()
})

test('关闭按钮聚焦时同一操作更新为成功，按钮移除不会让成功消息永久停留', async () => {
  feedback.error('保存失败', 'profile')
  await nextTick()
  const initial = toast()
  initial.querySelector('button').focus()
  await vi.advanceTimersByTimeAsync(13000)
  expect(toast()).toBe(initial)
  feedback.success('保存成功', 'profile')
  await nextTick()
  expect(toast()).toBe(initial)
  expect(toast().querySelector('button')).toBeNull()
  await vi.advanceTimersByTimeAsync(2399)
  expect(toast().textContent).toBe('保存成功')
  await vi.advanceTimersByTimeAsync(1)
  expect(toast()).toBeNull()
})

test('悬停期间更新同一条结果，离开后新消息拥有完整的显示时间', async () => {
  feedback.info('保存中', 'profile')
  await nextTick()
  await vi.advanceTimersByTimeAsync(3500)
  toast().dispatchEvent(new MouseEvent('mouseenter'))
  await vi.advanceTimersByTimeAsync(1000)
  feedback.success('保存成功', 'profile')
  await vi.advanceTimersByTimeAsync(4000)
  toast().dispatchEvent(new MouseEvent('mouseleave'))
  await vi.advanceTimersByTimeAsync(2399)
  expect(toast().textContent).toBe('保存成功')
  await vi.advanceTimersByTimeAsync(1)
  expect(toast()).toBeNull()
})
