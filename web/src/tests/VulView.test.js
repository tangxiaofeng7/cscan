import { describe, test, expect, afterEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import VulView from '@/components/asset/VulView.vue'
import request from '@/api/request'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })

const NEW_KEYS = ['filterAll', 'filterNew', 'filterFixed', 'filterPending', 'firstSeen',
  'statusMarkedFixed', 'reverifyTimeout', 'reverifyReadError', 'reverifyInconclusive']

function mounted(props = {}) {
  return mount(VulView, {
    props,
    global: {
      plugins: [i18n, ElementPlus],
      stubs: {
        // 避免 ProTable 发起真实请求
        ProTable: { template: '<div class="pro-table-stub"></div>', setup: () => ({ loadData: vi.fn() }) },
        'router-link': { template: '<a class="ql"><slot /></a>' }
      }
    }
  })
}

describe('VulView 快速筛选与列 (T4.3)', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
    request.post.mockReset()
  })

  test.each(['row', 'local', 'confirmation', 'changed', 'unmount'])('阻止等待中的记录重复提交 %s', async state => {
    vi.useFakeTimers()
    const wrapper = mounted()
    const vm = wrapper.vm
    const row = { id: 'a' }
    const decision = Promise.withResolvers()
    const confirm = vi.spyOn(ElMessageBox, 'confirm').mockReturnValue(decision.promise)
    try {
      if (state === 'row') row.reverifyStatus = 'reverifying'
      if (state === 'local') vm.startReverifyPoll(row)
      const first = vm.handleReverify(row)
      if (state === 'confirmation') vm.handleOperation('reverify', { ...row })
      if (state === 'changed') row.reverifyStatus = 'reverifying'
      if (state === 'unmount') wrapper.unmount()
      if (state === 'confirmation') decision.reject('cancel')
      else decision.resolve('confirm')
      await first
      expect(confirm).toHaveBeenCalledTimes(['row', 'local'].includes(state) ? 0 : 1)
      expect(request.post).not.toHaveBeenCalled()
    } finally {
      if (state !== 'unmount') wrapper.unmount()
    }
  })

  test.each(['pending', 'unanswered', 'unmounted'])('无终态时有界等待，过期回执不能写入 %s', async state => {
    vi.useFakeTimers()
    const wrapper = mounted()
    const vm = wrapper.vm
    const late = Promise.withResolvers()
    try {
      const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
      const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
      if (state === 'pending') request.post.mockResolvedValue({ code: 0, data: { id: 'a', reverifyStatus: 'reverifying' } })
      else request.post.mockReturnValue(late.promise)
      vm.startReverifyPoll({ id: 'a' })
      await vi.advanceTimersByTimeAsync(3100)
      expect(request.post).toHaveBeenCalledOnce()
      if (state === 'unmounted') wrapper.unmount()
      await vi.advanceTimersByTimeAsync(60_000)
      expect(vm.reverifyingMap.a).toBeUndefined()
      const attempts = request.post.mock.calls.length
      expect(attempts).toBeLessThanOrEqual(20)
      late.resolve({ code: 0, data: { id: 'a', reverifyStatus: 'done', reverifyConclusion: 'fixed' } })
      await vi.advanceTimersByTimeAsync(120_000)
      expect(request.post).toHaveBeenCalledTimes(attempts)
      expect(success).not.toHaveBeenCalled()
      expect(wrapper.emitted('data-changed')).toBeUndefined()
      if (state === 'unmounted') expect(warning).not.toHaveBeenCalled()
      else {
        expect(warning).toHaveBeenCalledExactlyOnceWith(zhCN.vul.reverifyWaitExpired)
        expect(vm.reverifyResult({ id: 'a' }).label).toBe('等待结果超时')
        expect(vm.reverifyBlocked({ id: 'a' })).toBe(true)
      }
    } finally {
      if (state !== 'unmounted') wrapper.unmount()
    }
  })

  test('自动查询超时后重新打开详情，使用最新回执并刷新列表', async () => {
    vi.useFakeTimers()
    const wrapper = mounted()
    try {
      const vm = wrapper.vm
      const row = { id: 'a', status: 'fixed', reverifyStatus: 'done', reverifyConclusion: 'fixed' }
      vi.spyOn(feedback, 'warning').mockImplementation(() => {})
      request.post.mockResolvedValue({ code: 0, data: { ...row, reverifyStatus: 'reverifying' } })
      vm.startReverifyPoll(row)
      await vi.advanceTimersByTimeAsync(60_000)
      expect(vm.reverifyResult(row).label).toBe('等待结果超时')
      request.post.mockResolvedValueOnce({ code: 0, data: { ...row, status: 'open', reverifyConclusion: 'still_vuln' } })
      await vm.showDetail(row)
      expect(vm.reverifyResult(vm.currentVul)).toMatchObject({ type: 'danger', label: '漏洞仍存在' })
      expect(vm.displayedStatus(vm.currentVul)).toBe('待修复')
      expect(vm.reverifyBlocked(vm.currentVul)).toBe(false)
      expect(vm.proTableRef.loadData).toHaveBeenCalledOnce()
    } finally {
      wrapper.unmount()
    }
  })

  test('详情先返回新结论时，旧的自动查询不能覆盖它', async () => {
    vi.useFakeTimers()
    const wrapper = mounted()
    try {
      const vm = wrapper.vm
      const row = { id: 'a', status: 'fixed', reverifyStatus: 'reverifying' }
      const late = Promise.withResolvers()
      request.post.mockReturnValueOnce(late.promise)
      vm.startReverifyPoll(row)
      await vi.advanceTimersByTimeAsync(3000)
      request.post.mockResolvedValueOnce({ code: 0, data: {
        id: 'a', status: 'open', reverifyStatus: 'done', reverifyConclusion: 'still_vuln'
      } })
      await vm.showDetail(row)
      late.resolve({ code: 0, data: row })
      await vi.advanceTimersByTimeAsync(60_000)
      expect(vm.reverifyResult(vm.currentVul).label).toBe('漏洞仍存在')
      expect(vm.displayedStatus(vm.currentVul)).toBe('待修复')
      expect(request.post).toHaveBeenCalledTimes(2)
    } finally {
      wrapper.unmount()
    }
  })

  test.each([
    ['fixed', 'fixed', '未检出漏洞', '已修复'],
    ['still_vuln', 'open', '漏洞仍存在', '待修复']
  ])('完整回执同步复验结论和处置状态 %s', async (reverifyConclusion, status, result, disposition) => {
    vi.useFakeTimers()
    const wrapper = mounted()
    try {
      const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
      const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
      request.post.mockResolvedValueOnce({ code: 0, data: { id: 'a', reverifyStatus: 'reverifying' } })
        .mockResolvedValueOnce({ code: 0, data: { id: 'a', status, reverifyStatus: 'done', reverifyConclusion } })
      wrapper.vm.startReverifyPoll({ id: 'a' })
      await vi.advanceTimersByTimeAsync(3000)
      expect(wrapper.vm.reverifyingMap.a).toBe(true)
      await vi.advanceTimersByTimeAsync(3000)
      const stillPresent = reverifyConclusion === 'still_vuln'
      expect(stillPresent ? warning : success).toHaveBeenCalledExactlyOnceWith(`复验完成，${result}。当前状态为“${disposition}”。`)
      expect(stillPresent ? success : warning).not.toHaveBeenCalled()
      expect(wrapper.vm.reverifyingMap.a).toBeUndefined()
      expect(wrapper.emitted('data-changed')).toHaveLength(1)
      expect(wrapper.vm.proTableRef.loadData).toHaveBeenCalledTimes(1)
    } finally {
      wrapper.unmount()
    }
  })

  test.each(['rejected', 'error', 'wrong-id'])('查询失败或返回其他记录时停止并提示 %s', async kind => {
    vi.useFakeTimers()
    const wrapper = mounted()
    try {
      const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
      if (kind === 'rejected') request.post.mockRejectedValueOnce(new Error('offline'))
      else request.post.mockResolvedValueOnce({ code: kind === 'error' ? 500 : 0, data: { id: 'b', reverifyStatus: 'done', reverifyConclusion: 'fixed' } })
      wrapper.vm.startReverifyPoll({ id: 'a' })
      await vi.advanceTimersByTimeAsync(3000)
      expect(warning).toHaveBeenCalledWith(zhCN.vul.reverifyQueryFailed)
      expect(wrapper.vm.reverifyResult({ id: 'a' }).label).toBe('结果获取失败')
      expect(wrapper.vm.reverifyingMap.a).toBeUndefined()
      expect(wrapper.emitted('data-changed')).toBeUndefined()
    } finally {
      wrapper.unmount()
    }
  })

  test.each([
    ['failed', 'inconclusive', true, '无法判定'],
    ['failed', 'unreachable', true, '目标不可达'],
    ['done', 'unreachable', true, '目标不可达'],
    ['done', 'reachable_untested', false, '未执行复验'],
    ['done', 'fixed', true, '无法判定'],
    ['done', '', false, '无法判定']
  ])('复验依据不足时提示具体原因 %s %s', async (reverifyStatus, reverifyConclusion, verifyPending, reason) => {
    vi.useFakeTimers()
    const wrapper = mounted()
    try {
      const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
      const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
      request.post.mockResolvedValueOnce({ code: 0, data: { id: 'a', reverifyStatus, reverifyConclusion, verifyPending } })
      wrapper.vm.startReverifyPoll({ id: 'a' })
      await vi.advanceTimersByTimeAsync(3000)
      expect(success).not.toHaveBeenCalled()
      expect(warning).toHaveBeenCalledWith(expect.stringContaining(reason))
      expect(wrapper.vm.reverifyingMap.a).toBeUndefined()
      expect(wrapper.emitted('data-changed')).toHaveLength(1)
      expect(wrapper.vm.proTableRef.loadData).toHaveBeenCalledTimes(1)
    } finally {
      wrapper.unmount()
    }
  })

  test('详情使用 evidence 摘要，失败明确降级，失权清空', async () => {
    const wrapper = mounted()
    const row = { id: 'b', matcherName: 'list' }
    let late
    request.post.mockReturnValueOnce(new Promise(resolve => { late = resolve }))
    const previous = wrapper.vm.showDetail({ id: 'a' })
    const evidence = { matcherName: 'detail', extractedResults: ['value'] }
    request.post.mockResolvedValueOnce({ code: 0, data: { id: 'b', evidence } })
    await wrapper.vm.showDetail(row)
    late({ code: 0, data: { id: 'a' } })
    await previous
    expect(wrapper.vm.currentVul).toMatchObject({ id: 'b', ...evidence })
    expect(wrapper.vm.detailFailed).toBe(false)
    request.post.mockResolvedValueOnce({ code: 500 })
    await wrapper.vm.showDetail(row)
    expect(wrapper.vm.currentVul).toEqual(row)
    expect(wrapper.vm.detailFailed).toBe(true)
    let finishRetry
    request.post.mockReturnValueOnce(new Promise(resolve => { finishRetry = resolve }))
    const retry = wrapper.vm.showDetail(row)
    wrapper.vm.detailVisible = false
    finishRetry({ code: 0, data: { id: 'b', evidence } })
    await retry
    expect(wrapper.vm.detailVisible).toBe(false)
    expect(wrapper.vm.currentVul).toEqual(row)
    request.post.mockResolvedValueOnce({ code: 403 })
    await wrapper.vm.showDetail(row)
    expect(wrapper.vm.currentVul).toEqual({})
    expect(wrapper.vm.detailVisible).toBe(false)
    wrapper.unmount()
  })

  test('i18n 双语 parity：新增筛选/列 key 齐全', () => {
    for (const k of NEW_KEYS) {
      expect(zhCN.vul[k], `zh vul.${k}`).toBeTruthy()
      expect(enUS.vul[k], `en vul.${k}`).toBeTruthy()
    }
  })

  test('默认筛选仅下发 sort=severity（不破坏敏感信息页固定过滤）', () => {
    const wrapper = mounted({ extraParams: { isRisk: true, riskSource: 'auto:info-leak' } })
    expect(wrapper.vm.activeFilter).toBe('all')
    expect(wrapper.vm.mergedExtraParams).toMatchObject({
      isRisk: true,
      riskSource: 'auto:info-leak',
      sort: 'severity'
    })
    expect(wrapper.vm.mergedExtraParams.isNew).toBeUndefined()
  })

  test('🆕 新发现 tab → isNew=true（与 dashboard riskNewInWindow 口径一致）', async () => {
    const wrapper = mounted()
    wrapper.vm.activeFilter = 'new'
    await flushPromises()
    expect(wrapper.vm.mergedExtraParams.isNew).toBe(true)
    expect(wrapper.vm.mergedExtraParams.sort).toBe('severity')
  })

  test('Critical / High tab → severity 过滤', async () => {
    const wrapper = mounted()
    wrapper.vm.activeFilter = 'critical'
    await flushPromises()
    expect(wrapper.vm.mergedExtraParams.severity).toBe('critical')
    wrapper.vm.activeFilter = 'high'
    await flushPromises()
    expect(wrapper.vm.mergedExtraParams.severity).toBe('high')
  })

  test('两组筛选项与标签使用相同的中文名称', () => {
    const wrapper = mounted()
    const options = prop => wrapper.vm.vulSearchItems.find(item => item.prop === prop).options
    expect(options('status')).toContainEqual({ label: '已标记修复', value: 'marked_fixed' })
    expect(options('reverifyStatus').map(item => item.label))
      .toEqual(['未复验', '复验中', '漏洞仍存在', '未检出漏洞', '目标不可达', '未执行复验', '无法判定'])
    expect(wrapper.vm.formatExportFilter('status', 'fixed')).toBe('已修复')
    expect(wrapper.vm.formatExportFilter('reverifyStatus', 'fixed')).toContain('未检出漏洞')
    wrapper.unmount()
  })

  test('已修复 / 复验无结论 tab → status / verifyPending', async () => {
    const wrapper = mounted()
    wrapper.vm.activeFilter = 'fixed'
    await flushPromises()
    expect(wrapper.vm.mergedExtraParams.status).toBe('fixed')
    wrapper.vm.activeFilter = 'pending'
    await flushPromises()
    expect(wrapper.vm.mergedExtraParams.verifyPending).toBe(true)
  })

  test('isNewlyFound：首见时间在 7 天窗口内判定为新发现', () => {
    const wrapper = mounted()
    const now = new Date()
    const within = new Date(now.getTime() - 3 * 24 * 3600 * 1000)
    const old = new Date(now.getTime() - 30 * 24 * 3600 * 1000)
    const fmt = (d) => d.toISOString().slice(0, 19).replace('T', ' ')
    expect(wrapper.vm.isNewlyFound({ firstSeenTime: fmt(within) })).toBe(true)
    expect(wrapper.vm.isNewlyFound({ firstSeenTime: fmt(old) })).toBe(false)
    expect(wrapper.vm.isNewlyFound({})).toBe(false)
    expect(wrapper.vm.isNewlyFound({ firstSeenTime: '' })).toBe(false)
  })

  test('首次发现列存在于列定义中', () => {
    const wrapper = mounted()
    const labels = wrapper.vm.vulColumns.map((c) => c.label)
    expect(labels).toContain('首次发现')
  })
})
