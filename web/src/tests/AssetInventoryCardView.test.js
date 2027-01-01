import { describe, test, expect, vi, beforeEach } from 'vitest'
import { reactive } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElTable } from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { getAssetTargetList, deleteAssetTarget } from '@/api/asset'
import InventoryArchiveDialog from '@/components/asset/InventoryArchiveDialog.vue'
import AssetInventoryCardView from '@/components/asset/AssetInventoryCardView.vue'

const h = vi.hoisted(() => ({
  calls: { targetList: 0 },
  row: {
    id: 'domain:example.com',
    targetType: 'domain',
    targetValue: 'example.com',
    labels: ['重保', '客户A'],
    memo: '核心资产，变更需审批',
    colorTag: '#f56c6c',
    scanStatus: 'completed',
    totalAssetServices: 3,
    lastScanTime: Date.now(),
  },
  resp: { code: 0, msg: 'success', total: 1 },
}))

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/stores/user', () => ({
  useUserStore: vi.fn(() => ({ isAdmin: true, loginRevision: 1, canAccess: () => true }))
}))
vi.mock('@/api/asset', () => ({
  getAssetTargetList: vi.fn(() => {
    h.calls.targetList++
    return Promise.resolve({ ...h.resp, list: [h.row] })
  }),
  deleteAssetTarget: vi.fn(() => Promise.resolve({ code: 0 })),
}))

const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })

function mounted() {
  return mount(AssetInventoryCardView, {
    global: { plugins: [i18n, ElementPlus] },
  })
}

describe('AssetInventoryCardView 目标列表', () => {
  beforeEach(() => {
    h.calls.targetList = 0
  })

  test('仅获新建权限时展示进入任务表单的按钮，撤销后立即隐藏', async () => {
    const wrapper = mounted()
    await flushPromises()
    const create = () => wrapper.findAll('button').find(button => button.text() === zhCN.menu.TaskCreate)
    expect(create()).toBeUndefined()
    await wrapper.setProps({ canCreateTask: true })
    await create().trigger('click')
    expect(wrapper.emitted('start-scan')).toEqual([[[]]])
    await wrapper.setProps({ canCreateTask: false })
    expect(create()).toBeUndefined()
    wrapper.unmount()
  })

  test('挂载即拉取目标列表并渲染目标行', async () => {
    const wrapper = mounted()
    await flushPromises()

    expect(h.calls.targetList).toBeGreaterThanOrEqual(1)
    expect(wrapper.text()).toContain('example.com')
    wrapper.unmount()
  })

  test('内层错误夹带已选记录时撤销旧选择并阻止归档', async () => {
    const view = mounted()
    try {
      await flushPromises()
      view.vm.handleSelectionChange([h.row])
      getAssetTargetList.mockResolvedValueOnce({ code: 0, data: { code: 500, list: [h.row], total: 1 } })
      await view.vm.fetchData()
      await flushPromises()
      expect(view.vm.selectedRows).toHaveLength(0)
      expect(view.text()).toContain('目标列表加载失败')
      expect(view.text()).not.toContain(h.row.targetValue)
      await view.get('.el-alert button').trigger('click')
      await flushPromises()
      expect(view.text()).toContain(h.row.targetValue)
    } finally { view.unmount() }
  })

  test('目标行渲染标签/备注/颜色标记', async () => {
    const wrapper = mounted()
    await flushPromises()

    const labels = wrapper.findAll('.row-label-tag').map(n => n.text())
    expect(labels).toEqual(expect.arrayContaining(['重保', '客户A']))
    expect(wrapper.find('.target-memo').text()).toContain('核心资产')
    expect(wrapper.find('.color-dot').attributes('style')).toContain('#f56c6c')
    wrapper.unmount()
  })

  test('行点击 emit view-target 携带目标 ID', async () => {
    const wrapper = mounted()
    await flushPromises()

    wrapper.findComponent(ElTable).vm.$emit('row-click', h.row)
    expect(wrapper.emitted('view-target')).toEqual([['domain:example.com']])
    wrapper.unmount()
  })

  test('画笔按钮 emit edit-target 且不触发行跳转', async () => {
    const wrapper = mounted()
    await flushPromises()

    await wrapper.find('.edit-icon').trigger('click')
    expect(wrapper.emitted('edit-target')).toEqual([['domain:example.com']])
    expect(wrapper.emitted('view-target')).toBeUndefined()
    wrapper.unmount()
  })
})

