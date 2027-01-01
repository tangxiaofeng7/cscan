import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import TargetSettingsDrawer from '@/components/asset/TargetSettingsDrawer.vue'

vi.mock('@/api/request', () => ({ default: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => session }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave() {}, onBeforeRouteUpdate() {} }))
const session = reactive({ isAdmin: false, loginRevision: 1 })
const url = '/asset/target/registration/history'
const history = vi.fn()
const meta = { id: 'sample-a', registrationRevision: 3 }
function change(revision) {
  return {
    actorName: 'Reviewer ' + revision, reason: '旧原因', revision,
    at: '2026-12-0' + revision + 'T16:01:00Z',
    before: revision === 1 ? null : { assetAffiliation: '原部门', responsiblePerson: '原负责人' },
    after: { assetAffiliation: '现部门', responsiblePerson: '记录人 ' + revision, evidence: '旧凭据' }
  }
}
const page = (revisions, total = revisions.length) => ({ code: 0, total, list: revisions.map(change) })
let wrapper
beforeEach(() => {
  Object.assign(session, { isAdmin: true, loginRevision: 1 })
  history.mockReset().mockResolvedValue(page([3, 2, 1]))
  request.mockReset().mockImplementation(config => {
    if (config.url === url) return history(config.data)
    if (config.url === '/asset/filterOptions') return Promise.resolve({ code: 0, labels: [] })
    throw new Error('Unexpected request')
  })
})
afterEach(() => wrapper?.unmount())

async function open(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(TargetSettingsDrawer, {
    props: { meta, modelValue: true },
    global: {
      plugins: [i18n, ElementPlus],
      stubs: { ElDrawer: { template: '<section><slot /></section>' }, InventoryArchiveDialog: true }
    }
  })
  await flushPromises()
}
async function toggle() {
  await wrapper.get('.history-toggle').trigger('click')
  await flushPromises()
}

test('管理员展开时才加载，三次变更保留倒序、修改人、上海时间和前后登记值', async () => {
  await open()
  expect(history).not.toHaveBeenCalled()
  await toggle()
  expect(request).toHaveBeenLastCalledWith({ url, method: 'post', data: { id: meta.id, page: 1, pageSize: 10 } })
  const rows = wrapper.findAll('.registration-history article')
  expect(rows).toHaveLength(3)
  for (const [index, row] of rows.entries()) {
    const revision = 3 - index
    expect(row.text()).toContain('Reviewer ' + revision)
    expect(row.text()).not.toMatch(/旧原因|旧凭据|变更原因|授权状态/)
    expect(row.get('time').text()).toContain('2026-12-0' + (revision + 1) + ' 00:01:00')
    const changes = row.findAll('tbody tr').map(tr => tr.findAll('th, td').map(cell => cell.text()))
    expect(changes).toEqual([
      ['资产所属', revision === 1 ? '—' : '原部门', '现部门'],
      ['负责人', revision === 1 ? '—' : '原负责人', '记录人 ' + revision]
    ])
  }
  await toggle()
  expect(wrapper.text()).not.toContain('Reviewer')
  expect(history).toHaveBeenCalledTimes(1)
})

test('只向管理员显示历史，降权、换会话或关闭抽屉立即清空', async () => {
  session.isAdmin = false
  await open()
  expect(wrapper.find('.history-toggle').exists()).toBe(false)
  expect(wrapper.find('.save-btn').exists()).toBe(false)
  expect(wrapper.get('textarea').element.disabled).toBe(true)
  wrapper.vm.form.memo = 'changed'
  wrapper.vm.registration.assetAffiliation = '新部门'
  await wrapper.vm.handleSave()
  await wrapper.vm.saveRegistration()
  expect(request).not.toHaveBeenCalled()
  expect(history).not.toHaveBeenCalled()
  session.isAdmin = true
  await nextTick()
  await toggle()
  expect(wrapper.text()).toContain('Reviewer')
  session.loginRevision++
  await nextTick()
  expect(wrapper.text()).not.toContain('Reviewer')
  await toggle()
  session.isAdmin = false
  await nextTick()
  expect(wrapper.find('.registration-history').exists()).toBe(false)
  session.isAdmin = true
  await wrapper.setProps({ modelValue: false })
  expect(wrapper.find('.registration-history').exists()).toBe(false)
})

test('翻页按每页十条读取，刷新版本回到首页，失败与空记录分开', async () => {
  history.mockResolvedValueOnce(page([3], 11)).mockResolvedValueOnce(page([1], 11))
    .mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(page([]))
  await open('en-US')
  await toggle()
  expect(wrapper.get('summary').text()).toBe('Compare before and after')
  await wrapper.get('.registration-history .btn-next').trigger('click')
  await flushPromises()
  expect(history).toHaveBeenLastCalledWith({ id: meta.id, page: 2, pageSize: 10 })
  expect(wrapper.text()).toContain('Reviewer 1')
  wrapper.vm.revision++
  await flushPromises()
  expect(history).toHaveBeenLastCalledWith({ id: meta.id, page: 1, pageSize: 10 })
  expect(wrapper.text()).not.toContain('Reviewer 1')
  expect(wrapper.text()).not.toContain('No registration changes')
  await wrapper.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('No registration changes')
})

test('切换目标后不呈现前一目标迟到的结果', async () => {
  const delayed = Promise.withResolvers()
  history.mockReturnValueOnce(delayed.promise).mockResolvedValueOnce(page([2]))
  await open()
  await toggle()
  await wrapper.setProps({ meta: { ...meta, id: 'sample-b' } })
  expect(wrapper.get('.history-toggle').attributes('aria-expanded')).toBe('false')
  await toggle()
  expect(history).toHaveBeenLastCalledWith({ id: 'sample-b', page: 1, pageSize: 10 })
  delayed.resolve(page([3]))
  await flushPromises()
  expect(wrapper.text()).toContain('Reviewer 2')
  expect(wrapper.text()).not.toContain('Reviewer 3')
})
