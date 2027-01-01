import { beforeEach, afterEach, expect, test, vi } from 'vitest'
import { h, reactive } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { createPinia, setActivePinia, disposePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { useBrandingStore } from '@/stores/branding'
import BrandingConfig from '@/views/settings/BrandingConfig.vue'
import { providePageRefresh } from '@/composables/usePageRefresh'
import { provideFormRefreshGuard } from '@/composables/useUnsavedForm'

vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn() }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))

const a = '1'.repeat(24)
const b = 'abc123'.repeat(4)
const c = '3'.repeat(24)
const brand = { title: 'Initial', logoData: '' }
const changed = { title: 'Changed', logoData: '' }
const result = (revision = a, config = brand) => ({ code: 0, revision, config: { ...config } })
let user, pinia, store, read, write, page

beforeEach(() => {
  vi.clearAllMocks()
  user = reactive({
    token: 'fixture', userId: 'one', loginRevision: 1, loginSessionId: 'session-one',
    role: 'editor', admin: true, allowed: true,
    canAccess: (path, adminOnly) => path === '/settings-branding' && user.allowed && (!adminOnly || user.admin),
    isCurrentLogin: vi.fn().mockReturnValue(true)
  })
  pinia = createPinia()
  setActivePinia(pinia)
  store = useBrandingStore()
  read = vi.fn().mockResolvedValue(result())
  write = vi.fn().mockResolvedValue(result(b, changed))
  request.post.mockReset().mockImplementation(async (path, payload, options) => {
    if (path === '/branding/config/get') return read(options)
    if (path === '/branding/config/save') {
      expect(options?.silentError).toBe(true)
      return write(payload)
    }
    throw new Error('Unexpected fixture request')
  })
  for (const type of ['error', 'banner']) vi.spyOn(feedback, type).mockImplementation(() => {})
})

async function open() {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(BrandingConfig, { global: { plugins: [ElementPlus, pinia, i18n] } })
  await flushPromises()
  return page.vm
}

async function openWithRefresh() {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  let refresh
  page = mount({
    setup() {
      const canRefresh = provideFormRefreshGuard()
      const reload = providePageRefresh()
      refresh = async () => await canRefresh() && reload()
      return () => h(BrandingConfig)
    }
  }, { global: { plugins: [ElementPlus, pinia, i18n] } })
  await flushPromises()
  return { vm: page.getComponent(BrandingConfig).vm, refresh }
}

afterEach(() => {
  page?.unmount()
  page = null
  disposePinia(pinia)
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  document.title = ''
  document.body.innerHTML = ''
})

const routerAt = name => ({ isReady: async () => {}, afterEach: () => vi.fn(), currentRoute: { value: { name } } })

test.each(['标题', '标志', '冲突'])('%s草稿在离开和全局刷新前要求确认，重读失败仍保留', async state => {
  const { vm, refresh } = await openWithRefresh()
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  if (state === '标志') vm.brandingForm.logoData = 'data:image/png;base64,AQ=='
  else vm.brandingForm.title = '未保存标题'
  if (state === '冲突') {
    write.mockResolvedValueOnce({ code: 409 })
    await vm.handleBrandingSave()
  }
  const draft = { ...vm.brandingForm }
  expect(await onBeforeRouteLeave.mock.lastCall[0]({ name: 'Profile' })).toBe(false)
  expect(await refresh()).toBe(false)
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(read).toHaveBeenCalledOnce()
  expect(vm.brandingForm).toEqual(draft)
  confirm.mockResolvedValue('confirm')
  read.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(result(b, changed))
  await refresh()
  expect(vm.brandingForm).toEqual(draft)
  if (state === '冲突') expect(vm.recovery).toBe('conflict')
  await refresh()
  expect(vm.brandingForm).toEqual(changed)
  expect(vm.recovery).toBe('')
  expect(await onBeforeRouteLeave.mock.lastCall[0]({ name: 'Profile' })).toBe(true)
  expect(confirm).toHaveBeenCalledTimes(4)
})

