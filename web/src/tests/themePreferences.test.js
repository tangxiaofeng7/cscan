import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createPinia, disposePinia, setActivePinia } from 'pinia'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ThemeSwitcher from '@/components/ThemeSwitcher.vue'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import { feedback } from '@/utils/feedback'
import request from '@/api/request'
import { useThemeStore } from '@/stores/theme'
import { useAppearanceStore } from '@/stores/appearance'
import { useLocaleStore } from '@/stores/locale'
import installDefaults from '@/config/application-defaults.json'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))

let pinia, user
const shared = {
  code: 0,
  config: { theme: 'light', themeStyle: 'fantastic:{"light":{"color":"indigo"}}' }
}

function boot() {
  if (pinia) disposePinia(pinia)
  pinia = createPinia()
  setActivePinia(pinia)
  const store = useThemeStore()
  store.initTheme()
  return store
}

beforeEach(() => {
  user = reactive({
    token: 'fixture', userId: 'admin', loginSessionId: 'session', loginRevision: 0,
    isAdmin: true, role: 'admin', isCurrentLogin: vi.fn(() => true)
  })
  request.post.mockReset().mockResolvedValue(shared)
})

afterEach(() => {
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
  disposePinia(pinia)
  pinia = null
  localStorage.clear()
  history.replaceState({}, '', '/')
})

test.each(['取消前', '取消后'])('全站配色在试色%s到达，取消后仍接收且保留本机明暗', async when => {
  localStorage.setItem('theme', 'light')
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const store = boot()
  store.toggleTheme()
  const previous = store.startEditing()
  store.setPalette('color', 'rose')
  if (when === '取消前') {
    gate.resolve(shared)
    await flushPromises()
    expect(store.palette.color).toBe('rose')
  }
  store.restore(previous)
  if (when === '取消后') gate.resolve(shared)
  await flushPromises()
  expect(store.palette.color).toBe('indigo')
  expect(store.scheme).toBe('dark')
  expect(localStorage.getItem('themeStyle')).toBe(store.themeStyle)
  expect(request.post).toHaveBeenCalledOnce()
})

test.each(['本机保存', '全站保存', '失败后取消'])('编辑期间收到全站配置后%s', async action => {
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const store = boot()
  const previous = store.startEditing()
  gate.resolve(shared)
  await flushPromises()
  store.reset()
  store.setPalette('color', 'rose')
  if (action === '本机保存') store.applyLocal()
  else if (action === '全站保存') await store.apply()
  else {
    request.post.mockResolvedValueOnce({ code: 500, msg: 'failed' })
    await expect(store.apply()).rejects.toThrow('failed')
    store.restore(previous)
  }
  expect(store.palette.color).toBe(action === '失败后取消' ? 'indigo' : 'rose')
})

test.each([
  ['1', true, false], ['0', false, false], ['0', true, true]
])('本地验收 %s，管理员 %s，全站保存入口 %s', async (local, admin, enabled) => {
  vi.stubEnv('VITE_LOCAL_CONSOLE', local)
  user.isAdmin = admin
  boot()
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  const wrapper = mount(ThemeSwitcher, {
    global: { plugins: [pinia, i18n], stubs: {
      ApplicationSettings: true, AppDrawer: { template: '<div><slot name="footer" /></div>' }
    } }
  })
  try {
    expect(wrapper.get('.app-settings-btn').classes()).not.toContain('theme-float')
    expect(wrapper.text()).toContain(zh.appearance.local)
    expect(wrapper.text()).toContain(enabled ? zh.theme.shared : zh.appearance.localHint)
    expect(wrapper.findAll('button').some(button => button.text() === zh.theme.apply)).toBe(enabled)
    if (!enabled) {
      await wrapper.vm.finish(true)
      expect(request.post.mock.calls.some(([path]) => path === '/theme/config/save')).toBe(false)
    }
  } finally {
    wrapper.unmount()
  }
})

