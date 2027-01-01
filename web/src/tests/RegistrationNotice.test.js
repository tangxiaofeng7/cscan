import { afterEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import RegistrationNotice from '@/components/asset/RegistrationNotice.vue'
import TargetSettingsDrawer from '@/components/asset/TargetSettingsDrawer.vue'
import { updateAssetTarget } from '@/api/asset'

vi.mock('vue-router', () => ({ onBeforeRouteLeave() {}, onBeforeRouteUpdate() {} }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ isAdmin: true, canAccess: () => true }) }))
vi.mock('@/api/asset', () => ({
  getAssetFilterOptions: vi.fn().mockResolvedValue({ labels: [] }),
  updateAssetTarget: vi.fn().mockResolvedValue({ code: 0 }),
}))
const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
const options = { global: { plugins: [i18n, ElementPlus] } }
const registration = { assetAffiliation: '平台组', responsiblePerson: '王莉' }
const empty = { assetAffiliation: '', responsiblePerson: '' }
const meta = { id: 'domain:example.test', registration, registrationRevision: 4, memo: '旧备注' }
let wrapper
afterEach(() => {
  wrapper?.unmount()
  vi.clearAllMocks()
})

describe('资产登记', () => {
  test.each([
    ['资产所属', { ...empty, assetAffiliation: '平台组' }],
    ['负责人', { ...empty, responsiblePerson: '王莉' }]
  ])('仅填%s即可保存，首次空白或重复保存不写入', async (label, record) => {
    wrapper = mount(TargetSettingsDrawer, {
      global: {
        ...options.global,
        stubs: {
          ElDrawer: { template: '<section><slot/><slot name="footer"/></section>' },
          InventoryArchiveDialog: true, ElTooltip: { template: '<slot />' }, ElColorPicker: true
        }
      },
      props: { modelValue: true, meta: { id: meta.id, registrationRevision: 0 } }
    })
    await flushPromises()
    const field = wrapper.get('input[aria-label="' + label + '"]')
    const save = wrapper.get('.save-btn')
    expect(save.element.disabled).toBe(true)
    await field.setValue('   ')
    await wrapper.vm.saveRegistration()
    expect(updateAssetTarget).not.toHaveBeenCalled()
    await field.setValue('  ' + (record.assetAffiliation || record.responsiblePerson) + '  ')
    await save.trigger('click')
    await flushPromises()
    expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
      targetId: meta.id, registrationRevision: 0, registration: record
    })
    expect(wrapper.vm.registrationChanged).toBe(false)
    expect(save.element.disabled).toBe(true)
    await wrapper.vm.saveRegistration()
    expect(updateAssetTarget).toHaveBeenCalledOnce()
  })

  test('仅显示有内容的登记字段，无资料或仅含旧字段时显示未登记', async () => {
    wrapper = shallowMount(RegistrationNotice, { ...options, props: { registration } })
    for (const value of ['资产登记', '已登记', '资产所属', '平台组', '负责人', '王莉']) {
      expect(wrapper.text()).toContain(value)
    }
    await wrapper.setProps({ registration: { ...empty, assetAffiliation: '平台组' } })
    expect(wrapper.text()).toContain('已登记')
    expect(wrapper.text()).not.toMatch(/负责人|王莉/)
    for (const value of [null, empty, { ...empty, responsiblePerson: '　' }, { authorization: 'authorized', scope: '旧范围' }]) {
      await wrapper.setProps({ registration: value })
      expect(wrapper.text()).toContain('未登记')
      expect(wrapper.text()).not.toMatch(/已登记|旧范围|授权|平台组/)
    }
  })

  test('只提交两项登记字段，清空旧资料后可按新版本重新登记', async () => {
    const original = { ...registration, evidence: '旧凭据', authorization: 'authorized' }
    wrapper = shallowMount(TargetSettingsDrawer, { ...options, props: { modelValue: true, meta: { ...meta, registration: original } } })
    const vm = wrapper.vm
    vm.form.memo = '待保存'
    Object.assign(vm.registration, empty)
    await vm.saveRegistration()
    expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
      targetId: meta.id, registrationRevision: 4, registration: empty
    })
    expect(vm.detailsChanged).toBe(true)
    Object.assign(vm.registration, registration)
    await vm.saveRegistration()
    expect(updateAssetTarget).toHaveBeenLastCalledWith({
      targetId: meta.id, registrationRevision: 5, registration
    })
  })

  test('登记被他人清空后仅改备注不会覆盖，未改动时不提交', async () => {
    wrapper = shallowMount(TargetSettingsDrawer, { ...options, props: { modelValue: true, meta } })
    const vm = wrapper.vm
    await vm.handleSave()
    expect(updateAssetTarget).not.toHaveBeenCalled()
    vm.form.memo = '新备注'
    await wrapper.setProps({ meta: { ...meta, registration: empty, registrationRevision: 5 } })
    await vm.handleSave()
    expect(updateAssetTarget).toHaveBeenCalledWith({ targetId: meta.id, memo: '新备注', expected: { memo: '旧备注' } })
    expect(vm.detailsChanged).toBe(false)
  })

  test('版本冲突不自动重试，保留登记与备注草稿', async () => {
    wrapper = shallowMount(TargetSettingsDrawer, { ...options, props: { modelValue: true, meta } })
    const vm = wrapper.vm
    vm.form.memo = '待保存'
    vm.registration.responsiblePerson = '张华'
    updateAssetTarget.mockResolvedValueOnce({ code: 409 })
    await vm.saveRegistration()
    expect(vm.conflict).toBe(true)
    expect(vm.registration.responsiblePerson).toBe('张华')
    expect(vm.detailsChanged).toBe(true)
    await vm.saveRegistration()
    expect(updateAssetTarget).toHaveBeenCalledTimes(1)
  })
})