test('读图或提交中不重建编辑器，空闲后允许无修改刷新', async () => {
  const { vm, refresh } = await openWithRefresh()
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  vm.logoReading = true
  expect(await refresh()).toBe(false)
  vm.logoReading = false
  const gate = Promise.withResolvers()
  write.mockReturnValueOnce(gate.promise)
  read.mockResolvedValue(result(b, changed))
  vm.brandingForm.title = changed.title
  const saving = vm.handleBrandingSave()
  expect(await refresh()).toBe(false)
  expect(read).toHaveBeenCalledOnce()
  gate.resolve(result(b, changed))
  await saving
  expect(await refresh()).toBe(true)
  expect(read).toHaveBeenCalledTimes(3)
  expect(confirm).not.toHaveBeenCalled()
})

test('直接打开外观设置时，无论请求返回多快都只有编辑页读取', async () => {
  await store.initialize(routerAt('BrandingConfig'))
  expect(read).not.toHaveBeenCalled()
  const vm = await open()
  expect(read).toHaveBeenCalledOnce()
  expect(vm.ready).toBe(true)
})

test('未登录的登录页仍会读取一次公开配置并更新浏览器标题', async () => {
  user.token = ''
  await store.initialize(routerAt('Login'))
  expect(read).toHaveBeenCalledOnce()
  expect(document.title).toBe(brand.title)
  expect(write).not.toHaveBeenCalled()
})

test('并发首读失败后允许用户重试，恢复前禁写', async () => {
  const gate = Promise.withResolvers()
  read.mockReturnValueOnce(gate.promise)
  const pending = store.load()
  const vm = await open()
  gate.reject(new Error('unavailable'))
  await pending
  await flushPromises()
  expect(read).toHaveBeenCalledOnce()
  expect(vm.failed).toBe(true)
  await vm.handleBrandingSave()
  expect(write).not.toHaveBeenCalled()
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(read).toHaveBeenCalledTimes(2)
  expect(vm.ready).toBe(true)
})

test.each(['absent', 'legacy'])('保留初读版本 %s，空标题原样核对，下一次写入携带新版本', async revision => {
  const empty = { title: '', logoData: '' }
  read.mockResolvedValueOnce(result(revision)).mockResolvedValueOnce(result(b, empty))
  write.mockResolvedValueOnce(result(b, empty))
  const vm = await open()
  vm.brandingForm.title = '   '
  await vm.handleBrandingSave()
  expect(write).toHaveBeenCalledWith({ ...empty, revision })
  expect(vm.brandingForm.title).toBe('')
  expect(vm.changed).toBe(false)
  expect(page.get('.browser-tab').text()).toBe('CSCAN')
  expect(document.title).toBe('CSCAN')
  expect(store.logoSrc).toBe('/logo.svg')
  vm.brandingForm.title = changed.title
  write.mockResolvedValueOnce(result(c, changed))
  read.mockResolvedValueOnce(result(c, changed))
  await vm.handleBrandingSave()
  expect(write.mock.calls[1][0].revision).toBe(b)
  expect(feedback.banner).toHaveBeenCalledTimes(2)
})

test.each(['', null, 1, 'ABSENT', 'legacy ', 'f'.repeat(23), 'A'.repeat(24), 'g'.repeat(24)])(
  '显式非法版本 %j 不允许写入', async revision => {
    read.mockResolvedValueOnce(result(revision))
    const vm = await open()
    expect(vm.failed).toBe(true)
    await vm.handleBrandingSave()
    expect((await store.save({ ...changed, revision })).code).not.toBe(0)
    expect(write).not.toHaveBeenCalled()
  }
)

test.each([{ title: 'No logo' }, { ...changed, updateTime: null }, { title: null, logoData: '' }])(
  '新版不完整的初读 %j 不能更新页头或编辑', async config => {
    read.mockResolvedValueOnce(result(a, config))
    const vm = await open()
    expect(vm.failed).toBe(true)
    expect(document.title).toBe('CSCAN')
    await vm.handleBrandingSave()
    expect(write).not.toHaveBeenCalled()
  }
)

