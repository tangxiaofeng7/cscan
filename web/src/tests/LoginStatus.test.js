import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createRequire } from 'node:module'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import { feedback } from '@/utils/feedback'
import Login from '@/views/Login.vue'
import SetupWizard from '@/components/SetupWizard.vue'

const auth = vi.hoisted(() => ({
  login: vi.fn(), register: vi.fn(), redirect: vi.fn(), logout: vi.fn()
}))
vi.mock('@/api/auth', () => ({ register: auth.register }))
vi.mock('@/stores/user', () => ({ useUserStore: () => auth }))
vi.mock('@/stores/theme', () => ({ useThemeStore: () => ({}) }))
vi.mock('@/stores/locale', () => ({ useLocaleStore: () => ({ currentLocale: language }) }))
vi.mock('@/stores/branding', () => ({
  DEFAULT_TITLE: 'CSCAN', DEFAULT_LOGO: '/logo.svg',
  useBrandingStore: () => ({ displayTitle: 'Example', logoSrc: '/logo.svg' })
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: auth.redirect }) }))

// Use the Node entry point so Element Plus can construct async-validator.
const ElementPlus = createRequire(import.meta.url)('element-plus')
let language, page, status, i18n, expectedAction
const response = body => ({ ok: true, json: async () => body })
const installed = { code: 0, hasUsers: true, isFirstDeploy: false, registerEnabled: false }
const retry = '.system-status-error.read-failure button'

beforeEach(() => {
  vi.clearAllMocks()
  // Validation can exit before consuming a queued one-shot response.
  for (const call of Object.values(auth)) call.mockReset()
  expectedAction = undefined
  for (const method of ['error', 'warning', 'success']) vi.spyOn(feedback, method).mockImplementation(() => {})
  language = 'zh-CN'
  status = vi.fn()
  vi.stubGlobal('fetch', status)
})
afterEach(() => {
  page?.unmount()
  page = null
  vi.useRealTimers()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
  for (const [name, call] of Object.entries(auth)) expect(call).toHaveBeenCalledTimes(name === expectedAction ? 1 : 0)
  for (const [path, options] of status.mock.calls) {
    expect(path).toBe('/api/v1/system/status')
    expect(options).toMatchObject({ method: 'POST', body: '{}' })
    expect(options.headers).toEqual({ 'Content-Type': 'application/json' })
  }
})