describe('目标列表的组织筛选', () => {
  const verified = { code: 0, verifiedOrgId: 'east', selectionVerified: true, total: 1, list: [h.row] }
  const east = { id: 'east', name: '东区', status: 'enable' }
  const directory = (...list) => ({ code: 0, total: list.length, list })

  beforeEach(() => { request.post.mockReset() })

  async function selectEast(view) {
    await flushPromises()
    request.post.mockResolvedValueOnce(directory(east))
    await view.vm.openOrganizations(true)
    getAssetTargetList.mockResolvedValueOnce(verified)
    view.vm.orgFilter = east.id
    await flushPromises()
    expect(view.get('.org-filter').text()).toContain(east.name)
    expect(view.vm.list).toEqual([h.row])
    view.vm.handleSelectionChange([h.row])
    getAssetTargetList.mockClear()
  }

  test('首次展开才加载，失败可重试，分页读完后仅提供已启用的组织', async () => {
    const view = mounted()
    try {
      await flushPromises()
      expect(request.post).not.toHaveBeenCalled()
      const disabled = Array.from({ length: 100 }, (_, i) => ({ id: String(i), name: '停用' + i, status: 'disable' }))
      request.post.mockRejectedValueOnce(new Error('offline'))
        .mockResolvedValueOnce({ code: 0, total: 101, list: disabled })
        .mockResolvedValueOnce({ code: 0, total: 101, list: [east] })
        .mockResolvedValueOnce(directory({ ...east, name: '新东区' }))
      await view.vm.openOrganizations(true)
      expect(view.vm.orgsUnavailable).toBe(true)
      await view.vm.openOrganizations(true)
      expect(request.post).toHaveBeenLastCalledWith('/organization/list', { page: 2, pageSize: 100 })
      expect(view.vm.enabledOrgs).toEqual([east])
      expect(view.vm.orgsUnavailable).toBe(false)
      await view.vm.openOrganizations(false)
      expect(request.post).toHaveBeenCalledTimes(3)
      await view.vm.openOrganizations(true)
      expect(request.post).toHaveBeenCalledTimes(4)
      expect(view.vm.enabledOrgs.map(org => org.name)).toEqual(['新东区'])
    } finally { view.unmount() }
  })

  test.each([
    ['读取失败', { code: 500 }, zhCN.task.orgUnavailable],
    ['权限拒绝', { code: 403 }, zhCN.task.orgUnavailable],
    ['已停用', directory({ ...east, status: 'disable' }), zhCN.common.disabled],
    ['已删除', directory({ id: 'west', name: east.name, status: 'enable' }), zhCN.task.reviewOrgUnknown]
  ])('重开时已选组织%s，保留编号，移除旧结果与勾选，重新核实前不扩大查询', async (_, result, warning) => {
    const view = mounted()
    try {
      await selectEast(view)
      request.post.mockResolvedValueOnce(result)
      await view.vm.openOrganizations(true)
      await flushPromises()
      expect(view.vm.orgFilter).toBe('east')
      expect(view.vm.list).toEqual([])
      expect(view.vm.total).toBe(0)
      expect(view.vm.selectedRows).toEqual([])
      expect(view.vm.loading).toBe(false)
      expect(view.text()).not.toContain(h.row.targetValue)
      expect(view.get('.org-filter').text()).not.toContain(east.name)
      expect(view.get('.org-warning').text()).toContain(warning)
      expect(view.get('.org-warning').text()).toContain(east.id)
      await view.vm.handleSearch()
      expect(await view.vm.refresh()).toBe(false)
      expect(getAssetTargetList).not.toHaveBeenCalled()
      request.post.mockResolvedValueOnce(directory({ ...east, name: '东区新名' }))
      getAssetTargetList.mockResolvedValueOnce(verified)
      await view.get('.org-warning button').trigger('click')
      await flushPromises()
      expect(view.get('.org-filter').text()).toContain('东区新名')
      expect(getAssetTargetList).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ orgId: east.id, refresh: true }))
      expect(view.vm.list).toEqual([h.row])
      expect(view.find('.org-warning').exists()).toBe(false)
    } finally { view.unmount() }
  })

  test('再次展开以最新组织名和查询为准，旧组织回执与旧台账迟到不能覆盖', async () => {
    const view = mounted()
    try {
      await selectEast(view)
      const oldRows = Promise.withResolvers()
      const oldOrgs = Promise.withResolvers()
      const fresh = { ...h.row, targetValue: '最新内容' }
      getAssetTargetList.mockReturnValueOnce(oldRows.promise).mockResolvedValueOnce({ ...verified, list: [fresh] })
      const old = view.vm.refresh()
      request.post.mockReturnValueOnce(oldOrgs.promise).mockResolvedValueOnce(directory({ ...east, name: '最新组织' }))
      const previous = view.vm.openOrganizations(true)
      await flushPromises()
      expect(view.vm.loadingOrgs).toBe(true)
      expect(view.vm.list).toEqual([])
      expect(view.vm.selectedRows).toEqual([])
      await view.vm.openOrganizations(false)
      await view.vm.openOrganizations(true)
      oldOrgs.resolve(directory({ ...east, name: '过期组织' }))
      oldRows.resolve(verified)
      await previous
      expect(await old).toBe(false)
      await flushPromises()
      expect(view.vm.orgFilter).toBe('east')
      expect(view.get('.org-filter').text()).toContain('最新组织')
      expect(view.vm.list).toEqual([fresh])
      expect(getAssetTargetList.mock.calls.map(([params]) => params.orgId)).toEqual(['east', 'east'])
    } finally { view.unmount() }
  })

  test('仅用户主动清空可恢复全量，组织刷新迟到不恢复旧筛选', async () => {
    const view = mounted()
    try {
      await selectEast(view)
      const pending = Promise.withResolvers()
      request.post.mockReturnValueOnce(pending.promise)
      const read = view.vm.openOrganizations(true)
      expect(view.vm.loadingOrgs).toBe(true)
      expect(getAssetTargetList).not.toHaveBeenCalled()
      view.vm.orgFilter = ''
      pending.resolve(directory())
      await read
      await flushPromises()
      expect(view.vm.orgFilter).toBe('')
      expect(view.vm.list).toEqual([h.row])
      expect(getAssetTargetList).toHaveBeenCalledOnce()
      expect(getAssetTargetList.mock.lastCall[0]).not.toHaveProperty('orgId')
    } finally { view.unmount() }
  })

  test('页面刷新先核对组织再拉取原页，停用时不发送台账请求', async () => {
    const view = mounted()
    try {
      await selectEast(view)
      const refreshPage = usePageRefresh.mock.lastCall[0]
      view.vm.page = 2
      const pending = Promise.withResolvers()
      request.post.mockReturnValueOnce(pending.promise).mockResolvedValueOnce(directory(east))
      const loading = refreshPage()
      expect(getAssetTargetList).not.toHaveBeenCalled()
      pending.resolve(directory({ ...east, status: 'disable' }))
      await loading
      expect(getAssetTargetList).not.toHaveBeenCalled()
      expect(view.vm.list).toEqual([])
      getAssetTargetList.mockResolvedValueOnce({ ...verified, total: 11 })
      await refreshPage()
      expect(getAssetTargetList).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({
        orgId: 'east', page: 2, refresh: true
      }))
      expect(view.vm.list).toEqual([h.row])
    } finally { view.unmount() }
  })

  test('组织名回读期间切换会话后旧选项和台账失效，仍保留筛选编号', async () => {
    const user = reactive({ isAdmin: true, loginRevision: 1, canAccess: () => true })
    useUserStore.mockReturnValueOnce(user)
    const view = mounted()
    try {
      await selectEast(view)
      const pending = Promise.withResolvers()
      request.post.mockReturnValueOnce(pending.promise)
      const read = view.vm.openOrganizations(true)
      user.loginRevision++
      pending.resolve(directory({ ...east, name: '上一会话名称' }))
      await read
      await flushPromises()
      expect(view.vm.orgFilter).toBe('east')
      expect(view.vm.enabledOrgs).toEqual([])
      expect(view.text()).not.toContain('上一会话名称')
      expect(view.vm.list).toEqual([])
      expect(view.vm.loading).toBe(false)
      expect(getAssetTargetList).not.toHaveBeenCalled()
    } finally { view.unmount() }
  })

  test('切换组织清空旧勾选并回到首页，忽略迟到响应，翻页与刷新保留组织和关键词', async () => {
    const view = mounted()
    try {
      await flushPromises()
      view.vm.typeFilter = 'domain'
      view.vm.statusFilter = 'completed'
      view.vm.archived = true
      await flushPromises()
      view.vm.searchQuery = 'example'
      view.vm.page = 3
      view.vm.handleSelectionChange([h.row])
      let resolvePrevious
      getAssetTargetList.mockImplementationOnce(() => new Promise(resolve => { resolvePrevious = resolve }))
      view.vm.orgFilter = 'west'
      expect(view.vm.selectedRows).toEqual([])
      expect(view.vm.list).toEqual([])
      expect(view.vm.total).toBe(0)
      expect(view.vm.viewingArchive).toBe(false)
      expect(getAssetTargetList).toHaveBeenLastCalledWith({
        workspaceId: '', orgId: 'west', page: 1, pageSize: 10, query: 'example', refresh: undefined,
      })
      getAssetTargetList.mockResolvedValueOnce({ code: 0, data: { ...verified, total: 11 } })
      view.vm.orgFilter = 'east'
      await flushPromises()
      resolvePrevious({ ...verified, verifiedOrgId: 'west', total: 0, list: [] })
      await flushPromises()
      expect(view.vm.total).toBe(11)
      expect(view.text()).toContain(h.row.targetValue)
      getAssetTargetList.mockResolvedValueOnce({ ...verified, total: 11 }).mockResolvedValueOnce({ ...verified, total: 11 })
      view.vm.handlePageChange(2)
      await flushPromises()
      await view.vm.refresh()
      expect(getAssetTargetList).toHaveBeenLastCalledWith(expect.objectContaining({
        orgId: 'east', page: 2, query: 'example', refresh: true,
      }))
      view.vm.orgFilter = ''
      await flushPromises()
      expect(view.vm.viewingArchive).toBe(true)
      expect(getAssetTargetList).toHaveBeenLastCalledWith(expect.objectContaining({
        page: 1, archived: true, targetType: 'domain', scanStatus: 'completed', query: 'example',
      }))
      expect(getAssetTargetList.mock.lastCall[0]).not.toHaveProperty('orgId')
    } finally { view.unmount() }
  })

  test.each([
    ['未确认组织', { verifiedOrgId: undefined }],
    ['组织不匹配', { verifiedOrgId: 'west' }],
    ['未通过核对', { selectionVerified: false }],
    ['混入其他组织', { list: [{ ...h.row, orgId: 'west' }] }],
    ['混入已归档记录', { list: [{ ...h.row, archived: true }] }],
  ])('%s 时拒绝展示，重试保持当前组织', async (_, changes) => {
    const view = mounted()
    try {
      await flushPromises()
      getAssetTargetList.mockResolvedValueOnce({ ...verified, ...changes })
      view.vm.orgFilter = 'east'
      await flushPromises()
      expect(view.text()).toContain('目标列表加载失败')
      expect(view.text()).not.toContain(h.row.targetValue)
      getAssetTargetList.mockResolvedValueOnce(verified)
      await view.get('.el-alert button').trigger('click')
      await flushPromises()
      expect(getAssetTargetList).toHaveBeenLastCalledWith(expect.objectContaining({ orgId: 'east', refresh: true }))
      expect(view.text()).toContain(h.row.targetValue)
    } finally { view.unmount() }
  })
})