test.each([
  ['写入未带新版本', { code: 0, config: changed }],
  ['写入返回原版本', result(a, changed)],
  ['写入返回非法版本', result('legacy', changed)],
  ['写入返回标题不符', result(b, brand)],
  ['写入缺少 Logo', result(b, { title: changed.title })],
  ['写入内层报错', { ...result(b, changed), data: { code: 500 } }],
  ['写入中断', new Error('interrupted')],
  ['回读中断', result(b, changed), new Error('interrupted')],
  ['回读版本不符', result(b, changed), result(c, changed)],
  ['回读版本丢失', result(b, changed), { code: 0, config: changed }],
  ['回读内层报错', result(b, changed), { ...result(b, changed), data: { code: 500 } }],
  ['回读时间不符', result(b, changed), result(b, { ...changed, updateTime: 'later' })],
  ['回读标题不符', result(b, changed), result(b, { ...changed, title: 'Other' })],
  ['回读 Logo 不符', result(b, changed), result(b, { ...changed, logoData: 'data:image/png;base64,AQ==' })]
])('%s时保留草稿和已确认的页头，禁止重复发送', async (_, receipt, confirmation) => {
  const vm = await open()
  vm.brandingForm.title = changed.title
  if (receipt instanceof Error) write.mockRejectedValueOnce(receipt)
  else write.mockResolvedValueOnce(receipt)
  if (confirmation instanceof Error) read.mockRejectedValueOnce(confirmation)
  else if (confirmation) read.mockResolvedValueOnce(confirmation)
  await vm.handleBrandingSave()
  expect(read).toHaveBeenCalledTimes(confirmation ? 2 : 1)
  expect(vm.brandingForm.title).toBe(changed.title)
  expect(vm.changed).toBe(true)
  expect(vm.recovery).toBe('uncertain')
  expect(feedback.banner).not.toHaveBeenCalled()
  expect(store.title).toBe(brand.title)
  expect(store.logoData).toBe(brand.logoData)
  expect(document.title).toBe(brand.title)
  await vm.handleBrandingSave()
  expect(write).toHaveBeenCalledOnce()
  read.mockResolvedValueOnce(result(b, changed))
  await vm.reloadSaved()
  expect(vm.changed).toBe(false)
  expect(vm.locked).toBe(false)
  expect(write).toHaveBeenCalledOnce()
})

test('首屏全局与编辑页读取共享一次请求，重进时不缓存已完成的结果', async () => {
  const gate = Promise.withResolvers()
  read.mockReturnValueOnce(gate.promise)
  const shell = store.load()
  const vm = await open()
  expect(read).toHaveBeenCalledOnce()
  gate.resolve(result())
  expect((await shell).code).toBe(0)
  await flushPromises()
  expect(vm.ready).toBe(true)
  page.unmount()
  read.mockResolvedValueOnce(result(b, changed))
  const next = await open()
  expect(read).toHaveBeenCalledTimes(2)
  expect(next.brandingForm.title).toBe(changed.title)
})

test('编辑原版本不会随公开页头后续读取变化，写入须核对新版本和内容', async () => {
  const vm = await open()
  vm.brandingForm.title = ' Changed '
  read.mockResolvedValueOnce(result(c, { title: 'Another', logoData: '' }))
  await store.load()
  expect(vm.brandingForm.title).toBe(' Changed ')
  read.mockResolvedValueOnce(result(b, changed))
  await vm.handleBrandingSave()
  expect(write).toHaveBeenCalledWith({ ...changed, revision: a })
  expect(read).toHaveBeenCalledTimes(3)
  expect(feedback.banner).toHaveBeenCalledOnce()
  expect(vm.changed).toBe(false)
})

test('冲突显示草稿、禁止重发，主动重读最新设置后才可重新保存', async () => {
  const vm = await open()
  vm.brandingForm.title = changed.title
  write.mockResolvedValueOnce({ code: 409 })
  await vm.handleBrandingSave()
  expect(page.get('.branding-recovery').text()).toContain('更新')
  expect(page.get('button[type=submit]').element.disabled).toBe(true)
  expect(vm.brandingForm.title).toBe(changed.title)
  await vm.handleBrandingSave()
  expect(write).toHaveBeenCalledOnce()
  read.mockRejectedValueOnce(new Error('interrupted')).mockResolvedValueOnce(result(a))
    .mockResolvedValueOnce({ code: 0, config: brand })
  for (let attempt = 0; attempt < 3; attempt++) {
    await vm.reloadSaved()
    expect(vm.brandingForm.title).toBe(changed.title)
    expect(vm.recovery).toBe('conflict')
    expect(vm.locked).toBe(true)
    await vm.handleBrandingSave()
  }
  expect(write).toHaveBeenCalledOnce()
  read.mockResolvedValueOnce(result(c, { ...brand, title: 'Newer' }))
  await page.get('.branding-recovery button').trigger('click')
  await flushPromises()
  expect(vm.brandingForm.title).toBe('Newer')
  expect(write).toHaveBeenCalledOnce()
  vm.brandingForm.title = changed.title
  read.mockResolvedValueOnce(result(b, changed))
  await vm.handleBrandingSave()
  expect(write.mock.calls[1][0].revision).toBe(c)
  expect(feedback.banner).toHaveBeenCalledOnce()
})

