import { describe, test, expect, beforeEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import AssetTimeline from '@/components/asset/AssetTimeline.vue'
import request from '@/api/request'
import { getAssetChangeHistory } from '@/api/asset'

const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })

// 受控 API 响应（vi.hoisted 确保 mock 工厂可引用同一可变状态）
const h = vi.hoisted(() => ({
  state: {
    history: { code: 0, list: [] },
    vul: { code: 0, list: [] },
    rejectHistory: false
  }
}))

vi.mock('@/api/request', () => ({
  default: {
    post: vi.fn((url) => {
      if (url === '/vul/list') return Promise.resolve(h.state.vul)
      return Promise.resolve({ code: 0 })
    })
  }
}))

vi.mock('@/api/asset', () => ({
  getAssetChangeHistory: vi.fn(() => {
    if (h.state.rejectHistory) return Promise.reject(new Error('network'))
    return Promise.resolve(h.state.history)
  })
}))

function mounted(props = {}) {
  return mount(AssetTimeline, {
    props: { assetId: 'a1', host: 'example.com', port: 443, ...props },
    global: {
      plugins: [i18n, ElementPlus]
    }
  })
}

const TL_KEYS = [
  'tab', 'loading', 'loadError', 'retry', 'empty',
  'firstFound', 'propertyChange', 'vulnFound', 'vulnFixed'
]

