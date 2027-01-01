import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import CronTaskCreate from '@/views/CronTaskCreate.vue'
import storedPorts from './fixtures/storedPortSettings.json'
import { getNucleiTemplateList, getCustomPocList } from '@/api/poc'
import request from '@/api/request'
import { getScanTemplateDetail } from '@/api/task'
import { useUserStore } from '@/stores/user'
import { getCronTaskDetail, getCronTaskList, renameCronTask, saveCronTask, updateCronTask } from '@/api/crontask'

const route = vi.hoisted(() => ({ name: 'CronTaskEdit', params: { id: 'plan-a' } }))
const navigate = vi.hoisted(() => vi.fn())
const beforeLeave = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: navigate, back: navigate }),
  onBeforeRouteLeave: beforeLeave,
  onBeforeRouteUpdate: vi.fn()
}))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/api/crontask', () => ({
  getCronTaskDetail: vi.fn(),
  getCronTaskList: vi.fn(),
  renameCronTask: vi.fn(),
  saveCronTask: vi.fn(),
  updateCronTask: vi.fn(),
  validateCronSpec: vi.fn()
}))
vi.mock('@/api/request', () => ({
  default: { post: vi.fn().mockResolvedValue({ code: 0, list: [] }) }
}))
vi.mock('@/api/task', () => ({
  getScanTemplateList: vi.fn().mockResolvedValue({ code: 0, list: [] }),
  getScanTemplateDetail: vi.fn()
}))
vi.mock('@/api/dirscan', () => ({ getDirScanDictEnabledList: vi.fn() }))
vi.mock('@/api/subdomain', () => ({ getSubdomainDictEnabledList: vi.fn() }))
vi.mock('@/api/poc', () => ({
  getNucleiTemplateList: vi.fn(), getCustomPocList: vi.fn(),
  getNucleiTemplateCategories: vi.fn(), getCustomPocCategories: vi.fn()
}))
vi.mock('@/components/TaskRegistrationReminder.vue', () => ({ default: {} }))

const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
const row = { id: 'plan-a', name: '季度审阅', taskType: 'scan', status: 'disable', nameRevision: 'a'.repeat(64) }
let wrapper
function validation() {
  return { validate: vi.fn(), validateField: vi.fn((_, callback) => callback(true)) }
}
function expectRename(name, source = row) {
  expect(renameCronTask).toHaveBeenCalledOnce()
  expect(renameCronTask.mock.calls[0]).toStrictEqual([{ id: source.id, name, nameRevision: source.nameRevision }])
}
function openForm(stubs = {}) {
  wrapper = shallowMount(CronTaskCreate, { attachTo: document.body, global: { plugins: [i18n, ElementPlus], stubs } })
  return wrapper
}
function leave() {
  return beforeLeave.mock.lastCall[0]({ name: 'CronTask', path: '/cron-task' }, route)
}

beforeEach(() => {
  route.name = 'CronTaskEdit'
  route.params = { id: row.id }
  useUserStore.mockReturnValue(reactive({ userId: 'reviewer-a', canAccess: () => true }))
  vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  getCronTaskDetail.mockReset().mockResolvedValue({ code: 0, data: row })
  getCronTaskList.mockResolvedValue({ code: 0, list: [row] })
  renameCronTask.mockReset()
  saveCronTask.mockReset()
  updateCronTask.mockReset()
})

afterEach(() => {
  try {
    // 名称校验、冲突、失败与重试都不得退回整表保存。
    expect(saveCronTask).not.toHaveBeenCalled()
    expect(updateCronTask).not.toHaveBeenCalled()
  } finally {
    wrapper?.unmount()
    vi.clearAllMocks()
  }
})

test.each([true, 'false', null])('受限标记 %j 的计划详情不回填，也不允许单独改名', async restricted => {
  getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: {
    ...row, name: 'private-name', target: 'private-target', restricted,
    editRevision: 'b'.repeat(64), templateId: 'old'
  } })
  const { vm } = openForm()
  await flushPromises()
  expect(vm.formIssue).toBe('denied')
  expect(JSON.stringify(vm.form)).not.toContain('private-')
  expect(vm.nameRevision).toBe('')
  expect(vm.editRevision).toBe('')
  expect(getScanTemplateDetail).not.toHaveBeenCalled()
  vm.formRef = validation()
  vm.form.name = '新名称'
  await vm.handleSubmit()
  expect(renameCronTask).not.toHaveBeenCalled()
})

test('手动填写计划目标时，双语说明和校验均要求非空', async () => {
  route.name = 'CronTaskCreate'
  route.params = {}
  const { vm } = openForm()
  await flushPromises()
  vm.form.targetMode = 'manual'
  const rule = vm.rules.target[0]
  const done = vi.fn()
  rule.validator(rule, '', done)
  expect(done).toHaveBeenCalledWith(expect.any(Error))
  expect(zhCN.cronTask.targetHint).toMatch(/必填/)
  expect(enUS.cronTask.targetHint).toMatch(/required/i)
})