test('首次安装和恢复默认使用同一份应用配置，空服务端回执不会改变配色', async () => {
  request.post.mockResolvedValue({ code: 0, config: { theme: 'system' } })
  const store = boot()
  const appearance = useAppearanceStore()
  const initial = { theme: 'dark', themeStyle: 'fantastic' }
  expect(store.snapshot()).toEqual(initial)
  await flushPromises()
  expect(store.snapshot()).toEqual(initial)
  expect(appearance.options).toEqual(installDefaults.layout)
  expect(appearance.options).toMatchObject({ navMode: 'side', navDark: false, watermark: false })
  expect(store.settings).toMatchObject({
    light: { base: 'neutral', color: 'default' }, dark: { base: 'neutral', color: 'default' },
    sync: true, radius: 0.5, colorAmblyopia: false
  })
  expect(store.scheme).toBe('dark')
  store.theme = 'light'
  store.setPalette('color', 'blue')
  store.settings.radius = 0
  Object.assign(appearance.options, { navMode: 'side-inset', navDark: true, watermark: true, tabDouble: 'none' })
  store.reset()
  appearance.reset()
  expect(store.snapshot()).toEqual(initial)
  expect(appearance.options).toEqual(installDefaults.layout)
  expect(localStorage.length).toBe(0)
})

test('新访客读取全站主题，不需要已登录的会话', async () => {
  user.token = ''
  user.isCurrentLogin.mockReturnValue(false)
  const store = boot()
  await flushPromises()
  expect(store.scheme).toBe('light')
  expect(store.palette.color).toBe('indigo')
  expect(request.post).toHaveBeenCalledOnce()
})

test('仅切换明暗时沿用安装配色，旧的本机主题和布局优先于安装配置', async () => {
  user.token = ''
  boot().toggleTheme()
  const refreshed = boot()
  expect(refreshed.snapshot()).toEqual({ theme: 'light', themeStyle: installDefaults.themeStyle })
  localStorage.setItem('themeStyle', 'fantastic:{"light":{"color":"green"},"radius":0.75}')
  localStorage.setItem('themeOverride', 'all')
  localStorage.setItem('cscan:appearance', JSON.stringify({
    navMode: 'side-inset', navDark: true, swapBars: false, homePinned: true, favorite: true,
    headerMode: 'invalid', watermark: true, dynamicTitle: false
  }))
  user.token = 'fixture'
  request.post.mockClear()
  const existing = boot()
  const appearance = useAppearanceStore()
  expect(existing.scheme).toBe('light')
  expect(existing.palette.color).toBe('green')
  expect(existing.settings.radius).toBe(0.75)
  expect(appearance.options).toMatchObject({
    navMode: 'side-inset', navDark: true, swapBars: false, homePinned: true, favorite: true,
    headerMode: 'fixed', watermark: true, dynamicTitle: false, navStyle: 'arrow'
  })
  expect(request.post).not.toHaveBeenCalled()
})

test('明暗切换即时生效，慢到的全站配置和刷新只更新色板', async () => {
  localStorage.setItem('theme', 'light')
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const store = boot()
  store.toggleTheme()
  expect(document.documentElement.classList.contains('dark')).toBe(true)
  expect(localStorage.getItem('theme')).toBe('dark')
  gate.resolve(shared)
  await flushPromises()
  expect(store.scheme).toBe('dark')
  expect(store.palette.color).toBe('indigo')

  request.post.mockResolvedValueOnce({ code: 0, config: { theme: 'light', themeStyle: 'fantastic' } })
  const refreshed = boot()
  await flushPromises()
  expect(refreshed.scheme).toBe('dark')
  expect(refreshed.palette.color).toBe('default')
  expect(request.post.mock.calls).toEqual(Array(2).fill(['/theme/config/get', undefined, { timeout: 4000, silentError: true }]))
})

