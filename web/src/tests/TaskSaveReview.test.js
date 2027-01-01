import { createI18n } from 'vue-i18n'
import { mount } from '@vue/test-utils'
import { afterEach, expect, test } from 'vitest'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import TaskSaveReview from '@/components/TaskSaveReview.vue'
import RecordFormActions from '@/components/RecordFormActions.vue'

let wrapper
afterEach(() => wrapper?.unmount())

function render(props, component = TaskSaveReview) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(component, { props, global: { plugins: [i18n, ElementPlus] } })
  return i18n
}

test.each([false, true])('回执未知时保留可见警示，隐藏常规保存说明，计划 %s', async plan => {
  const i18n = render({ plan, saveIssue: 'task.reviewUnconfirmed' })
  expect(wrapper.get('[role="alert"]').text()).toBe(zh.task.reviewUnconfirmed)
  expect(wrapper.find('.review-result').exists()).toBe(false)
  i18n.global.locale.value = 'en-US'
  await wrapper.vm.$nextTick()
  expect(wrapper.get('[role="alert"]').text()).toBe(en.task.reviewUnconfirmed)
})

test.each([
  ['idle', 'reviewIdle'], ['checking', 'reviewChecking'], ['reviewed', 'reviewRead'],
  ['attention', 'reviewAttention'], ['unavailable', 'reviewUnavailable'], ['unexpected', 'reviewUnavailable']
])('摘要只显示登记提醒，不授予权限 %s', async (review, key) => {
  const i18n = render({ review })
  expect(wrapper.get('[role="status"]').text()).toBe(zh.task[key])
  expect(wrapper.get('.review-result').text()).toBe(zh.task.reviewDraftNew)
  i18n.global.locale.value = 'en-US'
  await wrapper.vm.$nextTick()
  expect(wrapper.get('[role="status"]').text()).toBe(en.task[key])
  expect(wrapper.text()).not.toContain('task.review')
})

test('草稿核对显示更改类别、标签数量，未知组织不回显编号，冲突不声称保存', async () => {
  render({ name: '季度复核', orgId: 'org-private', editing: true, changes: ['name', 'tags', 'target'],
    tags: ['第一组', '第二组', '第三组', '第四组'] })
  expect(wrapper.text()).not.toContain('org-private')
  expect(wrapper.text()).toContain(zh.task.reviewOrgUnknown)
  expect(wrapper.findAll('.review-tag')).toHaveLength(3)
  expect(wrapper.get('.review-tags').text()).toContain('共 4 个')
  expect(wrapper.findAll('.change-label').map(el => el.text())).toEqual([zh.task.taskName, zh.task.tags, zh.task.reviewScope])
  expect(wrapper.text()).toContain(zh.task.reviewScopeChange)
  await wrapper.setProps({ conflict: true, changes: ['name'] })
  expect(wrapper.get('.review-result').text()).toBe(zh.task.reviewConflict)
  expect(wrapper.text()).not.toContain(zh.task.reviewScopeChange)
})

test('计划摘要不把筛选组织当作归属，折叠后保持提示和可访问关系', async () => {
  render({ plan: true, orgId: 'private', orgName: '另一个部门', tags: ['隐藏'] })
  expect(wrapper.text()).not.toMatch(/隐藏|另一个部门|所属组织/)
  expect(wrapper.get('.review-result').text()).toBe(zh.task.reviewPlanNew)
  const toggle = wrapper.get('.toggle-review')
  expect(toggle.attributes('aria-controls')).toBe(wrapper.get('.review-body').attributes('id'))
  await toggle.trigger('click')
  expect(toggle.attributes('aria-expanded')).toBe('true')
  await wrapper.setProps({ editing: true, name: '测试', review: 'attention', changes: ['name', 'other'] })
  expect(wrapper.get('.review-result').text()).toBe(zh.task.reviewPlanEdit)
  expect(wrapper.findAll('.change-label').map(el => el.text())).toEqual([zh.cronTask.cronTaskName, zh.task.reviewOther])
  await toggle.trigger('click')
  expect(toggle.attributes('aria-expanded')).toBe('false')
  expect(wrapper.get('.review-state').text()).toBe(zh.task.reviewAttention)
})

