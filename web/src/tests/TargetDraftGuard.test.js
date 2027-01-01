import { beforeEach, afterEach, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus, { ElMessageBox } from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import TargetSettingsDrawer from '@/components/asset/TargetSettingsDrawer.vue'
import { getAssetStat, updateAssetTarget } from '@/api/asset'

vi.mock('@/stores/user', () => ({ useUserStore: () => ({ isAdmin: true, canAccess: () => true, loginRevision: 1 }) }))
vi.mock('@/api/asset', () => ({
  getAssetStat: vi.fn(),
  getAssetFilterOptions: vi.fn().mockResolvedValue({ labels: [] }),
  updateAssetTarget: vi.fn()
}))
vi.mock('@/components/asset/AttackSurfaceInventory.vue', () => ({ default: { template: '<div />' } }))

const path = '/asset-management/space-search'
const query = { view: 'global', tab: 'service', targetId: 'a' }
const record = id => ({ id, targetValue: 'Record ' + id, memo: 'Memo ' + id })
let root, router, view, drawer, ask
beforeEach(async () => {
  vi.clearAllMocks()
  ask = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  getAssetStat.mockImplementation(async ({ targetId }) => ({
    code: 0, data: { target: record(targetId), metrics: [] }
  }))
  router = createRouter({ history: createMemoryHistory(), routes: [{ path, component: GlobalAttackSurfaceView }] })
  await router.push({ path, query })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  root = mount(RouterView, { attachTo: document.body, global: {
    plugins: [router, i18n, ElementPlus],
    stubs: { TargetSwitcher: true, InventoryArchiveDialog: true }
  } })
  await flushPromises()
  view = root.getComponent(GlobalAttackSurfaceView)
  view.vm.settingsOpen = true
  await flushPromises()
  drawer = root.getComponent(TargetSettingsDrawer)
  drawer.vm.form.memo = '保留原记录备注'
  drawer.vm.registration.assetAffiliation = '未保存的所属'
  drawer.vm.registration.responsiblePerson = '陈明'
  await nextTick()
})
afterEach(() => {
  root?.unmount()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

function expectOriginal() {
  expect(view.vm.settingsOpen).toBe(true)
  expect(drawer.vm.draftTitle).toBe('Record a')
  expect(drawer.vm.form.memo).toBe('保留原记录备注')
  expect(drawer.vm.registration).toEqual({ assetAffiliation: '未保存的所属', responsiblePerson: '陈明' })
}

test('同路径切换、返回清单或外部导航均可取消，当前记录的筛选变化不打断输入', async () => {
  view.vm.switchTarget('b')
  await flushPromises()
  expectOriginal()
  view.vm.backToTargets()
  await flushPromises()
  expectOriginal()
  await router.replace({ path, query: { ...query, targetId: 'c' } })
  expectOriginal()
  expect(router.currentRoute.value.query.targetId).toBe('a')
  expect(getAssetStat).toHaveBeenCalledOnce()
  await router.replace({ path, query: { ...query, tab: 'dir' } })
  expect(ask).toHaveBeenCalledTimes(3)
  expectOriginal()
  ask.mockResolvedValueOnce('confirm')
  view.vm.switchTarget('b')
  await flushPromises()
  expect(view.vm.settingsOpen).toBe(false)
  expect(router.currentRoute.value.query.targetId).toBe('b')
  expect(ask).toHaveBeenCalledTimes(4)
})

test('父组件直接更换记录时保留原稿并禁止跨记录保存，切回后恢复编辑', async () => {
  view.vm.target = record('b')
  await flushPromises()
  expectOriginal()
  expect(drawer.vm.recordChanged).toBe(true)
  await drawer.vm.handleSave()
  await drawer.vm.saveRegistration()
  expect(updateAssetTarget).not.toHaveBeenCalled()
  view.vm.target = record('a')
  await flushPromises()
  expectOriginal()
  expect(drawer.vm.recordChanged).toBe(false)
  ask.mockResolvedValueOnce('confirm')
  view.vm.target = record('c')
  await flushPromises()
  expect(drawer.vm.form.memo).toBe('Memo c')
  expect(drawer.vm.registration).toEqual({ assetAffiliation: '', responsiblePerson: '' })
  expect(ask).toHaveBeenCalledTimes(2)
})

test('关闭按钮、遮罩和 Escape 取消后均保留草稿', async () => {
  document.querySelector('.target-settings-drawer .el-drawer__close-btn').click()
  await flushPromises()
  expectOriginal()
  const overlay = document.querySelector('.target-settings-drawer').closest('.el-overlay')
  for (const type of ['mousedown', 'mouseup', 'click']) overlay.dispatchEvent(new MouseEvent(type, { bubbles: true }))
  await flushPromises()
  expectOriginal()
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }))
  await flushPromises()
  expectOriginal()
  expect(ask).toHaveBeenCalledTimes(3)
})
