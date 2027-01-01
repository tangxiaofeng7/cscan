import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import TaskCreate from '@/views/TaskCreate.vue'
import standardTemplate from '../../../rules/scan-template/standard-scan.json'
import storedPorts from './fixtures/storedPortSettings.json'
import { useUserStore } from '@/stores/user'
import request from '@/api/request'
import { getAssetTargetDetail } from '@/api/asset'
import { createTask, getScanConfig, getTaskDetail, saveScanConfig, startTask, updateTask } from '@/api/task'

const route = vi.hoisted(() => ({
  name: 'TaskEdit', params: { id: '65af3cf895caf0ea34ef75b1' }, query: {}
}))
const canAccess = vi.hoisted(() => vi.fn())
const navigate = vi.hoisted(() => vi.fn())
const beforeLeave = vi.hoisted(() => vi.fn())
const beforeUpdate = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: navigate, replace: navigate }),
  onBeforeRouteLeave: beforeLeave,
  onBeforeRouteUpdate: beforeUpdate
}))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/api/task', () => ({
  getTaskDetail: vi.fn(),
  getWorkerList: vi.fn().mockResolvedValue({ code: 0, list: [] }),
  getScanConfig: vi.fn().mockResolvedValue({ code: 0, config: '' }),
  createTask: vi.fn(),
  updateTask: vi.fn(),
  saveScanConfig: vi.fn().mockResolvedValue({ code: 0 }),
  startTask: vi.fn()
}))
vi.mock('@/api/request', () => ({
  default: { post: vi.fn().mockResolvedValue({ code: 0, list: [] }) }
}))
vi.mock('@/api/asset', () => ({ getAssetTargetDetail: vi.fn() }))
vi.mock('@/api/dirscan', () => ({ getDirScanDictEnabledList: vi.fn() }))
vi.mock('@/api/subdomain', () => ({ getSubdomainDictEnabledList: vi.fn() }))
vi.mock('@/api/poc', () => ({
  getNucleiTemplateList: vi.fn(), getCustomPocList: vi.fn(), getNucleiTemplateDetail: vi.fn(),
  getNucleiTemplateCategories: vi.fn(), getCustomPocCategories: vi.fn()
}))
vi.mock('@/components/ScanTemplateSelect.vue', () => ({ default: {} }))
vi.mock('@/components/TaskRegistrationReminder.vue', () => ({ default: {} }))

const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
const draft = {
  id: route.params.id, name: '财务季度复核', status: 'CREATED', statusSource: 'recorded', archived: false,
  draftRevision: 0
}
let wrapper
let expectedUpdates
let expectedCreates
let expectedConfigSaves
function validation() {
  return { validate: vi.fn().mockResolvedValue(true), validateField: vi.fn().mockResolvedValue(true) }
}
function mountEdit(stubs = {}) {
  wrapper = shallowMount(TaskCreate, {
    global: { plugins: [i18n, ElementPlus], stubs: { ElCard: { template: '<div><slot /></div>' }, ...stubs } }
  })
  return wrapper
}

function leave() {
  return beforeLeave.mock.lastCall[0]({ name: 'Task', path: '/task' }, route)
}

beforeEach(() => {
  route.name = 'TaskEdit'
  route.params = { id: draft.id }
  route.query = {}
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  expectedUpdates = 0
  expectedCreates = 0
  expectedConfigSaves = 0
  vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  canAccess.mockImplementation(path => path === '/task/edit/:id')
  useUserStore.mockReturnValue(reactive({ userId: 'reviewer-a', canAccess }))
  createTask.mockReset()
  saveScanConfig.mockReset().mockResolvedValue({ code: 0 })
  getTaskDetail.mockReset().mockResolvedValue({ code: 0, data: draft })
})