describe('AssetTimeline 变化时间线 (T4.3)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    h.state.history = { code: 0, list: [] }
    h.state.vul = { code: 0, list: [] }
    h.state.rejectHistory = false
  })

  test('i18n 双语 parity：timeline 命名空间 key 齐全', () => {
    for (const k of TL_KEYS) {
      expect(zhCN.asset.timeline[k], `zh asset.timeline.${k}`).toBeTruthy()
      expect(enUS.asset.timeline[k], `en asset.timeline.${k}`).toBeTruthy()
    }
    // field 别名至少含 propertyChange 涉及的字段
    for (const f of ['title', 'server', 'service', 'status', 'banner']) {
      expect(zhCN.asset.timeline.field[f], `zh asset.timeline.field.${f}`).toBeTruthy()
    }
  })

  test('四类事件分类：first_found / property_change / vuln_found / vuln_fixed', async () => {
    h.state.history = {
      code: 0,
      list: [
        // 无 changes → first_found
        { id: 'h1', createTime: '2026-07-29 10:00:00', taskId: 't1' },
        // 有 changes → property_change
        {
          id: 'h2',
          createTime: '2026-07-28 09:00:00',
          taskId: 't2',
          changes: [{ field: 'title', oldValue: 'Old', newValue: 'New' }]
        }
      ]
    }
    h.state.vul = {
      code: 0,
      list: [
        // open 漏洞 → vuln_found
        { id: 'v1', vulName: 'XSS', severity: 'high', firstSeenTime: '2026-07-27 08:00:00', authority: 'example.com', status: 'open' },
        // fixed 且有 fixedAt → vuln_found + vuln_fixed
        { id: 'v2', vulName: 'SQLi', severity: 'critical', firstSeenTime: '2026-07-26 07:00:00', authority: 'example.com', status: 'fixed', fixedAt: '2026-07-26 12:00:00' }
      ]
    }
    const wrapper = mounted()
    await flushPromises()
    await flushPromises() // 两次：onMounted 触发 + Promise.all resolve

    const events = wrapper.vm.events
    const types = events.map((e) => e.type)
    expect(types).toContain('first_found')
    expect(types).toContain('property_change')
    expect(types).toContain('vuln_found')
    expect(types).toContain('vuln_fixed')
    // 历史 2 条（first_found + property_change）+ 漏洞 3 条（v1 vuln_found + v2 vuln_found + v2 vuln_fixed）= 5
    expect(events.length).toBe(5)
    // 渲染节点数 == 事件数
    expect(wrapper.findAll('.tl-event').length).toBe(5)
  })

  test('属性变化渲染 old → new（标题：Old → New）', async () => {
    h.state.history = {
      code: 0,
      list: [
        {
          id: 'h2',
          createTime: '2026-07-28 09:00:00',
          taskId: 't2',
          changes: [{ field: 'title', oldValue: 'Old', newValue: 'New' }]
        }
      ]
    }
    const wrapper = mounted()
    await flushPromises()
    await flushPromises()

    const changeRows = wrapper.findAll('.tl-change-row')
    expect(changeRows.length).toBe(1)
    // field 经 i18n 映射为“标题”
    expect(wrapper.find('.tl-field').text()).toBe('标题')
    expect(wrapper.find('.tl-old').text()).toBe('Old')
    expect(wrapper.find('.tl-new').text()).toBe('New')
  })

  test('空状态：无历史且无误检漏洞时显示 el-empty（不报错）', async () => {
    h.state.history = { code: 0, list: [] }
    h.state.vul = { code: 0, list: [] }
    const wrapper = mounted()
    await flushPromises()
    await flushPromises()
    expect(wrapper.findAll('.tl-event').length).toBe(0)
    expect(wrapper.find('.el-empty').exists()).toBe(true)
    expect(wrapper.text()).toContain('暂无变化记录')
  })

  test('历史接口失败后允许重试，恢复后清除错误提示', async ({ onTestFinished }) => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    onTestFinished(() => log.mockRestore())
    h.state.rejectHistory = true
    const wrapper = mounted()
    await flushPromises()
    await flushPromises()
    expect(wrapper.vm.error).toBe(true)
    expect(wrapper.find('.tl-state.tl-error').exists()).toBe(true)
    expect(wrapper.text()).toContain('重试')
    h.state.rejectHistory = false
    await wrapper.get('.tl-error button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.tl-error').exists()).toBe(false)
    expect(wrapper.find('.el-empty').exists()).toBe(true)
    expect(log).not.toHaveBeenCalled()
  })

  test('历史及风险分别报错，保留成功来源并可重试', async () => {
    h.state.history = { code: 0, list: [{ id: 'first', createTime: '2026-01-01' }] }
    h.state.vul = { code: 500, list: [] }
    const wrapper = mounted()
    await flushPromises()
    expect(wrapper.vm.events).toHaveLength(1)
    expect(wrapper.text()).toContain('风险历史读取失败')
    h.state.history = { code: 500 }
    await wrapper.vm.loadTimeline()
    expect(wrapper.text()).toContain('资产变更读取失败')
    expect(wrapper.find('.el-empty').exists()).toBe(false)
    h.state.vul = { code: 0, list: [{ id: 'a', firstSeenTime: '2026-01-02' }] }
    await wrapper.vm.loadTimeline()
    expect(wrapper.vm.events.map(event => event.type)).toEqual(['vuln_found'])
  })

  test('分别加载第 21 条变更和第 101 条风险，保留修复、重开和再修复', async () => {
    h.state.history = { code: 0, total: 21, list: Array.from({ length: 20 }, (_, i) => ({ id: 'h' + i, createTime: '2026-01-02' })) }
    h.state.vul = { code: 0, total: 101, list: Array.from({ length: 100 }, (_, i) => ({ id: 'v' + i, firstSeenTime: '2026-01-02' })) }
    const wrapper = mounted()
    await flushPromises()
    expect(wrapper.vm.hasMore).toBe(true)
    expect(wrapper.vm.events).toHaveLength(120)
    h.state.history = { code: 0, page: 2, total: 21, list: [{ id: 'last', createTime: '2026-01-01' }] }
    h.state.vul = { code: 0, page: 2, total: 101, list: [{
      id: 'last', firstSeenTime: '2026-01-01', status: 'fixed', fixedAt: '2026-01-05',
      resolutionEvents: [{ status: 'fixed', at: '2026-01-03' }, { status: 'open', at: '2026-01-04' }, { status: 'fixed', at: '2026-01-05' }],
    }] }
    await wrapper.vm.loadMore()
    expect(wrapper.vm.events).toHaveLength(125)
    expect(wrapper.vm.events.slice(0, 3).map(event => event.status)).toEqual(['fixed', 'open', 'fixed'])
    expect(wrapper.vm.hasMore).toBe(false)
    wrapper.unmount()
  })

  test.each(['history', 'vul'])('来源 %s 持续不可用时，另一来源独立翻页，失败保留上页并能单独重试', async failed => {
    const healthy = failed === 'history' ? 'vul' : 'history'
    const size = healthy === 'history' ? 20 : 100
    const fetch = healthy === 'history' ? getAssetChangeHistory : request.post
    const other = healthy === 'history' ? request.post : getAssetChangeHistory
    h.state[failed] = { code: 500 }
    h.state[healthy] = { code: 0, total: size + 1, list: Array.from({ length: size }, (_, i) => ({ id: 'record-' + i, createTime: '2026-01-02' })) }
    const wrapper = mounted()
    await flushPromises()
    expect(wrapper.vm.error).toBe(true)
    expect(wrapper.vm.canLoadMore).toBe(true)
    h.state[healthy] = { code: 500 }
    await wrapper.vm.loadMore()
    expect(wrapper.vm.events).toHaveLength(size)
    expect(other).toHaveBeenCalledTimes(1)
    expect(fetch).toHaveBeenCalledTimes(2)
    h.state[healthy] = { code: 0, page: 2, total: size + 1, list: [{ id: 'last', createTime: '2026-01-01' }] }
    await wrapper.vm.retryFailed()
    expect(wrapper.vm.events).toHaveLength(size + 1)
    expect(wrapper.vm.error).toBe(true)
    expect(fetch.mock.lastCall.at(-1)).toMatchObject({ page: 2 })
    h.state[failed] = { code: 0, total: 0, list: [] }
    await wrapper.vm.retryFailed()
    expect(fetch).toHaveBeenCalledTimes(3)
    expect(wrapper.vm.error).toBe(false)
    expect(wrapper.vm.events).toHaveLength(size + 1)
    wrapper.unmount()
  })

  test('续读遇到失权时移除原记录，授权恢复后从头读', async () => {
    h.state.history = { code: 0, total: 21, list: Array.from({ length: 20 }, (_, i) => ({ id: 'h' + i, createTime: '2026-01-02' })) }
    const wrapper = mounted()
    await flushPromises()
    h.state.history = { code: 403 }
    await wrapper.vm.loadMore()
    expect(wrapper.vm.events).toHaveLength(0)
    h.state.history = { code: 0, total: 1, list: [{ id: 'new', createTime: '2026-01-03' }] }
    await wrapper.vm.retryFailed()
    expect(getAssetChangeHistory.mock.lastCall[0].page).toBe(1)
    expect(wrapper.vm.events).toHaveLength(1)
    wrapper.unmount()
  })

  test('资产切换后旧时间线迟到的成功和错误都不能覆盖新记录', async () => {
    let finishHistory, finishRisk
    getAssetChangeHistory.mockReturnValueOnce(new Promise(resolve => { finishHistory = resolve }))
    request.post.mockReturnValueOnce(new Promise(resolve => { finishRisk = resolve }))
    const wrapper = mounted()
    h.state.vul = { code: 0, total: 1, list: [{ id: 'b', vulName: 'B-only', createTime: '2026-02-02' }] }
    await wrapper.setProps({ assetId: 'b', host: 'b.invalid', port: 8443 })
    await flushPromises()
    finishHistory({ code: 0, total: 1, list: [{ id: 'a', createTime: '2026-02-01' }] })
    finishRisk({ code: 500 })
    await flushPromises()
    expect(getAssetChangeHistory.mock.lastCall[0]).toMatchObject({ assetId: 'b' })
    expect(request.post.mock.lastCall[1]).toMatchObject({ host: 'b.invalid', port: 8443 })
    expect(wrapper.vm.events).toMatchObject([{ name: 'B-only' }])
    expect(wrapper.vm.error).toBe(false)
    wrapper.unmount()
  })

  test('按时间倒序：较新事件排在前面', async () => {
    h.state.history = {
      code: 0,
      list: [
        // 较早的 first_found
        { id: 'h1', createTime: '2026-07-20 10:00:00' },
        // 较晚的 property_change
        {
          id: 'h2',
          createTime: '2026-07-29 10:00:00',
          changes: [{ field: 'server', oldValue: 'a', newValue: 'b' }]
        }
      ]
    }
    const wrapper = mounted()
    await flushPromises()
    await flushPromises()
    const times = wrapper.vm.events.map((e) => e.time)
    const parsed = times.map((s) => new Date(String(s).replace(' ', 'T')).getTime())
    const sortedDesc = [...parsed].sort((a, b) => b - a)
    expect(parsed).toEqual(sortedDesc)
  })
})
