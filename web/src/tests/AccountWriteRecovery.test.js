import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { feedback } from '@/utils/feedback'
import Users from '@/views/settings/UserManagement.vue'
import Roles from '@/views/settings/RoleManagement.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => admin }))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRouter: () => ({ push: navigate }) }))

const admin = reactive({
  role: 'admin', userId: 'operator', loginRevision: 1, loginSessionId: 'fixture',
  isCurrentLogin: () => true, canAccess: () => admin.allowed, logout: vi.fn()
})
const user = { id: 'u', username: 'sample', role: 'user', status: 'pending', avatar: '' }
const role = { id: 'r', name: 'reviewer', displayName: 'Reviewer', revision: 'initial' }
const calls = path => request.post.mock.calls.filter(([url]) => url === path)
const timeout = () => Promise.reject(Object.assign(new Error('private diagnostic'), { code: 'ETIMEDOUT' }))
const conflict = () => Promise.reject({ response: { status: 409 } })
let view, replies
beforeEach(() => {
  vi.clearAllMocks()
  admin.allowed = true
  for (const key of ['success', 'warning', 'error']) vi.spyOn(feedback, key).mockImplementation(() => {})
  replies = {
    '/user/list': { code: 0, total: 1, list: [{ ...user }] },
    '/role/list': { code: 0, list: [{ ...role }, { id: 'builtin', name: 'user', isBuiltIn: true }] },
    '/role/menus/options': { code: 0, menuPaths: ['/dashboard'] }
  }
  request.post.mockImplementation(async (path, data) => {
    const result = replies[path]
    if (!result) throw Error('Unexpected request ' + path)
    return typeof result === 'function' ? result(data) : result
  })
})
afterEach(() => {
  view?.unmount()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

async function open(kind) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  view = mount(kind === 'user' ? Users : Roles, { attachTo: document.body, global: { plugins: [i18n, ElementPlus] } })
  await flushPromises()
  return view.vm
}

async function editor(kind, edit = false) {
  const vm = await open(kind)
  const show = async () => {
    if (kind === 'user') {
      vm.showUserDialog(edit ? vm.userList[0] : null)
      if (edit) vm.userForm.role = 'reviewer'
      else Object.assign(vm.userForm, { username: ' example ', password: 'Fixture123' })
    } else {
      vm.showRoleDialog(edit ? vm.roleList[0] : null)
      if (edit) vm.roleForm.displayName = 'Draft'
      else Object.assign(vm.roleForm, { name: 'example', displayName: 'Draft' })
    }
    await flushPromises()
  }
  await show()
  return { vm, show, save: () => kind === 'user' ? vm.handleUserSubmit() : vm.handleRoleSubmit() }
}

function recheck() {
  const button = document.querySelector('.account-write-recovery button')
  expect(button).toBeTruthy()
  button.click()
  return flushPromises()
}

for (const kind of ['user', 'role']) {
  const list = '/' + kind + '/list'
  const create = '/' + kind + '/create'
  const update = '/' + kind + '/update'
  const match = { code: 0, total: 1, list: [kind === 'user'
    ? { ...user, id: 'other', username: 'example' } : { ...role, id: 'other', name: 'example' }] }

  test.each([['timeout', timeout], ['server error', { code: 500 }], ['invalid', {}],
    ['empty envelope', { code: 0, data: {} }], ['nested', { code: 0, data: { code: 503 } }]])(
    kind + ' creation %s retains input and blocks replay when the name is present', async (_, error) => {
      const { vm, save, show } = await editor(kind)
      replies[create] = error
      replies[list] = match
      await save()
      await flushPromises()
      await save()
      expect(calls(create)).toHaveLength(1)
      expect(calls(list)).toHaveLength(2)
      expect(vm[kind + 'DialogVisible']).toBe(true)
      expect(kind === 'user' ? vm.userForm.username : vm.roleForm.displayName).toBe(kind === 'user' ? ' example ' : 'Draft')
      expect(document.body.textContent).toContain('同名')
      expect(feedback.success).not.toHaveBeenCalled()
      await recheck()
      await save()
      vm[kind + 'DialogVisible'] = false
      await show()
      await save()
      expect(calls(create)).toHaveLength(1)
    })

  test(kind + ' failed recovery can be rechecked without submitting, then explicitly retried', async () => {
    const { vm, save } = await editor(kind)
    const available = replies[list]
    replies[create] = timeout
    replies[list] = timeout
    await save()
    await flushPromises()
    await save()
    expect(calls(create)).toHaveLength(1)
    expect(vm[kind + 'DialogVisible']).toBe(true)
    replies[list] = available
    await recheck()
    expect(calls(create)).toHaveLength(1)
    replies[create] = { code: 0 }
    await save()
    expect(calls(create)).toHaveLength(2)
    expect(vm[kind + 'DialogVisible']).toBe(false)
  })

  test(kind + ' an automatic read alone never re-enables the submission', async () => {
    const { save } = await editor(kind)
    const pending = Promise.withResolvers()
    const available = replies[list]
    replies[list] = () => pending.promise
    replies[create] = timeout
    const first = save()
    await flushPromises()
    await save()
    pending.resolve(available)
    await first
    await save()
    expect(calls(create)).toHaveLength(1)
    expect(calls(list)).toHaveLength(2)
    replies[list] = match
    await recheck()
    await save()
    expect(calls(create)).toHaveLength(1)
  })

  test.each([['timeout', timeout], ['business 500', { code: 500 }], ['business 409', { code: 409 }],
    ['HTTP 409', conflict]])(kind + ' edit %s blocks stale drafts even if the original row still exists', async (_, result) => {
    const { vm, save, show } = await editor(kind, true)
    replies[update] = result
    await save()
    await flushPromises()
    expect(calls(list)).toHaveLength(2)
    if (kind === 'user') expect(vm.userForm.role).toBe('reviewer')
    else expect(vm.roleForm.displayName).toBe('Draft')
    await vm.reload()
    await save()
    expect(calls(update)).toHaveLength(1)
    expect(feedback.success).not.toHaveBeenCalled()
    vm[kind + 'DialogVisible'] = false
    await show()
    replies[update] = { code: 0 }
    await save()
    expect(calls(update)).toHaveLength(2)
  })

  test(kind + ' a confirmed rejection allows correction without readback', async () => {
    const { save } = await editor(kind)
    replies[create] = { code: 400, msg: 'private diagnostic' }
    await save()
    expect(calls(list)).toHaveLength(1)
    replies[create] = { code: 0 }
    await save()
    expect(calls(create)).toHaveLength(2)
  })

  test(kind + ' a later matching row invalidates an earlier empty check', async () => {
    const { vm, save } = await editor(kind)
    replies[create] = timeout
    await save()
    await recheck()
    expect(vm.writeBlocked).toBe(false)
    replies[list] = match
    await vm.reload()
    await save()
    expect(calls(create)).toHaveLength(1)
    expect(vm.writeBlocked).toBe(true)
  })

  test(kind + ' revocation during a recheck clears the draft and prevents a late unlock', async () => {
    const { vm, save } = await editor(kind)
    replies[create] = timeout
    await save()
    const read = Promise.withResolvers()
    replies[list] = () => read.promise
    await recheck()
    admin.allowed = false
    read.resolve({ code: 0, list: [], total: 0 })
    await flushPromises()
    expect(vm[kind + 'DialogVisible']).toBe(false)
    expect(kind === 'user' ? vm.userForm.password : vm.roleForm.displayName).toBe('')
    await save()
    expect(calls(create)).toHaveLength(1)
  })
}

async function resetEditor(self) {
  if (self) replies['/user/list'].list[0].id = admin.userId
  const vm = await open('user')
  vm.showResetPasswordDialog(vm.userList[0])
  Object.assign(vm.resetForm, { oldPassword: 'Old12345', newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
  await flushPromises()
  return vm
}

test('本人重置密码收到空的内层回执时不退出登录或报告成功', async () => {
  const vm = await resetEditor(true)
  replies['/user/resetPassword'] = { code: 0, data: {} }
  await vm.handleResetPassword()
  expect(calls('/user/resetPassword')).toHaveLength(1)
  expect(admin.logout).not.toHaveBeenCalled()
  expect(navigate).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledWith(zh.user.passwordResetFailed, 'password-reset')
  expect(vm.resetPasswordVisible).toBe(true)
  expect(vm.resetting).toBe(false)
})

test.each([null, {}, [], 'success', { code: '0' }])('其他账号的重置回执缺少明确内层成功状态时保留表单 %#', async data => {
  const vm = await resetEditor(false)
  replies['/user/resetPassword'] = { code: 0, data }
  await vm.handleResetPassword()
  expect(calls('/user/resetPassword')).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledWith(zh.user.passwordResetFailed, 'password-reset')
  expect(vm.resetPasswordVisible).toBe(true)
  expect(vm.resetting).toBe(false)
})

test.each([false, true])('明确的嵌套成功回执只在重置本人时退出原登录（本人=%s）', async self => {
  const vm = await resetEditor(self)
  replies['/user/resetPassword'] = { code: 0, data: { code: 0 } }
  await vm.handleResetPassword()
  expect(calls('/user/resetPassword')).toHaveLength(1)
  expect(admin.logout).toHaveBeenCalledTimes(self ? 1 : 0)
  expect(navigate).toHaveBeenCalledTimes(self ? 1 : 0)
  expect(feedback.success).toHaveBeenCalledOnce()
  expect(feedback.error).not.toHaveBeenCalled()
  if (!self) expect(vm.resetPasswordVisible).toBe(false)
})

test('user recovery checks later search pages and releases only after a complete read', async () => {
  const { save } = await editor('user')
  const accounts = Array.from({ length: 101 }, (_, index) => ({
    ...user, id: String(index), username: index === 100 ? 'example' : 'example' + index
  }))
  replies['/user/create'] = timeout
  replies['/user/list'] = ({ page, pageSize }) => ({
    code: 0, total: accounts.length, list: accounts.slice((page - 1) * pageSize, page * pageSize)
  })
  await save()
  await recheck()
  expect(document.body.textContent).toContain('已有同名记录')
  await save()
  expect(calls('/user/create')).toHaveLength(1)
  accounts[100].username = 'example100'
  await recheck()
  replies['/user/create'] = { code: 0 }
  await save()
  expect(calls('/user/create')).toHaveLength(2)
})

test('user recovery does not infer absence from a filtered or incomplete page', async () => {
  const { vm, save } = await editor('user')
  vm.filterRole = 'user'
  await flushPromises()
  replies['/user/create'] = timeout
  replies['/user/list'] = { code: 0, list: [user], total: 42 }
  await save()
  await flushPromises()
  await recheck()
  expect(calls('/user/list').at(-1)[1]).toMatchObject({ page: 1, role: '', search: 'example' })
  await save()
  expect(calls('/user/create')).toHaveLength(1)
  expect(vm.filterRole).toBe('user')
  replies['/user/list'] = { code: 0, list: [], total: 0 }
  await recheck()
  replies['/user/create'] = { code: 0 }
  await save()
  expect(calls('/user/create')).toHaveLength(2)
})

test.each([
  ['user', 'delete', 'handleDeleteUser', timeout], ['user', 'approve', 'handleApproveUser', timeout],
  ['role', 'delete', 'handleDeleteRole', timeout], ['role', 'delete', 'handleDeleteRole', conflict]
])('%s %s rereads after error and rejects the old selection %#', async (kind, action, method, fault) => {
  const vm = await open(kind)
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  const row = vm[kind + 'List'][0]
  const write = '/' + kind + '/' + action
  replies[write] = fault
  await vm[method](row)
  expect(calls('/' + kind + '/list')).toHaveLength(2)
  await vm[method](row)
  expect(calls(write)).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
})
