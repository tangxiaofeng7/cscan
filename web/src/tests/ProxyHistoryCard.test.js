import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import ProxyHistoryCard from '@/views/settings/ProxyHistoryCard.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const success = { outcome: 'success', actorId: 'u-1', actorName: 'Taylor', ip: '10.0.0.2', at: '2026-01-02T03:04:05Z' }
const entries = [
  {
    ...success, revision: 5,
    changes: [
      { target: 'node:' + 'a'.repeat(24), name: 'Office', action: 'add',
        fields: { host: [null, 'new.invalid'], port: [null, 8443], password: [null, 'set'], enabled: [null, true] } },
      { target: 'node:' + 'b'.repeat(24), name: 'Branch', action: 'update',
        fields: { password: ['set', 'set'], host: ['old.invalid', 'new.invalid'] } },
      { target: 'notify', action: 'update', fields: { node: [null, 'Office'] } },
      { target: 'scan', action: 'update',
        fields: { enabled: [false, true], nodes: [[], ['Office', 'Branch']], phases: [['fingerprint', 'poc', 'future'], ['fingerprint']] } }
    ]
  },
  { ...success, actorId: 'u-2', actorName: '', ip: '', outcome: 'conflict', revision: 4, changes: undefined }
]
const page = (list, total = list.length) => ({ code: 0, data: { total, list } })
let wrapper

async function show(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(ProxyHistoryCard, {
    global: {
      plugins: [i18n, ElementPlus],
      stubs: { ElDrawer: { template: '<section class="drawer-stub"><slot /></section>' } }
    }
  })
  await flushPromises()
}

beforeEach(() => request.post.mockReset())
afterEach(() => wrapper?.unmount())

test('渲染变更记录：结果、动作与字段差异可读，密码只显示状态不显示值', async () => {
  request.post.mockResolvedValueOnce(page(entries))
  await show()
  expect(request.post).toHaveBeenCalledWith('/proxy/config/history', { page: 1, pageSize: 15, outcome: '' }, { silentError: true })
  const text = wrapper.text()
  expect(text).toContain('Taylor')
  expect(text).toContain('10.0.0.2')
  expect(text).toContain('2026-01-02 11:04:05')
  expect(text).toContain('变更')
  expect(text).toContain('新增')
  expect(text).toContain('修改')
  expect(text).toContain('版本冲突')
  expect(text).toContain('主机: — → new.invalid')
  expect(text).toContain('主机: old.invalid → new.invalid')
  expect(text).toContain('密码: 未设置 → 已设置')
  expect(text).toContain('密码: 已更换')
  expect(text).toContain('状态: — → 启用')
  expect(text).toContain('出口节点: 系统默认 → Office')
  expect(text).toContain('代理节点: — → Office, Branch')
  // 阶段按名称显示，新版本写入的未知阶段保留 key。
  expect(text).toContain('经代理的阶段: 指纹识别, 漏洞扫描, future → 指纹识别')
  expect(text).toContain('本次被拒绝，未产生变更。')
  expect(text).toContain('u-2')
  expect(text).not.toContain('set')
  expect(wrapper.findAll('.el-table__row')).toHaveLength(2)
})

test('英文界面按阶段名称显示经代理的阶段', async () => {
  const changes = [{ target: 'scan', action: 'update', fields: { phases: [['portscan', 'poc'], ['poc']] } }]
  request.post.mockResolvedValueOnce(page([{ ...success, revision: 7, changes }]))
  await show('en-US')
  expect(wrapper.text()).toContain('Phases via proxy: Port Scan, Vulnerability Scan → Vulnerability Scan')
})

test('旧版记录只显示已知字段，忽略未知字段和原型属性名', async () => {
  const fields = { host: ['old.invalid', 'new.invalid'], legacy: [null, 'hidden-secret'], constructor: ['hidden-url', null] }
  const changes = [{ target: 'node:' + 'c'.repeat(24), name: 'Office', action: 'update', fields }]
  request.post.mockResolvedValueOnce(page([{ ...success, revision: 6, changes }]))
  await show()
  expect(wrapper.text()).toContain('主机: old.invalid → new.invalid')
  expect(wrapper.html()).not.toMatch(/hidden-secret|hidden-url|legacy|constructor/)
})

test('结果筛选与翻页按参数请求，操作人回退到账号 ID', async () => {
  request.post.mockResolvedValueOnce(page([], 45))
  await show()
  wrapper.vm.outcome = 'invalid'
  request.post.mockResolvedValueOnce(page([entries[1]], 45))
  await wrapper.vm.read(1)
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/proxy/config/history', { page: 1, pageSize: 15, outcome: 'invalid' }, { silentError: true })
  request.post.mockResolvedValueOnce(page([entries[1]], 45)).mockResolvedValueOnce(page([entries[1]], 45))
  await wrapper.get('.btn-next').trigger('click')
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/proxy/config/history', { page: 2, pageSize: 15, outcome: 'invalid' }, { silentError: true })
  expect(wrapper.text()).toContain('u-2')
  expect(wrapper.text()).not.toContain('Taylor')
})

test('读取失败时显示重试入口，恢复后重新加载', async () => {
  request.post.mockRejectedValueOnce({ response: { status: 500 } })
  await show()
  expect(wrapper.get('.read-failure').exists()).toBe(true)
  expect(wrapper.text()).not.toContain('Taylor')
  request.post.mockResolvedValueOnce(page(entries))
  await wrapper.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('Taylor')
  expect(wrapper.text()).toContain('代理节点: — → Office, Branch')
})

test('非法记录使读取失败，不渲染无法识别的结果或动作', async () => {
  request.post.mockResolvedValueOnce(page([{ ...success, revision: 6, outcome: 'unknown', changes: [] }]))
  await show()
  expect(wrapper.get('.read-failure').exists()).toBe(true)
  expect(wrapper.text()).not.toContain('Taylor')
})

test('保存成功但内容没有变化的记录不会被显示成被拒绝', async () => {
  request.post.mockResolvedValueOnce(page([{ ...success, revision: 6, changes: [] }, entries[1]]))
  await show()
  const rows = wrapper.findAll('.el-table__row').map(row => row.text())
  expect(rows[0]).toContain('保存成功，配置内容没有变化。')
  expect(rows[0]).not.toContain('本次被拒绝')
  expect(rows[1]).toContain('本次被拒绝，未产生变更。')
})
