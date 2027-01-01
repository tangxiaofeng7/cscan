import { afterEach, expect, test, vi } from 'vitest'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElMenuItem, ElPagination, ElSubMenu, ElSwitch } from 'element-plus'
import { feedback } from '@/utils/feedback'
import * as icons from '@element-plus/icons-vue'
import * as lucide from 'lucide-vue-next'
import { i18n } from '@/i18n'
import appRouter from '@/router'
import { useUserStore } from '@/stores/user'
import { getRegistrationConfig, saveRegistrationConfig } from '@/api/auth'
import { getAssetInventory, getAssetMedia, getAssetTargetAssets } from '@/api/asset'
import Layout from '@/layouts/MainLayout.vue'
import Registration from '@/views/settings/RegistrationConfig.vue'
import GlobalAssetView from '@/components/asset/GlobalAssetView.vue'
import TargetInventory from '@/components/asset/TargetInventory.vue'

vi.mock('@/api/auth', () => ({
  getOnboardingStatus: async () => ({ code: 0, done: true }),
  getRegistrationConfig: vi.fn(),
  saveRegistrationConfig: vi.fn()
}))
vi.mock('@/api/asset', () => ({
  getAssetFilterOptions: async () => ({ code: 0, data: {} }),
  getAssetTargetCerts: async () => ({ code: 0, list: [] }),
  getAssetMedia: vi.fn(),
  getAssetInventory: vi.fn(),
  getAssetTargetAssets: vi.fn()
}))

let page
afterEach(() => {
  page?.unmount()
  page = undefined
  localStorage.clear()
  feedback.closeAll()
  vi.resetAllMocks()
})

test('菜单随权限变化移除空分组，路由图标引用已注册名称', async () => {
  const pinia = createPinia()
  localStorage.setItem('token', 'fixture')
  const user = useUserStore(pinia)
  user.role = 'admin'
  user.setAdminFlag(true)
  vi.spyOn(user, 'refreshProfile').mockResolvedValue(undefined)
  const routes = appRouter.getRoutes()
  for (const { path, meta } of routes) {
    if (!meta.icon) continue
    expect(typeof meta.icon, path).toBe('string')
    expect(Object.hasOwn(icons, meta.icon) || Object.hasOwn(lucide, meta.icon), path).toBe(true)
  }
  expect(appRouter.resolve('/settings-role').meta.icon).toBeTruthy()
  user.setManagedPaths(routes.map(route => route.path))
  user.setMenuPaths(['/dashboard', '/settings-role'])
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', redirect: '/dashboard' }, { path: '/dashboard', meta: { title: 'menu.Dashboard' }, component: { render: () => null } }]
  })
  await router.push('/dashboard')
  page = mount(Layout, {
    global: {
      plugins: [pinia, router, ElementPlus, i18n],
      stubs: { teleport: true, ElDropdown: true, ThemeSwitcher: true, LanguageSwitcher: true }
    }
  })
  const items = () => page.findAllComponents(ElMenuItem).map(item => item.props('index'))
  await flushPromises()
  const toggle = page.get('.menu-toggle')
  if (toggle.attributes('aria-expanded') === 'false') await toggle.trigger('click')
  await flushPromises()
  expect(items().sort()).toEqual(['/dashboard', '/settings-role'])
  expect(page.findAllComponents(ElSubMenu)).toHaveLength(1)
  user.setMenuPaths(['/dashboard'])
  await flushPromises()
  expect(items()).toEqual(['/dashboard'])
  expect(page.findAllComponents(ElSubMenu)).toHaveLength(0)
})

test.each([GlobalAssetView, TargetInventory])('服务清单筛选框有四个独立的可访问名称 %#', async component => {
  getAssetInventory.mockResolvedValue({ code: 0, total: 0, list: [] })
  getAssetTargetAssets.mockResolvedValue({ code: 0, data: { total: 0, list: [] } })
  page = mount(component, {
    props: { targetId: 'group' },
    global: { plugins: [ElementPlus, i18n], stubs: { AssetDetailSheet: true, ElDrawer: true } }
  })
  await flushPromises()
  const names = page.findAll('.filter-select input[role="combobox"]').map(field => field.attributes('aria-label'))
  expect(names).toEqual(['subPorts', 'subStatusCode', 'subTechnologies', 'labels'].map(key => i18n.global.t(`asset.targetView.${key}`)))
})

// The legacy screenshots tab is now part of both inventory tables.
test.each([
  ['全局', GlobalAssetView, getAssetInventory],
  ['分组', TargetInventory, getAssetTargetAssets]
])('%s截图列表每页默认十条，翻页保留页长', async (_, component, read) => {
  const screenshot = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=='
  const rows = Array.from({ length: 11 }, (_, i) => ({ id: String(i), host: 'fixture.invalid', port: 80, screenshot }))
  read.mockImplementation(async ({ page, pageSize }) => {
    const data = { total: rows.length, list: rows.slice((page - 1) * pageSize, page * pageSize) }
    return component === GlobalAssetView ? { code: 0, ...data } : { code: 0, data }
  })
  getAssetMedia.mockImplementation(async ({ ids }) => ({ code: 0, data: ids.map(id => ({ id, screenshot })) }))
  page = mount(component, {
    props: { targetId: 'group' },
    global: { plugins: [ElementPlus, i18n], stubs: { AssetDetailSheet: true, ElDrawer: true } }
  })
  await flushPromises()
  expect(read).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ page: 1, pageSize: 10 }))
  expect(page.getComponent(ElPagination).props('pageSize')).toBe(10)
  expect(page.findAll('.screenshot-thumb')).toHaveLength(10)
  await page.get('.el-pagination .btn-next').trigger('click')
  await flushPromises()
  expect(read).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, pageSize: 10 }))
  expect(page.findAll('.screenshot-thumb')).toHaveLength(1)
})

test('注册开关保存后显示服务端返回的更新时间', async () => {
  const pinia = createPinia()
  localStorage.setItem('token', 'fixture')
  const user = useUserStore(pinia)
  user.role = 'admin'
  user.setAdminFlag(true)
  user.setManagedPaths(['/registration-config'])
  user.setMenuPaths(['/registration-config'])
  getRegistrationConfig.mockResolvedValue({ code: 0, config: { enabled: false, requireApproval: true, updateTime: '2026-01-01' } })
  saveRegistrationConfig.mockResolvedValue({ code: 0, config: { enabled: true, requireApproval: true, updateTime: '2026-02-02' } })
  page = mount(Registration, { global: { plugins: [ElementPlus, pinia, i18n] } })
  await flushPromises()
  expect(page.get('.update-time').text()).toContain('2026-01-01')
  const [toggle, approval] = page.findAllComponents(ElSwitch)
  expect(approval.props('disabled')).toBe(true)
  await toggle.trigger('click')
  await flushPromises()
  expect(saveRegistrationConfig).toHaveBeenCalledExactlyOnceWith({ enabled: true, requireApproval: true })
  expect(approval.props('disabled')).toBe(false)
  expect(page.get('.update-time').text()).toContain('2026-02-02')
})