afterEach(async () => {
  try {
    // 允许防抖计时器结束，核对加载或拒绝编辑没有触发任何自动写入。
    await vi.advanceTimersByTimeAsync(600)
    expect(updateTask).toHaveBeenCalledTimes(expectedUpdates)
    expect(createTask).toHaveBeenCalledTimes(expectedCreates)
    expect(saveScanConfig).toHaveBeenCalledTimes(expectedConfigSaves)
    expect(startTask).not.toHaveBeenCalled()
    if (route.name === 'TaskEdit') expect(getScanConfig).not.toHaveBeenCalled()
    for (const [to] of navigate.mock.calls) {
      expect(to?.name).not.toBe('TaskCreate')
      expect(typeof to === 'string' ? to : to?.path || '').not.toMatch(/^\/task\/create(?:[/?#]|$)/)
    }
  } finally {
    wrapper?.unmount()
    vi.useRealTimers()
    vi.clearAllMocks()
  }
})

test('身份失效后旧组织读取即使返回成功也不能写入页面缓存', async () => {
  const pending = Promise.withResolvers()
  request.post.mockReturnValueOnce(pending.promise)
  const view = mountEdit()
  await flushPromises()
  expect(view.vm.loadingOrgs).toBe(true)
  useUserStore().userId = 'reviewer-b'
  pending.resolve({ code: 0, total: 1, list: [{ id: 'old', name: '旧组织', status: 'enable' }] })
  await flushPromises()
  expect(view.vm.organizations).toEqual([])
  expect(view.vm.loadingOrgs).toBe(false)
  expect(view.vm.editError).toBe('task.editDenied')
})

describe('旧版草稿的元数据', () => {
  const history = {
    ...draft, draftRevision: 13, name: '　示例甲组 · 旧名称  ', orgId: 'former-group',
    tags: ['历史标签甲', '历史标签乙'], legacyEnvelope: { note: '仅留在历史记录中' }
  }

  async function openHistory(data = history) {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: structuredClone(data) })
    // 当前可选组织和常用标签里已找不到旧值，仍应以详情作为编辑基线。
    request.post.mockResolvedValueOnce({ code: 0, list: [{ id: 'other-group', name: '其他组织', status: 'enable' }] })
      .mockResolvedValueOnce({ code: 0, list: [{ tags: ['当前常用标签'] }] })
    const view = mountEdit({
      ElForm: { template: '<form><slot /></form>' },
      ElFormItem: { template: '<div><slot /></div>' },
      TaskRecordFields: false
    })
    await flushPromises()
    view.vm.formRef = validation()
    return view
  }

  test.each([
    ['name', '  示例甲组 · 改名  ', '示例甲组 · 改名'],
    ['tags', ['历史标签乙', '补充标签'], ['历史标签乙', '补充标签']]
  ])('只改 %s 时保留原始历史值，严格核对更新请求', async (key, input, saved) => {
    const view = await openHistory()
    expect(view.vm.form).toMatchObject({ name: history.name, orgId: history.orgId, tags: history.tags })
    expect(view.vm.changes).toEqual([])
    expect(view.get('.record-org').text()).toBe(zhCN.task.reviewOrgUnknown)
    expect(view.find('.record-identity el-select-stub').exists()).toBe(false)
    const review = view.getComponent({ name: 'TaskSaveReview' })
    expect(review.props()).toMatchObject({ name: history.name, orgId: history.orgId, tags: history.tags })
    expect(review.props('orgName')).toBeUndefined()
    expect(JSON.stringify(review.props())).not.toContain(history.legacyEnvelope.note)
    view.vm.form[key] = input
    await view.vm.$nextTick()
    expect(review.props('changes')).toEqual([key])
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    const [payload] = updateTask.mock.calls[0]
    expect(payload).toStrictEqual({ id: history.id, draftRevision: history.draftRevision, [key]: saved })
    const unchanged = key === 'tags' ? 'name' : 'tags'
    expect(view.vm.form[unchanged]).toEqual(history[unchanged])
    expect(view.vm.form.orgId).toBe(history.orgId)
    expect(view.vm.changes).toEqual([])
    expect(await leave()).toBe(true)
  })

  test.each([null, '', 'legacy:旧值', 'null', '[]', '42'])('旧配置无法解析为对象时只允许修改名称与标签 %#', async config => {
    const view = await openHistory({ ...history, config })
    const review = view.getComponent({ name: 'TaskSaveReview' })
    expect(review.props('metadataOnly')).toBe(true)
    expect(JSON.stringify(review.props())).not.toContain('legacy:旧值')
    expect(view.find('[prop="target"]').exists()).toBe(false)
    view.vm.form.tags = ['复核']
    view.vm.form.name = '旧版复核'
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask.mock.calls[0][0]).toStrictEqual({
      id: history.id, draftRevision: history.draftRevision, name: '旧版复核', tags: ['复核']
    })
  })

  test('无法回填原配置时，混入其他改动须拦截整次提交', async () => {
    const view = await openHistory({ ...history, config: '旧格式' })
    view.vm.form.name = '改名'
    view.vm.form.target = '旧记录占位'
    await view.vm.handleSubmit()
    expect(feedback.error).toHaveBeenCalledWith(zhCN.task.reviewUnsupported, 'task-save')
  })

  test.each([['　', '　'], ['\t'], [''], [' ', '复核']])('禁止新空白项，保留原有空白项 %#', async (...tags) => {
    const view = await openHistory({ ...history, tags: ['　'] })
    view.vm.form.tags = tags
    await view.vm.$nextTick()
    expect(view.getComponent({ name: 'RecordFormActions' }).props('disabled')).toBe(true)
    await view.vm.handleSubmit()
    expect(updateTask).not.toHaveBeenCalled()
    view.vm.form.tags = ['　', '复核']
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask.mock.calls[0][0]).toStrictEqual({ id: history.id, draftRevision: history.draftRevision, tags: ['　', '复核'] })
  })

  test('撤销改名和标签后回到原始基线，不发送空更新', async () => {
    const view = await openHistory()
    view.vm.form.name = '暂存名称'
    view.vm.form.tags = []
    expect(view.vm.changes).toEqual(['name', 'tags'])
    view.vm.form.name = history.name
    view.vm.form.tags = [...history.tags]
    expect(view.vm.changes).toEqual([])
    await view.vm.handleSubmit()
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  test('明确去除原名两端的历史空格可以保存，撤销时仍按原文核对', async () => {
    const view = await openHistory()
    const trimmed = history.name.trim()
    view.vm.form.name = trimmed
    expect(view.vm.changes).toEqual(['name'])
    view.vm.form.name = history.name
    expect(view.vm.dirty).toBe(false)
    expect(await leave()).toBe(true)
    view.vm.form.name = trimmed
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask).toHaveBeenCalledWith({ id: history.id, draftRevision: history.draftRevision, name: trimmed })
    expect(view.vm.dirty).toBe(false)
    expect(await leave()).toBe(true)
  })

  test.each([
    ['orgId', 'other-group', 'orgId'],
    ['status', '旧状态', 'other'],
    ['legacyEnvelope', { note: '改写附加字段' }, 'other']
  ])('只读字段 %s 意外变化时，不连同待保存的标签一起写回', async (key, input, category) => {
    const view = await openHistory()
    view.vm.form.tags = ['补充标签']
    view.vm.form[key] = input
    expect(view.vm.changes).toContain(category)
    await view.vm.handleSubmit()
    expect(feedback.error).toHaveBeenCalledWith(zhCN.task.reviewUnsupported, 'task-save')
    expect(feedback.success).not.toHaveBeenCalled()
    expect(await leave()).toBe(false)
    expect(navigate).not.toHaveBeenCalled()
  })

  test('切换身份后旧标签和名称都退出核对区，旧会话不能提交', async () => {
    const view = await openHistory()
    view.vm.form.tags = ['旧身份的标签']
    expect(view.vm.changes).toEqual(['tags'])
    useUserStore().userId = 'reviewer-b'
    await view.vm.handleSubmit()
    await flushPromises()
    expect(view.find('.record-workspace').exists()).toBe(false)
    expect(view.vm.changes).toEqual([])
    expect(await leave()).toBe(true)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })
})