describe('库存状态与清理确认', () => {
  test('历史状态不代表目标完成，部分完成与资产登记分开显示', async () => {
    const partial = { ...h.row, id: 'domain:two.test', targetValue: 'two.test', relatedTaskStatus: 'partial',
      registration: { assetAffiliation: '二组', responsiblePerson: '陈华' } }
    getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [h.row, partial], total: 2 })
    const view = mounted()
    try {
      await flushPromises()
      expect(view.find('.status-unknown').text()).toContain('未知')
      expect(view.find('.status-partial').text()).toMatch(/关联任务.*部分完成.*本目标结果待确认/)
      expect(view.text()).toContain('二组')
      expect(view.text()).toContain('陈华')
    } finally { view.unmount() }
  })

  test('旧查询晚返回不会覆盖新列表，切换类型清空旧勾选，失败不会显示为空列表', async () => {
    const view = mounted()
    try {
      await flushPromises()
      view.vm.handleSelectionChange([h.row])
      let resolvePrevious
      getAssetTargetList.mockImplementationOnce(() => new Promise(resolve => { resolvePrevious = resolve }))
      view.vm.typeFilter = 'ip'
      expect(view.vm.selectedRows).toHaveLength(0)
      getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [{ ...h.row, targetValue: 'new.example' }], total: 1 })
      view.vm.typeFilter = 'domain'
      await flushPromises()
      resolvePrevious({ code: 0, list: [h.row], total: 1 })
      await flushPromises()
      expect(view.text()).toContain('new.example')
      expect(view.text()).not.toContain('example.com')
      view.vm.handleSelectionChange([h.row])
      getAssetTargetList.mockResolvedValueOnce({ code: 500 })
      await view.vm.fetchData()
      expect(view.vm.selectedRows).toHaveLength(0)
      expect(view.text()).toContain('目标列表加载失败')
      expect(view.find('.el-empty').exists()).toBe(false)
    } finally { view.unmount() }
  })

  test('归档末页唯一一条记录后只请求一次新的末页', async () => {
    getAssetTargetList.mockResolvedValueOnce({ ...h.resp, total: 21, list: [h.row] })
    const view = mounted()
    try {
      await flushPromises()
      view.vm.page = 3
      await flushPromises()
      getAssetTargetList.mockClear()
      getAssetTargetList.mockResolvedValueOnce({ ...h.resp, total: 20, list: [] })
        .mockResolvedValueOnce({ ...h.resp, total: 20, list: [h.row] })
      await view.vm.archiveDone([h.row.id])
      await flushPromises()
      expect(getAssetTargetList.mock.calls.map(([req]) => req.page)).toEqual([3, 2])
      expect(view.vm.page).toBe(2)
      expect(view.text()).toContain('example.com')
    } finally { view.unmount() }
  })

  test('三条归档中仅将成功目标通知列表，失败或超时的条目保留', async () => {
    const view = mount(InventoryArchiveDialog, { global: { plugins: [i18n, ElementPlus] } })
    try {
      const rows = ['one', 'two', 'three'].map(name => ({ id: `domain:${name}.invalid`, targetValue: `${name}.invalid` }))
      view.vm.open(rows)
      deleteAssetTarget.mockResolvedValueOnce({ code: 0, results: { target: { state: 'success', count: 1 } } })
        .mockResolvedValueOnce({ code: 500, msg: '失败' }).mockRejectedValueOnce(new Error('timeout'))
      await view.vm.run(false)
      expect(view.vm.rows.map(row => row.state)).toEqual(['success', 'failed', 'unconfirmed'])
      expect(deleteAssetTarget).toHaveBeenCalledWith(expect.objectContaining({ targetId: 'domain:one.invalid', deleteAssets: false, confirm: true }))
      view.vm.closed()
      expect(view.emitted('done')).toEqual([[['domain:one.invalid']]])
    } finally { view.unmount() }
  })

  test('清理需要逐项预览，提交与预览相同的数量', async () => {
    const view = mount(InventoryArchiveDialog, { global: { plugins: [i18n, ElementPlus] } })
    try {
      view.vm.open([h.row])
      view.vm.cascade = true
      const before = deleteAssetTarget.mock.calls.length
      await view.vm.run(false)
      expect(deleteAssetTarget.mock.calls).toHaveLength(before)
      const counts = { asset: 3, vul: 1, jsfinder: 0, dirscan_result: 2 }
      const results = Object.fromEntries(Object.entries(counts).map(([key, count]) => [key, { count, state: 'pending' }]))
      const previewId = 'a'.repeat(64)
      deleteAssetTarget.mockResolvedValueOnce({ code: 0, results, sharedCount: 2, previewId })
      await view.vm.run(true)
      expect(view.vm.reviewed).toBe(true)
      deleteAssetTarget.mockResolvedValueOnce({ code: 409, msg: '已变化' })
      await view.vm.run(false)
      expect(deleteAssetTarget).toHaveBeenLastCalledWith(expect.objectContaining({ expected: { ...counts, shared: 2 }, confirm: true, previewId }))
      expect(view.vm.rows[0].state).toBe('failed')
      expect(view.vm.rows[0].conflict).toBe(true)
      expect(view.vm.rows[0].msg).toBeFalsy()
    } finally { view.unmount() }
  })
})