async function open() {
  i18n = createI18n({ legacy: false, locale: language, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(Login, { attachTo: document.body, global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  return page.vm
}

test.each([false, true])('切换语言时只重译已显示的错误，异常输入不会提交，注册模式 %s', async register => {
  status.mockResolvedValue(response({ ...installed, registerEnabled: true }))
  const vm = await open()
  if (register) await page.get('.toggle-link').trigger('click')
  const form = register ? vm.registerForm : vm.loginForm
  form.username = '   '
  if (register) form.password = form.confirmPassword = 'Aa1' + '文'.repeat(24)
  await flushPromises()
  expect((register ? vm.registerFormRef : vm.loginFormRef).fields.length).toBe(register ? 3 : 2)
  if (register) await vm.handleRegister()
  else await vm.handleLogin()
  await flushPromises()
  await vi.waitFor(() => expect(page.text()).toContain(zh.auth.pleaseEnterUsername))
  if (register) expect(page.text()).toContain('72字节')
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  await vi.waitFor(() => expect(page.text()).toContain(en.auth.pleaseEnterUsername))
  expect(page.text()).not.toContain(zh.auth.pleaseEnterUsername)
  if (register) expect(page.text()).toContain('72 UTF-8 bytes')
})

test.each(['zh-CN', 'en-US'])('%s 状态失败保留站内重试，重复触发只请求一次，恢复后保留手动输入', async locale => {
  language = locale
  const messages = locale === 'zh-CN' ? zh : en
  const gate = Promise.withResolvers()
  status.mockRejectedValueOnce(new Error('offline')).mockReturnValueOnce(gate.promise)
  const vm = await open()
  expect(page.attributes('data-system-status')).toBe('failed')
  expect(page.get('.read-failure').text()).toContain(messages.accountFeedback.systemUnavailable)
  expect(page.get(retry).text()).toBe(messages.readState.retry)
  expect(page.get(retry).attributes('type')).toBe('button')
  expect(page.find('.toggle-link, .setup-container').exists()).toBe(false)
  await page.get('input[name=username]').setValue('local fixture')
  await page.get(retry).trigger('click')
  await vm.checkSystemStatus()
  expect(status).toHaveBeenCalledTimes(2)
  expect(page.attributes('data-system-status')).toBe('checking')
  expect(page.find('.toggle-link, .login-form, .setup-container').exists()).toBe(false)
  gate.resolve(response({ ...installed, registerEnabled: true }))
  await flushPromises()
  expect(page.attributes('data-system-status')).toBe('ready')
  expect(page.find('.read-failure').exists()).toBe(false)
  expect(page.get('input[name=username]').element.value).toBe('local fixture')
  expect(page.get('.toggle-link').text()).toBe(messages.auth.register)
})

test.each([
  ['HTTP 错误', { ok: false, json: async () => installed }],
  ['JSON 解析异常', { ok: true, json: async () => { throw new Error('invalid') } }],
  ['错误业务码', response({ ...installed, code: 500, registerEnabled: true })],
  ['嵌套错误回执', response({ ...installed, data: { code: 500 }, registerEnabled: true })],
  ['缺失已有用户状态', response({ code: 0, registerEnabled: true })],
  ['用户状态为字符串', response({ ...installed, hasUsers: 'false' })],
  ['注册开关为字符串', response({ ...installed, registerEnabled: 'true' })],
  ['注册开关为空', response({ ...installed, registerEnabled: null })],
  ['首装状态冲突', response({ ...installed, isFirstDeploy: true })],
  ['首装状态类型错误', response({ ...installed, isFirstDeploy: 0 })],
  ['首装与开关冲突', response({ code: 0, hasUsers: false, registerEnabled: false })]
])('%s 时注册与首装关闭，重试失败仍有提示，恢复后遵守关闭开关', async (_, failure) => {
  status.mockResolvedValueOnce(failure).mockResolvedValueOnce(failure).mockResolvedValueOnce(response(installed))
  const vm = await open()
  for (let i = 0; i < 2; i++) {
    expect(page.attributes('data-system-status')).toBe('failed')
    expect(vm.registerEnabled).toBe(false)
    expect(vm.systemHasUsers).toBeNull()
    vm.toggleMode()
    await vm.handleRegister()
    expect(page.find('.toggle-link, .setup-container, input[name=confirm-password]').exists()).toBe(false)
    expect(page.find('.login-form').exists()).toBe(true)
    await page.get(retry).trigger('click')
    await flushPromises()
  }
  expect(page.attributes('data-system-status')).toBe('ready')
  expect(page.find('.login-form').exists()).toBe(true)
  expect(page.find('.read-failure, .toggle-link').exists()).toBe(false)
})

test.each([
  [{ code: 0, hasUsers: true }, '.login-form'],
  [{ code: 0, hasUsers: false }, '.setup-container'],
  [{ code: 0, hasUsers: false, isFirstDeploy: true, registerEnabled: true }, '.setup-container']
])('首装与旧版状态兼容，不直接开放普通注册 %j', async (payload, selector) => {
  status.mockResolvedValue(response(payload))
  await open()
  expect(page.attributes('data-system-status')).toBe('ready')
  expect(page.find(selector).exists()).toBe(true)
  expect(page.find('.read-failure, .toggle-link').exists()).toBe(false)
})

test('从注册模式重新检测时立即撤销旧开关，迟到的注册校验不能提交', async () => {
  status.mockResolvedValueOnce(response({ ...installed, registerEnabled: true })).mockResolvedValueOnce(response({ code: 500 }))
  const vm = await open()
  await page.get('.toggle-link').trigger('click')
  const validation = Promise.withResolvers()
  vi.spyOn(vm.registerFormRef, 'validate').mockReturnValueOnce(validation.promise)
  const pending = vm.handleRegister()
  await vm.checkSystemStatus()
  validation.resolve(true)
  await pending
  expect(vm.isRegisterMode).toBe(false)
  expect(vm.registerEnabled).toBe(false)
  expect(page.find(retry).exists()).toBe(true)
})

test('状态请求超时后可以重试，离开时终止正在检查的请求', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  status.mockImplementation((_, { signal }) => new Promise((resolve, reject) => {
    signal.addEventListener('abort', () => reject(new Error('aborted')), { once: true })
  }))
  await open()
  await vi.advanceTimersByTimeAsync(10000)
  await flushPromises()
  expect(page.attributes('data-system-status')).toBe('failed')
  await page.get(retry).trigger('click')
  const signal = status.mock.calls[1][1].signal
  expect(signal.aborted).toBe(false)
  page.unmount()
  page = null
  expect(signal.aborted).toBe(true)
  await flushPromises()
})

test.each([
  [{ code: 401 }, 'zh-CN', zh.accountFeedback.invalidCredentials],
  [{ code: 10002 }, 'en-US', en.accountFeedback.invalidCredentials],
  [{ response: { status: 403 } }, 'zh-CN', null]
])('登录拒绝清空已提交的密码，保留用户名且不重复全局提示 %#', async (reply, locale, expected) => {
  language = locale
  status.mockResolvedValue(response(installed))
  const vm = await open()
  Object.assign(vm.loginForm, { username: 'sample', password: 'Example1234' })
  expectedAction = 'login'
  if (reply.response) auth.login.mockRejectedValueOnce(reply)
  else auth.login.mockResolvedValueOnce(reply)
  await vm.handleLogin()
  expect(vm.loginForm).toMatchObject({ username: 'sample', password: '' })
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
  if (expected) expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expected)
  else expect(feedback.error).not.toHaveBeenCalled()
})

test('登录被拒时保留请求发出后另行输入的新口令', async () => {
  status.mockResolvedValue(response(installed))
  const vm = await open()
  Object.assign(vm.loginForm, { username: 'sample', password: 'Example1234' })
  expectedAction = 'login'
  const pending = Promise.withResolvers()
  auth.login.mockReturnValueOnce(pending.promise)
  const result = vm.handleLogin()
  await flushPromises()
  expect(auth.login).toHaveBeenCalledOnce()
  vm.loginForm.password = 'changed after submit'
  pending.resolve({ code: 401 })
  await result
  expect(auth.login.mock.calls[0][0].password).toBe('Example1234')
  expect(vm.loginForm.password).toBe('changed after submit')
})

const registrationFailures = [
  [{ code: 403, msg: 'private diagnostic' }, 'zh-CN', zh.accountFeedback.registrationClosed],
  [{ code: 0, status: 'enable', data: { code: 403 } }, 'en-US', en.accountFeedback.registrationClosed],
  [{ code: 0, status: 'enable', data: { code: 401 } }, 'zh-CN', zh.auth.registerFailed],
  [{ code: 0, status: 'enable', data: { code: 500 } }, 'en-US', en.auth.registerFailed],
  [{ code: 500, msg: 'private diagnostic', data: { code: 0 } }, 'en-US', en.auth.registerFailed],
  [{ code: 0, data: { code: 400, msg: '用户名已存在' } }, 'en-US', en.accountFeedback.usernameTaken],
  [{ response: { status: 401 } }, 'zh-CN', null]
]
test.each(registrationFailures.flatMap(row => [false, true].map(first => [first, ...row])))(
  '注册拒绝时不提交登录、不进入成功页、不显示诊断原文，首次创建账号 %s %#', async (first, reply, locale, expected) => {
    language = locale
    status.mockResolvedValue(response({ code: 0, hasUsers: !first, registerEnabled: true }))
    const vm = await open()
    if (!first) vm.loginForm.password = 'previous draft'
    await page.get(first ? '.start-btn' : '.toggle-link').trigger('click')
    await page.get('input[name=username]').setValue('sample')
    await page.get('input[name=password]').setValue('Example1234')
    await page.get('input[name=confirm-password]').setValue('Example1234')
    expectedAction = 'register'
    if (reply.response) auth.register.mockRejectedValueOnce(reply)
    else auth.register.mockResolvedValueOnce(reply)
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(auth.register).toHaveBeenCalledOnce()
    expect(page.find('.complete-step').exists()).toBe(false)
    expect(vm.registrationNotice).toBe('')
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.warning).not.toHaveBeenCalled()
    if (expected) expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expected)
    else expect(feedback.error).not.toHaveBeenCalled()
    const code = reply.response?.status ?? (reply.code === 0 ? reply.data.code : reply.code)
    if ([401, 403].includes(code)) {
      if (!first) {
        expect(vm.registerForm).toMatchObject({ password: '', confirmPassword: '' })
        expect(vm.registerEnabled).toBe(code !== 403)
        expect(vm.isRegisterMode).toBe(code !== 403)
      }
      for (const field of page.findAll('input[type=password]')) expect(field.element.value).toBe('')
    }
  })