describe('存量草稿覆盖确认', () => {
  async function openPendingEdit() {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, config: '{}' } })
    const view = mountEdit({ ElForm: { template: '<form><slot /></form>' } })
    await flushPromises()
    // 只用无意义的旧记录占位文字触发确认，不提供可用的业务数据。
    view.vm.form.target = '旧记录占位'
    const checks = validation()
    view.vm.formRef = checks
    await view.vm.$nextTick()
    const actions = view.getComponent({ name: 'RecordFormActions' })
    expect(actions.props('approvalRequired')).toBe(true)
    return { view, checks, actions }
  }

  test('未勾选或已取消确认时，页面按钮与直接提交都不能进入校验', async () => {
    const { view, checks, actions } = await openPendingEdit()
    expect(actions.props('disabled')).toBe(true)
    await view.vm.handleSubmit()
    actions.vm.$emit('update:approved', true)
    await view.vm.$nextTick()
    expect(actions.props('disabled')).toBe(false)
    actions.vm.$emit('update:approved', false)
    await view.vm.handleSubmit()
    expect(checks.validate).not.toHaveBeenCalled()
    expect(checks.validateField).not.toHaveBeenCalled()
    expect(view.vm.dirty).toBe(true)
    expect(navigate).not.toHaveBeenCalled()
  })

  test.each(['取消再勾选', '改名后撤销', '取消离开', '同账号重登', '更换账号'])(
    '重复提交只校验一次，等待期间%s令旧确认失效', async kind => {
      const { view, checks, actions } = await openPendingEdit()
      let finish
      checks.validate.mockReturnValue(new Promise(resolve => { finish = resolve }))
      actions.vm.$emit('update:approved', true)
      const pending = view.vm.handleSubmit()
      const duplicate = view.vm.handleSubmit()
      await view.vm.$nextTick()
      expect(checks.validate).toHaveBeenCalledOnce()
      expect(actions.props('disabled')).toBe(true)
      if (kind === '取消再勾选') view.vm.overwriteApproved = false
      if (kind === '改名后撤销') {
        view.vm.form.name = '临时名称'
        view.vm.form.name = draft.name
      }
      if (kind === '取消离开') expect(await leave()).toBe(false)
      if (kind === '同账号重登') useUserStore().loginRevision = 1
      if (kind === '更换账号') useUserStore().userId = 'reviewer-b'
      expect(view.vm.overwriteApproved).toBe(false)
      // 即使表单值相同并重新勾选，也不能让已失效的校验继续提交。
      view.vm.overwriteApproved = true
      finish(true)
      await Promise.all([pending, duplicate])
      expect(view.vm.validating).toBe(false)
      expect(updateTask).not.toHaveBeenCalled()
      expect(feedback.success).not.toHaveBeenCalled()
      expect(feedback.error).not.toHaveBeenCalled()
      expect(navigate).not.toHaveBeenCalled()
    })

  test('放弃更改弹窗打开时不允许勾选或提交，取消离开后仍须重新确认', async () => {
    const { view, checks } = await openPendingEdit()
    view.vm.overwriteApproved = true
    let finish
    ElMessageBox.confirm.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const leaving = leave()
    expect(view.vm.leavePending).toBe(true)
    view.vm.overwriteApproved = true
    expect(view.vm.overwriteApproved).toBe(false)
    await view.vm.handleSubmit()
    finish('cancel')
    expect(await leaving).toBe(false)
    await view.vm.handleSubmit()
    expect(checks.validate).not.toHaveBeenCalled()
    expect(updateTask).not.toHaveBeenCalled()
    expect(view.vm.dirty).toBe(true)
  })
})

describe('草稿名称的首尾空格', () => {
  test('仅增加空格或撤销其他改动后只剩空格，不提交或提示离开', async () => {
    const view = mountEdit()
    await flushPromises()
    const checks = validation()
    view.vm.formRef = checks
    view.vm.form.name = `　${draft.name}  `
    expect(view.vm.dirty).toBe(false)
    expect(view.vm.changes).toEqual([])
    await view.vm.handleSubmit()
    view.vm.form.tags = ['临时标签']
    expect(view.vm.changes).toEqual(['tags'])
    view.vm.form.tags = []
    expect(view.vm.dirty).toBe(false)
    await view.vm.handleSubmit()
    expect(checks.validateField).not.toHaveBeenCalled()
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  })

  test('等值名称和标签一起变更时只保存标签，移除额外空格后仍为已保存', async () => {
    const view = mountEdit()
    await flushPromises()
    const checks = validation()
    view.vm.formRef = checks
    view.vm.form.name = `  ${draft.name}　`
    view.vm.form.tags = ['新增标签']
    expect(view.vm.changes).toEqual(['tags'])
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask.mock.calls[0][0]).toStrictEqual({ id: draft.id, draftRevision: 0, tags: ['新增标签'] })
    expect(checks.validateField).not.toHaveBeenCalled()
    expect(view.vm.dirty).toBe(false)
    view.vm.form.name = draft.name
    expect(view.vm.changes).toEqual([])
    expect(await leave()).toBe(true)
  })

  test('改名后以实际提交的名称为基线，撤销后不重复保存', async () => {
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '　示例新名称  '
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask).toHaveBeenCalledWith({ id: draft.id, draftRevision: 0, name: '示例新名称' })
    expect(view.vm.dirty).toBe(false)
    view.vm.form.name = draft.name
    expect(view.vm.changes).toEqual(['name'])
    view.vm.form.name = '示例新名称'
    expect(view.vm.dirty).toBe(false)
    await view.vm.handleSubmit()
    expect(await leave()).toBe(true)
  })

  test('校验期间只增加空格也必须中止原提交', async () => {
    const view = mountEdit()
    await flushPromises()
    let finish
    view.vm.formRef = { validateField: () => new Promise(resolve => { finish = resolve }) }
    view.vm.form.name = '等待校验的名称'
    const pending = view.vm.handleSubmit()
    view.vm.form.name = '　等待校验的名称  '
    finish(true)
    await pending
    expect(view.vm.changes).toEqual(['name'])
    expect(updateTask).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })
})