test.each(['http', 'nested'])('%s 409 要求重新读取新版本才解除冲突', async kind => {
  const vm = await open()
  vm.brandingForm.title = changed.title
  if (kind === 'http') write.mockRejectedValueOnce({ response: { status: 409 } })
  else write.mockResolvedValueOnce({ code: 0, data: { code: 409 } })
  await vm.handleBrandingSave()
  expect(vm.recovery).toBe('conflict')
  read.mockResolvedValueOnce(result(a, { ...brand, title: 'Inconsistent' }))
  await vm.reloadSaved()
  expect(vm.locked).toBe(true)
  expect(vm.brandingForm.title).toBe(changed.title)
  expect(document.title).toBe(brand.title)
  await vm.handleBrandingSave()
  expect(write).toHaveBeenCalledOnce()
})

test('写入中锁定控件，回执不抹掉提交后的输入', async () => {
  const gate = Promise.withResolvers()
  const vm = await open()
  vm.brandingForm.title = changed.title
  write.mockReturnValueOnce(gate.promise)
  read.mockResolvedValueOnce(result(b, changed))
  const pending = vm.handleBrandingSave()
  await flushPromises()
  expect(page.get('.identity-panel input[type=text]').element.disabled).toBe(true)
  expect(page.get('button[type=submit]').element.disabled).toBe(true)
  vm.brandingForm.title = 'Later input'
  await vm.handleBrandingSave()
  gate.resolve(result(b, changed))
  await pending
  expect(write).toHaveBeenCalledOnce()
  expect(vm.brandingForm.title).toBe('Later input')
  expect(vm.changed).toBe(true)
  expect(document.title).toBe(changed.title)
  vm.restoreSaved()
  expect(vm.brandingForm.title).toBe(changed.title)
  expect(vm.changed).toBe(false)
})