test('登录前的切换也能保留到登录后，旧缓存仍可接受全站配置', async () => {
  localStorage.setItem('theme', 'light')
  request.post.mockResolvedValue({ code: 0, config: { theme: 'dark', themeStyle: 'console' } })
  const store = boot()
  await flushPromises()
  expect(store.isDark).toBe(true)
  user.token = ''
  await flushPromises()
  store.toggleTheme()
  user.token = 'second'
  await flushPromises()
  expect(store.isDark).toBe(false)
  expect(request.post.mock.calls).toEqual(Array(2).fill(['/theme/config/get', undefined, { timeout: 4000, silentError: true }]))
})

test('预览和撤销不写本机，显式保存到本机后保留全部设置和独立明暗色板', async () => {
  history.replaceState({}, '', '/?preview=fantastic')
  localStorage.setItem('theme', 'system')
  localStorage.setItem('themeStyle', 'console')
  const store = boot()
  expect(store.scheme).toBe('light')
  store.toggleTheme()
  expect(localStorage.getItem('theme')).toBe('system')
  const before = store.startEditing()
  store.setPalette('color', 'rose')
  store.reset()
  store.restore(before)
  expect(store.snapshot()).toEqual({ theme: 'dark', themeStyle: 'fantastic' })
  expect(localStorage.getItem('themeStyle')).toBe('console')
  expect(localStorage.length).toBe(2)

  store.setSync(false)
  store.setPalette('base', 'mist')
  store.settings.radius = 0.75
  store.settings.colorAmblyopia = true
  store.applyLocal()
  expect(store.preview).toBe(false)
  store.toggleTheme()
  history.replaceState({}, '', '/')
  const refreshed = boot()
  await flushPromises()
  expect(refreshed.snapshot()).toEqual(store.snapshot())
  expect(refreshed.scheme).toBe('light')
  expect(refreshed.settings).toMatchObject({
    light: { base: 'neutral' }, dark: { base: 'mist' },
    sync: false, radius: 0.75, colorAmblyopia: true
  })
  expect(request.post).not.toHaveBeenCalled()
})

test('本机保存阻止未完成的读取覆盖新配置，全站保存成功后才解除本机覆盖', async () => {
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const store = boot()
  store.theme = 'dark'
  store.setPalette('color', 'rose')
  store.applyLocal()
  gate.resolve(shared)
  await flushPromises()
  expect(store.palette.color).toBe('rose')

  request.post.mockResolvedValueOnce({ code: 500, msg: 'failed' })
  await expect(store.apply()).rejects.toThrow('failed')
  const refreshed = boot()
  await flushPromises()
  expect(refreshed.snapshot()).toEqual(store.snapshot())
  await refreshed.apply()
  expect(request.post).toHaveBeenLastCalledWith('/theme/config/save', refreshed.snapshot(), { silentError: true })
  const next = boot()
  await flushPromises()
  expect(next.scheme).toBe('light')
  expect(next.palette.color).toBe('indigo')
})

function editor(messages = zh) {
  const i18n = createI18n({ legacy: false, locale: 'current', messages: { current: messages } })
  return mount(ThemeSwitcher, {
    global: { plugins: [pinia, i18n], stubs: {
      ApplicationSettings: true, AppDrawer: { template: '<div><slot name="footer" /></div>' }
    } }
  })
}

function draft(messages) {
  localStorage.setItem('themeOverride', 'all')
  localStorage.setItem('locale', 'zh-CN')
  const store = boot()
  const appearance = useAppearanceStore()
  const before = { theme: store.snapshot(), layout: { ...appearance.options } }
  const wrapper = editor(messages)
  wrapper.vm.show()
  store.setPalette('color', 'rose')
  appearance.options.navDark = !appearance.options.navDark
  wrapper.vm.language = 'en-US'
  const saved = vi.spyOn(feedback, 'banner').mockImplementation(() => {})
  const failed = vi.spyOn(feedback, 'error').mockImplementation(() => {})
  return { wrapper, store, appearance, before, saved, failed }
}