describe('草稿修订号和未保存更改', () => {
  test.each([undefined, null, -1, '0', 1.1, Number.MAX_SAFE_INTEGER + 1])('缺少可信修订号 %s 时只提示重新读取', async draftRevision => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, draftRevision } })
    const view = mountEdit()
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.vm.editError).toBe('task.editRevisionMissing')
    expect(await leave()).toBe(true)
  })

  test.each([0, 9])('成功保存时精确传回修订号 %s，离开无需二次确认', async draftRevision => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, draftRevision } })
    const view = mountEdit()
    await flushPromises()
    const checks = validation()
    view.vm.formRef = checks
    view.vm.form.name = '  更新草稿名　'
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask).toHaveBeenCalledWith({ id: draft.id, draftRevision, name: '更新草稿名' })
    expect(checks.validateField).toHaveBeenCalledWith('name')
    expect(checks.validate).not.toHaveBeenCalled()
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  })

  test('草稿以当前名称回填，清空标签不回写名称、组织、旧配置或登记范围', async () => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: {
      ...draft, orgId: 'group-a', tags: ['旧标签'], target: 'example.invalid',
      config: JSON.stringify({ name: '改名前的旧值', oldField: '原样保留' })
    } })
    const view = mountEdit()
    await flushPromises()
    expect(view.vm.form.name).toBe(draft.name)
    expect(view.vm.changes).toEqual([])
    const checks = validation()
    view.vm.formRef = checks
    await view.vm.handleSubmit()
    expect(updateTask).not.toHaveBeenCalled()
    view.vm.form.tags = []
    expect(view.vm.changes).toEqual(['tags'])
    updateTask.mockResolvedValueOnce({ code: 0 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    expect(updateTask).toHaveBeenCalledWith({ id: draft.id, draftRevision: 0, tags: [] })
    expect(checks.validate).not.toHaveBeenCalled()
    expect(checks.validateField).not.toHaveBeenCalled()
    expect(view.vm.changes).toEqual([])
  })

  test('接口不接收的修改不会被误报为成功，也不会泄露到核对摘要', async () => {
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '更名'
    view.vm.form.extraPrivateField = '不可展示'
    expect(view.vm.changes).toEqual(['name', 'other'])
    await view.vm.handleSubmit()
    expect(feedback.error).toHaveBeenCalledWith(zhCN.task.reviewUnsupported, 'task-save')
    expect(await leave()).toBe(false)
    expect(navigate).not.toHaveBeenCalled()
  })

  test.each(['http', 'business'])('修订冲突 %s 保留输入，禁止重复写入', async kind => {
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '仍待确认的草稿名'
    if (kind === 'http') updateTask.mockRejectedValueOnce({ response: { status: 409 } })
    else updateTask.mockResolvedValueOnce({ code: 409 })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    await flushPromises()
    expect(view.vm.editError).toBe('task.editConflict')
    expect(view.find('.create-card').exists()).toBe(true)
    expect(view.get('el-form-stub').attributes()).toHaveProperty('disabled')
    expect(view.vm.form.name).toBe('仍待确认的草稿名')
    expect(navigate).not.toHaveBeenCalled()
    expect(await leave()).toBe(false)
    ElMessageBox.confirm.mockResolvedValueOnce('confirm')
    expect(await leave()).toBe(true)
    await view.vm.handleSubmit()
    expect(updateTask).toHaveBeenCalledOnce()
  })

  test.each([['name', '已改名'], ['orgId', 'org-b'], ['tags', ['复核']]])('回填不提示，修改 %s 后取消离开保留输入', async (key, value) => {
    const view = mountEdit()
    await flushPromises()
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    const original = view.vm.form[key]
    view.vm.form[key] = value
    expect(await leave()).toBe(false)
    expect(view.vm.form[key]).toEqual(value)
    ElMessageBox.confirm.mockResolvedValueOnce('confirm')
    expect(await leave()).toBe(true)
    view.vm.form[key] = original
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).toHaveBeenCalledTimes(2)
  })

  test('切换草稿与关闭页面均保护输入，切换身份后允许退出', async () => {
    const view = mountEdit()
    await flushPromises()
    view.vm.form.name = '未保存的改名'
    const update = beforeUpdate.mock.lastCall[0]
    expect(await update({ path: '/task/edit/b' }, { path: '/task/edit/a' })).toBe(false)
    const unloading = () => window.dispatchEvent(new Event('beforeunload', { cancelable: true }))
    expect(unloading()).toBe(false)
    useUserStore().userId = 'reviewer-b'
    expect(await leave()).toBe(true)
    expect(unloading()).toBe(true)
    expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  })

  test.each(['same-tick', 'pending'])('新建时输入后清空不误弹，%s 切换账号不会保留旧草稿', async phase => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const view = mountEdit()
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(true)
    view.vm.form.name = '暂存名称'
    expect(await leave()).toBe(false)
    view.vm.form.name = ''
    expect(await leave()).toBe(true)
    view.vm.form.name = '另一条未保存输入'
    if (phase === 'pending') await flushPromises()
    useUserStore().userId = 'reviewer-b'
    await flushPromises()
    expect(await leave()).toBe(true)
    expect(view.find('.create-card').exists()).toBe(false)
  })

  test('新建任务拒绝内层失败的组织行，原地重试后失权清空缓存', async () => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const options = { code: 0, total: 1, list: [{ id: 'a', name: '甲组', status: 'enable' }] }
    request.post.mockResolvedValueOnce({ ...options, data: { code: 500 } })
    const view = mountEdit({
      ElForm: { template: '<form><slot /></form>' },
      ElFormItem: { template: '<div><slot /></div>' },
      TaskRecordFields: { template: '<div><slot name="organization" /></div>' },
      ElButton: { template: '<button><slot /></button>' }
    })
    await flushPromises()
    expect(view.vm.organizations).toEqual([])
    expect(view.get('[role="alert"]').text()).toContain(zhCN.task.orgUnavailable)
    request.post.mockResolvedValueOnce(options)
    await view.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(view.vm.orgsUnavailable).toBe(false)
    view.vm.form.orgId = 'a'
    expect(view.vm.reviewOrgName).toBe('甲组')
    request.post.mockResolvedValueOnce({ ...options, data: { code: 403 } })
    await view.vm.loadOrganizations()
    expect(view.vm.orgsUnavailable).toBe(true)
    expect(view.vm.organizations).toEqual([])
    expect(view.vm.reviewOrgName).toBeUndefined()
  })

  test('新建记录组织选项覆盖第 101 项，刷新失败保留选择', async () => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const list = Array.from({ length: 101 }, (_, i) => ({ id: String(i), status: 'enable', name: '组织' + (i + 1) }))
    const first = { code: 0, total: 101, list: list.slice(0,100) }
    request.post.mockResolvedValueOnce(first).mockResolvedValueOnce({ ...first, list: list.slice(100) })
    const view = mountEdit()
    await flushPromises()
    expect(view.vm.organizations.at(-1).name).toBe('组织101')
    view.vm.form.orgId = '100'
    request.post.mockResolvedValueOnce(first).mockResolvedValueOnce({ code: 500 })
    await view.vm.loadOrganizations()
    expect(view.vm.orgsUnavailable).toBe(true)
    expect(view.vm.reviewOrgName).toBe('组织101')
    expect(view.vm.form.orgId).toBe('100')
  })

  test.each([0, 600])('新建等待 %i ms 放弃后，名称与登记范围不串入偏好或新表单', async delay => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const saved = { code: 0, config: JSON.stringify({ name: '旧名称', target: 'old.invalid' }) }
    getScanConfig.mockResolvedValueOnce(saved).mockResolvedValueOnce(saved)
    const view = mountEdit()
    await flushPromises()
    expect(view.vm.form.name).toBe('')
    expect(view.vm.form.target).toBe('')
    view.vm.form.name = '已放弃'
    view.vm.form.target = 'discard.invalid'
    await vi.advanceTimersByTimeAsync(delay)
    ElMessageBox.confirm.mockResolvedValueOnce('confirm')
    expect(await leave()).toBe(true)
    view.unmount()
    const reopened = mountEdit()
    await flushPromises()
    expect(reopened.vm.form.name).toBe('')
    expect(reopened.vm.form.target).toBe('')
    expect(saveScanConfig).not.toHaveBeenCalled()
  })

  async function submitWithPreferences(expectedWrites, otherResult = { code: 500 }) {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const view = mountEdit()
    await flushPromises()
    expect(getScanConfig).toHaveBeenCalledOnce()
    expect(saveScanConfig).not.toHaveBeenCalled()
    view.vm.formRef = validation()
    view.vm.form.name = '本地偏好回归'
    expectedConfigSaves = expectedWrites
    expectedCreates = 1
    createTask.mockResolvedValueOnce(otherResult)
    await view.vm.handleSubmit()
    return view
  }

  test.each([
    ['请求异常', new Error('private diagnostic')],
    ['空回执', null],
    ['读取失败', { code: 500, msg: 'private diagnostic' }],
    ['成功回执未提供配置', { code: 0 }],
    ['修订号为空', { code: 0, config: '{}', revision: '' }],
    ['修订号无效', { code: 0, config: '{}', revision: 'not-a-revision' }],
    ['修订号为非字符串', { code: 0, config: '{}', revision: null }],
    ['有修订号但无配置', { code: 0, revision: 'initial' }],
    ['内层拒绝', { code: 0, data: { code: 409 } }],
    ['配置损坏', { code: 0, config: '{"private diagnostic":' }],
    ['数组', { code: 0, config: '[]' }],
    ['字符串', { code: 0, config: '"private diagnostic"' }],
    ['布尔值', { code: 0, config: 'false' }],
    ['数字', { code: 0, config: '1' }],
    ['空对象引用', { code: 0, config: 'null' }]
  ])('个人偏好%s时不覆盖已存数据或输出原始错误', async (_, reply) => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    if (reply instanceof Error) getScanConfig.mockRejectedValueOnce(reply)
    else getScanConfig.mockResolvedValueOnce(reply)
    await submitWithPreferences(0)
    expect(log).not.toHaveBeenCalled()
    expect(saveScanConfig).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zhCN.task.defaultConfigSaveFailed)
  })

  test.each(['', '{}'])('兼容旧版明确返回的空偏好，仍允许首次保存 %#', async config => {
    getScanConfig.mockResolvedValueOnce({ code: 0, config })
    await submitWithPreferences(1)
    expect(saveScanConfig).toHaveBeenCalledOnce()
    expect(saveScanConfig.mock.calls[0][0]).not.toHaveProperty('revision')
    expect(feedback.warning).not.toHaveBeenCalled()
  })

  test.each([
    null, { code: 409 }, { code: 500, msg: 'private diagnostic' },
    { code: 0, data: { code: 409 } }, new Error('private diagnostic')
  ])('个人偏好保存未确认时只提示一次，不泄露诊断或重提 %#', async reply => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    if (reply instanceof Error) saveScanConfig.mockRejectedValueOnce(reply)
    else saveScanConfig.mockResolvedValueOnce(reply)
    await submitWithPreferences(1)
    expect(log).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zhCN.task.defaultConfigSaveFailed)
  })

  test('提交偏好只使用读到的修订号，确认成功后才换成新版本', async () => {
    const revision = '66a71042123456789abcdef0'
    getScanConfig.mockResolvedValueOnce({ code: 0, config: '', revision: 'initial' })
    saveScanConfig.mockResolvedValueOnce({ code: 0, revision })
      .mockResolvedValueOnce({ code: 0, revision: '66a71042123456789abcdef1' })
    const view = await submitWithPreferences(1, { code: 400 })
    expect(saveScanConfig.mock.calls[0][0].revision).toBe('initial')
    expectedCreates = 2
    expectedConfigSaves = 2
    createTask.mockResolvedValueOnce({ code: 400 })
    view.vm.formRef = validation()
    await view.vm.handleSubmit()
    expect(saveScanConfig.mock.calls[1][0].revision).toBe(revision)
    expect(feedback.warning).not.toHaveBeenCalled()
  })

  const storedRevision = '66a71042123456789abcdef0'
  test.each([
    ['业务冲突', { code: 409 }, 'defaultConfigConflict'],
    ['内层冲突', { code: 0, data: { code: 409 } }, 'defaultConfigConflict'],
    ['HTTP 409', { response: { status: 409 } }, 'defaultConfigConflict'],
    ['缺少修订号', { code: 0 }, 'defaultConfigSaveFailed'],
    ['返回初始版本', { code: 0, revision: 'initial' }, 'defaultConfigSaveFailed'],
    ['修订号不合法', { code: 0, revision: 'private diagnostic' }, 'defaultConfigSaveFailed'],
    ['修订号未轮换', { code: 0, revision: storedRevision }, 'defaultConfigSaveFailed']
  ])('保存偏好遇到%s时不再覆盖其他窗口的修改', async (_, reply, warning) => {
    getScanConfig.mockResolvedValueOnce({ code: 0, config: '{}', revision: storedRevision })
    if (reply.response) saveScanConfig.mockRejectedValueOnce(reply)
    else saveScanConfig.mockResolvedValueOnce(reply)
    const view = await submitWithPreferences(1, { code: 400 })
    expect(saveScanConfig.mock.calls[0][0].revision).toBe(storedRevision)
    expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zhCN.task[warning])
    expect(view.vm.form.name).toBe('本地偏好回归')
    expectedCreates = 2
    createTask.mockResolvedValueOnce({ code: 400 })
    view.vm.formRef = validation()
    await view.vm.handleSubmit()
    expect(saveScanConfig).toHaveBeenCalledOnce()
    expect(getScanConfig).toHaveBeenCalledOnce()
  })

  test.each(['成功', '冲突'])('偏好保存期间同一账号重新登录，忽略旧会话的%s回执', async result => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    getScanConfig.mockResolvedValueOnce({ code: 0, config: '{}', revision: storedRevision })
    const pending = Promise.withResolvers()
    saveScanConfig.mockReturnValueOnce(pending.promise)
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '旧会话输入'
    expectedConfigSaves = 1
    const saving = view.vm.handleSubmit()
    await flushPromises()
    expect(saveScanConfig).toHaveBeenCalledWith(expect.objectContaining({ revision: storedRevision }))
    useUserStore().loginRevision = 1
    if (result === '成功') pending.resolve({ code: 0, revision: '66a71042123456789abcdef1' })
    else pending.reject({ response: { status: 409 } })
    await saving
    expect(view.find('.create-card').exists()).toBe(false)
    expect(createTask).not.toHaveBeenCalled()
    expect(feedback.warning).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  test('显式选择的台账记录不会被随后读取的旧偏好覆盖', async () => {
    route.name = 'TaskCreate'
    route.params = {}
    route.query = { targetId: 'first,second' }
    canAccess.mockImplementation(path => path === '/task/create')
    for (const value of ['first.invalid', 'second.invalid']) {
      getAssetTargetDetail.mockResolvedValueOnce({ code: 0, data: { meta: { targetValue: value } } })
    }
    let finish
    getScanConfig.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = mountEdit()
    await flushPromises()
    expect(getAssetTargetDetail.mock.calls).toEqual([[{ targetId: 'first' }], [{ targetId: 'second' }]])
    const chosen = 'first.invalid\nsecond.invalid'
    expect(view.vm.form.target).toBe(chosen)
    finish({ code: 0, config: JSON.stringify({ target: 'unrelated.invalid', name: '放弃的草稿' }) })
    await flushPromises()
    expect(view.vm.form.target).toBe(chosen)
    expect(view.vm.form.name).toBe('')
  })

  test('同一新建路由内切换账号，旧账号的迟到回填不能写入', async () => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    let finish
    getScanConfig.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = mountEdit()
    await flushPromises()
    expect(getScanConfig).toHaveBeenCalledOnce()
    useUserStore().userId = 'reviewer-b'
    finish({ code: 0, config: JSON.stringify({ name: '上个账号的草稿名' }) })
    await flushPromises()
    expect(view.vm.form.name).not.toBe('上个账号的草稿名')
    expect(view.find('.create-card').exists()).toBe(false)
    expect(await leave()).toBe(true)
  })

  test.each([
    ['内置模板', standardTemplate.portscan],
    ['自定义模板', storedPorts],
    ['个人偏好', storedPorts]
  ])('%s 回填端口参数后，表单、偏好与草稿逐字段一致', async (source, portscan) => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    if (source === '个人偏好') {
      getScanConfig.mockResolvedValueOnce({ code: 0, config: JSON.stringify({ portscan, name: '旧名', target: 'old.invalid' }) })
    }
    const view = mountEdit()
    await flushPromises()
    if (source !== '个人偏好') view.vm.handleTemplateConfigLoaded({ portscan: structuredClone(portscan) })
    await flushPromises()
    expect(view.vm.form.name).toBe('')
    expect(view.vm.form.target).toBe('')
    expect(view.vm.buildConfig().portscan).toStrictEqual(portscan)
    view.vm.formRef = validation()
    view.vm.form.name = '保存参数'
    view.vm.form.target = 'sample.invalid'
    expectedCreates = 1
    expectedConfigSaves = 1
    createTask.mockResolvedValueOnce({ code: 0 })
    await view.vm.handleSubmit()
    expect(createTask.mock.calls[0][0].saveAsDraft).toBe(true)
    for (const writer of [saveScanConfig, createTask]) {
      expect(JSON.parse(writer.mock.calls[0][0].config).portscan).toStrictEqual(portscan)
    }
  })

  test('切换模板只补空白名称，不能覆盖输入或跨账号回填', async () => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const view = mountEdit()
    await flushPromises()
    view.vm.handleTemplateConfigLoaded({ name: '　参考名称 ' })
    expect(view.vm.form.name).toBe('参考名称')
    view.vm.form.name = '已填写的名称'
    view.vm.handleTemplateConfigLoaded({ name: '旧名称' })
    expect(view.vm.form.name).toBe('已填写的名称')
    view.vm.form.name = ''
    useUserStore().userId = 'reviewer-b'
    view.vm.handleTemplateConfigLoaded({ name: '迟到的名称' })
    expect(view.vm.form.name).toBe('')
  })

  test.each(['个人偏好', '模板', '手动切回'])('%s 的自动模式不保留手选记录', async source => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const pocscan = {
      enable: false, mode: 'auto', nucleiTemplateIds: ['alpha'], customPocIds: ['beta'],
      nucleiSelectAll: true, customPocSelectAll: true,
      nucleiSelectAllFilter: { keyword: 'previous' }, customPocSelectAllFilter: { tag: 'previous' }
    }
    if (source === '个人偏好') getScanConfig.mockResolvedValueOnce({ code: 0, config: JSON.stringify({ pocscan }) })
    const view = mountEdit()
    await flushPromises()
    const vm = view.vm
    if (source !== '个人偏好') {
      vm.handleTemplateConfigLoaded({ pocscan: { nucleiTemplateIds: ['old'], customPocIds: ['other'] } })
      expect(vm.buildConfig().pocscan).toMatchObject({ mode: 'manual', nucleiTemplateIds: ['old'], customPocIds: ['other'] })
      vm.handleTemplateConfigLoaded({ pocscan: { mode: 'manual' } })
      expect(vm.form.pocscanMode).toBe('manual')
      if (source === '模板') vm.handleTemplateConfigLoaded({ pocscan })
      else {
        vm.handleTemplateConfigLoaded({ pocscan: { ...pocscan, mode: 'manual' } })
        vm.form.pocscanNucleiTemplates = [{ id: 'alpha' }]
        vm.form.pocscanCustomPocs = [{ id: 'beta' }]
        vm.form.pocscanMode = 'auto'
        vm.handlePocModeChange('auto')
      }
    }
    expect(vm.form).toMatchObject({
      pocscanMode: 'auto', pocscanNucleiTemplateIds: [], pocscanCustomPocIds: [],
      pocscanNucleiTemplates: [], pocscanCustomPocs: []
    })
    expect(vm.nucleiSelectAll || vm.customPocSelectAll).toBe(false)
    expect(vm.nucleiSelectAllFilter.keyword).toBe('')
    expect(vm.customPocSelectAllFilter.tag).toBe('')
    // 即使旧弹窗迟到，序列化仍以当前模式为准。
    vm.form.pocscanCustomPocIds = ['late']
    vm.formRef = validation()
    vm.form.name = '离线草稿'
    expectedCreates = 1
    expectedConfigSaves = 1
    createTask.mockResolvedValueOnce({ code: 0 })
    await vm.handleSubmit()
    for (const writer of [saveScanConfig, createTask]) {
      const saved = JSON.parse(writer.mock.calls[0][0].config).pocscan
      expect(saved).toMatchObject({ enable: false, mode: 'auto' })
      for (const key of ['nucleiTemplateIds', 'customPocIds', 'nucleiSelectAll', 'customPocSelectAll', 'nucleiSelectAllFilter', 'customPocSelectAllFilter']) {
        expect(saved).not.toHaveProperty(key)
      }
    }
  })

  test('可选组织和标签先选择后清空，应与空初值等价', async () => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, tags: null } })
    const view = mountEdit()
    await flushPromises()
    view.vm.form.orgId = 'abc'
    view.vm.form.tags = ['月度']
    expect(await leave()).toBe(false)
    view.vm.form.orgId = undefined
    view.vm.form.tags = []
    expect(await leave()).toBe(true)
  })

  test.each([500, 'timeout', 403, undefined, '0'])('保存回执异常 %s 根据当前权限保护输入', async code => {
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '修改后的名称'
    if (code === 'timeout') updateTask.mockRejectedValueOnce(new Error('timeout'))
    else updateTask.mockResolvedValueOnce({ code })
    expectedUpdates = 1
    await view.vm.handleSubmit()
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(code !== 403)
    expect(await leave()).toBe(code === 403)
    if (code !== 403) {
      expect(view.vm.saveIssue).toBe('task.reviewUnconfirmed')
      expect(view.vm.form.name).toBe('修改后的名称')
      await view.vm.handleSubmit()
    }
    expect(navigate).not.toHaveBeenCalled()
  })
})

