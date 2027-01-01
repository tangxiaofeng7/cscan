import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { feedback } from '@/utils/feedback'
import UserManagement from '@/views/settings/UserManagement.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({
  role: 'admin', userId: 'operator', isCurrentLogin: () => true, canAccess: () => true
}) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))

const account = { id: 'first', username: '  Alice  ', status: 'pending', role: 'user' }
const other = { ...account, id: 'other', username: 'Bob' }
const duplicate = { ...other, id: account.id }
const versioned = { ...account, revision: 'ab'.repeat(32) }
const newer = { ...account, revision: 'c'.repeat(64) }
const writes = () => request.post.mock.calls.filter(([url]) => !url.endsWith('/list'))
let page

beforeEach(() => {
  vi.clearAllMocks()
  for (const level of ['success', 'warning', 'error']) vi.spyOn(feedback, level).mockImplementation(() => {})
})
afterEach(() => {
  page?.unmount()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

async function open(list = [account, other]) {
  request.post.mockImplementation(async path => {
    if (path === '/user/list') return { code: 0, list, total: list.length }
    if (path === '/role/list') return { code: 0, list: [{ id: 'role', name: 'user' }] }
    return { code: 0 }
  })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(UserManagement, { global: { plugins: [i18n, ElementPlus] } })
  await flushPromises()
  return page.vm
}

test.each([
  ['编号缺失', { id: undefined }],
  ['编号空白', { id: ' ' }],
  ['编号含前后空格', { id: ' first ' }],
  ['编号类型错误', { id: 123 }],
  ['编号重复', { id: account.id }],
  ['用户名空白', { username: '   ' }]
])('账号列表存在%s时整页读取失败，禁止以旧行发起操作', async (_, patch) => {
  const vm = await open([account, { ...other, ...patch }])
  expect(vm.userFailed).toBe(true)
  expect(vm.userList).toEqual([])
  expect(page.get('.page-heading button').element.disabled).toBe(true)
  vm.showUserDialog(account)
  vm.showResetPasswordDialog(account)
  expect(vm.userDialogVisible).toBe(false)
  expect(vm.resetPasswordVisible).toBe(false)
  expect(writes()).toEqual([])
})

test('同一 ObjectID 的大小写变体不能指向两个账号', async () => {
  const id = 'ab'.repeat(12)
  const vm = await open([{ ...account, id }, { ...other, id: id.toUpperCase() }])
  expect(vm.userFailed).toBe(true)
  expect(vm.userList).toEqual([])
})

test('编辑入口拒绝缺少编号、错行或已不在列表中的账号', async () => {
  const vm = await open()
  for (const row of [{ ...other, id: '' }, duplicate, { ...account, id: 'missing' }]) {
    vm.showUserDialog(row)
    expect(vm.userDialogVisible).toBe(false)
  }
  vm.showUserDialog()
  expect(vm.userDialogVisible).toBe(true)
  expect(vm.userForm.username).toBe('')
})

test.each(['', other.id])('编辑草稿的编号变为 %s 后禁止创建或更新账号', async id => {
  const vm = await open()
  vm.showUserDialog(vm.userList[0])
  vm.userForm.id = id
  await flushPromises()
  vi.spyOn(vm.userFormRef, 'validate').mockResolvedValue(true)
  await vm.handleUserSubmit()
  expect(writes()).toEqual([])
})

test.each(['handleApproveUser', 'handleDeleteUser'])('%s 在确认期间出现重复编号时取消提交，释放原操作锁', async method => {
  const vm = await open()
  const pending = vm[method](vm.userList[0])
  expect(vm.access.prompt.value.content().message).toContain(account.username)
  vm.userList.push(duplicate)
  vm.access.prompt.value.finish(true)
  await pending
  expect(writes()).toEqual([])
  expect(vm.pendingRows.size).toBe(0)
  expect(feedback.warning).toHaveBeenCalledWith(zh.accountFeedback.accountChanged)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  await vm[method](vm.userList[2])
  expect(confirm).not.toHaveBeenCalled()
  expect(writes()).toEqual([])
})

test.each([true, false])('表单校验期间出现重复编号后拦截写入（重置=%s）', async reset => {
  const vm = await open()
  const row = vm.userList[0]
  if (reset) {
    vm.showResetPasswordDialog(row)
    Object.assign(vm.resetForm, { newPassword: 'fixture', confirmPassword: 'fixture' })
  } else vm.showUserDialog(row)
  await flushPromises()
  const check = Promise.withResolvers()
  vi.spyOn(reset ? vm.resetFormRef : vm.userFormRef, 'validate').mockReturnValue(check.promise)
  const pending = reset ? vm.handleResetPassword() : vm.handleUserSubmit()
  vm.userList.push(duplicate)
  check.resolve(true)
  await pending
  expect(writes()).toEqual([])
  if (reset) {
    expect(vm.resetForm.newPassword).toBe('')
    expect(vm.staleReset).toBe(true)
  } else expect(vm.staleUser).toBe(true)
})

test('保留带空格的历史名称，刷新后同一账号可继续编辑和审核', async () => {
  const vm = await open()
  vm.showUserDialog({ ...account })
  expect(vm.userForm.username).toBe(account.username)
  await vm.reload()
  await flushPromises()
  vm.userForm.username = 'Alice-renamed'
  await vm.handleUserSubmit()
  await flushPromises()
  expect(writes()[0].slice(0, 2)).toEqual(['/user/update', {
    id: account.id, username: 'Alice-renamed', role: 'user', status: 'pending', avatar: ''
  }])
  const pending = vm.handleApproveUser(vm.userList[0])
  expect(vm.access.prompt.value.content().message).toContain(account.username)
  vm.access.prompt.value.finish(true)
  await pending
  expect(writes()[1].slice(0, 2)).toEqual(['/user/approve', { id: account.id, status: 'enable' }])
})

test.each([undefined, null, 42, '', 'a'.repeat(63), 'A'.repeat(64), 'g'.repeat(64)])(
  '账号明确返回异常版本时阻止操作 %#', async revision => {
    const vm = await open([{ ...account, revision }])
    expect(vm.userFailed).toBe(true)
    expect(vm.userList).toEqual([])
    expect(writes()).toEqual([])
  })

test('同页混用有版本和无版本的账号时拒绝整页', async () => {
  const vm = await open([other, versioned])
  expect(vm.userFailed).toBe(true)
  expect(vm.userList).toEqual([])
})

test('读过账号版本后经过空页也不降级，完整版本恢复后可以重试', async () => {
  const rows = [versioned]
  const vm = await open(rows)
  rows.length = 0
  await vm.reload()
  expect(vm.usersReady).toBe(true)
  rows.push(account)
  await vm.reload()
  expect(vm.userFailed).toBe(true)
  expect(vm.userList).toEqual([])
  rows[0] = newer
  await vm.reload()
  expect(vm.userList).toEqual([newer])
  expect(writes()).toEqual([])
})

test('编辑账号使用原版本，新建账号不附带版本', async () => {
  const vm = await open([versioned])
  vm.showUserDialog(vm.userList[0])
  Object.assign(vm.userForm, { username: 'Renamed', revision: newer.revision })
  await vm.reload()
  await flushPromises()
  await vm.handleUserSubmit()
  await flushPromises()
  expect(writes()[0].slice(0, 2)).toEqual(['/user/update', {
    id: account.id, username: 'Renamed', role: 'user', status: 'pending', avatar: '', revision: versioned.revision
  }])
  vm.showUserDialog()
  Object.assign(vm.userForm, { username: 'Created', password: 'Fixture123', revision: newer.revision })
  await flushPromises()
  await vm.handleUserSubmit()
  expect(writes()[1][0]).toBe('/user/create')
  expect(writes()[1][1]).not.toHaveProperty('revision')
})

test('编辑校验期间版本改变时保留草稿，重新选中最新记录后才能提交', async () => {
  const rows = [versioned]
  const vm = await open(rows)
  const previous = vm.userList[0]
  vm.showUserDialog(previous)
  vm.userForm.username = 'Draft'
  await flushPromises()
  const gate = Promise.withResolvers()
  vi.spyOn(vm.userFormRef, 'validate').mockReturnValueOnce(gate.promise)
  const pending = vm.handleUserSubmit()
  rows[0] = newer
  await vm.reload()
  gate.resolve(true)
  await pending
  vm.showUserDialog(previous)
  expect(vm.userForm.username).toBe('Draft')
  expect(vm.staleUser).toBe(true)
  await vm.handleUserSubmit()
  expect(writes()).toEqual([])
  vm.showUserDialog(vm.userList[0])
  await flushPromises()
  await vm.handleUserSubmit()
  expect(writes()).toHaveLength(1)
  expect(writes()[0][1].revision).toBe(newer.revision)
})

test.each([
  ['handleApproveUser', '/user/approve', { status: 'enable' }],
  ['handleDeleteUser', '/user/delete', {}]
])('%s 确认期间版本变化则取消，仅提交重新确认的版本', async (method, path, extra) => {
  const vm = await open([versioned])
  const row = vm.userList[0]
  const first = vm[method](row)
  row.revision = newer.revision
  vm.access.prompt.value.finish(true)
  await first
  expect(writes()).toEqual([])
  expect(vm.pendingRows.size).toBe(0)
  const second = vm[method](row)
  vm.access.prompt.value.finish(true)
  await second
  expect(writes()[0].slice(0, 2)).toEqual([path, { id: account.id, revision: newer.revision, ...extra }])
})

function fillReset(vm) {
  vm.showResetPasswordDialog(vm.userList[0])
  Object.assign(vm.resetForm, { newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
}

test('重置目标仅版本变化也要清空口令，重新打开后只提交最新版本', async () => {
  const rows = [versioned]
  const vm = await open(rows)
  fillReset(vm)
  rows[0] = newer
  await vm.reload()
  expect(vm.resetForm.newPassword).toBe('')
  expect(vm.staleReset).toBe(true)
  await vm.handleResetPassword()
  expect(writes()).toEqual([])
  fillReset(vm)
  await flushPromises()
  await vm.handleResetPassword()
  expect(writes()[0].slice(0, 2)).toEqual(['/user/resetPassword', {
    id: account.id, newPassword: 'Fixture123', revision: newer.revision
  }])
})

test.each(['business', 'http'])('重置遇到版本冲突时清空口令并重读，不能原样重发（%s）', async mode => {
  const rows = [versioned]
  const vm = await open(rows)
  fillReset(vm)
  await flushPromises()
  rows[0] = newer
  if (mode === 'business') request.post.mockResolvedValueOnce({ code: 0, data: { code: 409 } })
  else request.post.mockRejectedValueOnce({ response: { status: 409 } })
  await vm.handleResetPassword()
  await vm.handleResetPassword()
  expect(writes()).toHaveLength(1)
  expect(writes()[0][1].revision).toBe(versioned.revision)
  expect(vm.resetForm.newPassword).toBe('')
  expect(vm.staleReset).toBe(true)
  expect(vm.userList).toEqual([newer])
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each(['business', 'http'])('重置期间账号已删除时清空口令并阻止再次提交（%s）', async mode => {
  const rows = [versioned]
  const vm = await open(rows)
  fillReset(vm)
  await flushPromises()
  rows.pop()
  if (mode === 'business') request.post.mockResolvedValueOnce({ code: 0, data: { code: 404 } })
  else request.post.mockRejectedValueOnce({ response: { status: 404 } })
  await vm.handleResetPassword()
  expect(vm.resetForm.newPassword).toBe('')
  expect(vm.resetForm.confirmPassword).toBe('')
  expect(vm.staleReset).toBe(true)
  expect(vm.userList).toEqual([])
  await vm.handleResetPassword()
  expect(writes()).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('重置其他账号成功后更新列表版本，后续操作使用新版本', async () => {
  const rows = [versioned]
  const vm = await open(rows)
  fillReset(vm)
  await flushPromises()
  request.post.mockImplementationOnce(async () => {
    rows[0] = newer
    return { code: 0 }
  })
  await vm.handleResetPassword()
  expect(vm.resetPasswordVisible).toBe(false)
  expect(vm.userList).toEqual([newer])
  const pending = vm.handleApproveUser(vm.userList[0])
  vm.access.prompt.value.finish(true)
  await pending
  expect(writes().map(([, data]) => data.revision)).toEqual([versioned.revision, newer.revision])
})
