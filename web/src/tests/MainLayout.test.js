import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import { useAppearanceStore } from '@/stores/appearance'
import { useUserStore } from '@/stores/user'
import { i18n } from '@/i18n'
import MainLayout from '@/layouts/MainLayout.vue'

vi.mock('@/api/request', () => ({
  default: { post: vi.fn().mockResolvedValue({ code: 0, done: true }) }
}))

const widthKey = 'cscan:sidebar-width:alice'
const pointer = { pointerId: 1, isPrimary: true, button: 0 }
let wrapper
let pinia
const media = new Map()

async function renderLayout(userId = 'alice') {
  wrapper?.unmount()
  localStorage.setItem('userId', userId)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', meta: { title: 'menu.Dashboard' }, component: { render: () => null } }]
  })
  await router.push('/')
  pinia = createPinia()
  vi.spyOn(useUserStore(pinia), 'refreshProfile').mockResolvedValue(undefined)
  wrapper = mount(MainLayout, {
    global: {
      plugins: [pinia, router, i18n, ElementPlus],
      stubs: { teleport: true, ThemeSwitcher: true, LanguageSwitcher: true, ElDropdown: true }
    }
  })
  await flushPromises()
}

const width = () => wrapper.get('.layout-container').element.style.getPropertyValue('--sidebar-space')
const handle = () => wrapper.find('[role="separator"]')
const toggle = () => wrapper.get('.menu-toggle').trigger('click')

async function startDrag(clientX) {
  const grip = handle()
  grip.element.setPointerCapture = vi.fn()
  await grip.trigger('pointerdown', { ...pointer, clientX })
  expect(grip.element.setPointerCapture).toHaveBeenCalledWith(pointer.pointerId)
  return grip
}

async function resizeWindow(width) {
  vi.stubGlobal('innerWidth', width)
  for (const [limit, query] of media) {
    if (query.matches === (width <= limit)) continue
    query.matches = width <= limit
    query.dispatchEvent(new Event('change'))
  }
  window.dispatchEvent(new Event('resize'))
  await nextTick()
}

beforeEach(() => {
  vi.stubGlobal('innerWidth', 1440)
  vi.stubGlobal('matchMedia', text => {
    const limit = Number(text.match(/max-width:\s*(\d+)px/)?.[1])
    if (!media.has(limit)) media.set(limit, Object.assign(new EventTarget(), { matches: window.innerWidth <= limit }))
    return media.get(limit)
  })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  localStorage.clear()
  media.clear()
  vi.unstubAllGlobals()
})

describe('导航菜单宽度', () => {
  test('拖动时实时调整，松手后按账号记住宽度', async () => {
    await renderLayout()
    expect(width()).toBe('272px')
    const grip = await startDrag(275)
    await grip.trigger('pointermove', { ...pointer, clientX: 343 })
    expect(width()).toBe('340px')
    expect(localStorage.getItem(widthKey)).toBeNull()
    await grip.trigger('pointerup', { ...pointer, clientX: 343 })
    expect(localStorage.getItem(widthKey)).toBe('340')
    await renderLayout('bob')
    expect(width()).toBe('272px')
    await renderLayout()
    expect(width()).toBe('340px')
  })

  test('折叠、窗口缩小和移动端抽屉不会覆盖桌面宽度', async () => {
    localStorage.setItem(widthKey, '440')
    await renderLayout()
    await toggle()
    expect(wrapper.get('.layout-container').classes()).toContain('collapsed')
    expect(width()).toBe('')
    expect(handle().exists()).toBe(false)
    await toggle()
    expect(width()).toBe('440px')
    await resizeWindow(900)
    expect(handle().exists()).toBe(false)
    await toggle()
    expect(width()).toBe('360px')
    await resizeWindow(390)
    await toggle()
    expect(width()).toBe('')
    expect(handle().exists()).toBe(false)
    await wrapper.get('.sidebar-backdrop').trigger('click')
    await resizeWindow(1440)
    expect(width()).toBe('440px')
    expect(localStorage.getItem(widthKey)).toBe('440')
  })

  test('缓存无效时使用默认值，拖动有上下限且可取消', async () => {
    localStorage.setItem(widthKey, 'invalid')
    await renderLayout()
    expect(width()).toBe('272px')
    const grip = await startDrag(272)
    await grip.trigger('pointermove', { ...pointer, clientX: 800 })
    expect(width()).toBe('480px')
    await grip.trigger('pointermove', { ...pointer, clientX: 10 })
    expect(width()).toBe('180px')
    await grip.trigger('pointercancel', pointer)
    expect(width()).toBe('272px')
    expect(localStorage.getItem(widthKey)).toBe('invalid')
  })

  test('忽略其他指针，窗口失焦后松手不保存临时宽度', async () => {
    localStorage.setItem(widthKey, '320')
    await renderLayout()
    const grip = await startDrag(320)
    await grip.trigger('pointermove', { ...pointer, clientX: 410 })
    await grip.trigger('pointerup', { pointerId: 2 })
    expect(width()).toBe('410px')
    window.dispatchEvent(new Event('blur'))
    await grip.trigger('pointerup', pointer)
    expect(width()).toBe('320px')
    expect(localStorage.getItem(widthKey)).toBe('320')
  })

  test('方向键调整后保存宽度，双击恢复自适应默认值', async () => {
    await renderLayout()
    await handle().trigger('keydown', { key: 'ArrowRight' })
    expect(width()).toBe('282px')
    expect(localStorage.getItem(widthKey)).toBe('282')
    await handle().trigger('dblclick')
    expect(width()).toBe('272px')
    expect(localStorage.getItem(widthKey)).toBeNull()
    await resizeWindow(1240)
    expect(width()).toBe('224px')
  })

  test('切换账号或布局时取消拖拽，顶栏、图标栏与抽屉不显示调宽控件', async () => {
    localStorage.setItem(widthKey, '330')
    await renderLayout()
    const grip = await startDrag(330)
    await grip.trigger('pointermove', { ...pointer, clientX: 410 })
    useUserStore(pinia).userId = 'bob'
    await grip.trigger('pointerup', pointer)
    expect(width()).toBe('272px')
    expect(localStorage.getItem(widthKey)).toBe('330')
    expect(localStorage.getItem('cscan:sidebar-width:bob')).toBeNull()
    const { options } = useAppearanceStore(pinia)
    for (const mode of ['top', 'top-centered', 'rail', 'rail-centered', 'drawer']) {
      options.navMode = mode
      await nextTick()
      expect(handle().exists()).toBe(false)
      expect(width()).toBe('')
    }
    options.navMode = 'side'
    await nextTick()
    expect(handle().attributes('aria-controls')).toBe('navigation')
    await handle().trigger('keydown', { key: 'Home' })
    expect(width()).toBe('180px')
    await handle().trigger('keydown', { key: 'End' })
    expect(width()).toBe('480px')
  })
})