describe('异步表单保护', () => {
  test.each(['撤销', '再改名称', '改标签', '切换账号'])('校验期间%s不提交未经核对的改动', async kind => {
    const view = mountEdit()
    await flushPromises()
    let finish
    view.vm.formRef = { validateField: () => new Promise(resolve => { finish = resolve }) }
    view.vm.form.name = '待校验的新名称'
    const pending = view.vm.handleSubmit()
    if (kind === '撤销') view.vm.form.name = draft.name
    if (kind === '再改名称') view.vm.form.name = '重新输入'
    if (kind === '改标签') view.vm.form.tags = ['补充标签']
    if (kind === '切换账号') useUserStore().userId = 'reviewer-b'
    finish(true)
    await pending
    expect(navigate).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
  })

  test.each(['切换账号', '回填发生变化'])('草稿已提交，%s后收到回执不跳转', async kind => {
    const view = mountEdit()
    await flushPromises()
    let finish
    view.vm.formRef = validation()
    view.vm.form.name = '已提交的名称'
    updateTask.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    expectedUpdates = 1
    const pending = view.vm.handleSubmit()
    await flushPromises()
    if (kind === '切换账号') useUserStore().userId = 'reviewer-b'
    else view.vm.form.name = draft.name
    finish({ code: 0 })
    await pending
    expect(navigate).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    if (kind === '切换账号') expect(feedback.warning).not.toHaveBeenCalled()
    else {
      expect(view.vm.saveIssue).toBe('task.reviewSavedEarlier')
      await view.vm.handleSubmit()
      expect(await leave()).toBe(false)
    }
  })

  test('新建回执超时保留只读输入，禁止重复提交', async () => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '待确认的新记录'
    expectedCreates = 1
    expectedConfigSaves = 1
    createTask.mockRejectedValueOnce(new Error('timeout'))
    await view.vm.handleSubmit()
    const preferences = JSON.parse(saveScanConfig.mock.calls[0][0].config)
    expect(preferences).not.toHaveProperty('name')
    expect(preferences).not.toHaveProperty('target')
    expect(Object.keys(preferences).length).toBeGreaterThan(0)
    expect(view.vm.saveIssue).toBe('task.reviewUnconfirmed')
    expect(view.vm.form.name).toBe('待确认的新记录')
    await view.vm.handleSubmit()
    expect(navigate).not.toHaveBeenCalled()
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(await leave()).toBe(false)
  })

  test.each(['校验', '默认值回执', '新建回执'])('新建页等待%s期间切换账号，停止后续操作', async kind => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const view = mountEdit()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '  新记录  '
    let finish
    const pending = new Promise(resolve => { finish = resolve })
    if (kind === '校验') view.vm.formRef.validate.mockReturnValueOnce(pending)
    else {
      expectedConfigSaves = 1
      if (kind === '默认值回执') saveScanConfig.mockReturnValueOnce(pending)
      else {
        expectedCreates = 1
        createTask.mockReturnValueOnce(pending)
      }
    }
    const saving = view.vm.handleSubmit()
    await flushPromises()
    if (kind === '新建回执') expect(createTask).toHaveBeenCalledWith(expect.objectContaining({ name: '新记录' }))
    useUserStore().userId = 'reviewer-b'
    finish(kind === '校验' ? true : { code: 0 })
    await saving
    expect(navigate).not.toHaveBeenCalled()
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.warning).not.toHaveBeenCalled()
  })
})

