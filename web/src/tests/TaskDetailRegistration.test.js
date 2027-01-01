import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { getAssetStat, getAssetFilterOptions, updateAssetTarget } from '@/api/asset'
import { useUserStore } from '@/stores/user'
import TaskRegistrationReminder from '@/components/TaskRegistrationReminder.vue'
import TargetSettingsDrawer from '@/components/asset/TargetSettingsDrawer.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/asset', () => ({
  getAssetStat: vi.fn(), getAssetFilterOptions: vi.fn(), updateAssetTarget: vi.fn()
}))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave() {}, onBeforeRouteUpdate() {} }))

const ip = { id: 'ip:192.0.2.10', label: '192.0.2.10' }
const domain = { id: 'domain:example.com', label: 'example.com' }
const advice = (fields = {}) => ({
  code: 0, incomplete: false, missing: 1, groups: [ip], registrations: [], ...fields
})
const stat = (fields = {}) => ({
  code: 0, data: { target: { id: ip.id, targetValue: ip.label, archived: false, registrationRevision: 0, ...fields } }
})
let user, wrapper
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  user = reactive({
    token: 'test', userId: 'first', role: 'admin', loginRevision: 1, isAdmin: true, inventory: true,
    canAccess(path, adminOnly) {
      return path === '/asset-management/space-search' && this.inventory && (!adminOnly || this.isAdmin)
    }
  })
  useUserStore.mockReturnValue(user)
  request.post.mockResolvedValue(advice())
  getAssetStat.mockResolvedValue(stat())
  updateAssetTarget.mockResolvedValue({ code: 0 })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.useRealTimers()
  vi.resetAllMocks()
})

const button = text => wrapper.findAll('button').find(item => item.text().includes(text))
const settle = () => vi.advanceTimersByTimeAsync(400)
async function render(props = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = mount(TaskRegistrationReminder, {
    props: { targets: ip.label, taskDetail: true, ...props },
    global: {
      plugins: [i18n, ElementPlus],
      stubs: {
        AppDrawer: {
          props: ['modelValue', 'title'],
          template: '<section v-if="modelValue" role="dialog">{{ title }}<slot/><slot name="footer"/></section>'
        },
        InventoryArchiveDialog: true,
        RouterLink: { template: '<a><slot /></a>' }
      }
    }
  })
  await settle()
}
async function click(text) {
  const action = button(text)
  expect(action, text).toBeDefined()
  await action.trigger('click')
  await flushPromises()
}

