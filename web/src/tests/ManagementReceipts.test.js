import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { saveAs } from 'file-saver'
import request from '@/api/request'
import { sessionCache } from '@/utils/sessionPrivacy'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import ScanTemplate from '@/views/ScanTemplate.vue'
import Fingerprint from '@/views/Fingerprint.vue'
import Poc from '@/views/Poc.vue'

vi.mock('@/api/request', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
vi.mock('file-saver', () => ({ saveAs: vi.fn() }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ query: { tab } }),
  useRouter: () => ({ replace: vi.fn() })
}))

const fingerprintImport = '/fingerprint/import'
const fingerprintList = '/fingerprint/list'
const templateImport = '/task/template/import'
const templateList = '/task/template/list'
const draft = JSON.stringify([{ name: 'first' }, { name: 'second' }])
const complete = { code: 0, imported: 2, skipped: 0, errors: [] }
const denied = { code: 500, msg: 'private-fixture' }
const calls = path => request.post.mock.calls.filter(([url]) => url === path)
let page, tab, i18n

async function open(component, activeTab, stubs = {}) {
  tab = activeTab
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = shallowMount(component, { global: { plugins: [createPinia(), ElementPlus, i18n], stubs: { RouterLink: true, ...stubs } } })
  await flushPromises()
  return page.vm
}

beforeEach(() => {
  saveAs.mockClear()
  request.post.mockReset().mockImplementation(async path => {
    if (path === '/fingerprint/categories') return { code: 0, categories: [] }
    if (path === fingerprintList) return { code: 0, list: [{ id: 'entry' }], total: 1 }
    if (path === '/poc/custom/list') return { code: 0, list: [], total: 0 }
    if (path === '/poc/custom/categories') return { code: 0 }
    if (path === templateList) return { code: 0, list: [], total: 0 }
    throw new Error('Unexpected fixture request ' + path)
  })
  for (const method of ['success', 'error', 'warning', 'info']) {
    vi.spyOn(feedback, method).mockImplementation(() => {})
  }
  vi.spyOn(ElMessageBox, 'alert').mockResolvedValue('confirm')
})

afterEach(() => {
  page?.unmount()
  page = null
  vi.useRealTimers()
  vi.restoreAllMocks()
  localStorage.clear()
  sessionStorage.clear()
})

test.each([' ', 'bad', '{}', '[]'])('空或无效模板输入 %j 保留原文且不发送', async text => {
  const vm = await open(ScanTemplate)
  vm.showImportDialog()
  vm.importData = text
  await vm.handleImport()
  expect(calls(templateImport)).toHaveLength(0)
  expect(vm.importDialogVisible).toBe(true)
  expect(vm.importData).toBe(text)
  expect(text.trim() ? feedback.error : feedback.warning).toHaveBeenCalledOnce()
})