function assertUnwritten() {
  expect(localStorage.getItem('themeOverride')).toBe('all')
  expect(localStorage.getItem('themeStyle')).toBeNull()
  expect(localStorage.getItem('theme')).toBeNull()
  expect(localStorage.getItem('cscan:appearance')).toBeNull()
  expect(localStorage.getItem('locale')).toBe('zh-CN')
}

function rejectStorage(key, method = 'setItem', beforeReject) {
  const storage = localStorage
  vi.stubGlobal('localStorage', new Proxy(storage, {
    get(target, property) {
      if (property !== method) return target[property]
      return (name, ...args) => {
        if (name === key) {
          beforeReject?.(target)
          throw new DOMException('private diagnostic', 'QuotaExceededError')
        }
        return target[property](name, ...args)
      }
    }
  }))
}

test.each(['theme', 'themeStyle', 'themeOverride', 'cscan:appearance', 'locale'])(
  '本机保存写入 %s 失败，撤回之前的写入并保留草稿，恢复后可重试', async key => {
    user.isAdmin = false
    const { wrapper, store, appearance, before, failed } = draft()
    const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
    const locale = useLocaleStore()
    const previousLanguage = locale.currentLocale
    localStorage.setItem('themeOverride', 'mode')
    localStorage.setItem('theme', 'light')
    localStorage.setItem('themeStyle', 'fantastic')
    localStorage.setItem('cscan:appearance', JSON.stringify(before.layout))
    localStorage.setItem('unrelated', 'unchanged')
    rejectStorage(key)
    try {
      await wrapper.vm.finish(false)
      expect(localStorage.getItem('theme')).toBe('light')
      expect(localStorage.getItem('themeStyle')).toBe('fantastic')
      expect(localStorage.getItem('themeOverride')).toBe('mode')
      expect(localStorage.getItem('cscan:appearance')).toBe(JSON.stringify(before.layout))
      expect(localStorage.getItem('locale')).toBe('zh-CN')
      expect(localStorage.getItem('unrelated')).toBe('unchanged')
      expect(appearance.saved).toEqual(before.layout)
      expect(appearance.options.navDark).not.toBe(before.layout.navDark)
      expect(store.palette.color).toBe('rose')
      expect(locale.currentLocale).toBe(previousLanguage)
      expect(wrapper.vm.open).toBe(true)
      expect(wrapper.vm.saving).toBe(false)
      expect(success).not.toHaveBeenCalled()
      expect(failed).toHaveBeenCalledExactlyOnceWith(zh.theme.localFailed, 'local-theme')
      vi.unstubAllGlobals()
      await wrapper.vm.finish(false)
      expect(wrapper.vm.open).toBe(false)
      expect(success).toHaveBeenCalledExactlyOnceWith(zh.appearance.saved, 'local-theme')
      expect(localStorage.getItem('themeStyle')).toBe(store.themeStyle)
      expect(localStorage.getItem('themeOverride')).toBe('all')
      expect(localStorage.getItem('locale')).toBe('en-US')
      expect(appearance.saved).toEqual(appearance.options)
      expect(request.post).not.toHaveBeenCalled()
    } finally { wrapper.unmount() }
  })

test('本机保存失败后取消，仍可接收编辑期间到达的全站主题', async () => {
  const store = boot()
  const wrapper = editor()
  wrapper.vm.show()
  store.setPalette('color', 'rose')
  await flushPromises()
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  rejectStorage('cscan:appearance')
  try {
    await wrapper.vm.finish(false)
    expect(localStorage.getItem('themeOverride')).toBeNull()
    expect(localStorage.getItem('themeStyle')).toBeNull()
    wrapper.vm.cancel()
    expect(store.palette.color).toBe('indigo')
    expect(localStorage.getItem('themeStyle')).toBe(store.themeStyle)
  } finally { wrapper.unmount() }
})