test.each([false, true])('注册拒绝后仍可编辑时保留提交后改填的口令，首次创建账号 %s', async first => {
  status.mockResolvedValue(response({ code: 0, hasUsers: !first, registerEnabled: true }))
  await open()
  await page.get(first ? '.start-btn' : '.toggle-link').trigger('click')
  await page.get('input[name=username]').setValue('sample')
  const password = page.get('input[name=password]')
  const confirm = page.get('input[name=confirm-password]')
  await password.setValue('Example1234')
  await confirm.setValue('Example1234')
  expectedAction = 'register'
  const pending = Promise.withResolvers()
  auth.register.mockReturnValueOnce(pending.promise)
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(auth.register).toHaveBeenCalledOnce()
  await password.setValue('Changed1234')
  pending.resolve({ code: first ? 403 : 401 })
  await flushPromises()
  expect(password.element.value).toBe('Changed1234')
  expect(confirm.element.value).toBe('')
})

test.each(['重复提交', '离开表单', '改写输入'])('首次账号表单校验期间%s，不使用过期的校验结果', async action => {
  status.mockResolvedValue(response({ code: 0, hasUsers: false }))
  await open()
  await page.get('.start-btn').trigger('click')
  await page.get('input[name=username]').setValue('sample')
  await page.get('input[name=password]').setValue('Example1234')
  await page.get('input[name=confirm-password]').setValue('Example1234')
  const form = page.getComponent(SetupWizard).vm.formRef
  const gate = Promise.withResolvers()
  vi.spyOn(form, 'validate').mockReturnValue(gate.promise)
  auth.register.mockResolvedValueOnce({ code: 403 })
  const submit = page.get('form')
  await submit.trigger('submit')
  if (action === '重复提交') {
    expectedAction = 'register'
    await submit.trigger('submit')
  } else if (action === '离开表单') {
    await page.get('.wizard-footer button').trigger('click')
    expect(page.find('form').exists()).toBe(false)
  } else {
    await page.get('input[name=password]').setValue('new')
  }
  gate.resolve(true)
  await flushPromises()
  expect(auth.register).toHaveBeenCalledTimes(action === '重复提交' ? 1 : 0)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(page.find('.complete-step').exists()).toBe(false)
})