test('列表只展示选填的资产资料，刷新后能反映登记清空', async () => {
  const registration = { assetAffiliation: '', responsiblePerson: '赵明' }
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [{ ...h.row, registration }], total: 1 })
  const view = mounted()
  try {
    await flushPromises()
    const notice = () => view.get('.registration-notice').text()
    expect(notice()).toContain('已登记')
    expect(notice()).toContain('赵明')
    expect(notice()).not.toContain('资产所属')
    await view.vm.refresh()
    await flushPromises()
    expect(notice()).toContain('未登记')
    expect(notice()).not.toContain('赵明')
  } finally { view.unmount() }
})

test('归档遇到业务拒绝和连接中断时仍等待最后一项回执，再通知列表刷新', async () => {
  const view = mount(InventoryArchiveDialog, { global: { plugins: [i18n, ElementPlus] } })
  const slow = Promise.withResolvers()
  try {
    view.vm.open(['a', 'b', 'c'].map(name => ({ id: `domain:${name}.example`, targetValue: `${name}.example` })))
    deleteAssetTarget.mockResolvedValueOnce({ code: 500 })
      .mockRejectedValueOnce(new Error('offline')).mockReturnValueOnce(slow.promise)
    const pending = view.vm.run(false)
    await flushPromises()
    expect(view.vm.busy).toBe(true)
    expect(view.emitted('done')).toBeUndefined()
    slow.resolve({ code: 0, results: { target: { state: 'success', count: 1 } } })
    await pending
    expect(view.vm.busy).toBe(false)
    expect(view.vm.rows.map(row => row.state)).toEqual(['failed', 'unconfirmed', 'success'])
    view.vm.closed()
    expect(view.emitted('done')).toEqual([[['domain:c.example']]])
  } finally { view.unmount() }
})