test('恢复默认语言时删除失败，不改变已保存的界面语言和布局', async () => {
  const { wrapper, appearance, before, failed } = draft(en)
  const locale = useLocaleStore()
  locale.changeLocale('en-US')
  wrapper.vm.language = 'zh-CN'
  rejectStorage('locale', 'removeItem')
  try {
    await wrapper.vm.finish(false)
    expect(failed).toHaveBeenCalledExactlyOnceWith(en.theme.localFailed, 'local-theme')
    expect(locale.currentLocale).toBe('en-US')
    expect(localStorage.getItem('locale')).toBe('en-US')
    expect(localStorage.getItem('themeStyle')).toBeNull()
    expect(localStorage.getItem('cscan:appearance')).toBeNull()
    expect(appearance.saved).toEqual(before.layout)
    wrapper.vm.cancel()
    expect(appearance.options).toEqual(before.layout)
  } finally { wrapper.unmount() }
})

test('撤回时一个键不可写，继续恢复其他键并保留另一窗口刚写的值', async () => {
  const { wrapper, failed } = draft()
  rejectStorage('locale', 'setItem', storage => storage.setItem('theme', 'system'))
  rejectStorage('cscan:appearance', 'removeItem')
  try {
    await wrapper.vm.finish(false)
    expect(localStorage.getItem('cscan:appearance')).not.toBeNull()
    expect(localStorage.getItem('themeStyle')).toBeNull()
    expect(localStorage.getItem('theme')).toBe('system')
    expect(failed).toHaveBeenCalledExactlyOnceWith(zh.theme.localFailed, 'local-theme')
    expect(wrapper.vm.open).toBe(true)
  } finally { wrapper.unmount() }
})

test('取消时缓存全站色板失败也恢复布局，且不留下部分主题缓存', async () => {
  const store = boot()
  const wrapper = editor()
  const appearance = useAppearanceStore()
  const layout = { ...appearance.options }
  wrapper.vm.show()
  appearance.options.navDark = !layout.navDark
  await flushPromises()
  rejectStorage('themeStyle')
  try {
    wrapper.vm.cancel()
    expect(store.palette.color).toBe('indigo')
    expect(appearance.options).toEqual(layout)
    expect(localStorage.getItem('theme')).toBeNull()
    expect(localStorage.getItem('themeStyle')).toBeNull()
    expect(wrapper.vm.open).toBe(false)
  } finally { wrapper.unmount() }
})

test.each([
  ['themeOverride', 'removeItem', zh],
  ['cscan:appearance', 'setItem', zh],
  ['locale', 'setItem', en]
])('全站已保存但本机 %s 失败时明确区分结果，关闭抽屉且不再次提交', async (key, method, messages) => {
  const { wrapper, store, appearance, before, saved, failed } = draft(messages)
  const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  rejectStorage(key, method)
  try {
    await wrapper.vm.finish(true)
    assertUnwritten()
    expect(store.palette.color).toBe('rose')
    expect(appearance.saved).toEqual(before.layout)
    expect(appearance.options).toEqual(before.layout)
    expect(wrapper.vm.open).toBe(false)
    expect(saved).not.toHaveBeenCalled()
    expect(failed).not.toHaveBeenCalled()
    expect(warning).toHaveBeenCalledExactlyOnceWith(messages.theme.sharedOnly, 'shared-theme')
    await wrapper.vm.finish(true)
    expect(request.post).toHaveBeenCalledExactlyOnceWith('/theme/config/save', store.snapshot(), { silentError: true })
  } finally { wrapper.unmount() }
})