test.each([false, true])('表单验证等待期间输入改变，不能提交未校验的新值 · 注册 %s', async register => {
  status.mockResolvedValue(response({ ...installed, registerEnabled: true }))
  const vm = await open()
  if (register) await page.get('.toggle-link').trigger('click')
  const form = register ? vm.registerForm : vm.loginForm
  form.username = 'sample'
  form.password = 'Example1234'
  if (register) form.confirmPassword = form.password
  const gate = Promise.withResolvers()
  vi.spyOn(register ? vm.registerFormRef : vm.loginFormRef, 'validate').mockReturnValue(gate.promise)
  const pending = register ? vm.handleRegister() : vm.handleLogin()
  form.password = 'new'
  gate.resolve(true)
  await pending
  expect(form.password).toBe('new')
  expect(feedback.success).not.toHaveBeenCalled()
})

test('登录和注册互换时保留各自账号名，不恢复隐藏表单的旧密码', async () => {
  status.mockResolvedValue(response({ ...installed, registerEnabled: true }))
  const vm = await open()
  Object.assign(vm.loginForm, { username: 'sample', password: 'Example1234' })
  await page.get('.toggle-link').trigger('click')
  expect(vm.loginForm).toEqual({ username: 'sample', password: '' })
  Object.assign(vm.registerForm, { username: 'other', password: 'Example1234', confirmPassword: 'Example1234' })
  await page.get('.toggle-link').trigger('click')
  expect(vm.registerForm).toEqual({ username: 'other', password: '', confirmPassword: '' })
  expect(page.get('input[name=password]').element.value).toBe('')
  await page.get('.toggle-link').trigger('click')
  for (const input of page.findAll('input[type=password]')) expect(input.element.value).toBe('')
})

test.each(['登录', '注册', '首次创建'])('凭据被拒绝后，%s表单重新输入的口令默认遮掩', async kind => {
  status.mockResolvedValue(response({ code: 0, hasUsers: kind !== '首次创建', registerEnabled: true }))
  await open()
  if (kind !== '登录') await page.get(kind === '注册' ? '.toggle-link' : '.start-btn').trigger('click')
  await page.get('input[name=username]').setValue('sample')
  const fields = () => page.findAll('input[name=password], input[name=confirm-password]')
  expect(fields()).toHaveLength(kind === '登录' ? 1 : 2)
  for (const input of fields()) await input.setValue('Example1234')
  for (const icon of page.findAll('.el-input__password')) await icon.trigger('click')
  expect(fields().every(input => input.element.type === 'text')).toBe(true)
  expectedAction = kind === '登录' ? 'login' : 'register'
  auth[expectedAction].mockResolvedValueOnce({ code: 401 })
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(fields()).toHaveLength(kind === '登录' ? 1 : 2)
  for (const input of fields()) {
    expect(input.element.value).toBe('')
    await input.setValue('Next1234')
    expect(input.element.type).toBe('password')
  }
})

test('首次账号表单退回上一步再打开时不恢复密码或确认密码', async () => {
  status.mockResolvedValue(response({ code: 0, hasUsers: false }))
  await open()
  await page.get('.start-btn').trigger('click')
  await page.get('input[name=username]').setValue('sample')
  for (const input of page.findAll('input[type=password]')) await input.setValue('Example1234')
  await page.get('.wizard-footer button').trigger('click')
  await page.get('.start-btn').trigger('click')
  expect(page.get('input[name=username]').element.value).toBe('sample')
  const inputs = page.findAll('input[type=password]')
  expect(inputs).toHaveLength(2)
  expect(inputs.every(input => input.element.value === '')).toBe(true)
})