test.each([true, false])('无法回填配置时始终显示可编辑字段，折叠不误报登记范围为空，计划 %s', async plan => {
  const key = plan ? 'reviewPlanMetadata' : 'reviewDraftMetadata'
  const i18n = render({ plan, editing: true, metadataOnly: true, tags: ['　', '　', '核对'] })
  expect(wrapper.get('[role="status"]').text()).toBe(zh.task[key])
  expect(wrapper.text()).not.toContain(zh.task.reviewIdle)
  if (plan) {
    for (const notice of ['reviewRenameOnly', 'reviewRenameUnavailable', 'reviewPlanFull']) {
      await wrapper.setProps({ noticeKey: 'task.' + notice })
      expect(wrapper.get('.review-result').text()).toBe(zh.task[notice])
    }
  } else {
    expect(wrapper.findAll('.review-tag').map(el => el.text())).toEqual([zh.task.reviewBlankTag, zh.task.reviewBlankTag, '核对'])
  }
  i18n.global.locale.value = 'en-US'
  await wrapper.vm.$nextTick()
  expect(wrapper.get('[role="status"]').text()).toBe(en.task[key])
})

test('改名核对同时显示原名称和新名称，撤销或离开编辑态即隐藏原值', async () => {
  const i18n = render({ editing: true, name: '  更新名称  ', originalName: '原值　', changes: ['name'] })
  expect(wrapper.get('.review-original').element.textContent).toBe('原值　')
  expect(wrapper.get('.review-name').text()).toBe('更新名称')
  i18n.global.locale.value = 'en-US'
  await wrapper.vm.$nextTick()
  expect(wrapper.text()).toContain(en.task.reviewOriginalName)
  await wrapper.setProps({ changes: [] })
  expect(wrapper.find('.review-original').exists()).toBe(false)
  await wrapper.setProps({ editing: false, changes: ['name'] })
  expect(wrapper.find('.review-original').exists()).toBe(false)
})

test('仅改草稿范围时确认新范围，不提示重建旧配置', async () => {
  const i18n = render({
    label: '保存', approvalRequired: true, scopeChange: true, notice: zh.task.reviewScopeChange
  }, RecordFormActions)
  expect(wrapper.get('.overwrite-review p').text()).toContain('保留原有扫描配置')
  expect(wrapper.get('label').text()).toBe('我已核对修改后的范围。')
  expect(wrapper.get('button').element.disabled).toBe(true)
  i18n.global.locale.value = 'en-US'
  await wrapper.vm.$nextTick()
  expect(wrapper.get('label').text()).toBe('I have reviewed the new scope.')
})

test('整份保存必须明确勾选，核对提示与复选框关联，取消或等待时不可提交', async () => {
  const i18n = render({ label: '保存', approvalRequired: true, notice: zh.task.reviewPlanFull }, RecordFormActions)
  const checkbox = wrapper.get('input[type=checkbox]')
  const save = wrapper.get('button')
  expect(checkbox.attributes('aria-describedby')).toEqual(wrapper.get('.overwrite-review p').attributes('id'))
  expect(checkbox.element.checked).toBe(false)
  expect(save.element.disabled).toBe(true)
  await checkbox.setValue(true)
  expect(wrapper.emitted('update:approved')).toEqual([[true]])
  await wrapper.setProps({ approved: true })
  expect(save.element.disabled).toBe(false)
  i18n.global.locale.value = 'en-US'
  await wrapper.vm.$nextTick()
  expect(wrapper.get('label').text()).toBe(en.task.reviewAcceptOverwrite)
  await checkbox.setValue(false)
  expect(wrapper.emitted('update:approved').at(-1)).toEqual([false])
  await wrapper.setProps({ approved: false, busy: true })
  expect(checkbox.element.disabled).toBe(true)
  await save.trigger('click')
  expect(wrapper.emitted('save')).toBeUndefined()
})

test('保存受限和等待回执期间，底部按钮不发送保存事件', async () => {
  render({ label: '保存', disabled: true }, RecordFormActions)
  const [save, cancel] = wrapper.findAll('button')
  await save.trigger('click')
  await wrapper.setProps({ disabled: false, busy: true })
  await save.trigger('click')
  expect(wrapper.emitted('save')).toBeUndefined()
  await wrapper.setProps({ busy: false })
  await save.trigger('click')
  await cancel.trigger('click')
  expect(wrapper.emitted('save')).toHaveLength(1)
  expect(wrapper.emitted('cancel')).toHaveLength(1)
})