describe('历史引用的状态提示', () => {
  async function openReference() {
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...row, templateId: 'old' } })
    const container = { template: '<div><slot /></div>' }
    const view = openForm({ ElCard: container, ElForm: container, ElFormItem: container })
    await flushPromises()
    return view
  }

  test.each([
    ['missing', { code: 404, msg: 'private-notice' }],
    ['denied', { code: 403, msg: 'private-notice' }],
    ['omitted', { code: 0, data: { id: 'old' } }],
    ['restricted', { code: 0, data: { id: 'old', restricted: true, config: '{"note":"private-notice"}' } }],
    ['nested', { code: 0, data: { code: 404 } }],
    ['empty', { code: 0, data: null }],
    ['different', { code: 0, data: { id: 'different', config: '{}' } }],
    ['error', null]
  ])('引用无法核实时明确提示失效风险 %s', async (_, response) => {
    if (response) getScanTemplateDetail.mockResolvedValueOnce(response)
    else getScanTemplateDetail.mockRejectedValueOnce(new Error('private-notice'))
    const view = await openReference()
    expect(view.get('[role="alert"].template-issue').text()).toMatch(/模板.*失效.*旧配置/)
    expect(enUS.cronTask.templateUnavailable).toMatch(/template.*unavailable.*saved/i)
    expect(view.text()).not.toContain('private-notice')
    expect(view.text()).not.toContain(zhCN.cronTask.templateSelectedHint)
    expect(view.vm.form.templateId).toBe('old')
    expect(view.vm.changes).toEqual([])
  })

  test('主动预览在表单中以纯文本展开，切换模板后清除，不改动草稿', async () => {
    getScanTemplateDetail.mockResolvedValueOnce({ code: 0, data: { id: 'old', config: '{"label":"<strong>sample</strong>"}' } })
    const view = await openReference()
    const preview = view.get('#template-preview')
    expect(preview.text()).toBe('')
    view.vm.previewTemplateConfig()
    await flushPromises()
    expect(preview.text()).toContain('<strong>sample</strong>')
    expect(preview.find('strong').exists()).toBe(false)
    expect(view.get('[aria-controls="template-preview"]').attributes('aria-expanded')).toBe('true')
    expect(view.vm.changes).toEqual([])
    view.vm.previewTemplateConfig()
    expect(view.vm.templatePreview).toBe('')
    view.vm.previewTemplateConfig()
    await view.vm.onTemplateSelect('')
    expect(view.vm.templatePreview).toBe('')
  })

  test('迟到的有效引用不能抹去新选择的失效提示', async () => {
    let finish
    getScanTemplateDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = await openReference()
    expect(view.text()).not.toContain(zhCN.cronTask.templateSelectedHint)
    getScanTemplateDetail.mockResolvedValueOnce({ code: 404 })
    view.vm.form.templateId = 'missing'
    await view.vm.onTemplateSelect('missing')
    finish({ code: 0, data: { id: 'old', config: '{}' } })
    await flushPromises()
    expect(view.get('.template-issue').text()).toContain(zhCN.cronTask.templateUnavailable)
    expect(view.vm.selectedTemplateConfig).toBeNull()
    getScanTemplateDetail.mockResolvedValueOnce({ code: 0, data: { id: 'current', config: '{}' } })
    view.vm.form.templateId = 'current'
    await view.vm.onTemplateSelect('current')
    await flushPromises()
    expect(view.find('.template-issue').exists()).toBe(false)
    expect(view.text()).toContain(zhCN.cronTask.templateSelectedHint)
  })
})