test('明暗偏好标记写入失败时不留下单独的明暗缓存，本次切换仍生效', async () => {
  request.post.mockResolvedValueOnce({ code: 0, config: { theme: 'system' } })
  const store = boot()
  rejectStorage('themeOverride')
  store.toggleTheme()
  await flushPromises()
  expect(store.scheme).toBe('light')
  expect(localStorage.getItem('theme')).toBeNull()
  expect(localStorage.getItem('themeOverride')).toBeNull()
})

test('运行中拒绝读取本机偏好时可打开、取消试色，初始化时保留安装默认值', async () => {
  rejectStorage('theme', 'getItem')
  rejectStorage('themeOverride', 'getItem')
  rejectStorage('locale', 'getItem')
  const store = boot()
  const wrapper = editor()
  try {
    wrapper.vm.show()
    expect(wrapper.vm.open).toBe(true)
    expect(wrapper.vm.language).toBe(useLocaleStore().currentLocale)
    store.setPalette('color', 'rose')
    wrapper.vm.cancel()
    await flushPromises()
    expect(store.snapshot()).toEqual({ theme: installDefaults.theme, themeStyle: installDefaults.themeStyle })
    expect(request.post).not.toHaveBeenCalled()
  } finally { wrapper.unmount() }
})

test.each(['撤权', '撤权再授权', '切换会话', '跨窗口更新', '重登', '切换账号', '切换角色', '卸载', '取消'])(
  '全站主题保存等待期间%s，旧成功回执不能提交本机偏好或显示成功', async change => {
    const { wrapper, store, appearance, before, saved, failed } = draft()
    const gate = Promise.withResolvers()
    request.post.mockReturnValueOnce(gate.promise)
    try {
      const pending = wrapper.vm.finish(true)
      expect(request.post).toHaveBeenCalledOnce()
      if (change.startsWith('撤权')) user.isAdmin = false
      if (change === '撤权再授权') user.isAdmin = true
      if (change === '切换会话') user.loginSessionId = 'other'
      if (change === '跨窗口更新') user.isCurrentLogin.mockReturnValue(false)
      if (change === '重登') user.loginRevision++
      if (change === '切换账号') user.userId = 'other'
      if (change === '切换角色') user.role = 'other'
      if (change === '卸载') wrapper.unmount()
      if (change === '取消') wrapper.vm.cancel()
      gate.resolve({ code: 0 })
      await pending
      assertUnwritten()
      expect(store.snapshot()).toEqual(before.theme)
      expect(appearance.options).toEqual(before.layout)
      expect(saved).not.toHaveBeenCalled()
      expect(failed).not.toHaveBeenCalled()
    } finally {
      if (change !== '卸载') wrapper.unmount()
    }
  })

test.each(['取消', '重开', '撤权后恢复', '换回原会话'])('主题存储层%s也不能恢复旧回执', async change => {
  localStorage.setItem('themeOverride', 'all')
  const store = boot()
  const original = store.startEditing()
  store.setPalette('color', 'rose')
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const pending = store.apply()
  if (change === '取消') store.restore(original)
  if (change === '重开') store.startEditing()
  if (change === '撤权后恢复') {
    user.isAdmin = false
    user.isAdmin = true
  }
  if (change === '换回原会话') {
    user.loginSessionId = 'other'
    user.loginSessionId = 'session'
  }
  gate.resolve({ code: 0 })
  await pending
  expect(localStorage.getItem('themeOverride')).toBe('all')
  expect(localStorage.getItem('themeStyle')).toBeNull()
  if (change === '取消') expect(store.snapshot()).toEqual(original)
})

test.each(['本地控制台', '无权限', '无登录', '其他窗口登录'])('主题存储层拦截%s的全站保存，不改为本机保存', async change => {
  localStorage.setItem('themeOverride', 'all')
  const store = boot()
  if (change === '本地控制台') vi.stubEnv('VITE_LOCAL_CONSOLE', '1')
  if (change === '无权限') user.isAdmin = false
  if (change === '无登录') user.token = ''
  if (change === '其他窗口登录') user.isCurrentLogin.mockReturnValue(false)
  await store.apply()
  expect(request.post).not.toHaveBeenCalled()
  expect(localStorage.getItem('themeStyle')).toBeNull()
})

