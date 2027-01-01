import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import AppDrawer from '@/components/common/AppDrawer.vue'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'

let drawer
const prompt = () => document.querySelector('.drawer-close-confirm')
const mask = () => document.querySelector('.app-drawer-mask')
const panel = () => document.querySelector('.app-drawer')

async function open(props = {}, locale = 'zh-CN') {
  const beforeClose = vi.fn()
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  drawer = mount(AppDrawer, {
    attachTo: document.body,
    props: { modelValue: true, title: 'Sample', beforeClose, ...props },
    slots: { default: '<input value="draft">' },
    global: { plugins: [ElementPlus, i18n] }
  })
  await flushPromises()
  return beforeClose
}

async function clickMask(start = mask(), end = mask()) {
  for (const [target, event] of [[start, 'mousedown'], [end, 'mouseup'], [mask(), 'click']]) {
    target.dispatchEvent(new MouseEvent(event, { bubbles: true }))
  }
  await flushPromises()
}

afterEach(() => {
  drawer?.unmount()
  document.body.innerHTML = ''
})

test.each([
  ['zh-CN', true, zh.drawer.keepViewing], ['zh-CN', false, zh.drawer.keepEditing],
  ['en-US', true, en.drawer.keepViewing], ['en-US', false, en.drawer.keepEditing]
])('遮罩确认按语言与只读状态显示安全选项 %s · %s', async (locale, readOnly, action) => {
  const close = await open({ readOnly, appendToBody: true }, locale)
  await clickMask()
  expect(close).not.toHaveBeenCalled()
  const cancel = prompt().querySelector('button')
  expect(cancel.textContent.trim()).toBe(action)
  cancel.click()
  await flushPromises()
  expect(prompt()).toBeNull()
  expect(panel().querySelector('input').value).toBe('draft')
  await clickMask()
  const confirm = prompt().querySelector('.el-button--primary')
  confirm.click()
  confirm.click()
  await flushPromises()
  expect(close).toHaveBeenCalledOnce()
  expect(prompt()).toBeNull()
})

test.each(['locked', 'modelValue'])('保存或父组件关闭时取消待处理的遮罩确认 · %s', async key => {
  const close = await open()
  await clickMask()
  const obsolete = prompt().querySelector('.el-button--primary')
  await drawer.setProps({ [key]: key === 'locked' })
  await flushPromises()
  expect(prompt()).toBeNull()
  await drawer.setProps({ [key]: key !== 'locked' })
  obsolete.click()
  await flushPromises()
  expect(close).not.toHaveBeenCalled()
  expect(prompt()).toBeNull()
})

test('提交期间屏蔽关闭按钮、遮罩和 Escape，恢复可用后重新确认', async () => {
  const close = await open({ locked: true })
  expect(panel().querySelector('.el-drawer__close-btn')).toBeNull()
  await clickMask()
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }))
  await flushPromises()
  expect(close).not.toHaveBeenCalled()
  expect(prompt()).toBeNull()
  await drawer.setProps({ locked: false })
  await clickMask()
  expect(prompt()).not.toBeNull()
})

test('按下和抬起跨越边界不会误关，显式关闭不复用遮罩来源', async () => {
  const close = await open()
  await clickMask(panel(), mask())
  await clickMask(mask(), panel())
  expect(prompt()).toBeNull()
  expect(close).not.toHaveBeenCalled()
  panel().querySelector('.el-drawer__close-btn').click()
  expect(close).toHaveBeenCalledOnce()
  expect(prompt()).toBeNull()
})

test('已有丢弃确认的表单不会叠加第二个提示', async () => {
  const close = await open({ hasDiscardGuard: true })
  await clickMask()
  expect(close).toHaveBeenCalledOnce()
  expect(prompt()).toBeNull()
})
