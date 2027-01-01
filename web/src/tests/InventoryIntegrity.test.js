import { afterEach, describe, expect, test, vi } from 'vitest'
import { shallowMount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import GlobalAssetView from '@/components/asset/GlobalAssetView.vue'
import AssetDetailSheet from '@/components/asset/AssetDetailSheet.vue'
import { getAssetDetail, getAssetFilterOptions, getAssetInventory, getAssetTargetCerts } from '@/api/asset'
import { readExportRows } from '@/components/asset/inventoryPage'
import { inventoryRowCsv } from '@/components/asset/inventoryCsv'

vi.mock('@/api/asset', () => ({
  getAssetDetail: vi.fn(), getAssetTargetCerts: vi.fn(), getAssetInventory: vi.fn(),
  getAssetFilterOptions: vi.fn().mockResolvedValue({ code: 0, data: {} }),
}))

let wrapper
function mount(component, props) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  wrapper = shallowMount(component, { props, global: { plugins: [i18n, ElementPlus] } })
  return wrapper.vm
}
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.useRealTimers()
  vi.clearAllMocks()
})

describe('服务清单完整性', () => {
  test.each([
    ['domain:fixture.test', undefined], ['ip:192.0.2.5', 'domain:fixture.test'], ['', 'ip:192.0.2.5']
  ])('筛选选项只接受与当前目标一致的回执 %s', async (targetId, wrongTarget) => {
    const page = { code: 0, list: [], total: 0 }
    getAssetInventory.mockResolvedValueOnce(page).mockResolvedValueOnce(page)
    getAssetFilterOptions.mockResolvedValueOnce({ code: 0, targetId: wrongTarget, ports: [9001], labels: ['foreign'] })
    const vm = mount(GlobalAssetView, { targetId })
    await flushPromises()
    expect(getAssetFilterOptions).toHaveBeenCalledWith({ targetId: targetId || undefined })
    expect(vm.filterOptions.ports).toEqual([])
    expect(vm.filterOptions.labels).toEqual([])
    getAssetFilterOptions.mockResolvedValueOnce({ code: 0, targetId: targetId || undefined, ports: [443] })
    await vm.refresh()
    expect(vm.filterOptions.ports).toEqual([443])
  })

  const list = Array.from({ length: 101 }, (_, i) => ({ id: String(i), host: i + '.example' }))
  const snapshot = { params: { page: 1, pageSize: 10, webOnly: true }, total: 101, list: list.slice(0, 10) }
  const result = page => ({ code: 0, total: 101, page, list: list.slice((page - 1) * 100, page * 100) })
  const collect = (fetch, current = () => true) => readExportRows(snapshot, fetch, current, vi.fn(), row => row.host)

  test('逐页复核 ID 和导出字段，固定范围，导出 101 行', async () => {
    const fetch = vi.fn(({ page }) => result(page))
    expect(await collect(fetch)).toEqual(list.map(row => row.host))
    expect(fetch.mock.calls.map(([params]) => params.page)).toEqual([1, 2, 1, 2])
    for (const [params] of fetch.mock.calls) expect(params).toMatchObject({ webOnly: true, pageSize: 100 })
  })

  test.each([
    [{ updatedAtMs: 1000 }, { updatedAtMs: 1001 }],
    [{ updatedAtMs: 1000 }, {}],
    [{ labels: ['a b'] }, { labels: ['a', 'b'] }],
    [{ title: '=1' }, { title: "'=1" }],
  ])('复核时即使导出文本相同也拒绝原始记录变化 %j → %j', async (first, second) => {
    expect(inventoryRowCsv(first)).toBe(inventoryRowCsv(second))
    const fetch = vi.fn(({ page }) => {
      const data = result(page)
      if (page === 2) data.list[0] = { ...data.list[0], ...(fetch.mock.calls.length === 2 ? first : second) }
      return data
    })
    await expect(readExportRows(snapshot, fetch, () => true, vi.fn(), inventoryRowCsv)).rejects.toThrow('Inventory changed')
  })

  test('复核忽略相对时间变化，旧版无毫秒字段仍可正常下载 101 行', async () => {
    const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:inventory')
    const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    getAssetInventory.mockResolvedValueOnce({ code: 0, list: snapshot.list, total: 101 })
    const vm = mount(GlobalAssetView, { targetId: 'domain:example', metricFilters: { webOnly: true } })
    await flushPromises()
    expect(wrapper.text()).toContain('各行仍可能来自不同时间点')
    const fetch = ({ page }) => {
      const data = result(page)
      data.list = data.list.map(row => ({ ...row, lastUpdated: '片刻前' }))
      return Promise.resolve(data)
    }
    for (let i = 0; i < 4; i++) getAssetInventory.mockImplementationOnce(fetch)
    await vm.handleExport()
    expect(click).toHaveBeenCalledOnce()
    const signals = getAssetInventory.mock.calls.slice(1).map(([, options]) => options.signal)
    expect(signals).toHaveLength(4)
    expect(new Set(signals).size).toBe(1)
    expect(signals[0].aborted).toBe(false)
    expect(revoke).toHaveBeenCalledWith('blob:inventory')
    const bytes = new Uint8Array(await create.mock.calls[0][0].arrayBuffer())
    expect(Array.from(bytes.slice(0, 3))).toEqual([239, 187, 191])
    const csv = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    expect(csv).toMatch(/^主机,/)
    expect(csv.trim().split(/\r?\n/).slice(1).map(row => row.split(',')[0])).toEqual(list.map(row => row.host))
    expect(csv.endsWith('\r\n')).toBe(true)
    for (const [params] of getAssetInventory.mock.calls) expect(params).toMatchObject({ targetId: 'domain:example', webOnly: true })
  })

  test.each(['cancel', 'refresh', 'late403'])('旧批次迟到不能下载或取消新批次 %s', async action => {
    const page = { code: 0, total: 1, list: [list[0]] }
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    getAssetInventory.mockResolvedValueOnce(page)
    const vm = mount(GlobalAssetView)
    await flushPromises()
    let finish, finishNext
    getAssetInventory.mockResolvedValueOnce(page).mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const previous = vm.handleExport()
    await flushPromises()
    expect(vm.verifying).toBe(true)
    const oldSignal = getAssetInventory.mock.lastCall[1].signal
    expect(oldSignal.aborted).toBe(false)
    if (action === 'refresh') {
      getAssetInventory.mockResolvedValueOnce(page)
      await vm.fetchData()
    } else vm.cancelExport()
    expect(oldSignal.aborted).toBe(true)
    expect(vm.canExport).toBe(true)
    getAssetInventory.mockReturnValueOnce(new Promise(resolve => { finishNext = resolve }))
    const next = vm.handleExport()
    const newSignal = getAssetInventory.mock.lastCall[1].signal
    expect(newSignal).not.toBe(oldSignal)
    // These transports deliberately ignore the signal and resolve late.
    finish(action === 'late403' ? { code: 403 } : page)
    await previous
    expect(newSignal.aborted).toBe(false)
    expect(vm.requestStatus).toBe('success')
    expect(vm.exporting).toBe(true)
    expect(vm.canExport).toBe(false)
    vm.cancelExport()
    expect(newSignal.aborted).toBe(true)
    const before = getAssetInventory.mock.calls.length
    finishNext(page)
    await next
    expect(click).not.toHaveBeenCalled()
    expect(getAssetInventory).toHaveBeenCalledTimes(before)
  })

  test.each(['query', 'labels', 'target', 'unmount'])('%s 变化中止导出请求，迟到的拒绝不触发新下载', async action => {
    const page = { code: 0, total: 1, list: [list[0]] }
    getAssetInventory.mockResolvedValueOnce(page)
    const vm = mount(GlobalAssetView)
    await flushPromises()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    let rejectPage
    getAssetInventory.mockReturnValueOnce(new Promise((_, reject) => { rejectPage = reject }))
    const pending = vm.handleExport()
    const [params, { signal }] = getAssetInventory.mock.lastCall
    expect(params).not.toHaveProperty('signal')
    expect(signal.aborted).toBe(false)
    if (action === 'query') vm.filters.query = 'other'
    if (action === 'labels') vm.filters.labels = ['other']
    if (action === 'target') {
      getAssetInventory.mockResolvedValueOnce(page)
      await wrapper.setProps({ targetId: 'domain:other.example' })
    }
    if (action === 'unmount') {
      wrapper.unmount()
      wrapper = null
    }
    expect(signal.aborted).toBe(true)
    rejectPage({ response: { status: 403 } })
    await pending
    expect(click).not.toHaveBeenCalled()
    expect(vm.requestStatus).not.toBe('forbidden')
    expect(vm.exporting).toBe(false)
  })

  test('当前页已变更时停止导出并要求刷新', async () => {
    const values = ms => ({ code: 0, list: [{ ...list[0], updatedAtMs: ms }], total: 1 })
    getAssetInventory.mockResolvedValueOnce(values(1234)).mockResolvedValueOnce(values(1235))
    const vm = mount(GlobalAssetView)
    await flushPromises()
    await vm.handleExport()
    expect(vm.requestStatus).toBe('changed')
    expect(vm.failureMessage).toContain('请刷新')
    expect(vm.canExport).toBe(false)
    getAssetInventory.mockResolvedValueOnce(values(1235))
    await vm.fetchData()
    expect(vm.canExport).toBe(true)
  })

  test.each([
    ['业务错误', { code: 500 }],
    ['重复 ID', { list: [list[1]] }],
    ['总数漂移', { total: 102 }],
    ['缺页', { list: [] }],
    ['页码错位', { page: 1 }],
  ])('拒绝第二页%s', async (_, override) => {
    const fetch = vi.fn(({ page }) => page === 1 ? result(1) : { ...result(2), ...override })
    await expect(collect(fetch)).rejects.toBeTruthy()
  })

  test.each([{ id: 'new' }, { host: 'changed.example' }])('总数不变仍拒绝被替换的记录 %j', async change => {
    const fetch = vi.fn(({ page }) => {
      const data = result(page)
      if (fetch.mock.calls.length === 3) data.list[55] = { ...data.list[55], ...change }
      return data
    })
    await expect(collect(fetch)).rejects.toThrow('Inventory changed')
  })

  test('中途切换筛选或当前页已过期时停止导出', async () => {
    let valid = true
    await expect(collect(() => { valid = false; return result(1) }, () => valid)).rejects.toThrow('query changed')
    await expect(collect(({ page }) => {
      const data = result(page)
      if (page === 1) data.list[0] = { id: 'new' }
      return data
    })).rejects.toThrow('Inventory changed')
  })

  test('首次失败、真正空表、同条件刷新失败和失权分别处理', async () => {
    getAssetInventory.mockResolvedValueOnce({ code: 500 })
    const vm = mount(GlobalAssetView)
    await flushPromises()
    expect(vm.requestStatus).toBe('error')
    expect(vm.canExport).toBe(false)
    getAssetInventory.mockResolvedValueOnce({ code: 0, list: [], total: 0 })
    await vm.fetchData()
    expect(vm.requestStatus).toBe('success')
    expect(vm.canExport).toBe(false)
    getAssetInventory.mockResolvedValueOnce({ code: 0, list: snapshot.list, total: snapshot.total })
    await vm.fetchData()
    expect(vm.canExport).toBe(true)
    getAssetInventory.mockRejectedValueOnce(new Error('network'))
    await vm.fetchData()
    expect(vm.requestStatus).toBe('error')
    expect(vm.list).toHaveLength(10)
    expect(vm.snapshotTime).toBeTruthy()
    expect(vm.canExport).toBe(false)
    getAssetInventory.mockRejectedValueOnce({ code: 'ECONNABORTED' })
    await vm.fetchData()
    expect(vm.requestStatus).toBe('timeout')
    expect(vm.list).toHaveLength(10)
    expect(vm.canExport).toBe(false)
    getAssetInventory.mockResolvedValueOnce({ code: 403 })
    await vm.fetchData()
    expect(vm.requestStatus).toBe('forbidden')
    expect(vm.list).toEqual([])
  })

  test('清单首屏请求十行，连续输入只提交最后一次，离开页面取消待发请求', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const empty = { code: 0, list: [], total: 0 }
    getAssetInventory.mockResolvedValueOnce(empty).mockResolvedValueOnce(empty)
    const vm = mount(GlobalAssetView)
    await flushPromises()
    expect(getAssetInventory).toHaveBeenCalledOnce()
    expect(getAssetInventory).toHaveBeenCalledWith(expect.objectContaining({ page: 1, pageSize: 10 }))
    vm.filters.query = 'a'
    vm.filters.query = 'ab'
    vm.filters.query = 'abc'
    expect(getAssetInventory).toHaveBeenCalledOnce()
    await vi.runOnlyPendingTimersAsync()
    expect(getAssetInventory).toHaveBeenCalledTimes(2)
    expect(getAssetInventory).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, query: 'abc' }))
    vm.filters.query = 'discard'
    wrapper.unmount()
    wrapper = null
    await vi.runOnlyPendingTimersAsync()
    expect(getAssetInventory).toHaveBeenCalledTimes(2)
  })

  test('搜索框变化立即关闭旧抽屉并丢弃防抖期间迟到的旧响应', async () => {
    const page = { code: 0, list: snapshot.list, total: 101 }
    getAssetInventory.mockResolvedValueOnce(page)
    const vm = mount(GlobalAssetView)
    await flushPromises()
    vm.openAssetDetail(vm.list[0])
    expect(vm.assetSheetOpen).toBe(true)
    vm.filters.query = 'item'
    expect(vm.assetSheetOpen).toBe(false)
    expect(vm.list).toEqual([])
    let finish
    getAssetInventory.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const previous = vm.fetchData()
    vm.filters.query = 'other'
    finish(page)
    await previous
    expect(vm.list).toEqual([])
    vm.openAssetDetail(snapshot.list[0])
    expect(vm.assetSheetOpen).toBe(false)
    expect(vm.canExport).toBe(false)
    getAssetInventory.mockResolvedValueOnce({ code: 0, total: 1, list: [{ id: 'other' }] })
    await vm.fetchData()
    expect(getAssetInventory).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, query: 'other' }))
    expect(vm.list).toEqual([{ id: 'other' }])
  })

  test('导出复核末页失权后及时清除行、证书、筛选，迟到选项不能回填', async () => {
    let late
    getAssetFilterOptions.mockReturnValueOnce(new Promise(resolve => { late = resolve }))
    getAssetInventory.mockResolvedValueOnce({ code: 0, list: snapshot.list, total: 101 })
    const vm = mount(GlobalAssetView)
    await flushPromises()
    vm.filters.labels = ['private']
    vm.filterOptions.labels = ['private']
    getAssetInventory.mockResolvedValueOnce({ code: 0, list: snapshot.list, total: 101 })
    await vm.fetchData()
    vm.certList = [{ host: 'private.example' }]
    getAssetInventory.mockResolvedValueOnce(result(1)).mockResolvedValueOnce(result(2))
      .mockResolvedValueOnce(result(1)).mockResolvedValueOnce({ code: 403 })
    await vm.handleExport()
    late({ code: 0, data: { labels: ['old'] } })
    await flushPromises()
    expect(vm.requestStatus).toBe('forbidden')
    expect(vm.list).toEqual([])
    expect(vm.certList).toEqual([])
    expect(vm.filters.labels).toEqual([])
    expect(vm.filterOptions.labels).toEqual([])
    getAssetFilterOptions.mockResolvedValueOnce({ code: 0, data: { labels: ['allowed'] } })
    getAssetInventory.mockResolvedValueOnce({ code: 0, list: [], total: 0 })
    await vm.fetchData()
    await flushPromises()
    expect(vm.filterOptions.labels).toEqual(['allowed'])
  })

  test.each([false, true])('A 先回包时不回填已关闭抽屉或正在加载的 B，已改选 %s', async opened => {
    let finishA, finishB
    getAssetDetail.mockReturnValueOnce(new Promise(resolve => { finishA = resolve }))
      .mockReturnValueOnce(new Promise(resolve => { finishB = resolve }))
    const vm = mount(AssetDetailSheet, { modelValue: true, assetId: 'a' })
    await wrapper.setProps({ modelValue: false })
    if (opened) await wrapper.setProps({ modelValue: true, assetId: 'b' })
    finishA({ code: 0, data: { id: 'a', host: 'old.example', port: 443 } })
    await flushPromises()
    expect(vm.asset).toBeNull()
    expect(getAssetTargetCerts).not.toHaveBeenCalled()
    if (!opened) await wrapper.setProps({ modelValue: true, assetId: 'b' })
    finishB({ code: 0, data: { id: 'b', host: 'new.example', port: 443 } })
    getAssetTargetCerts.mockResolvedValueOnce({ code: 0, list: [] })
    await flushPromises()
    expect(vm.asset.id).toBe('b')
    expect(getAssetTargetCerts).toHaveBeenCalledWith(expect.objectContaining({ host: 'new.example' }))
  })

  test('证书摘要失效时清空原证书并拒绝迟到的旧证书', async () => {
    const detail = { code: 0, data: { id: 'a', host: 'site.example', port: 443 } }
    getAssetDetail.mockResolvedValueOnce(detail).mockResolvedValueOnce(detail)
    let late
    getAssetTargetCerts.mockReturnValueOnce(new Promise(resolve => { late = resolve }))
    const vm = mount(AssetDetailSheet, { modelValue: true, assetId: 'a', expectedTls: { status: 'valid' } })
    await flushPromises()
    await wrapper.setProps({ expectedTls: { status: 'unavailable' } })
    late({ code: 0, list: [{ ...detail.data, status: 'valid' }] })
    await flushPromises()
    expect(vm.cert).toBeNull()
    expect(vm.certFailed).toBe(true)
    expect(getAssetTargetCerts).toHaveBeenCalledTimes(1)
  })

  test('关闭后改选资产，迟到的响应不得覆盖新资产和证书', async () => {
    let late
    getAssetDetail.mockReturnValueOnce(new Promise(resolve => { late = resolve }))
    const vm = mount(AssetDetailSheet, { modelValue: true, assetId: 'a', targetId: 'target' })
    await wrapper.setProps({ modelValue: false })
    const b = { id: 'b', host: 'service.example', port: 443 }
    getAssetDetail.mockResolvedValueOnce({ code: 0, data: b })
    getAssetTargetCerts.mockResolvedValueOnce({ code: 0, list: [{ ...b, status: 'expired' }] })
    await wrapper.setProps({ modelValue: true, assetId: 'b' })
    await flushPromises()
    late({ code: 0, data: { ...b, id: 'a', port: 8443 } })
    await flushPromises()
    expect(vm.asset).toEqual(b)
    expect(vm.cert.status).toBe('expired')
    expect(getAssetTargetCerts).toHaveBeenCalledTimes(1)
    expect(getAssetTargetCerts).toHaveBeenCalledWith({ targetId: 'target', host: b.host, port: 443, page: 1, pageSize: 1 })
    getAssetDetail.mockResolvedValueOnce({ code: 0, data: b })
    getAssetTargetCerts.mockResolvedValueOnce({ code: 0, list: [{ ...b, port: 8443, status: 'valid' }] })
    await vm.loadAssetDetail()
    expect(vm.cert).toBeNull()
    expect(vm.certFailed).toBe(true)
    getAssetDetail.mockResolvedValueOnce({ code: 0, data: { ...b, id: 'other' } })
    await vm.loadAssetDetail()
    expect(vm.failed).toBe(true)
    expect(vm.asset).toBeNull()
  })
})
