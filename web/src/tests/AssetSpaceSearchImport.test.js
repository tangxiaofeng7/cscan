import { afterEach, describe, expect, test, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import AssetSpaceSearch from '@/views/AssetSpaceSearch.vue'
import AppDrawer from '@/components/common/AppDrawer.vue'
import { importAssets } from '@/api/asset'
import { useUserStore } from '@/stores/user'

vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({}) }))
const refresh = vi.hoisted(() => vi.fn())
vi.mock('@/components/asset/AssetInventoryCardView.vue', () => ({
  default: { template: '<div />', methods: { refresh } }
}))
vi.mock('@/components/asset/GlobalAttackSurfaceView.vue', () => ({ default: {} }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/api/asset', () => ({ importAssets: vi.fn().mockResolvedValue({ code: 0 }) }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/task', () => ({ getTaskList: vi.fn() }))

let wrapper
function form(role = 'admin', orgId = 'org') {
  useUserStore.mockReturnValue(reactive({
    role, isAdmin: role !== 'viewer', menu: true, loginRevision: 1,
    canAccess(path, adminOnly) {
      return this.menu && path === '/asset-management/space-search' && adminOnly === true
    }
  }))
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  wrapper = shallowMount(AssetSpaceSearch, { global: {
    plugins: [i18n, ElementPlus], stubs: { AssetInventoryCardView: false }
  } })
  wrapper.vm.importOrganizations = [{ id: 'org', status: 'enable' }]
  wrapper.vm.addForm.orgId = orgId
  return wrapper.vm
}

afterEach(() => {
  wrapper?.unmount()
  refresh.mockReset()
  vi.clearAllMocks()
  vi.restoreAllMocks()
})

describe('手动添加的管理权限', () => {
  test.each([['viewer', true], ['custom-admin', false]])('%s 无管理权限时不显示导入框也不能提交', async (role, menu) => {
    const vm = form(role)
    useUserStore().menu = menu
    vm.openAddDialog()
    await nextTick()
    expect(wrapper.findComponent(AppDrawer).exists()).toBe(false)
    expect(vm.addDialogVisible).toBe(false)
    vm.addForm.targets = 'first.example'
    await vm.handleAddSubmit()
    expect(importAssets).not.toHaveBeenCalled()
  })

  test.each([
    ['切换会话', user => { user.loginRevision++ }],
    ['撤销后恢复菜单', user => { user.menu = false; user.menu = true }]
  ])('%s 后清除导入框，旧回执不能写入新表单', async (_, change) => {
    const vm = form('custom-admin', '')
    const pending = Promise.withResolvers()
    importAssets.mockReturnValueOnce(pending.promise)
    const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
    vm.openAddDialog()
    vm.addForm.targets = 'first.example'
    const previous = vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledOnce()
    change(useUserStore())
    expect(vm.addDialogVisible).toBe(false)
    expect(vm.addForm.targets).toBe('')
    vm.openAddDialog()
    vm.addForm.targets = 'second.example'
    pending.resolve({ code: 0, total: 1, newCount: 1, skipCount: 0, errorCount: 0, rows: [{ index: 0, status: 'created' }] })
    await previous
    expect(vm.addDialogVisible).toBe(true)
    expect(vm.addForm.targets).toBe('second.example')
    expect(success).not.toHaveBeenCalled()
  })
})

describe('导入回执与重试', () => {
  test.each(['timeout', 'malformed', '500', '200', 'nested'])('导入 %s 后强制重读，人工逐行核对前禁止再次提交并保留输入', async failure => {
    const vm = form('custom-admin', '')
    vm.openAddDialog()
    const input = 'first.invalid\nsecond.invalid'
    vm.addForm.targets = input
    const read = Promise.withResolvers()
    refresh.mockReturnValueOnce(read.promise).mockResolvedValueOnce(true)
    if (failure === 'timeout') importAssets.mockRejectedValueOnce(new Error('timeout'))
    else if (failure === 'nested') importAssets.mockResolvedValueOnce({
      code: 0, total: 2, newCount: 2, skipCount: 0, errorCount: 0, data: { code: 500 },
      rows: [{ index: 0, status: 'created' }, { index: 1, status: 'created' }]
    })
    else importAssets.mockResolvedValueOnce({ code: Number(failure) || 0 })
    const first = vm.handleAddSubmit()
    await nextTick()
    read.resolve(false)
    await first
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledOnce()
    expect(refresh).toHaveBeenCalledOnce()
    expect(vm.addForm.targets).toBe(input)
    vm.addDialogVisible = false
    vm.openAddDialog()
    expect(vm.addForm.targets).toBe(input)
    await vm.verifyImport()
    expect(refresh).toHaveBeenCalledTimes(2)
    expect(vm.importCheck).toBe('checked')
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledOnce()
    vm.importReviewed = true
    vm.addForm.targets = 'second.invalid'
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledOnce()
    vm.importReviewed = true
    importAssets.mockResolvedValueOnce({ code: 0, total: 1, newCount: 1, errorCount: 0, skipCount: 0, rows: [{ index: 0, status: 'created' }] })
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledTimes(2)
    expect(importAssets).toHaveBeenLastCalledWith({ targets: ['second.invalid'] })
  })

  test('导入核对回读尚未返回时不可重发，切换账号使旧回读失效', async () => {
    const vm = form('custom-admin', '')
    vm.openAddDialog()
    vm.addForm.targets = 'first.invalid'
    const read = Promise.withResolvers()
    refresh.mockReturnValueOnce(read.promise)
    importAssets.mockRejectedValueOnce(new Error('timeout'))
    const first = vm.handleAddSubmit()
    await nextTick()
    await nextTick()
    expect(refresh).toHaveBeenCalledOnce()
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledOnce()
    useUserStore().loginRevision++
    vm.openAddDialog()
    vm.addForm.targets = 'second.invalid'
    read.resolve(true)
    await first
    expect(vm.importCheck).toBe('')
    expect(vm.addForm.targets).toBe('second.invalid')
  })

  test('明确拒绝的导入可在修正后重新提交', async () => {
    const vm = form('custom-admin', '')
    vm.openAddDialog()
    vm.addForm.targets = 'first.invalid'
    importAssets.mockResolvedValueOnce({ code: 400 }).mockResolvedValueOnce({ code: 400 })
    await vm.handleAddSubmit()
    vm.addForm.targets = 'second.invalid'
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledTimes(2)
  })

  test('主记录已保存但历史待补齐，只重试未完成行并识别补齐回执', async () => {
    const vm = form()
    vm.addDialogVisible = true
    vm.addForm.targets = 'new.example\npending.example'
    importAssets.mockResolvedValueOnce({
      code: 207, total: 2, newCount: 1, skipCount: 0, errorCount: 0, pendingCount: 1,
      rows: [{ index: 0, status: 'created' }, { index: 1, status: 'pending' }],
    })
    await vm.handleAddSubmit()
    expect(vm.addForm.targets).toBe('pending.example')
    expect(vm.importSummary).toContain('保留原归属和地址关联')
    expect(vm.addErrors).toMatchObject([{ line: 2, message: expect.stringContaining('待补齐') }])
    importAssets.mockResolvedValueOnce({
      code: 0, total: 1, newCount: 0, skipCount: 0, errorCount: 0, repairedCount: 1,
      rows: [{ index: 0, status: 'repaired' }],
    })
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenLastCalledWith({ orgId: 'org', targets: ['pending.example'] })
    expect(vm.importSummary).toContain('已补齐原记录（保留原归属和地址关联）')
    expect(vm.addDialogVisible).toBe(false)
  })

  test('部分失败仅保留失败行、原行号、已知地址和组织，重试不重发成功项', async () => {
    const vm = form()
    vm.addDialogVisible = true
    vm.addForm.targets = 'first.example\n# 提示\nsecond.example\t192.0.2.7\nthird.example'
    importAssets.mockResolvedValueOnce({
      code: 207, total: 3, newCount: 1, skipCount: 1, errorCount: 1,
      rows: [{ index: 0, status: 'created' }, { index: 1, status: 'failed', message: '保存失败' }, { index: 2, status: 'skipped' }],
    })
    const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    await vm.handleAddSubmit()
    expect(warning).toHaveBeenCalledWith(expect.stringContaining('新增 1 · 已存在 1 · 失败 1'))
    expect(vm.addDialogVisible).toBe(true)
    expect(vm.addForm.targets).toBe('second.example\t192.0.2.7')
    expect(vm.addErrors).toMatchObject([{ line: 3, message: '保存失败' }])
    importAssets.mockResolvedValueOnce({ code: 0, total: 1, newCount: 1, skipCount: 0, errorCount: 0, rows: [{ index: 0, status: 'created' }] })
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenLastCalledWith({
      orgId: 'org', targets: ['second.example'], addressBindings: [{ target: 'second.example', ip: '192.0.2.7' }],
    })
    expect(vm.addDialogVisible).toBe(false)
    expect(vm.addForm.targets).toBe('')
  })

  test.each([
    ['全失败', 422, 0, 1, 'failed', 'error'],
    ['旧错误响应为业务码 0', 0, 0, 1, 'failed', 'error'],
    ['全重复', 0, 1, 0, 'skipped', 'info'],
  ])('%s 保留输入且不提示新增成功', async (_, code, skipCount, errorCount, status, tone) => {
    const vm = form()
    vm.addDialogVisible = true
    vm.addForm.targets = 'first.example'
    const resultFeedback = vi.spyOn(feedback, tone).mockImplementation(() => {})
    const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
    importAssets.mockResolvedValueOnce({ code, total: 1, newCount: 0, skipCount, errorCount, rows: [{ index: 0, status }] })
    await vm.handleAddSubmit()
    expect(resultFeedback).toHaveBeenCalled()
    expect(success).not.toHaveBeenCalled()
    expect(vm.addDialogVisible).toBe(true)
    expect(vm.addForm.targets).toBe('first.example')
  })

  test('明细数量与总数冲突，保留全部输入', async () => {
    const vm = form()
    vm.addForm.targets = 'first.example\nsecond.example'
    importAssets.mockResolvedValueOnce({ code: 0, total: 2, newCount: 2, skipCount: 0, errorCount: 0, rows: [{ index: 0, status: 'created' }] })
    await vm.handleAddSubmit()
    expect(vm.addForm.targets).toBe('first.example\nsecond.example')
  })
})

describe('手动添加资产的已知 IPv4 关联', () => {
  test.each([
    ['192.0.2.0/28', 'importNoRange'], ['192.0.2.1-192.0.2.5', 'importNoRange'],
    ['192.0.2.1 - 192.0.2.5', 'importNoRange'], ['2001:db8::1', 'importNoIPv6'],
    ['https://[2001:db8::1]/', 'importNoIPv6'], ['ftp://x.example.test', 'importHttpOnly'],
    ['bad host!!', 'importInvalidTarget'], ['<b>x</b>', 'importInvalidTarget'],
    ['example.test:80oops', 'importInvalidPort'], ['example.test:65536', 'importInvalidPort']
  ])('手工导入校验只接受单个地址并说明原因 %s', async (value, key) => {
    const vm = form()
    vm.addForm.targets = 'valid.example\n' + value
    await vm.handleAddSubmit()
    expect(importAssets).not.toHaveBeenCalled()
    expect(zhCN.asset[key]).toBeTruthy()
    expect(vm.addErrors).toEqual([expect.objectContaining({ line: 2, message: zhCN.asset[key] })])
    expect(vm.addForm.targets).toBe('valid.example\n' + value)
  })

  test('手工导入校验仅规范协议大小写，保留原行与关联', async () => {
    const vm = form()
    vm.addForm.targets = 'HTTPS://Gamma.Example.Test:443\nHtTp://Foo.example/CasePath 192.0.2.1'
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledWith({
      orgId: 'org',
      targets: ['https://Gamma.Example.Test:443', 'http://Foo.example/CasePath'],
      addressBindings: [{ target: 'http://Foo.example/CasePath', ip: '192.0.2.1' }]
    })
  })

  test('保留原 URL、单列和行顺序，只发送用户填写的关联', async () => {
    const vm = form()
    const url = 'https://Portal.example:8443/Orders?view=1'
    const ip = '192.0.2.10'
    vm.addForm.targets = ['# 备注', url + '\t' + ip, '', 'portal.example:80', 'portal.example   ' + ip, url + ' ' + ip].join('\r\n')
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledWith({
      orgId: 'org',
      targets: [url, 'portal.example:80', 'portal.example', url],
      addressBindings: [{ target: url, ip }, { target: 'portal.example', ip }]
    })
  })

  test('自定义管理员单列导入不附加任何可选字段', async () => {
    const vm = form('custom-admin', '')
    vm.addForm.targets = '  192.0.2.10:80 \n# 备注\nportal.example\n'
    await vm.handleAddSubmit()
    expect(importAssets).toHaveBeenCalledWith({ targets: ['192.0.2.10:80', 'portal.example'] })
  })

  test.each([['admin', ''], ['custom-admin', 'org']])('无有效内置管理员和组织组合时拦截第二列 (%s, %s)', async (role, orgId) => {
    const vm = form(role, orgId)
    vm.addForm.targets = 'portal.example 192.0.2.10'
    await vm.handleAddSubmit()
    expect(vm.addErrors).toHaveLength(1)
    expect(importAssets).not.toHaveBeenCalled()
  })

  test('同名域名跨协议、端口和路径冲突时拒绝整批并保留行号', async () => {
    const vm = form()
    vm.addForm.targets = 'https://Portal.example:8443/a 192.0.2.10\n\n# 备注\nhttp://portal.example/b 192.0.2.11'
    await vm.handleAddSubmit()
    expect(vm.addErrors).toMatchObject([{ line: 4, message: expect.stringContaining('portal.example') }])
    expect(importAssets).not.toHaveBeenCalled()
  })

  test.each([
    '192.0.2.10 192.0.2.10', 'https://192.0.2.10/path 192.0.2.10', 'http://[2001:db8::1] 192.0.2.10',
    '*.example 192.0.2.10', 'https://user@portal.example 192.0.2.10', 'portal.example 2001:db8::1',
    'portal.example 192.0.2.256', 'portal.example 192.0.2.01', 'portal.example 192.0.2.10 extra'
  ])('拒绝无效关联 %s', row => {
    expect(form().parseImportRows(row).errors).toHaveLength(1)
  })
})