describe('编辑草稿前核对记录', () => {
  function mountDetailAlert() {
    return mountEdit({
      ElAlert: { template: '<div role="alert"><slot /></div>' },
      ElButton: { template: '<button><slot /></button>' }
    })
  }

  test.each([
    ['无详情字段', { code: 0 }],
    ['详情为空', { code: 0, data: null }],
    ['误返回数组', { code: 0, data: [draft] }],
    ['仅有 ID', { code: 0, data: { id: draft.id } }],
    ['其他记录', { code: 0, data: { ...draft, id: '65af3cf895caf0ea34ef75b2' } }],
    ['待启动记录缺少名称', { code: 0, data: { ...draft, name: undefined } }],
    ['名称错误', { code: 0, data: { ...draft, name: {} } }],
    ['状态缺失', { code: 0, data: { ...draft, status: '' } }],
    ['来源缺失', { code: 0, data: { ...draft, statusSource: undefined } }],
    ['归档标记错误', { code: 0, data: { ...draft, archived: 'false' } }],
    ['目标格式错误', { code: 0, data: { ...draft, target: [] } }],
    ['组织格式错误', { code: 0, data: { ...draft, orgId: {} } }],
    ['标签格式错误', { code: 0, data: { ...draft, tags: [null] } }]
  ])('详情%s显示读取失败，可在原路径重试', async (_, response) => {
    getTaskDetail.mockResolvedValueOnce(response)
    const view = mountDetailAlert()
    await flushPromises()
    expect(view.vm.editError).toBe('task.detailLoadFailed')
    expect(view.find('.create-card').exists()).toBe(false)
    expect(request.post).not.toHaveBeenCalled()
    expect(view.get('[role="alert"] button').text()).toBe(zhCN.task.reloadDetail)
    await view.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(getTaskDetail.mock.calls).toEqual([[{ id: draft.id }], [{ id: draft.id }]])
    expect(view.vm.editError).toBe('')
    expect(view.vm.form.name).toBe(draft.name)
    expect(view.find('.create-card').exists()).toBe(true)
    expect(navigate).not.toHaveBeenCalled()
  })

  test('旧书签返回已结束的状态摘要时不要求草稿名称，也不提示重试', async () => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: {
      id: draft.id, status: 'SUCCESS', statusSource: 'recorded', archived: false
    } })
    const view = mountDetailAlert()
    await flushPromises()
    expect(view.vm.editError).toBe('task.editBlocked')
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.find('[role="alert"] button').exists()).toBe(false)
    expect(request.post).not.toHaveBeenCalled()
  })

  test.each([{ status: 'SUCCESS' }, { archived: true }, { statusSource: 'inferred' }, { statusSource: 'unknown' }])(
    '完整记录不满足编辑状态时仍禁止编辑及重试 %#', async fields => {
      getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, ...fields } })
      const view = mountDetailAlert()
      await flushPromises()
      expect(view.vm.editError).toBe('task.editBlocked')
      expect(view.find('.create-card').exists()).toBe(false)
      expect(view.find('[role="alert"] button').exists()).toBe(false)
      expect(request.post).not.toHaveBeenCalled()
    }
  )

  test.each([500, 403])('详情内层 %i 携带完整草稿时隐藏编辑，仅暂时失败允许原地重试', async code => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, code, name: '过期草稿' } })
    const view = mountDetailAlert()
    await flushPromises()
    expect(view.vm.editError).toBe(code === 403 ? 'task.editDenied' : 'task.detailLoadFailed')
    expect(view.vm.form.name).not.toBe('过期草稿')
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.find('[role="alert"] button').exists()).toBe(code === 500)
    expect(request.post).not.toHaveBeenCalled()
    if (code === 500) {
      await view.get('[role="alert"] button').trigger('click')
      await flushPromises()
      expect(getTaskDetail).toHaveBeenCalledTimes(2)
      expect(view.vm.editError).toBe('')
      expect(view.vm.form.name).toBe(draft.name)
      expect(view.find('.create-card').exists()).toBe(true)
    }
  })

  test('按路径 ID 获取详情，在确认状态与权限前隐藏表单', async () => {
    let finish
    getTaskDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = mountEdit()
    expect(view.find('.create-card').exists()).toBe(false)
    await flushPromises()
    expect(getTaskDetail).toHaveBeenCalledWith({ id: route.params.id })
    expect(view.find('.create-card').exists()).toBe(false)
    finish({ code: 0, data: draft })
    await flushPromises()
    expect(canAccess).toHaveBeenCalledWith('/task/edit/:id')
    expect(view.find('.create-card').exists()).toBe(true)
    expect(view.get('.page-title').text()).toBe(zhCN.task.editTask)
  })

  test.each([
    ['状态已变化', { status: 'SUCCESS' }],
    ['历史推断值', { statusSource: 'inferred' }],
    ['未知来源', { statusSource: 'unknown' }],
    ['缺少来源', { statusSource: undefined }],
    ['原状态缺失', { status: '' }],
    ['已归档', { archived: true }],
    ['归档标记缺失', { archived: undefined }],
    ['响应 ID 不匹配', { id: '65af3cf895caf0ea34ef75b2' }]
  ])('%s时不进入编辑或新建', async (_, fields) => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...draft, ...fields } })
    const view = mountEdit()
    await flushPromises()
    expect(getTaskDetail).toHaveBeenCalledWith({ id: route.params.id })
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.text()).not.toContain(zhCN.task.newTask)
  })

  test.each([403, 404, 500, 'timeout', 'missing'])('读取异常 %s 不回落到新建', async kind => {
    if (kind === 'timeout') getTaskDetail.mockRejectedValueOnce(new Error('timeout'))
    else if (kind === 'missing') getTaskDetail.mockResolvedValueOnce({ code: 0, data: null })
    else getTaskDetail.mockResolvedValueOnce({ code: kind, data: draft })
    const view = mountEdit()
    await flushPromises()
    expect(getTaskDetail).toHaveBeenCalledWith({ id: route.params.id })
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.text()).not.toContain(zhCN.task.newTask)
  })

  test('只有创建权限不能打开编辑表单', async () => {
    canAccess.mockImplementation(path => path === '/task/create')
    const view = mountEdit()
    await flushPromises()
    expect(canAccess).toHaveBeenCalledWith('/task/edit/:id')
    expect(getTaskDetail).not.toHaveBeenCalled()
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.text()).not.toContain(zhCN.task.newTask)
  })

  test('用户切换后迟到的原用户详情不能打开表单', async () => {
    let finish
    getTaskDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = mountEdit()
    await flushPromises()
    expect(getTaskDetail).toHaveBeenCalledOnce()
    useUserStore().userId = 'reviewer-b'
    finish({ code: 0, data: draft })
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(false)
  })

  test('用户切换后立即收起已显示的原用户草稿', async () => {
    const view = mountEdit()
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(true)
    useUserStore().userId = 'reviewer-b'
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(false)
  })
})

test.each(['a.test,b.test', 'a.test;b.test', 'a.test b.test', 'a.test\tb.test', 'a[.]test', 'a\u200b.test'])(
  '草稿逐行校验与计数一致，不在校验时拆分或还原 %s', async input => {
    route.name = 'TaskCreate'
    route.params = {}
    canAccess.mockImplementation(path => path === '/task/create')
    const { vm } = mountEdit()
    await flushPromises()
    const validate = vm.rules.target.find(rule => rule.validator).validator
    const callback = vi.fn()
    vm.form.target = '# comment\n' + input
    validate({}, vm.form.target, callback)
    expect(callback).toHaveBeenCalledWith(expect.any(Error))
    expect(vm.targetStats).toMatchObject({ total: 1, invalid: 1 })
    vm.form.target = 'a.test\r\nb.test'
    validate({}, vm.form.target, callback)
    expect(callback).toHaveBeenLastCalledWith()
    expect(vm.targetStats).toMatchObject({ total: 2, invalid: 0 })
  }
)
