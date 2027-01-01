import { afterEach, expect, test, vi } from 'vitest'
import { createPinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import { useBrandingStore } from '@/stores/branding'
import { i18n } from '@/i18n'
import request from '@/api/request'
import { getRoleList, getRoleMenuOptions, register, updateRole } from '@/api/auth'
import Login from '@/views/Login.vue'
import SetupWizard from '@/components/SetupWizard.vue'
import Roles from '@/views/settings/RoleManagement.vue'
import NotificationFilter from '@/views/HighRiskFilter.vue'

vi.mock('vue-router', () => ({ useRouter: () => ({}) }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/auth', () => ({
  getRoleList: vi.fn(), getRoleMenuOptions: vi.fn(), register: vi.fn(), updateRole: vi.fn()
}))

let page
function open(component) {
  const pinia = createPinia()
  if (component === Roles || component === NotificationFilter) {
    localStorage.setItem('token', 'fixture')
    const user = useUserStore(pinia)
    user.role = 'admin'
    user.userId = 'fixture-admin'
    user.setAdminFlag(true)
    user.setManagedPaths(['/settings-role', '/high-risk-filter', '/asset-management/space-search', '/fingerprint'])
    user.setMenuPaths(['/settings-role', '/high-risk-filter'])
  }
  page = mount(component, {
    global: {
      plugins: [ElementPlus, pinia, i18n],
      stubs: {
        ElTable: true, ElPagination: true, ElCheckboxGroup: component === NotificationFilter,
        AppDrawer: { template: '<div v-if="$attrs.modelValue"><slot /></div>' }
      }
    }
  })
}

afterEach(() => {
  page?.unmount()
  localStorage.clear()
  feedback.closeAll()
  vi.unstubAllGlobals()
  vi.resetAllMocks()
})

test.each([false, true, undefined])('登录页展示品牌，注册入口服从注册开关 %s', async registerEnabled => {
  vi.stubGlobal('fetch', vi.fn(async () => Response.json({ code: 0, hasUsers: true, registerEnabled })))
  request.post.mockResolvedValue({ code: 0, config: { title: 'Test Site', logoData: '/test.png' } })
  open(Login)
  await useBrandingStore().load()
  await flushPromises()
  expect(fetch).toHaveBeenCalledWith('/api/v1/system/status', expect.objectContaining({ method: 'POST' }))
  expect(request.post).toHaveBeenCalledWith('/branding/config/get', undefined, expect.objectContaining({ silentError: true }))
  expect(page.get('.brand [title]').attributes('title')).toBe('Test Site')
  expect(page.get('img').attributes('src')).toBe('/test.png')
  expect(document.title).toBe('Test Site')
  expect(page.find('.toggle-link').exists()).toBe(registerEnabled === true)
})

test('首次安装表单校验失败后可修改重试，不提交或抛出未处理异常', async () => {
  open(SetupWizard)
  page.vm.currentStep = 1
  await flushPromises()
  const validate = vi.spyOn(page.vm.formRef, 'validate').mockRejectedValue(new Error('required'))
  await expect(page.vm.handleSubmit()).resolves.toBeUndefined()
  expect(validate).toHaveBeenCalledOnce()
  expect(register).not.toHaveBeenCalled()
  expect(page.vm.currentStep).toBe(1)
  expect(page.vm.submitting).toBe(false)
})

test('编辑角色时勾选子页面并保留原有跨分组权限', async () => {
  getRoleMenuOptions.mockResolvedValue({ code: 0, menuPaths: ['/dashboard', '/task/edit/:id'] })
  const role = { id: 'id', name: 'editor', displayName: 'Editor', menuPaths: ['/dashboard'], revision: 'initial' }
  getRoleList.mockResolvedValue({ code: 0, list: [role] })
  updateRole.mockResolvedValue({ code: 0 })
  open(Roles)
  await flushPromises()
  page.vm.showRoleDialog(role)
  await flushPromises()
  const edit = page.get('.menu-perm-items input[value="/task/edit/:id"]')
  expect(edit.element.closest('label').textContent).toContain(i18n.global.t('menu.TaskEdit'))
  await edit.setValue(true)
  await page.vm.handleRoleSubmit()
  expect(updateRole).toHaveBeenCalledWith(expect.objectContaining({ menuPaths: ['/dashboard', '/task/edit/:id'] }))
})

test('通知过滤页面读取嵌套配置并保留显式关闭的开关', async () => {
  const config = {
    enabled: true, newAssetNotify: true, fixedNotify: false, newRiskNotify: false,
    highRiskFingerprints: [], highRiskPorts: [], highRiskPocSeverities: []
  }
  request.post.mockImplementation(async path => path === '/notify/highrisk/config/get'
    ? { code: 0, data: { config } }
    : { code: 0, list: [] })
  open(NotificationFilter)
  await flushPromises()
  expect(page.vm.filterConfig).toMatchObject(config)
})