describe('任务详情内的资产登记', () => {
  test('按需读取台账，仅保存两个选填字段，保存后重新读取登记', async () => {
    await render()
    expect(request.post).toHaveBeenCalledExactlyOnceWith('/asset/target/registrationAdvice', {
      targets: ip.label, assetIds: [], includeGroups: true
    })
    expect(wrapper.text()).toContain('1 个目标组未登记')
    expect(getAssetStat).not.toHaveBeenCalled()
    await click('登记资产')
    expect(getAssetStat).toHaveBeenCalledExactlyOnceWith({ targetId: ip.id })
    const drawer = wrapper.getComponent(TargetSettingsDrawer)
    expect(drawer.text()).toContain('资产登记 · ' + ip.label)
    expect(drawer.text()).toContain('资产所属')
    expect(drawer.text()).toContain('负责人')
    expect(drawer.text()).not.toMatch(/授权状态|授权范围|证据日期|变更原因|审批来源|归档/)
    expect(drawer.text()).not.toContain(zh.asset.targetView.rediscover)
    expect(drawer.text()).not.toContain(zh.asset.targetView.colorTag)
    expect(getAssetFilterOptions).not.toHaveBeenCalled()
    const registration = { assetAffiliation: '平台组', responsiblePerson: '李明' }
    Object.assign(drawer.vm.registration, registration)
    await nextTick()
    request.post.mockResolvedValueOnce(advice({ missing: 0, registrations: [{ label: ip.label, registration }] }))
    await click('保存登记')
    expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
      targetId: ip.id, registrationRevision: 0, registration
    })
    await settle()
    expect(request.post).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(feedback.success).toHaveBeenCalledExactlyOnceWith('已保存资产登记', 'registration')
    expect(wrapper.text()).toContain(registration.assetAffiliation)
    expect(wrapper.text()).toContain(registration.responsiblePerson)
    expect(button('编辑登记')).toBeDefined()
  })

  test('多组时按所选分组读取最新登记和版本，清空后恢复登记入口', async () => {
    request.post.mockResolvedValueOnce(advice({
      groups: [domain, ip],
      registrations: [{ label: domain.label, registration: { assetAffiliation: '原部门', responsiblePerson: '' } }]
    }))
    const registration = { assetAffiliation: '新部门', responsiblePerson: '王莉' }
    getAssetStat.mockResolvedValueOnce(stat({
      id: domain.id, targetValue: domain.label, registrationRevision: 7, registration
    }))
    await render({ targets: ip.label + '\nwww.example.com' })
    expect(button('登记资产')).toBeDefined()
    await click('编辑登记')
    expect(getAssetStat).toHaveBeenCalledExactlyOnceWith({ targetId: domain.id })
    const drawer = wrapper.getComponent(TargetSettingsDrawer)
    expect(drawer.vm.registration).toEqual(registration)
    const empty = { assetAffiliation: '', responsiblePerson: '' }
    Object.assign(drawer.vm.registration, empty)
    await nextTick()
    request.post.mockResolvedValueOnce(advice({ missing: 2, groups: [domain, ip] }))
    await click('保存登记')
    expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
      targetId: domain.id, registrationRevision: 7, registration: empty
    })
    await settle()
    expect(wrapper.text()).toContain('2 个目标组未登记')
    expect(button('编辑登记')).toBeUndefined()
  })

  test('切回窗口重读提醒时保留草稿，失去台账权限时清除', async () => {
    await render()
    await click('登记资产')
    const drawer = wrapper.getComponent(TargetSettingsDrawer)
    expect(drawer.vm.registration).toEqual({ assetAffiliation: '', responsiblePerson: '' })
    drawer.vm.registration.assetAffiliation = '草稿所属'
    window.dispatchEvent(new Event('focus'))
    await settle()
    expect(request.post).toHaveBeenCalledTimes(2)
    expect(wrapper.getComponent(TargetSettingsDrawer).vm.registration.assetAffiliation).toBe('草稿所属')
    user.inventory = false
    await nextTick()
    expect(wrapper.findComponent(TargetSettingsDrawer).exists()).toBe(false)
    expect(wrapper.text()).toContain('管理员')
    expect(updateAssetTarget).not.toHaveBeenCalled()
  })

  test('保存出现版本冲突时保留表单且不重复提交', async () => {
    updateAssetTarget.mockResolvedValueOnce({ code: 409 })
    await render()
    await click('登记资产')
    const drawer = wrapper.getComponent(TargetSettingsDrawer)
    drawer.vm.registration.responsiblePerson = '张华'
    await nextTick()
    await click('保存登记')
    expect(drawer.vm.registration.responsiblePerson).toBe('张华')
    expect(button('保存登记').element.disabled).toBe(true)
    expect(request.post).toHaveBeenCalledOnce()
    expect(updateAssetTarget).toHaveBeenCalledOnce()
  })

  test('旧接口无法定位域名分组时提供手工路径，不推测归属', async () => {
    request.post.mockResolvedValueOnce(advice({ groups: undefined }))
    await render({ targets: 'sub.example.com' })
    expect(button('登记资产')).toBeUndefined()
    expect(wrapper.text()).toContain('打开目标视图')
    expect(getAssetStat).not.toHaveBeenCalled()
  })

  test('旧接口没有分组清单时，单个 IPv4 仍可核对目标后登记', async () => {
    request.post.mockResolvedValueOnce(advice({ groups: undefined }))
    await render()
    await click('登记资产')
    expect(getAssetStat).toHaveBeenCalledExactlyOnceWith({ targetId: ip.id })
    expect(wrapper.get('[role="dialog"]').text()).toContain(ip.label)
  })

  test.each([
    ['普通用户', { isAdmin: false }, {}],
    ['无台账权限', { inventory: false }, {}],
    ['任务创建表单', {}, { taskDetail: false }]
  ])('%s 不提供编辑入口', async (_, permissions, props) => {
    Object.assign(user, permissions)
    await render(props)
    expect(button('登记资产')).toBeUndefined()
    expect(button('编辑登记')).toBeUndefined()
    expect(getAssetStat).not.toHaveBeenCalled()
  })

  test.each([
    { archived: true }, { missing: true }, { id: domain.id }, { registrationRevision: -1 },
    { registrationRevision: 3, registration: { assetAffiliation: {}, responsiblePerson: '' } }
  ])('目标记录不可用或不匹配时不打开编辑器 %j', async fields => {
    getAssetStat.mockResolvedValueOnce(stat(fields))
    await render()
    await click('登记资产')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(updateAssetTarget).not.toHaveBeenCalled()
  })

  test.each(['目标', '身份'])('切换%s后丢弃旧台账回执', async change => {
    const pending = Promise.withResolvers()
    getAssetStat.mockReturnValueOnce(pending.promise)
    await render()
    await click('登记资产')
    if (change === '目标') await wrapper.setProps({ targets: domain.label })
    else user.userId = 'next'
    pending.resolve(stat())
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(updateAssetTarget).not.toHaveBeenCalled()
  })
})