test.each([['zh', zh], ['en', en]])('主题保存失败 %s 各显示一次分类提示并保留草稿', async (_, messages) => {
  const { wrapper, store, saved, failed } = draft(messages)
  try {
    const rejected = { code: 403, msg: 'private diagnostic' }
    for (const [response, resultFeedback, http] of [
      [rejected, messages.error.forbidden],
      [{ code: 0, data: rejected }, messages.error.forbidden],
      [{ response: { status: 403 } }, messages.error.forbidden, true],
      [{ code: 0, data: { code: 429 } }, messages.error.throttled],
      [{ code: 503 }, messages.error.serviceUnavailable],
      [{ code: 'ETIMEDOUT' }, messages.error.requestTimeout, true],
      [null, messages.theme.failed]
    ]) {
      if (http) request.post.mockRejectedValueOnce(response)
      else request.post.mockResolvedValueOnce(response)
      await wrapper.vm.finish(true)
      expect(failed).toHaveBeenCalledExactlyOnceWith(resultFeedback, 'shared-theme')
      expect(request.post).toHaveBeenLastCalledWith('/theme/config/save', store.snapshot(), { silentError: true })
      expect(saved).not.toHaveBeenCalled()
      expect(store.palette.color).toBe('rose')
      assertUnwritten()
      failed.mockClear()
    }
    request.post.mockResolvedValueOnce({ code: 0, data: { code: 0 } })
    await wrapper.vm.finish(true)
    expect(saved).toHaveBeenCalledExactlyOnceWith(messages.feedback.theme, 'shared-theme')
    expect(localStorage.getItem('locale')).toBe('en-US')
    expect(localStorage.getItem('themeOverride')).toBeNull()
    expect(localStorage.getItem('themeStyle')).toBe(store.themeStyle)
    expect(localStorage.getItem('cscan:appearance')).not.toBeNull()
  } finally { wrapper.unmount() }
})

test('全站保存期间会话失效已由全局提示，页面不重复显示', async () => {
  const { wrapper, saved, failed } = draft()
  try {
    request.post.mockRejectedValueOnce({ response: { status: 401 }, sessionExpiredHandled: true })
    await wrapper.vm.finish(true)
    expect(failed).not.toHaveBeenCalled()
    expect(saved).not.toHaveBeenCalled()
    assertUnwritten()
  } finally { wrapper.unmount() }
})

test('重开主题设置时上次的拒绝回执不提示也不释放新保存锁', async () => {
  const { wrapper, store, saved, failed } = draft()
  const first = Promise.withResolvers()
  const second = Promise.withResolvers()
  request.post.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
  try {
    const stale = wrapper.vm.finish(true)
    user.isAdmin = false
    user.isAdmin = true
    wrapper.vm.show()
    store.setPalette('color', 'indigo')
    const latest = wrapper.vm.finish(true)
    first.reject({ response: { status: 403 } })
    await stale
    expect(request.post).toHaveBeenCalledTimes(2)
    expect(failed).not.toHaveBeenCalled()
    await wrapper.vm.finish(true)
    expect(request.post).toHaveBeenCalledTimes(2)
    second.resolve({ code: 0 })
    await latest
    expect(saved).toHaveBeenCalledOnce()
    expect(store.palette.color).toBe('indigo')
  } finally { wrapper.unmount() }
})

test('被拒的读取不会改变主题或作为取消后的待应用配置', async () => {
  request.post.mockResolvedValueOnce({ ...shared, data: { code: 403 } })
  const store = boot()
  const original = store.startEditing()
  await flushPromises()
  store.restore(original)
  expect(store.snapshot()).toEqual(original)
  expect(localStorage.getItem('themeStyle')).toBeNull()
})