test('跨标签登录变化后丢弃写入回执且不发起下一次读取', async () => {
  const vm = await open()
  const gate = Promise.withResolvers()
  write.mockReturnValueOnce(gate.promise)
  vm.brandingForm.title = changed.title
  const pending = vm.handleBrandingSave()
  user.isCurrentLogin.mockReturnValue(false)
  gate.resolve(result(b, changed))
  await pending
  expect(read).toHaveBeenCalledOnce()
  expect(store.title).toBe(brand.title)
  expect(page.find('.identity-panel').exists()).toBe(false)
  expect(feedback.banner).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['userId', 'loginSessionId', 'loginRevision', 'token'])('切换 %s 后取消旧读，新身份独立读取', async field => {
  const gate = Promise.withResolvers()
  read.mockReturnValueOnce(gate.promise).mockResolvedValueOnce(result(b, changed))
  const prior = store.load()
  const signal = read.mock.calls[0][0].signal
  expect(signal.aborted).toBe(false)
  user[field] = field === 'loginRevision' ? 2 : 'another'
  expect(signal.aborted).toBe(true)
  await store.load()
  gate.resolve(result(a))
  expect((await prior).code).not.toBe(0)
  expect(read).toHaveBeenCalledTimes(2)
  expect(store.title).toBe(changed.title)
})

test('重进时等待写入与回读，共用一次确认请求', async () => {
  const gate = Promise.withResolvers()
  write.mockReturnValueOnce(gate.promise)
  const vm = await open()
  vm.brandingForm.title = changed.title
  const pending = vm.handleBrandingSave()
  page.unmount()
  const next = await open()
  expect(read).toHaveBeenCalledOnce()
  expect(next.ready).toBe(false)
  read.mockResolvedValueOnce(result(b, changed))
  gate.resolve(result(b, changed))
  await pending
  await flushPromises()
  expect(next.ready).toBe(true)
  expect(next.brandingForm.title).toBe(changed.title)
  expect(read).toHaveBeenCalledTimes(2)
  expect(feedback.banner).not.toHaveBeenCalled()
})

test('等待写入结束重读时切换账号，旧编辑器和等待中的页面均不能借新身份重新读取', async () => {
  const gate = Promise.withResolvers()
  write.mockReturnValueOnce(gate.promise)
  const vm = await open()
  vm.brandingForm.title = changed.title
  const pending = vm.handleBrandingSave()
  page.unmount()
  const next = await open()
  user.loginRevision++
  gate.resolve(result(b, changed))
  await pending
  await flushPromises()
  expect(next.detached).toBe(true)
  expect(next.ready).toBe(false)
  expect(next.brandingForm.title).toBe('')
  expect(read).toHaveBeenCalledOnce()
  expect(store.title).toBe(brand.title)
  expect(feedback.banner).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test('上传过程中切换账号，清空编辑内容，忽略文件回调', async () => {
  const vm = await open()
  let reader
  vi.stubGlobal('FileReader', class {
    readAsDataURL() { reader = this }
  })
  vm.brandingForm.title = changed.title
  vm.handleBrandingLogoSelect({ file: new File(['fixture'], 'logo.png') })
  expect(vm.logoReading).toBe(true)
  user.userId = 'another'
  reader.result = 'data:image/png;base64,AQ=='
  reader.onload()
  reader.onerror()
  await vm.handleBrandingSave()
  expect(page.find('.identity-panel').exists()).toBe(false)
  expect(vm.brandingForm).toMatchObject({ title: '', logoData: '' })
  expect(write).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['角色变化', '管理员标记撤回', '撤销菜单后恢复'])('%s使旧草稿失效，不允许继续写入外观', async event => {
  const vm = await open()
  vm.brandingForm.title = changed.title
  if (event === '角色变化') user.role = 'another'
  else if (event === '管理员标记撤回') user.admin = false
  else {
    user.allowed = false
    user.allowed = true
  }
  await vm.handleBrandingSave()
  await flushPromises()
  expect.soft(write).not.toHaveBeenCalled()
  expect(vm.brandingForm.title).toBe('')
  expect(page.find('.identity-panel').exists()).toBe(false)
  expect(page.get('.el-alert').text()).toContain(zh.auth.pageCleared)
})

test.each(['首读', '写入', '核对'])('外观%s期间撤权后恢复，迟到结果不更新页头或旧编辑器', async phase => {
  const gate = Promise.withResolvers()
  if (phase === '首读') read.mockReturnValueOnce(gate.promise)
  const vm = await open()
  let pending
  if (phase !== '首读') {
    vm.brandingForm.title = changed.title
    if (phase === '写入') write.mockReturnValueOnce(gate.promise)
    if (phase === '核对') read.mockReturnValueOnce(gate.promise)
    else read.mockResolvedValueOnce(result(b, changed))
    pending = vm.handleBrandingSave()
    await flushPromises()
    expect(write).toHaveBeenCalledOnce()
  }
  const count = phase === '核对' ? 2 : 1
  expect(read).toHaveBeenCalledTimes(count)
  user.admin = false
  user.admin = true
  gate.resolve(result(b, changed))
  await pending
  await flushPromises()
  expect.soft(read).toHaveBeenCalledTimes(count)
  expect.soft(feedback.banner).not.toHaveBeenCalled()
  expect.soft(store.title).toBe(phase === '首读' ? 'CSCAN' : brand.title)
  expect(vm.detached).toBe(true)
  expect(vm.brandingForm.title).toBe('')
})

test.each(['HTTP', '业务', '内层'])('外观写入被 %s 403 拒绝后清空表单，禁止重试旧草稿', async kind => {
  const vm = await open()
  vm.brandingForm.title = changed.title
  if (kind === 'HTTP') write.mockRejectedValueOnce({ response: { status: 403 } })
  else write.mockResolvedValueOnce(kind === '业务' ? { code: 403 } : { code: 0, data: { code: 403 } })
  await vm.handleBrandingSave()
  await vm.handleBrandingSave()
  await flushPromises()
  expect.soft(write).toHaveBeenCalledOnce()
  expect.soft(vm.brandingForm.title).toBe('')
  expect(page.find('.identity-panel, .read-failure').exists()).toBe(false)
  expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
  expect(feedback.banner).not.toHaveBeenCalled()
})

test.each(['未登录', '普通用户'])('%s可读取公开品牌但不能在外观页写入', async kind => {
  if (kind === '未登录') user.token = ''
  else user.admin = false
  await store.load()
  expect(store.title).toBe(brand.title)
  const vm = await open()
  await vm.handleBrandingSave()
  await store.save({ ...changed, revision: a })
  expect.soft(write).not.toHaveBeenCalled()
  expect(read).toHaveBeenCalledOnce()
  expect(page.find('.identity-panel').exists()).toBe(false)
})

test.each(['路由等待', '公开首读'])('%s时只撤回外观权限，普通页面仍能读取品牌', async phase => {
  const gate = Promise.withResolvers()
  const router = routerAt('Profile')
  if (phase === '路由等待') router.isReady = () => gate.promise
  else read.mockReturnValueOnce(gate.promise)
  read.mockResolvedValueOnce(result(b, changed))
  const initial = store.initialize(router)
  await flushPromises()
  user.admin = false
  gate.resolve(result())
  await initial
  await flushPromises()
  expect(read).toHaveBeenCalledTimes(phase === '路由等待' ? 1 : 2)
  expect(store.loaded).toBe(true)
  expect(store.title).toBe(changed.title)
  expect(document.title).toBe(changed.title)
  expect(write).not.toHaveBeenCalled()
})

test.each(['Profile', 'BrandingConfig'])('等待菜单授权后直达 %s，页头和编辑页只读一次', async name => {
  user.admin = false
  const gate = Promise.withResolvers()
  const pending = store.initialize({ ...routerAt(name), isReady: () => gate.promise })
  expect(read).not.toHaveBeenCalled()
  user.admin = true
  gate.resolve()
  await pending
  if (name === 'BrandingConfig') {
    expect(read).not.toHaveBeenCalled()
    expect((await open()).ready).toBe(true)
  }
  expect(read).toHaveBeenCalledOnce()
  expect(store.title).toBe(brand.title)
})

test.each(['路由等待', '公开首读'])('%s时更换已登录身份，旧初始化不得补读', async phase => {
  const gate = Promise.withResolvers()
  const router = routerAt('Profile')
  if (phase === '路由等待') router.isReady = () => gate.promise
  else read.mockReturnValueOnce(gate.promise)
  const initial = store.initialize(router)
  await flushPromises()
  user.loginRevision++
  gate.resolve(result())
  await initial
  expect(read).toHaveBeenCalledTimes(phase === '路由等待' ? 0 : 1)
  expect(store.loaded).toBe(false)
  expect(store.title).toBe('CSCAN')
})

test.each(['Profile', 'BrandingConfig'])('匿名首读被登录中断，按实际落点 %s 重新读取一次', async name => {
  user.token = ''
  const gate = Promise.withResolvers()
  const router = routerAt('Login')
  const hooks = new Set()
  router.afterEach = cb => { hooks.add(cb); return () => hooks.delete(cb) }
  const navigate = (...args) => hooks.forEach(cb => cb(...args))
  read.mockReturnValueOnce(gate.promise).mockResolvedValueOnce(result(b, changed))
  const start = store.initialize(router)
  await flushPromises()
  user.token = 'new'
  user.loginRevision++
  gate.resolve(result())
  await start
  expect(read).toHaveBeenCalledOnce()
  expect(store.loaded).toBe(false)
  const from = router.currentRoute.value
  navigate({ name: 'Profile' }, from, new Error('redirect'))
  expect(read).toHaveBeenCalledOnce()
  router.currentRoute.value = { name }
  navigate(router.currentRoute.value, from)
  await flushPromises()
  expect(hooks.size).toBe(0)
  if (name === 'BrandingConfig') {
    expect(read).toHaveBeenCalledOnce()
    expect((await open()).ready).toBe(true)
  }
  expect(read).toHaveBeenCalledTimes(2)
  expect(store.title).toBe(changed.title)
  expect(write).not.toHaveBeenCalled()
})