describe('旧版停用计划的元数据', () => {
  const history = {
    ...row, name: '　示例乙组 · 旧计划  ', nameRevision: 'b'.repeat(64), runCount: 8,
    tags: ['旧版附注'], legacyEnvelope: { note: '仅留在历史记录中' }
  }

  async function openHistory(data = history) {
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: structuredClone(data) })
    const view = openForm({
      ElCard: { template: '<div><slot /></div>' },
      ElForm: { template: '<form><slot /></form>' }
    })
    await flushPromises()
    view.vm.formRef = validation()
    return view
  }

  test('以详情名称回填，改名不把停用状态、历史统计或附加字段当成可写数据', async () => {
    const view = await openHistory()
    expect(getCronTaskList).not.toHaveBeenCalled()
    expect(view.vm.form.name).toBe(history.name)
    expect(view.vm.changes).toEqual([])
    const review = view.getComponent({ name: 'TaskSaveReview' })
    expect(review.props()).toMatchObject({ name: history.name, plan: true, editing: true })
    expect(JSON.stringify(review.props())).not.toMatch(/旧版附注|仅留在历史记录中/)
    view.vm.form.name = '  示例乙组 · 新名称  '
    expect(view.vm.changes).toEqual(['name'])
    expect(view.vm.saveHint).toBe('task.reviewRenameOnly')
    const checks = view.vm.formRef
    renameCronTask.mockResolvedValueOnce({ code: 0 })
    await view.vm.handleSubmit()
    expect(checks.validateField).toHaveBeenCalledWith('name', expect.any(Function))
    expect(checks.validate).not.toHaveBeenCalled()
    expectRename('示例乙组 · 新名称', history)
    expect(view.vm.changes).toEqual([])
  })

  test.each([
    ['字段缺失', {}],
    ['空值', { config: null }],
    ['空字符串', { config: '' }],
    ['旧版附加内容', { config: '{"legacyNote":"匿名旧值"}' }],
    ['不透明的非 JSON 内容', { config: 'legacy::匿名旧值' }]
  ])('旧记录配置为%s时仅改名称，原始内容不进入摘要或请求', async (_, extra) => {
    const view = await openHistory({ ...history, ...extra })
    expect(view.vm.form.name).toBe(history.name)
    expect(view.vm.changes).toEqual([])
    const review = view.getComponent({ name: 'TaskSaveReview' })
    expect(JSON.stringify(review.props())).not.toContain('匿名旧值')
    view.vm.form.name = '单独修订的计划名'
    expect(view.vm.changes).toEqual(['name'])
    renameCronTask.mockResolvedValueOnce({ code: 0 })
    await view.vm.handleSubmit()
    expectRename('单独修订的计划名', history)
    expect(await leave()).toBe(true)
    expect(feedback.success).toHaveBeenCalledOnce()
  })

  test.each([undefined, null, '', 0, 'a'.repeat(63), 'a'.repeat(65), 'g'.repeat(64), 'A'.repeat(64)])(
    '名称修订号缺失或错误时阻止改名 %#', async nameRevision => {
      const data = { ...history, nameRevision }
      if (nameRevision === undefined) delete data.nameRevision
      const view = await openHistory(data)
      view.vm.form.name = '无版本的改名'
      await view.vm.$nextTick()
      expect(view.vm.saveHint).toBe('task.reviewRenameUnavailable')
      expect(view.getComponent({ name: 'RecordFormActions' }).props('disabled')).toBe(true)
      await view.vm.handleSubmit()
      expect(view.vm.saveIssue).toBe('')
      expect(renameCronTask).not.toHaveBeenCalled()
      expect(feedback.success).not.toHaveBeenCalled()
      expect(navigate).not.toHaveBeenCalled()
      view.vm.form.name = data.name
      expect(await leave()).toBe(true)
    })

  test.each([{ status: 'unknown' }, { status: null }, { taskType: '' }])('管理字段不可靠时停用改名 %#', async data => {
    const view = await openHistory({ ...history, ...data })
    view.vm.form.name = '新名称'
    expect(view.vm.canSave()).toBe(false)
    await view.vm.handleSubmit()
    expect(renameCronTask).not.toHaveBeenCalled()
  })

  test('不可读配置只允许修改计划名称，不能提交混入的旧表单内容', async () => {
    const view = await openHistory({ ...history, config: '旧格式' })
    expect(view.getComponent({ name: 'TaskSaveReview' }).props('metadataOnly')).toBe(true)
    view.vm.form.name = '新名称'
    view.vm.form.orgId = '另一个部门'
    expect(view.vm.canSave()).toBe(false)
    await view.vm.handleSubmit()
    expect(view.vm.formRef.validate).not.toHaveBeenCalled()
    expect(renameCronTask).not.toHaveBeenCalled()
  })

  test('只增加首尾空格时仍为原名，不产生写入或离开确认', async () => {
    const view = await openHistory(row)
    view.vm.form.name = `　${row.name}  `
    await view.vm.$nextTick()
    expect(view.getComponent({ name: 'RecordFormActions' }).props('disabled')).toBe(true)
    expect(view.vm.changes).toEqual([])
    await view.vm.handleSubmit()
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  })

  test('纯空白名称即使通过表单校验也不能写入', async () => {
    const view = await openHistory()
    view.vm.form.name = ' 　'
    await view.vm.handleSubmit()
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(await leave()).toBe(false)
  })

  test('主动去除原名中的历史空格时按读取的版本单独改名', async () => {
    const view = await openHistory()
    view.vm.form.name = history.name.trim()
    expect(view.vm.changes).toEqual(['name'])
    renameCronTask.mockResolvedValueOnce({ code: 0 })
    await view.vm.handleSubmit()
    expectRename(history.name.trim(), history)
    expect(view.vm.dirty).toBe(false)
  })

  test('改名后恢复含首尾空格的原名，不重写未修改的停用计划', async () => {
    const view = await openHistory()
    const actions = view.getComponent({ name: 'RecordFormActions' })
    expect(actions.props('disabled')).toBe(true)
    view.vm.form.name = '临时名称'
    await view.vm.$nextTick()
    expect(actions.props('disabled')).toBe(false)
    view.vm.form.name = history.name
    await view.vm.$nextTick()
    expect(actions.props('disabled')).toBe(true)
    expect(view.vm.changes).toEqual([])
    expect(await leave()).toBe(true)
    await view.vm.handleSubmit()
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
  })

  test('切换身份后不呈现旧计划，忽略旧身份改名的成功回执', async () => {
    const view = await openHistory()
    let finish
    renameCronTask.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    view.vm.form.name = '旧身份的修改'
    const pending = view.vm.handleSubmit()
    await flushPromises()
    expectRename('旧身份的修改', history)
    useUserStore().userId = 'reviewer-b'
    finish({ code: 0 })
    await pending
    await flushPromises()
    expect(view.find('.record-workspace').exists()).toBe(false)
    expect(await leave()).toBe(true)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  test.each([
    ['HTTP 409', { response: { status: 409 } }, 'task.reviewConflict'],
    ['业务码 409', { code: 409 }, 'task.reviewConflict'],
    ['业务码 40002', { code: 40002 }, 'task.reviewConflict'],
    ['记录不存在', { code: 404 }, 'task.reviewRenameMissing']
  ])('改名遇到%s时保留只读输入，不自动重试或退回整表保存', async (_, error, issue) => {
    const view = await openHistory()
    view.vm.form.name = '版本冲突时的输入'
    if (error.response) renameCronTask.mockRejectedValueOnce(error)
    else renameCronTask.mockResolvedValueOnce(error)
    await view.vm.handleSubmit()
    await flushPromises()
    expect(view.vm.saveIssue).toBe(issue)
    expect(view.vm.form.name).toBe('版本冲突时的输入')
    expect(view.getComponent({ name: 'TaskSaveReview' }).props('saveIssue')).toBe(issue)
    expect(view.getComponent({ name: 'RecordFormActions' }).props('disabled')).toBe(true)
    expect(await leave()).toBe(false)
    await view.vm.handleSubmit()
    expectRename('版本冲突时的输入', history)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  test('等待改名回执时又发生变化，保留后续输入且不重复写入', async () => {
    const view = await openHistory()
    let finish
    renameCronTask.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    view.vm.form.name = '已提交的名称'
    const pending = view.vm.handleSubmit()
    await flushPromises()
    await view.vm.handleSubmit()
    expectRename('已提交的名称', history)
    view.vm.form.name = '等待期间的新输入'
    finish({ code: 0 })
    await pending
    expect(view.vm.saveIssue).toBe('task.reviewSavedEarlier')
    expect(view.vm.form.name).toBe('等待期间的新输入')
    await view.vm.handleSubmit()
    expectRename('已提交的名称', history)
    expect(await leave()).toBe(false)
    expect(navigate).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
  })
})

describe('停用计划整份保存前的覆盖确认', () => {
  const stored = { ...row, editRevision: 'd'.repeat(64), orgId: '', config: '{}', legacyNote: '历史附注' }

  async function openPendingEdit(data = stored) {
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: structuredClone(data) })
    const view = openForm({
      ElCard: { template: '<div><slot /></div>' },
      ElForm: { template: '<form><slot /></form>' }
    })
    await flushPromises()
    const checks = validation()
    checks.validate.mockImplementation(callback => callback(true))
    view.vm.formRef = checks
    view.vm.form.orgId = '匿名部门'
    await view.vm.$nextTick()
    expect(view.vm.overwriteNeeded).toBe(true)
    expect(getCronTaskDetail).toHaveBeenCalledOnce()
    return { view, checks, actions: view.getComponent({ name: 'RecordFormActions' }) }
  }

  function expectNoWrite() {
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(saveCronTask).not.toHaveBeenCalled()
    expect(updateCronTask).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  }

  test('保存前重新读取到受限标记时清除旧内容并终止提交', async () => {
    const { view } = await openPendingEdit({ ...stored, target: 'private-history' })
    const vm = view.vm
    vm.overwriteApproved = true
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...stored, restricted: true } })
    await vm.handleSubmit()
    await flushPromises()
    expect(vm.formIssue).toBe('denied')
    expect(vm.editRevision).toBe('')
    expect(vm.nameRevision).toBe('')
    expect(vm.form.target).toBe('')
    expectNoWrite()
  })

  test('只改时间的停用计划逐项保留原有端口参数', async () => {
    const data = {
      ...stored, configSource: 'custom', config: JSON.stringify({ portscan: storedPorts }),
      scheduleType: 'cron', cronSpec: '0 0 1 * * *', target: 'sample.invalid'
    }
    const { view } = await openPendingEdit(data)
    view.vm.form.orgId = ''
    view.vm.form.cronSpec = '0 0 2 * * *'
    await flushPromises()
    expect(view.vm.buildConfig().portscan).toStrictEqual(storedPorts)
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data })
    updateCronTask.mockResolvedValueOnce({ code: 0 })
    view.vm.overwriteApproved = true
    await view.vm.handleSubmit()
    await flushPromises()
    expect(updateCronTask).toHaveBeenCalledOnce()
    const [payload] = updateCronTask.mock.calls[0]
    expect(payload.cronSpec).toBe('0 0 2 * * *')
    expect(JSON.parse(payload.config).portscan).toStrictEqual(storedPorts)
    updateCronTask.mockClear()
  })

  test.each([
    ['nucleiTemplateIds', 'pocscanNucleiTemplates', getNucleiTemplateList],
    ['customPocIds', 'pocscanCustomPocs', getCustomPocList]
  ])('切回自动模式不接收迟到的 %s 名称', async (key, field, list) => {
    const waiting = Promise.withResolvers()
    list.mockReturnValueOnce(waiting.promise)
    const pocscan = { enable: false, mode: 'manual', [key]: ['previous'] }
    const { view } = await openPendingEdit({ ...stored, config: JSON.stringify({ pocscan }) })
    expect(list).toHaveBeenCalledOnce()
    view.vm.form.pocscanMode = 'auto'
    view.vm.handlePocModeChange('auto')
    waiting.resolve({ code: 0, list: [{ id: 'previous' }] })
    await flushPromises()
    expect(view.vm.form[field]).toEqual([])
  })

  test('旧计划无模式时保留两类手选数据及已保存的筛选条件', async () => {
    const pocscan = {
      enable: false, nucleiTemplateIds: ['alpha'], customPocIds: ['beta'],
      nucleiSelectAll: true, customPocSelectAll: true,
      nucleiSelectAllFilter: { keyword: 'a' }, customPocSelectAllFilter: { tag: 'b' }
    }
    getNucleiTemplateList.mockResolvedValueOnce({ code: 0, list: [{ id: 'alpha' }] })
    getCustomPocList.mockResolvedValueOnce({ code: 0, list: [{ id: 'beta' }] })
    const { view } = await openPendingEdit({ ...stored, config: JSON.stringify({ pocscan }) })
    expect(view.vm.form.pocscanNucleiTemplates).toEqual([{ id: 'alpha' }])
    expect(view.vm.form.pocscanCustomPocs).toEqual([{ id: 'beta' }])
    expect(view.vm.buildConfig().pocscan).toMatchObject({ ...pocscan, mode: 'manual' })
    expectNoWrite()
  })

  test('停用计划的自动模式不恢复手选记录，也不提交旧编号', async () => {
    const pocscan = {
      enable: false, mode: 'auto', nucleiTemplateIds: ['alpha'], customPocIds: ['beta'],
      nucleiSelectAll: true, customPocSelectAll: true
    }
    const data = { ...stored, configSource: 'custom', config: JSON.stringify({ pocscan }) }
    const { view } = await openPendingEdit(data)
    const vm = view.vm
    expect(vm.form.pocscanNucleiTemplateIds).toEqual([])
    expect(vm.form.pocscanCustomPocIds).toEqual([])
    expect(getNucleiTemplateList).not.toHaveBeenCalled()
    expect(getCustomPocList).not.toHaveBeenCalled()
    expect(vm.nucleiSelectAll || vm.customPocSelectAll).toBe(false)
    vm.applyConfig({ pocscan: { customPocIds: ['legacy'] } })
    expect(vm.buildConfig().pocscan).toMatchObject({ mode: 'manual', customPocIds: ['legacy'] })
    vm.form.pocscanMode = 'auto'
    vm.handlePocModeChange('auto')
    vm.form.pocscanNucleiTemplateIds = ['late']
    await flushPromises()
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data })
    updateCronTask.mockResolvedValueOnce({ code: 0 })
    vm.overwriteApproved = true
    await vm.handleSubmit()
    await flushPromises()
    expect(updateCronTask).toHaveBeenCalledOnce()
    const saved = JSON.parse(updateCronTask.mock.calls[0][0].config).pocscan
    updateCronTask.mockClear()
    expect(saved.mode).toBe('auto')
    for (const key of ['nucleiTemplateIds', 'customPocIds', 'nucleiSelectAll', 'customPocSelectAll']) {
      expect(saved).not.toHaveProperty(key)
    }
  })

  test.each([undefined, null, '', 'bad', 'G'.repeat(64), row.nameRevision])('整份版本不可用 %#，禁止用名称版本代替', async editRevision => {
    const { view, actions, checks } = await openPendingEdit({ ...stored, editRevision })
    expect(view.vm.saveHint).toBe('task.reviewPlanUnavailable')
    expect(actions.props('approvalRequired')).toBe(false)
    view.vm.overwriteApproved = true
    await view.vm.handleSubmit()
    expect(checks.validate).not.toHaveBeenCalled()
    expect(getCronTaskDetail).toHaveBeenCalledOnce()
    expectNoWrite()
  })

  test.each(['未勾选', '取消勾选', '缺少版本'])('%s时不校验也不发起二次核对', async kind => {
    const missing = kind === '缺少版本'
    const { view, checks, actions } = await openPendingEdit(missing ? { ...stored, nameRevision: null } : stored)
    expect(actions.props('approvalRequired')).toBe(!missing)
    if (missing) {
      expect(view.vm.saveHint).toBe('task.reviewPlanUnavailable')
      view.vm.overwriteApproved = true
    }
    if (kind === '取消勾选') {
      actions.vm.$emit('update:approved', true)
      await view.vm.$nextTick()
      expect(actions.props('disabled')).toBe(false)
      actions.vm.$emit('update:approved', false)
    }
    await view.vm.$nextTick()
    expect(actions.props('disabled')).toBe(true)
    await view.vm.handleSubmit()
    expect(checks.validate).not.toHaveBeenCalled()
    expect(getCronTaskDetail).toHaveBeenCalledOnce()
    expectNoWrite()
  })

  test.each(['取消再勾选', '改名后撤销', '取消离开', '同账号重登'])('等待校验时%s，迟到的校验不触发二次核对', async kind => {
    const { view, checks } = await openPendingEdit()
    let finish
    const waitForCheck = new Promise(resolve => { finish = resolve })
    checks.validate.mockImplementation(callback => waitForCheck.then(callback))
    view.vm.overwriteApproved = true
    const pending = view.vm.handleSubmit()
    const duplicate = view.vm.handleSubmit()
    expect(checks.validate).toHaveBeenCalledOnce()
    if (kind === '取消再勾选') view.vm.overwriteApproved = false
    if (kind === '改名后撤销') {
      view.vm.form.name = '临时名称'
      view.vm.form.name = stored.name
    }
    if (kind === '取消离开') expect(await leave()).toBe(false)
    if (kind === '同账号重登') useUserStore().loginRevision = 1
    expect(view.vm.overwriteApproved).toBe(false)
    view.vm.overwriteApproved = true
    finish(true)
    await Promise.all([pending, duplicate])
    expect(view.vm.validating).toBe(false)
    expect(getCronTaskDetail).toHaveBeenCalledOnce()
    expectNoWrite()
  })

  test.each([
    ['无权限', { code: 403 }, 'denied'],
    ['记录已删除', { response: { status: 404 } }, 'missing'],
    ['请求超时', new Error('timeout'), '']
  ])('二次核对遇到%s时撤销确认，不提交也不自动重试', async (_, error, issue) => {
    const { view, checks } = await openPendingEdit()
    if (error.code) getCronTaskDetail.mockResolvedValueOnce(error)
    else getCronTaskDetail.mockRejectedValueOnce(error)
    view.vm.overwriteApproved = true
    await view.vm.handleSubmit()
    await flushPromises()
    expect(checks.validate).toHaveBeenCalledOnce()
    expect(getCronTaskDetail).toHaveBeenNthCalledWith(2, { id: row.id })
    expect(view.vm.overwriteApproved).toBe(false)
    expect(view.vm.formIssue).toBe(issue)
    if (issue) expect(view.find('.record-workspace').exists()).toBe(false)
    else {
      expect(view.vm.form.orgId).toBe('匿名部门')
      expect(view.vm.dirty).toBe(true)
      expect(feedback.error).toHaveBeenCalledWith(zhCN.task.reviewPlanCheckFailed)
    }
    await view.vm.handleSubmit()
    expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
    expectNoWrite()
  })

  test.each([
    ['HTTP 403', { response: { status: 403 } }],
    ['业务码 403', { code: 403 }]
  ])('二次核对时即使撤销勾选，%s 也必须收起原记录', async (_, rejection) => {
    const { view } = await openPendingEdit()
    let finish
    getCronTaskDetail.mockReturnValueOnce(new Promise((resolve, reject) => {
      finish = () => rejection.code ? resolve(rejection) : reject(rejection)
    }))
    view.vm.overwriteApproved = true
    const pending = view.vm.handleSubmit()
    await flushPromises()
    view.vm.overwriteApproved = false
    finish()
    await pending
    expect(view.vm.formIssue).toBe('denied')
    expect(view.find('.record-workspace').exists()).toBe(false)
    expectNoWrite()
  })

  test.each([409, 40002])('核对返回冲突 %s 时保留只读输入，禁止重试', async code => {
    const { view } = await openPendingEdit()
    getCronTaskDetail.mockResolvedValueOnce({ code })
    view.vm.overwriteApproved = true
    await view.vm.handleSubmit()
    expect(view.vm.saveIssue).toBe('task.reviewConflict')
    expect(view.vm.form.orgId).toBe('匿名部门')
    await view.vm.handleSubmit()
    expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
    expectNoWrite()
  })

  test.each([
    ['名称修订号', { nameRevision: 'b'.repeat(64) }],
    ['整份修订号', { editRevision: 'c'.repeat(64) }],
    ['名称', { name: '他人更新的名称' }],
    ['组织', { orgId: '其他部门' }],
    ['历史附注', { legacyNote: '他人修改的附注' }]
  ])('二次核对中同一条记录的%s发生变化，提示冲突并保留只读输入', async (_, changed) => {
    const { view, actions } = await openPendingEdit()
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...stored, ...changed } })
    view.vm.overwriteApproved = true
    await view.vm.handleSubmit()
    await flushPromises()
    expect(view.vm.saveIssue).toBe('task.reviewConflict')
    expect(view.vm.overwriteApproved).toBe(false)
    expect(view.vm.form.orgId).toBe('匿名部门')
    expect(actions.props('disabled')).toBe(true)
    await view.vm.handleSubmit()
    expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
    expectNoWrite()
  })

  test.each([
    ['版本冲突', { code: 409 }, 'task.reviewConflict'],
    ['服务不可用', { response: { status: 404 } }, 'task.reviewPlanMissing'],
    ['记录不存在', { code: 40001 }, 'task.reviewPlanMissing'],
    ['无法确认写入', { code: 500 }, 'task.reviewUnconfirmed'],
    ['撤权', { response: { status: 403 } }, 'denied']
  ])('二次核对后整份更新遇到%s，禁止重试或回退新建', async (_, response, issue) => {
    const { view } = await openPendingEdit()
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...stored, runCount: 5 } })
    if (response.response) updateCronTask.mockRejectedValueOnce(response)
    else updateCronTask.mockResolvedValueOnce(response)
    view.vm.overwriteApproved = true
    await view.vm.handleSubmit()
    await flushPromises()
    expect(updateCronTask).toHaveBeenCalledOnce()
    const [payload] = updateCronTask.mock.calls[0]
    expect(payload).toMatchObject({ id: stored.id, editRevision: stored.editRevision })
    for (const key of ['nameRevision', 'status', 'legacyNote', 'runCount']) expect(payload).not.toHaveProperty(key)
    expect(view.vm.overwriteApproved).toBe(false)
    if (issue === 'denied') {
      expect(view.vm.formIssue).toBe('denied')
      expect(view.find('.record-workspace').exists()).toBe(false)
    } else {
      expect(view.vm.saveIssue).toBe(issue)
      expect(view.vm.form.orgId).toBe('匿名部门')
      expect(view.getComponent({ name: 'RecordFormActions' }).props('disabled')).toBe(true)
    }
    updateCronTask.mockClear()
    await view.vm.handleSubmit()
    expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
    expectNoWrite()
  })

  test.each(['取消再勾选', '离开待确认', '退回仅改名', '更换账号'])('二次核对期间%s，匹配的旧回执也不能提交', async kind => {
    const { view, checks, actions } = await openPendingEdit()
    let finish
    getCronTaskDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    view.vm.overwriteApproved = true
    const pending = view.vm.handleSubmit()
    await flushPromises()
    expect(actions.props('busy')).toBe(true)
    expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
    const duplicate = view.vm.handleSubmit()
    let leaving, close
    if (kind === '取消再勾选') {
      view.vm.overwriteApproved = false
      view.vm.overwriteApproved = true
    }
    if (kind === '离开待确认') {
      ElMessageBox.confirm.mockReturnValueOnce(new Promise(resolve => { close = resolve }))
      leaving = leave()
      expect(view.vm.leavePending).toBe(true)
      expect(view.vm.overwriteApproved).toBe(false)
    }
    if (kind === '退回仅改名') {
      view.vm.form.name = '临时改名'
      view.vm.form.orgId = stored.orgId
      expect(view.vm.changes).toEqual(['name'])
    }
    if (kind === '更换账号') useUserStore().userId = 'reviewer-b'
    finish({ code: 0, data: structuredClone(stored) })
    await Promise.all([pending, duplicate])
    if (leaving) {
      close('cancel')
      expect(await leaving).toBe(false)
    }
    expect(checks.validate).toHaveBeenCalledOnce()
    expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
    expect(view.vm.validating).toBe(false)
    expect(view.vm.saveIssue).toBe('')
    expectNoWrite()
  })
})