test.each([
  [{ ...complete, data: denied }, 'templateUnconfirmed'],
  [{ code: 206, imported: 1, skipped: 0, errors: ['第 2 项读取或写入失败'] }, 'templatePartial'],
  [{ ...denied, imported: 0, skipped: 1, errors: ['private-fixture'] }, 'templateRejected'],
  [{ ...complete, imported: 0, skipped: 2 }, 'templateSkipped'],
  [null, 'templateUnconfirmed']
])('配置导入 %j 不丢草稿或显示原始错误', async (reply, key) => {
  const vm = await open(ScanTemplate)
  vm.showImportDialog()
  vm.importData = draft
  if (reply) request.post.mockResolvedValueOnce(reply)
  else request.post.mockRejectedValueOnce(new Error('private-fixture'))
  await vm.handleImport()
  expect(calls(templateImport)).toEqual([[templateImport, { data: draft, skipExisting: true }, { silentError: true }]])
  expect(vm.importDialogVisible).toBe(true)
  expect(vm.importData).toBe(draft)
  expect(vm.importing).toBe(false)
  expect(vm.importReceipt.key).toBe(key)
  expect(JSON.stringify(vm.importReceipt)).not.toContain('private-fixture')
  if (key === 'templatePartial') expect(vm.importReceipt.issues).toEqual([{ index: 2, key: 'templateWriteFailed' }])
  expect(calls(templateList)).toHaveLength(key === 'templatePartial' ? 2 : 1)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('完整回执只关闭一次弹窗，等待期间不重复提交', async () => {
  const vm = await open(ScanTemplate)
  vm.showImportDialog()
  vm.importData = draft
  request.post.mockResolvedValueOnce(complete)
  await Promise.all([vm.handleImport(), vm.handleImport()])
  expect(calls(templateImport)).toHaveLength(1)
  expect(calls(templateList)).toHaveLength(2)
  expect(vm.importDialogVisible).toBe(false)
  expect(vm.importing).toBe(false)
  expect(feedback.success).toHaveBeenCalledOnce()
})

function upload(bytes) {
  const name = 'private-document.yaml'
  const raw = new File([bytes], name)
  return { raw, name, size: raw.size }
}

test.each([
  ['GBK', [0xd6, 0xd0, 0xce, 0xc4]],
  ['truncated', [0x61, 0xe4, 0xb8]],
  ['UTF-16', [0xff, 0xfe, 0x61, 0]],
  ['NUL', [0x61, 0, 0x62, 0]]
])('文本附件编码异常 %s 不进入待写入列表，不回显文件名', async (label, bytes) => {
  const vm = await open(Fingerprint, 'custom')
  vm.showImportDialog()
  await vm.handleFileChange(upload(Uint8Array.from(bytes)))
  await vi.waitFor(() => expect(feedback.error).toHaveBeenCalledOnce())
  expect(feedback.error).toHaveBeenCalledWith(zh.fingerprint.fileEncodingError)
  expect(feedback.error.mock.calls[0][0]).toMatch(/UTF-8/)
  expect(feedback.error.mock.calls[0][0]).not.toContain('private-document')
  expect(vm.importFiles).toEqual([])
  expect(calls(fingerprintImport)).toHaveLength(0)
})

test.each(['', '\uFEFF'])('文本附件 UTF-8 读取只去掉开头的编码标记 %#', async prefix => {
  const vm = await open(Fingerprint, 'custom')
  vm.showImportDialog()
  const text = '中文\n\uFEFF第二行 😀'
  await vm.handleFileChange(upload(prefix + text))
  await vi.waitFor(() => expect(vm.importFiles.map(file => file.content)).toEqual([text]))
  expect(feedback.error).not.toHaveBeenCalled()
  expect(calls(fingerprintImport)).toHaveLength(0)
})

test.each(['clear', 'reopen', 'unmount'])('文本附件离开原选择 %s 后丢弃迟到内容', async action => {
  const vm = await open(Fingerprint, 'custom')
  vm.showImportDialog()
  const data = Promise.withResolvers()
  const read = vm.handleFileChange({ name: 'old.json', raw: { arrayBuffer: () => data.promise } })
  if (action === 'clear') vm.clearImportFile()
  if (action === 'reopen') vm.showImportDialog()
  if (action === 'unmount') page.unmount()
  data.resolve(new TextEncoder().encode('old').buffer)
  await read
  expect(vm.importFiles).toEqual([])
  expect(feedback.error).not.toHaveBeenCalled()
  expect(calls(fingerprintImport)).toHaveLength(0)
})

test.each([
  ['zh-CN', /已收到同步请求.*尚未确认是否有更新/],
  ['en-US', /request received.*changes.*not confirmed/i]
])('同步回执只确认收到请求，不推断后台已开始或完成 %s', async (locale, text) => {
  const vm = await open(Fingerprint, 'builtin')
  i18n.global.locale.value = locale
  vi.useFakeTimers()
  request.post.mockResolvedValueOnce({ code: 0, msg: '指纹同步已开始，请稍后刷新查看' })
  await vm.handleSyncCommand('sync')
  expect(feedback.info).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(text))
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
  request.post.mockResolvedValueOnce({ code: 0, data: denied })
  await vm.handleSyncCommand('sync')
  expect(feedback.info).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith((locale === 'zh-CN' ? zh : en).common.operationFailed)
})

const receiptDialog = {
  AppDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
  ElCard: { template: '<article><slot /></article>' },
  ElTag: { template: '<span><slot /></span>' },
  ElAlert: { template: '<aside><slot /></aside>' },
  ElEmpty: { props: ['description'], template: '<span>{{ description }}</span>' }
}

test.each([
  ['zh-CN', /整体替换.*未提供.*清空/],
  ['en-US', /replace all.*omitted.*cleared/i]
])('覆盖设置前明确告知遗漏项会清空，取消不写入 %s', async (locale, warning) => {
  const vm = await open(Fingerprint, 'custom', receiptDialog)
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  i18n.global.locale.value = locale
  vm.showHttpServiceImportDialog()
  vm.httpServiceImportContent = 'private-draft'
  await flushPromises()
  request.post.mockClear()
  await vm.handleImportHttpService()
  expect(request.post).not.toHaveBeenCalled()
  expect(confirm).toHaveBeenCalledOnce()
  const [message, , options] = confirm.mock.calls[0]
  expect(message).toMatch(warning)
  expect(page.text()).toContain(message)
  expect(message).not.toContain('private-draft')
  expect(options.type).toBe('warning')
  expect(vm.httpServiceImportDialogVisible).toBe(true)
  expect(vm.httpServiceImportContent).toBe('private-draft')
  expect(vm.httpServiceImportLoading).toBe(false)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each(['edit', 'reopen', 'session', 'leave', 'tab'])('覆盖设置的旧确认失效 %s', async change => {
  const vm = await open(Fingerprint, 'custom')
  vm.showHttpServiceImportDialog()
  vm.httpServiceImportContent = 'private-draft'
  const pending = Promise.withResolvers()
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockReturnValue(pending.promise)
  request.post.mockClear()
  const result = vm.handleImportHttpService()
  const duplicate = vm.handleImportHttpService()
  if (change === 'edit') vm.httpServiceImportContent = 'changed'
  if (change === 'reopen') {
    vm.httpServiceImportDialogVisible = false
    vm.showHttpServiceImportDialog()
  }
  if (change === 'tab') vm.activeTab = 'builtin'
  if (change === 'session') {
    localStorage.setItem('token', 'fixture')
    localStorage.setItem('userId', 'different')
    localStorage.setItem('cscan:login-session', 'new')
  }
  if (change === 'leave') {
    page.unmount()
    page = null
  }
  vm.httpServiceImportContent = 'private-draft'
  pending.resolve('confirm')
  await Promise.all([result, duplicate])
  expect(confirm).toHaveBeenCalledOnce()
  expect(calls('/httpservice/import')).toHaveLength(0)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('覆盖设置仅接受当前确认，并保留被拒绝的草稿', async () => {
  const vm = await open(Fingerprint, 'custom')
  vm.showHttpServiceImportDialog()
  vm.httpServiceImportContent = 'private-draft'
  const gate = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(gate.promise)
  request.post.mockClear().mockResolvedValueOnce({ code: 0, data: denied })
  const result = vm.handleImportHttpService()
  expect(request.post).not.toHaveBeenCalled()
  gate.resolve('confirm')
  await result
  expect(request.post).toHaveBeenCalledOnce()
  expect(vm.httpServiceImportDialogVisible).toBe(true)
  expect(vm.httpServiceImportContent).toBe('private-draft')
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.fingerprint.importFailed)
})

test.each(['reopen', 'edit', 'replace'])('覆盖设置时忽略迟到的文件内容 %s', async change => {
  const vm = await open(Fingerprint, 'custom')
  const readers = []
  vi.spyOn(FileReader.prototype, 'readAsText').mockImplementation(function () { readers.push(this) })
  vm.showHttpServiceImportDialog()
  vm.handleHttpServiceFileChange({ name: 'old.txt' })
  if (change === 'reopen') {
    vm.httpServiceImportDialogVisible = false
    vm.showHttpServiceImportDialog()
  }
  if (change === 'edit') vm.httpServiceImportContent = 'current'
  if (change === 'replace') {
    vm.handleHttpServiceFileChange({ name: 'current.txt' })
    readers[1].onload({ target: { result: 'current' } })
  }
  readers[0].onload({ target: { result: 'expired' } })
  expect(vm.httpServiceImportContent).toBe(change === 'reopen' ? '' : 'current')
  expect(vm.httpServiceImportFileName).not.toBe('old.txt')
})

test.each([
  ['stopped', 7523, 0], ['stopped', 78, 78], ['stopping', 78, 0], ['partial', 78, 5], ['unknown', 78, 78]
])('不完整记录不得按计划总数宣称全部检测或无匹配 %s %#', async (status, total, completed) => {
  const vm = await open(Fingerprint, 'custom', receiptDialog)
  request.post.mockClear()
  vm.persistentTask = { status, total, completed, matched: 0 }
  vm.batchValidateResult = { totalScanned: total, matchedCount: 0, matched: [] }
  vm.batchResultDialogVisible = true
  for (const [locale, lang] of [['zh-CN', zh.fingerprint], ['en-US', en.fingerprint]]) {
    i18n.global.locale.value = locale
    await flushPromises()
    const title = page.get('.persistent-task-title').text()
    const dialog = page.get('.batch-validate-result').text()
    expect(title).toBe(status === 'stopped' ? lang.batchStopped :
      status === 'stopping' ? lang.batchStopping : lang.batchUnconfirmed)
    expect(dialog).not.toContain(lang.noMatches)
    expect(dialog).not.toContain(String(total))
    expect(dialog).toContain(lang.batchCountUnconfirmed)
    if (status === 'stopped') expect(dialog).toContain(lang.batchStopped)
  }
  expect(request.post).not.toHaveBeenCalled()
})

test('明确完成的记录仍展示已确认的空结果', async () => {
  const vm = await open(Fingerprint, 'custom', receiptDialog)
  vm.persistentTask = { status: 'completed', total: 3, completed: 3, matched: 0 }
  vm.batchValidateResult = { totalScanned: 3, matchedCount: 0, matched: [] }
  vm.batchResultDialogVisible = true
  await flushPromises()
  expect(page.get('.persistent-task-title').text()).toBe(zh.fingerprint.batchComplete)
  expect(page.get('.batch-validate-result').text()).toContain(zh.fingerprint.noMatches)
  expect(page.get('.batch-validate-result').text()).toContain('共检测 3 个')
})

test.each(['builtin', 'custom'])('%s 文件导入仅按确认计数反馈，失败保留草稿', async kind => {
  const builtin = kind === 'builtin'
  const vm = await open(Fingerprint, kind)
  const submit = builtin ? vm.handleImportBuiltinFingerprints : vm.handleImportFingerprints
  await submit()
  expect(calls(fingerprintImport)).toHaveLength(0)
  expect(feedback.warning).toHaveBeenCalledWith(zh.fingerprint.selectFile)
  for (const [reply, type, label] of [
    [{ code: 0, data: denied, imported: 1, skipped: 0 }, 'error', '无法确认导入结果'],
    [{ ...denied, imported: 0, skipped: 1 }, 'error', '导入失败'],
    [null, 'error', '无法确认导入结果'],
    [{ code: 206, imported: 1, skipped: 1 }, 'warning', '部分导入'],
    [{ code: 0, imported: 0, skipped: 2 }, 'info', '全部跳过'],
    [{ code: 0, imported: 2, skipped: 0 }, 'success', '导入成功']
  ]) {
    const file = { name: 'private-fixture', content: 'fixture' }
    if (builtin) {
      vm.showBuiltinImportDialog()
      vm.builtinImportContent = file.content
      vm.builtinImportFileName = file.name
    } else {
      vm.showImportDialog()
      vm.importFiles = [file]
    }
    request.post.mockClear()
    feedback.success.mockClear()
    feedback.info.mockClear()
    if (reply) request.post.mockResolvedValueOnce(reply)
    else request.post.mockRejectedValueOnce(new Error(file.name))
    await Promise.all([submit(), submit()])
    expect(calls(fingerprintImport)).toHaveLength(1)
    expect(calls(fingerprintImport)[0][1].isBuiltin).toBe(builtin ? true : undefined)
    expect(calls(fingerprintList)[0][1].isBuiltin).toBe(builtin)
    expect(calls(fingerprintImport)[0][2]).toEqual({ silentError: true })
    expect(ElMessageBox.alert).not.toHaveBeenCalled()
    const retry = ['warning', 'error'].includes(type)
    const result = vm.importResults[kind]
    if (retry) expect(result.type).toBe(type)
    else expect(result).toBeNull()
    const message = retry ? result.message : feedback[type].mock.calls[0][0]
    expect(message).toContain(label)
    expect(message).not.toContain(file.name)
    expect(builtin ? vm.builtinImportDialogVisible : vm.importDialogVisible).toBe(retry)
    expect(builtin ? vm.builtinImportLoading : vm.importLoading).toBe(false)
    if (retry) {
      expect(message).toContain('请核对第 1 个文件')
      expect(builtin ? vm.builtinImportContent : vm.importFiles[0].content).toBe(file.content)
    }
    expect(feedback.success).toHaveBeenCalledTimes(type === 'success' ? 1 : 0)
    expect(feedback.info).toHaveBeenCalledTimes(type === 'info' ? 1 : 0)
    expect(feedback.error).not.toHaveBeenCalled()
  }
})

test('多文件断开仅显示原序号，保留已确认的新增数', async () => {
  const vm = await open(Fingerprint, 'custom')
  vm.showImportDialog()
  vm.importFiles = ['first', 'second'].map(content => ({ name: 'private-fixture', content }))
  request.post.mockResolvedValueOnce({ code: 0, imported: 3, skipped: 0 })
    .mockRejectedValueOnce(new Error('private-fixture'))
  await vm.handleImportFingerprints()
  expect(vm.importDialogVisible).toBe(true)
  expect(calls(fingerprintImport).map(([, file]) => file.content)).toEqual(['first', 'second'])
  expect(ElMessageBox.alert).not.toHaveBeenCalled()
  const { message, type } = vm.importResults.custom
  expect(message).toContain('已确认新增 3 条')
  expect(message).toContain('请核对第 2 个文件')
  expect(message).not.toMatch(/private-fixture|第 1 个文件/)
  expect(type).toBe('warning')
})

test('导出读取被拒时没有下载或成功提示', async () => {
  const vm = await open(Fingerprint, 'custom')
  request.post.mockResolvedValueOnce(denied)
  await vm.handleExportFingerprints()
  expect(calls(fingerprintList)).toHaveLength(2)
  expect(vm.exportLoading).toBe(false)
  expect(saveAs).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledWith(zh.fingerprint.exportFailed)
  expect(feedback.success).not.toHaveBeenCalled()
})

const documentDraft = { id: 'fixture', templateId: 'draft', name: 'Draft', content: 'label: local',
  tags: [], enabled: false, severity: 'info' }

test.each([
  [{ code: 503, msg: 'private-fixture' }, 'validationUnavailable'],
  [{ code: 504, msg: 'private-fixture' }, 'validationTimeout'],
  [{ code: 499, msg: 'private-fixture' }, 'validationCancelled'],
  [{ code: 400, msg: '内容必须是单个 YAML 对象' }, 'invalidDocument'],
  [{ code: 400, msg: 'POC内容不能为空' }, 'pleaseEnterPocContent'],
  [{ code: 500, msg: '无法确认校验结果' }, 'validationUnknown'],
  [{ code: 0, valid: true, data: denied }, 'validationUnknown', 'saveFailed'],
  [{ code: 0, data: denied }, 'validationUnknown', 'saveFailed'],
  [{ code: 0, valid: false, error: 'private-fixture' }, 'validationUnknown', 'saveFailed'],
  [null, 'validationUnknown', 'saveFailed']
])('文档校验和保存拒绝时保留草稿与缓存 %j', async (reply, validation, save = validation) => {
  const vm = await open(Poc, 'customPoc')
  vm.showCustomPocForm(documentDraft)
  vm.aiGeneratedPocCache = 'private-fixture'
  vm.customPocFormRef = { validate: vi.fn().mockResolvedValue(true) }
  for (const [action, path, key] of [
    [vm.handleValidatePocSyntax, '/poc/custom/validateSyntax', validation],
    [vm.handleSaveCustomPoc, '/poc/custom/save', save]
  ]) {
    feedback.error.mockClear()
    if (reply) request.post.mockResolvedValueOnce(reply)
    else request.post.mockRejectedValueOnce(new Error('private-fixture'))
    await action()
    expect(calls(path)).toHaveLength(1)
    expect(calls(path)[0][2]).toEqual({ silentError: true })
    expect(vm.customPocDialogVisible).toBe(true)
    expect(vm.customPocForm.content).toBe(documentDraft.content)
    expect(vm.aiGeneratedPocCache).toBe('private-fixture')
    expect(vm.syntaxValidating).toBe(false)
    const expected = path === '/poc/custom/save' ? [zh.poc[key], 'rule-save'] : [zh.poc[key]]
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(...expected)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(calls('/poc/custom/list')).toHaveLength(1)
  }
})

async function openTextLists() {
  const data = {
    highRiskRoutes: ['Alaska', 'Canada', 'Canada', 'Peru'],
    authRequiredKeywords: [], sensitiveKeywords: [], domainBlacklist: []
  }
  request.post.mockResolvedValueOnce({ code: 0, data })
  const slots = { template: '<div><slot /></div>' }
  await open(Poc, 'jsfinderConfig', {
    ElTabs: slots, ElCard: slots, ElRow: slots, ElCol: slots, ElInput: false,
    ElTabPane: { props: ['name'], template: '<div v-if="name === \'jsfinderConfig\'"><slot /></div>' }
  })
  expect(calls('/jsfinder/config/get')).toHaveLength(1)
  return page.findAll('.jsfinder-list-card')
}

test('多组配置失败时保留输入，重试成功后显示本区域时间，继续编辑立即失效', async () => {
  const [card] = await openTextLists()
  const field = card.get('textarea')
  await field.setValue('fixture')
  expect(page.vm.listStatus.message).toBe(zh.feedback.unsaved)
  request.post.mockResolvedValueOnce({ code: 0, data: denied })
  await page.vm.handleSaveJSFinderConfig()
  expect(field.element.value).toBe('fixture')
  expect(page.vm.listStatus).toEqual({ type: 'error', message: zh.feedback.failed })
  expect(feedback.error).not.toHaveBeenCalled()
  request.post.mockResolvedValueOnce({ code: 0 }).mockResolvedValueOnce({ code: 0, data: {
    highRiskRoutes: ['fixture'], authRequiredKeywords: [], sensitiveKeywords: [], domainBlacklist: []
  } })
  await page.vm.handleSaveJSFinderConfig()
  expect(page.vm.listStatus.message).toMatch(/^已保存于 /)
  expect(feedback.success).not.toHaveBeenCalled()
  await field.setValue('next')
  expect(page.vm.listStatus.message).toBe(zh.feedback.unsaved)
})

test('匹配项徽标按展示的条目计数，保留重复行，不重复计算同一行', async () => {
  const [card] = await openTextLists()
  const input = page.get('.jsfinder-search-bar input')
  await input.setValue('a')
  const matches = card.findAll('.jsfinder-match-chip')
  expect(card.get('.jsfinder-match-badge').text()).toBe('匹配 3 项')
  expect(matches.map(entry => entry.text())).toEqual(['Alaska', 'Canada', 'Canada'])
  await input.setValue('absent')
  expect(card.find('.jsfinder-match-badge').exists()).toBe(false)
  await input.setValue('')
  expect(card.find('.jsfinder-match-strip').exists()).toBe(false)
})

test.each([0, 1, 2, 3])('多行文本编辑 %i 保留末尾空格和换行，不改变其他输入框', async index => {
  const cards = await openTextLists()
  const field = cards[index].get('textarea')
  const other = cards[(index + 1) % cards.length].get('textarea')
  const before = other.element.value
  for (const value of [' North ', ' North \n', ' North \n\nSouth ']) {
    await field.setValue(value)
    await flushPromises()
    expect(field.element.value).toBe(value)
    expect(other.element.value).toBe(before)
  }
  expect(request.post).toHaveBeenCalledOnce()
})

async function openValidationReceipt() {
  const vm = await open(Poc, 'customPoc', {
    AppDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
    ElTag: { template: '<span><slot /></span>' }
  })
  vm.pocValidateDialogVisible = true
  vm.pocValidateLoading = true
  vm.pocValidateLogs = []
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  return vm
}

const noFinding = { code: 0, status: 'SUCCESS', totalCount: 1, completedCount: 1, results: [{ matched: false }] }
test.each([
  [{ status: 'FAILURE' }, 'poc.validateFailed'],
  [{ status: 'TIMEOUT' }, 'poc.validateTimeout'],
  [{ status: 'PARTIAL' }, 'task.partial'],
  [{ status: 'FAILURE', results: [] }, 'poc.validateFailed'],
  [{ results: [] }, 'poc.validationUnknown'],
  [{ results: [{ matched: null }] }, 'poc.validationUnknown'],
  [{ totalCount: 2 }, 'task.partial'],
  [{ data: denied }, 'poc.validationUnknown'],
  [{ code: 500, msg: 'private-fixture' }, 'poc.validationUnknown'],
  [null, 'poc.validationUnknown']
])('单条回执 %j 不能在结果、日志和提示中报完成', async (extra, key) => {
  const vm = await openValidationReceipt()
  if (extra) request.post.mockResolvedValueOnce({ ...noFinding, ...extra })
  else request.post.mockRejectedValueOnce(new Error('private-fixture'))
  vm.startPollingResult('fixture')
  await vi.advanceTimersByTimeAsync(4100)
  expect(calls('/poc/queryResult')).toHaveLength(1)
  expect(vm.pocValidateLoading).toBe(false)
  const reason = i18n.global.t(key)
  expect(page.get('.validate-logs .logs-header').text()).toContain(reason)
  expect(page.get('.validate-result .result-header').text()).toContain(reason)
  expect(page.text()).not.toMatch(/未发现漏洞|验证完成|private-fixture/)
  expect(vm.pocValidateLogs.at(-1).message).toContain(reason)
  expect(feedback.info).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect([...feedback.warning.mock.calls, ...feedback.error.mock.calls]).toEqual([[reason]])
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  expect(page.get('.validate-result .result-header').text()).toContain(i18n.global.t(key))
  expect(page.text()).not.toContain(en.poc.validateCompleteNoVuln)
})

test('明确成功且未匹配的回执允许给出范围内结论', async () => {
  const vm = await openValidationReceipt()
  request.post.mockResolvedValueOnce(noFinding)
  vm.startPollingResult('fixture')
  await vi.advanceTimersByTimeAsync(2100)
  expect(page.get('.validate-result .result-header').text()).toContain(zh.poc.validateCompleteNoVuln)
  expect(vm.pocValidateLoading).toBe(false)
  expect(feedback.info).toHaveBeenCalledWith(zh.poc.validateCompleteNoVuln)
})

test('迟到的未匹配不能覆盖后一次明确失败', async () => {
  const vm = await openValidationReceipt()
  let finish
  request.post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ code: 0, status: 'FAILURE' })
  vm.startPollingResult('old')
  await vi.advanceTimersByTimeAsync(2100)
  vm.startPollingResult('new')
  await vi.advanceTimersByTimeAsync(2100)
  finish(noFinding)
  await flushPromises()
  expect(vm.pocValidateResult.status).toBe('FAILURE')
  expect(feedback.info).not.toHaveBeenCalled()
})

test('一直没有终态时停止查询并显示超时', async () => {
  const vm = await openValidationReceipt()
  request.post.mockResolvedValue({ code: 0, status: 'RUNNING' })
  vm.startPollingResult('fixture')
  await vi.advanceTimersByTimeAsync(124000)
  expect(calls('/poc/queryResult')).toHaveLength(60)
  expect(page.get('.validate-result').text()).toContain(zh.poc.validateTimeout)
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(feedback.info).not.toHaveBeenCalled()
})

test('已确认的风险记录仍然可见', async () => {
  const vm = await openValidationReceipt()
  request.post.mockResolvedValueOnce({ ...noFinding, results: [{ matched: true, details: 'receipt-1', severity: 'info' }] })
  vm.startPollingResult('fixture')
  await vi.advanceTimersByTimeAsync(2100)
  expect(page.get('.validate-result').text()).toContain(zh.poc.vulnFound)
  expect(page.get('.result-details').text()).toContain('receipt-1')
  expect(feedback.info).not.toHaveBeenCalled()
})

async function openBatch(total = 1) {
  const vm = await open(Poc, 'customPoc', {
    LogViewer: false,
    AppDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
    ElProgress: { props: ['status', 'percentage'], template: '<output :data-status="status">{{ percentage }}</output>' }
  })
  vm.templateBatchValidateDialogVisible = true
  vm.templateBatchValidateLoading = true
  vm.templateBatchValidateProgress.total = total
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  request.post.mockClear()
  return vm
}

test('所有提交都被拒绝时显示失败，保留零进度并隐藏服务端诊断', async () => {
  const vm = await openBatch(2)
  vm.templateBatchValidateLoading = false
  vm.selectedTemplates = [{ id: 'one' }, { id: 'two' }]
  vm.templateBatchValidateUrls = 'https://fixture.invalid'
  request.post.mockResolvedValue(denied)
  await vm.handleTemplateBatchValidate()
  await flushPromises()
  expect(calls('/poc/custom/validate')).toHaveLength(2)
  expect(calls('/poc/queryResult')).toHaveLength(0)
  expect(vm.templateBatchValidateLoading).toBe(false)
  expect(vm.templateBatchValidateProgress).toMatchObject({ total: 2, completed: 0, status: 'exception' })
  expect(page.get('.batch-validate-progress').text()).toContain(zh.poc.validateFailed)
  expect(page.text()).not.toContain(denied.msg)
  expect(feedback.error).toHaveBeenCalledWith(zh.poc.validateFailed)
  expect(feedback.success).not.toHaveBeenCalled()
})

const positive = { ...noFinding, results: [{ matched: true, details: 'record' }] }
test.each([
  [{ ...noFinding, status: 'FAILURE' }, 'poc.validateFailed'],
  [{ ...noFinding, status: 'TIMEOUT' }, 'poc.validateTimeout'],
  [{ ...noFinding, results: [] }, 'poc.validationUnknown'],
  [{ ...noFinding, data: denied }, 'poc.validationUnknown'],
  [denied, 'poc.validationUnknown'],
  [null, 'poc.validationUnknown']
])('批量回执 %j 未确认时进度和提示均不能报成功', async (reply, key) => {
  const vm = await openBatch()
  if (reply) request.post.mockResolvedValueOnce(reply)
  else request.post.mockRejectedValueOnce(new Error('private-fixture'))
  vm.startBatchPolling('fixture', ['one'])
  await vi.advanceTimersByTimeAsync(4100)
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(['/poc/queryResult'])
  expect(vm.templateBatchValidateLoading).toBe(false)
  expect(vm.templateBatchValidateProgress.completed).toBe(0)
  expect(vm.templateBatchValidateResults).toEqual([])
  expect(page.get('.batch-validate-progress output').attributes('data-status')).toBe('exception')
  expect(page.get('.batch-validate-progress').text()).toContain(i18n.global.t(key))
  expect(page.text()).not.toMatch(/未发现漏洞|验证完成|private-fixture/)
  expect(feedback.error).toHaveBeenCalledWith(i18n.global.t(key))
  expect(feedback.info).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  [['one', 'two'], { code: 0, status: 'FAILURE' }],
  [['one', 'two'], { code: 0, status: 'PARTIAL', results: [{ matched: null }] }],
  [['one', 'two'], { code: 0, status: 'RUNNING' }],
  [['one'], null],
  [['one', 'one'], null]
])('批量记录部分可确认时保留结果并显示部分完成 %j %j', async (ids, second) => {
  const vm = await openBatch(2)
  request.post.mockResolvedValueOnce(positive).mockResolvedValue(second)
  vm.startBatchPolling('fixture', ids)
  await vi.advanceTimersByTimeAsync(244000)
  expect(vm.templateBatchValidateLoading).toBe(false)
  expect(vm.templateBatchValidateProgress.completed).toBe(1)
  expect(vm.templateBatchValidateResults).toEqual(positive.results)
  expect(page.get('.batch-validate-progress output').attributes('data-status')).toBe('warning')
  expect(page.get('.batch-validate-progress output').text()).toBe('50')
  expect(page.get('.batch-validate-progress').text()).toContain(zh.task.partial)
  expect(feedback.warning).toHaveBeenCalledOnce()
  expect(feedback.info).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('批量记录全部确认且未匹配才允许显示成功进度', async () => {
  const vm = await openBatch(2)
  request.post.mockResolvedValue(noFinding)
  vm.startBatchPolling('fixture', ['one', 'two'])
  await vi.advanceTimersByTimeAsync(4100)
  expect(vm.templateBatchValidateProgress.completed).toBe(2)
  expect(page.get('.batch-validate-progress output').attributes('data-status')).toBe('success')
  expect(feedback.info).toHaveBeenCalledWith(expect.stringContaining('未发现漏洞'))
})

test('关闭批量记录后迟到的结果不得跨批次污染新记录', async () => {
  const vm = await openBatch()
  let finish
  request.post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ code: 0, status: 'FAILURE' })
  vm.startBatchPolling('old', ['one'])
  await vi.advanceTimersByTimeAsync(2100)
  vm.handleBatchValidateDialogClose()
  vm.templateBatchValidateLoading = true
  vm.startBatchPolling('new', ['two'])
  finish(positive)
  await vi.advanceTimersByTimeAsync(2100)
  expect(vm.templateBatchValidateResults).toEqual([])
  expect(feedback.error).toHaveBeenCalledWith(zh.poc.validateFailed)
  expect(feedback.success).not.toHaveBeenCalled()
})

async function openAssetRecord(total = 1) {
  const vm = await openBatch()
  vm.templateBatchValidateDialogVisible = false
  vm.scanAssetsDialogVisible = true
  vm.scanAssetsStarted = true
  vm.scanAssetsLoading = true
  vm.scanAssetsProgress.total = total
  vm.scanAssetsTaskIds = ['record']
  return vm
}

test.each([
  [{ ...noFinding, status: 'FAILURE' }, 'exception', 'poc.validateFailed'],
  [{ ...noFinding, status: 'TIMEOUT' }, 'exception', 'poc.validateTimeout'],
  [{ ...noFinding, results: [] }, 'exception', 'poc.validationUnknown'],
  [{ ...positive, status: 'PARTIAL' }, 'warning', 'task.partial'],
  [denied, 'exception', 'poc.validationUnknown'],
  [null, 'exception', 'poc.validationUnknown']
])('存量资产回执 %j 不得推断为全部未匹配', async (reply, status, key) => {
  const vm = await openAssetRecord(2)
  if (reply) request.post.mockResolvedValueOnce(reply)
  else request.post.mockRejectedValueOnce(new Error('private-fixture'))
  vm.startScanAssetsPoll()
  await vi.advanceTimersByTimeAsync(4100)
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(['/poc/queryResult'])
  expect(vm.scanAssetsLoading).toBe(false)
  expect(vm.scanAssetsProgress.completed).toBe(status === 'warning' ? 1 : 0)
  expect(vm.scanAssetsProgress.vulnCount).toBe(status === 'warning' ? 1 : 0)
  const progress = page.get('.scan-assets-progress')
  expect(progress.get('output').attributes('data-status')).toBe(status)
  expect(progress.text()).toContain(i18n.global.t(key))
  expect(progress.text()).not.toMatch(/扫描完成|未发现漏洞|private-fixture/)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.info).not.toHaveBeenCalled()
})

test.each([[1, 'success'], [2, 'warning']])('存量资产总数 %i 与一条结果比对，日志计数不能代替回执', async (total, status) => {
  const vm = await openAssetRecord(total)
  vm.scanAssetsProgress.vulnCount = 9
  request.post.mockResolvedValueOnce(noFinding)
  vm.startScanAssetsPoll()
  await vi.advanceTimersByTimeAsync(2100)
  expect(vm.scanAssetsProgress.vulnCount).toBe(0)
  expect(vm.scanAssetsProgress.completed).toBe(1)
  expect(page.get('.scan-assets-progress output').attributes('data-status')).toBe(status)
  expect(feedback.info).toHaveBeenCalledTimes(total === 1 ? 1 : 0)
})

test('关闭资产记录后不再采信旧响应', async () => {
  const vm = await openAssetRecord()
  let finish
  request.post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  vm.startScanAssetsPoll()
  await vi.advanceTimersByTimeAsync(2100)
  vm.handleScanAssetsDialogClose()
  finish(noFinding)
  await flushPromises()
  expect(vm.scanAssetsProgress.completed).toBe(0)
  expect(vm.scanAssetsLogs).toEqual([])
  expect(feedback.success).not.toHaveBeenCalled()
})

test('空资产清单单独说明没有可用目标，不读取结果', async () => {
  const vm = await openAssetRecord(0)
  vm.scanAssetsTaskIds = []
  vm.startScanAssetsPoll()
  await vi.advanceTimersByTimeAsync(4100)
  expect(request.post).not.toHaveBeenCalled()
  expect(page.get('.scan-assets-progress').text()).toContain(zh.asset.noValidTargets)
  expect(feedback.info).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

async function openPersistentRecord(extra) {
  localStorage.setItem('token', 'fixture')
  localStorage.setItem('userId', 'test')
  localStorage.setItem('cscan:login-session', 'login')
  if (extra) {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    sessionCache('poc').set(JSON.stringify({
      status: 'running', batchId: 'fixture', urls: 'https://fixture.invalid', scope: 'all',
      total: 1, completed: 0, savedAt: Date.now(), ...extra
    }))
  }
  return open(Poc, 'customPoc', {
    ElCard: { template: '<article><slot/></article>' },
    ElButton: { template: '<button><slot/></button>' }
  })
}

test.each([
  [{ ...noFinding, status: 'FAILURE' }, 'failed', 'poc.validateFailed'],
  [{ ...noFinding, status: 'TIMEOUT' }, 'failed', 'poc.validateTimeout'],
  [{ ...positive, status: 'PARTIAL' }, 'partial', 'task.partial'],
  [{ ...positive, totalCount: 3 }, 'partial', 'task.partial'],
  [{ ...noFinding, results: [] }, 'failed', 'poc.validationUnknown'],
  [{ ...noFinding, data: denied }, 'failed', 'poc.validationUnknown'],
  [denied, 'failed', 'poc.validationUnknown'],
  [null, 'failed', 'poc.validationUnknown']
])('常驻记录 %j 刷新前后状态一致，失败记录不会缓存为成功', async (reply, status, key) => {
  let vm = await openPersistentRecord({})
  if (reply) request.post.mockResolvedValueOnce(reply)
  else request.post.mockRejectedValueOnce(new Error('private-fixture'))
  await vi.advanceTimersByTimeAsync(4100)
  for (const refresh of [false, true]) {
    if (refresh) {
      page.unmount()
      vm = await openPersistentRecord()
      await vi.advanceTimersByTimeAsync(4100)
    }
    expect(vm.persistentTask.status).toBe(status)
    expect(vm.globalBatchValidateLoading).toBe(false)
    expect(vm.globalBatchValidateResults).toEqual(status === 'partial' ? positive.results : [])
    const bar = page.get('.persistent-task-bar').text()
    expect(bar).toContain(i18n.global.t(key))
    if (status === 'partial') expect(bar).toContain('查看结果')
    expect(bar).not.toMatch(/已完成|private-fixture/)
    expect(feedback.info).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
  }
  expect(calls('/poc/queryResult')).toHaveLength(1)
  expect(JSON.parse(sessionCache('poc').get()).status).toBe(status)
})

test.each([[], [{ matched: null }], [{ matched: false }]])('旧版仅按停止标记完成的缓存 %j 不作为成功证据', async results => {
  const vm = await openPersistentRecord({ status: 'completed', completed: 1, results })
  expect(vm.persistentTask.status).not.toBe('completed')
  expect(page.get('.persistent-task-bar').text()).not.toContain('已完成')
  expect(calls('/poc/queryResult')).toHaveLength(0)
})

test('一个目标多条明确回执刷新后仍可查看，打开另一张草稿不清空结果', async () => {
  let vm = await openPersistentRecord({})
  const results = [...positive.results, ...noFinding.results]
  request.post.mockResolvedValueOnce({ ...noFinding, totalCount: 2, completedCount: 2, results })
  await vi.advanceTimersByTimeAsync(4100)
  expect(vm.persistentTask).toMatchObject({ status: 'completed', total: 2, completed: 2, matched: 1 })
  page.unmount()
  vm = await openPersistentRecord()
  expect(vm.persistentTask).toMatchObject({ status: 'completed', total: 2, matched: 1 })
  vm.showGlobalBatchValidateDialog()
  expect(vm.globalBatchValidateResults).toEqual(results)
  expect(sessionCache('poc').get()).not.toContain('fixture.invalid')
})

test.each(['dismiss', 'session', 'unmount'])('常驻记录 %s 后迟到的响应不能恢复结果或提示成功', async action => {
  const vm = await openPersistentRecord({})
  let finish
  request.post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await vi.advanceTimersByTimeAsync(2100)
  if (action === 'dismiss') vm.dismissPersistentTask()
  if (action === 'session') localStorage.setItem('cscan:login-session', 'next')
  if (action === 'unmount') page.unmount()
  finish(noFinding)
  await vi.advanceTimersByTimeAsync(4100)
  expect(calls('/poc/queryResult')).toHaveLength(1)
  expect(feedback.info).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  if (action !== 'unmount') expect(sessionCache('poc').get()).toBeNull()
})

const documentRow = templateId => ({ templateId, content: 'fixture text' })

test.each([['same', 'same'], ['a/b', 'a:b'], ['Text', 'text']])(
  '归档文件名冲突 %s 和 %s 时中止下载，不得覆盖后报成功', async (first, second) => {
    const vm = await open(Poc, 'customPoc')
    vm.customPocs = [documentRow(first), documentRow(second)]
    vm.pocPagination.total = 2
    await vm.handleExportPocs()
    expect(saveAs).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).toHaveBeenCalledWith(zh.poc.exportConflict)
    expect(vm.exportPocLoading).toBe(false)
  }
)

test.each([
  ['首批截断', { code: 0, list: Array.from({ length: 100 }, (_, i) => documentRow(String(i))), total: 139 }],
  ['总数变动', { code: 0, list: [documentRow('one')], total: 1 }],
  ['查询失败', denied]
])('归档清单不完整时拒绝下载当前页 %s', async (_, response) => {
  const vm = await open(Poc, 'customPoc')
  vm.customPocs = [documentRow('one')]
  vm.pocPagination.total = 139
  request.post.mockResolvedValueOnce(response)
  await vm.handleExportPocs()
  expect(saveAs).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledWith(zh.poc.exportIncomplete)
  expect(vm.exportPocLoading).toBe(false)
})

test('归档清单完整且无同名冲突时保留正常下载', async () => {
  const vm = await open(Poc, 'customPoc')
  vm.customPocs = [documentRow('first'), documentRow('second')]
  vm.pocPagination.total = 2
  await vm.handleExportPocs()
  expect(saveAs).toHaveBeenCalledOnce()
  expect(feedback.success).toHaveBeenCalledWith(i18n.global.t('poc.exportedPocs', { count: 2 }))
})

test.each(['dirscan', 'subdomain', 'weakpass'])('字典保存阻止空白与重复写入 %s', async type => {
  const vm = await open(Poc, 'customPoc')
  const form = vm[type + 'DictForm']
  const submit = vm['handleSave' + type[0].toUpperCase() + type.slice(1) + 'Dict']
  vm[type + 'DictFormRef'] = { validate: vi.fn().mockResolvedValue(true) }
  request.post.mockClear().mockResolvedValue(denied)
  for (const fields of [{ name: '  ', content: 'fixture' }, { name: 'fixture', content: ' \n' }]) {
    Object.assign(form, fields)
    await submit()
  }
  expect(request.post).not.toHaveBeenCalled()
  form.content = 'fixture'
  await Promise.all([submit(), submit(), submit()])
  const path = '/' + type + '/dict/save'
  expect(calls(path)).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  await submit()
  expect(calls(path)).toHaveLength(2)
})

test('端口设置保存失败保留草稿及原因，成功后只显示时间', async () => {
  const vm = await open(Fingerprint, 'custom')
  request.get.mockResolvedValueOnce({ code: 0, data: { httpPorts: [], httpsPorts: [], nonHttpPorts: [] } })
  await vm.loadWebPortsConfig()
  vm.webPortsConfig.httpPortsText = '80'
  request.post.mockRejectedValueOnce(new Error('private-fixture'))
  await vm.handleSaveWebPortsConfig()
  expect(vm.portStatus).toEqual({ type: 'error', message: zh.feedback.connectionFailed })
  expect(vm.webPortsConfig.httpPortsText).toBe('80')
  request.post.mockResolvedValueOnce({ code: 0 })
  await vm.handleSaveWebPortsConfig()
  expect(vm.portStatus.message).toMatch(/^已保存于 /)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['handleToggleEnabled', 'handleToggleActiveFingerprintEnabled', 'handleToggleHttpServiceEnabled'])(
  '%s 在失败时恢复开关，只在确认后显示对应行的勾选', async method => {
    const vm = await open(Fingerprint, 'custom')
    const row = { id: 'sample', enabled: true }
    request.post.mockResolvedValueOnce({ code: 0, data: denied })
    await vm[method](row)
    expect(row.enabled).toBe(false)
    expect(vm.actions.has(row)).toBe(false)
    expect(feedback.error).toHaveBeenCalledWith(zh.feedback.statusFailed, 'fingerprint-status-sample')
    row.enabled = true
    request.post.mockResolvedValueOnce({ code: 0 })
    await vm[method](row)
    expect(vm.actions.has(row)).toBe(true)
    expect(feedback.success).not.toHaveBeenCalled()
  }
)

test.each(['0', '-5', '65536', '80.5', '1abc', '3e2'])('保存端口配置时不得截断或丢弃非法值 %s', async invalid => {
  const vm = await open(Fingerprint, 'custom')
  request.get.mockResolvedValueOnce({ code: 0, data: { httpPorts: [], httpsPorts: [], nonHttpPorts: [] } })
  await vm.loadWebPortsConfig()
  expect(vm.webPortsReady).toBe(true)
  request.post.mockClear().mockResolvedValue(denied)
  const original = '1, ' + invalid
  vm.webPortsConfig.httpPortsText = original
  await vm.handleSaveWebPortsConfig()
  expect(request.post).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledWith(zh.fingerprint.invalidPortEntry)
  vm.addCommonHttpPorts()
  expect(vm.webPortsConfig.httpPortsText).toBe(original)
})
