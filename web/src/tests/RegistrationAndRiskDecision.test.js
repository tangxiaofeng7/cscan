import { afterEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { updateVulStatus } from '@/api/asset'
import TaskRegistrationReminder from '@/components/TaskRegistrationReminder.vue'
import RiskDecisionDialog from '@/components/asset/RiskDecisionDialog.vue'
import { syncShanghaiClock } from '@/components/asset/shanghaiDate'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ userId: 'current', token: 'mock' }) }))
vi.mock('@/api/asset', () => ({ updateVulStatus: vi.fn() }))
const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
const plugins = [i18n, ElementPlus]
let wrapper
afterEach(() => {
  wrapper?.unmount()
  vi.useRealTimers()
  syncShanghaiClock(Date.now())
  vi.resetAllMocks()
})

describe('任务资产登记', () => {
  test('切换到资产分组后，迟到的手工目标结果不会覆盖当前提醒', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const result = label => ({
      code: 0, missing: 0, incomplete: false,
      registrations: [{ label, registration: { assetAffiliation: '资产组', responsiblePerson: '' } }]
    })
    let finishFirst
    request.post.mockImplementationOnce(() => new Promise(resolve => { finishFirst = resolve }))
      .mockResolvedValueOnce(result('current.test'))
    wrapper = mount(TaskRegistrationReminder, { global: { plugins }, props: { targets: 'old.test' } })
    await vi.advanceTimersByTimeAsync(400)
    expect(request.post).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ targets: '', assetIds: ['domain:current.test'] })
    await vi.advanceTimersByTimeAsync(400)
    expect(request.post).toHaveBeenLastCalledWith('/asset/target/registrationAdvice', {
      targets: '', assetIds: ['domain:current.test']
    })
    expect(wrapper.get('.advice-list').text()).toContain('current.test')
    finishFirst(result('old.test'))
    await flushPromises()
    expect(wrapper.get('.advice-list').text()).toContain('current.test')
    expect(wrapper.text()).not.toContain('old.test')
  })

  test.each(['network', 'business'])('登记查询失败不阻断表单操作（%s）', async failure => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    if (failure === 'network') request.post.mockRejectedValueOnce(new Error('offline'))
    else request.post.mockResolvedValueOnce({ code: 500 })
    wrapper = mount({
      components: { TaskRegistrationReminder },
      template: '<form @submit.prevent="$emit(\'save\')"><TaskRegistrationReminder targets="a.test" /><button>保存</button></form>'
    }, { global: { plugins }, attachTo: document.body })
    await vi.advanceTimersByTimeAsync(400)
    expect(wrapper.text()).toContain('暂时无法读取资产登记。')
    expect(wrapper.find('.advice-list').exists()).toBe(false)
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('save')).toHaveLength(1)
  })
})

test('正式接受风险必须有审批凭据，完整后仅提交当前记录和处置数据', async () => {
  syncShanghaiClock(Date.parse('2026-04-01T10:00:00+08:00'))
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  updateVulStatus.mockResolvedValueOnce({ code: 0, updated: 1 })
  wrapper = mount(RiskDecisionDialog, { global: { plugins, stubs: {
    AppDrawer: { props: ['modelValue'], template: '<section v-if="modelValue"><slot/><slot name="footer"/></section>' },
    ElDatePicker: { template: '<input type="date" @input="$emit(\'update:modelValue\', $event.target.value)" />' }
  } } })
  wrapper.vm.open({ id: 'risk-one', authority: 'a.test', vulName: '待复核项' }, 'accepted',
    { id: 'risk-one', current: () => true })
  await wrapper.vm.$nextTick()
  const [owner, approval] = wrapper.findAll('.el-input input')
  await owner.setValue('责任人甲')
  await wrapper.get('textarea').setValue('已完成业务复核')
  await wrapper.get('[type=date]').setValue('2026-04-02')
  const confirm = wrapper.get('button.el-button--primary')
  await approval.setValue('   ')
  await confirm.trigger('click')
  expect(feedback.warning).toHaveBeenCalledWith(zhCN.vul.decisionInvalid)
  expect(updateVulStatus).not.toHaveBeenCalled()
  expect(wrapper.emitted('changed')).toBeUndefined()
  await approval.setValue('AP-42')
  await confirm.trigger('click')
  await flushPromises()
  expect(updateVulStatus).toHaveBeenCalledExactlyOnceWith({
    ids: ['risk-one'], status: 'accepted', owner: '责任人甲', remark: '已完成业务复核',
    reviewDate: '2026-04-02', approvalRef: 'AP-42'
  })
  expect(wrapper.emitted('changed')).toHaveLength(1)
  expect(wrapper.find('section').exists()).toBe(false)
})