describe('定时计划表单', () => {
  test.each(['CronTaskCreate', 'CronTaskEdit'])('%s 初始和回填无提示，改名后可取消离开', async name => {
    route.name = name
    if (name === 'CronTaskCreate') route.params = {}
    const view = openForm()
    await flushPromises()
    expect(view.find('.create-card').isVisible()).toBe(true)
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    view.vm.form.name = '新名称'
    expect(await leave()).toBe(false)
    expect(view.vm.form.name).toBe('新名称')
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  test.each([500, 403])('计划详情内层 %i 携带完整记录时隐藏编辑，仅暂时失败允许原地重试', async code => {
    getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...row, code, name: '过期计划' } })
    const view = openForm({
      ElAlert: { template: '<div role="alert"><slot /></div>' },
      ElButton: { template: '<button><slot /></button>' }
    })
    await flushPromises()
    expect(view.vm.formIssue).toBe(code === 403 ? 'denied' : 'failed')
    expect(view.vm.form.name).not.toBe('过期计划')
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.find('[role="alert"] button').exists()).toBe(code === 500)
    expect(getCronTaskList).not.toHaveBeenCalled()
    if (code === 500) {
      await view.get('[role="alert"] button').trigger('click')
      await flushPromises()
      expect(getCronTaskDetail).toHaveBeenCalledTimes(2)
      expect(view.vm.formIssue).toBe('')
      expect(view.vm.form.name).toBe(row.name)
      expect(view.get('.create-card').isVisible()).toBe(true)
    }
    expect(renameCronTask).not.toHaveBeenCalled()
  })

  test.each([403, 404, 500, 'timeout', 'mismatch', 'incomplete'])('详情异常 %s 不通过列表回填或提交', async kind => {
    if (kind === 'timeout') getCronTaskDetail.mockRejectedValueOnce(new Error('timeout'))
    else if (kind === 'mismatch') getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...row, id: 'plan-b' } })
    else if (kind === 'incomplete') getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: null })
    else getCronTaskDetail.mockResolvedValueOnce({ code: kind, data: row })
    const view = openForm()
    await flushPromises()
    expect(getCronTaskDetail).toHaveBeenCalledWith({ id: row.id })
    expect(getCronTaskList).not.toHaveBeenCalled()
    expect(view.find('.create-card').exists()).toBe(false)
    expect(view.find('el-alert-stub').exists()).toBe(true)
    view.vm.formRef = validation()
    await view.vm.handleSubmit()
    expect(view.vm.formRef.validate).not.toHaveBeenCalled()
    expect(view.vm.formRef.validateField).not.toHaveBeenCalled()
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(await leave()).toBe(true)
  })

  test('切换身份后丢弃旧响应，不阻止用户退出', async () => {
    let finish
    getCronTaskDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = openForm()
    await flushPromises()
    expect(getCronTaskDetail).toHaveBeenCalledOnce()
    expect(view.find('.create-card').isVisible()).toBe(false)
    useUserStore().userId = 'reviewer-b'
    finish({ code: 0, data: row })
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(false)
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  })

  test('异步回填前、回填后及清空新增的可选组织时均不误报', async () => {
    let finish
    getCronTaskDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = openForm()
    await flushPromises()
    expect(await leave()).toBe(true)
    finish({ code: 0, data: row })
    await flushPromises()
    expect(await leave()).toBe(true)
    view.vm.form.orgId = '部门'
    expect(await leave()).toBe(false)
    view.vm.form.orgId = undefined
    expect(await leave()).toBe(true)
    expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  })

  test('新建计划拒绝内层失败的组织行，原地重试后失权清空缓存', async () => {
    route.name = 'CronTaskCreate'
    route.params = {}
    const options = { code: 0, total: 1, list: [{ id: 'a', name: '甲组', status: 'enable' }] }
    request.post.mockResolvedValueOnce({ ...options, data: { code: 500 } })
    const view = openForm({
      ElCard: { template: '<div><slot /></div>' },
      ElForm: { template: '<div><slot /></div>' },
      ElButton: { template: '<button><slot /></button>' }
    })
    await flushPromises()
    expect(view.vm.organizationList).toEqual([])
    expect(view.get('.organization-issue').text()).toContain(zhCN.task.orgUnavailable)
    request.post.mockResolvedValueOnce(options)
    await view.get('.organization-issue button').trigger('click')
    await flushPromises()
    expect(view.find('.organization-issue').exists()).toBe(false)
    expect(view.vm.organizationList).toEqual(options.list)
    request.post.mockResolvedValueOnce({ ...options, data: { code: 403 } })
    await view.vm.loadOrganizations()
    expect(view.vm.orgsUnavailable).toBe(true)
    expect(view.vm.organizationList).toEqual([])
    expect(view.vm.selectionReady).toBe(false)
  })

  test('手动模式可见组织读取失败，重试后第 101 个组织可用，无需切换模式', async () => {
    route.name = 'CronTaskCreate'
    route.params = {}
    const list = Array.from({ length: 101 }, (_, i) => ({ id: String(i), status: 'enable', name: '组织' + (i + 1) }))
    request.post.mockResolvedValueOnce({ code: 500 })
      .mockResolvedValueOnce({ code: 0, total: list.length, list: list.slice(0,100) })
      .mockResolvedValueOnce({ code: 0, total: list.length, list: list.slice(100) })
    const view = openForm({
      ElCard: { template: '<div><slot /></div>' },
      ElForm: { template: '<div><slot /></div>' },
      ElButton: { template: '<button><slot /></button>' }
    })
    await flushPromises()
    expect(view.vm.form.targetMode).toBe('manual')
    expect(view.get('.organization-issue').text()).toContain(zhCN.task.orgUnavailable)
    await view.get('.organization-issue button').trigger('click')
    await flushPromises()
    expect(view.find('.organization-issue').exists()).toBe(false)
    expect(view.vm.organizationList.at(-1).name).toBe('组织101')
    expect(request.post.mock.calls.every(([path]) => path === '/organization/list')).toBe(true)
    expect(await leave()).toBe(true)
  })

  test.each(['切换账号', '回执拒绝'])('组织核对后%s，立即撤销并隐藏选择，不能重新提交', async kind => {
    route.name = 'CronTaskCreate'
    route.params = {}
    request.post.mockResolvedValueOnce({ code: 0, list: [{ id: 'A', name: '甲', status: 'enable' }], total: 1 })
    const view = openForm()
    await flushPromises()
    const vm = view.vm
    const page = { code: 0, verifiedOrgId: 'A', selectionVerified: true, list: [{ id: '1' }], total: 1 }
    request.post.mockResolvedValueOnce(page).mockResolvedValueOnce(page)
    vm.form.orgId = 'A'
    vm.form.targetMode = 'asset'
    await flushPromises()
    await vm.selectAllAssets()
    expect(vm.form.assetIds).toEqual(['1'])
    if (kind === '切换账号') useUserStore().userId = 'reviewer-b'
    else {
      request.post.mockResolvedValueOnce({ code: 0, data: { ...page, code: 403 } })
      await vm.loadAssetTargets()
    }
    expect(vm.formIssue).toBe('denied')
    expect(vm.organizationList).toEqual([])
    expect(vm.assetTargetList).toEqual([])
    expect(vm.form.assetIds).toEqual([])
    expect(vm.selectionReady).toBe(false)
    expect(vm.canSelectAll).toBe(false)
    expect(vm.canSave()).toBe(false)
    const calls = request.post.mock.calls.length
    await vm.selectAllAssets()
    expect(request.post).toHaveBeenCalledTimes(calls)
  })

  test('新建时清空已输入的名称不误报，权限撤销后收起旧表单', async () => {
    route.name = 'CronTaskCreate'
    route.params = {}
    const view = openForm()
    await flushPromises()
    view.vm.form.name = '名称'
    expect(await leave()).toBe(false)
    view.vm.form.name = ''
    expect(await leave()).toBe(true)
    view.vm.form.name = '名称二'
    useUserStore().canAccess = () => false
    await flushPromises()
    expect(view.find('.create-card').exists()).toBe(false)
    expect(await leave()).toBe(true)
  })

  test.each(['http', 'business'])('保存时 %s 权限失效，不再显示原数据或阻止退出', async kind => {
    const view = openForm()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '尚未确认'
    if (kind === 'http') renameCronTask.mockRejectedValueOnce({ response: { status: 403 } })
    else renameCronTask.mockResolvedValueOnce({ code: 403 })
    await view.vm.handleSubmit()
    await flushPromises()
    expectRename('尚未确认')
    expect(view.find('.create-card').exists()).toBe(false)
    expect(await leave()).toBe(true)
    expect(navigate).not.toHaveBeenCalled()
  })

  test.each(['新输入', '　待校验  ', row.name])('校验期间改名为 %s 不能提交未经核对的内容', async name => {
    const view = openForm()
    await flushPromises()
    view.vm.form.name = '待校验'
    view.vm.formRef = { validateField: vi.fn((_, callback) => {
      view.vm.form.name = name
      return callback(true)
    }) }
    await view.vm.handleSubmit()
    expect(view.vm.formRef.validateField).toHaveBeenCalledWith('name', expect.any(Function))
    expect(renameCronTask).not.toHaveBeenCalled()
    expect(await leave()).toBe(name === row.name)
  })

  test.each([0, 400, 500, 408, undefined])('只有保存成功才跳过离开确认，业务码 %s', async code => {
    const view = openForm()
    await flushPromises()
    view.vm.formRef = validation()
    view.vm.form.name = '　另一个名称  '
    renameCronTask.mockResolvedValueOnce({ code })
    await view.vm.handleSubmit()
    expectRename('另一个名称')
    if (code === 0 || code === 400) expect(view.vm.saveIssue).toBe('')
    else {
      expect(view.vm.saveIssue).toBe('task.reviewUnconfirmed')
      await view.vm.handleSubmit()
      expectRename('另一个名称')
      view.vm.handleBack()
      expect(navigate).toHaveBeenCalledWith('/cron-task')
    }
    expect(await leave()).toBe(code === 0)
    expect(ElMessageBox.confirm).toHaveBeenCalledTimes(code === 0 ? 0 : 1)
  })
})
