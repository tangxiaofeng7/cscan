import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zhCN from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import DirScanView from '@/components/asset/DirScanView.vue'
import JSFinderView from '@/components/asset/JSFinderView.vue'
import VulView from '@/components/asset/VulView.vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/asset-management/space-search', query: {} }),
  useRouter: () => ({ replace: vi.fn() })
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ isAdmin: false, canAccess: () => false }) }))

const views = [
  {
    name: '目录', component: DirScanView, api: '/dirscan/result/list', filename: 'dirscan_results',
    header: 'URL,Path,StatusCode,ContentLength,ContentWords,ContentLines,Duration(ms),ContentType,Title,RedirectUrl,Host,Port,Authority,CreateTime,UpdateTime',
    row: {
      url: '=1', path: ' /路径', statusCode: '+2', duration: '@3', contentType: 'text/plain',
      title: '标题\r\n"样例"', redirectUrl: 'a,b', host: '样例', port: '-4', authority: '  ＝5',
      createTime: '开始', scanTime: '更新', legacyNote: '\t文字'
    },
    line: "'=1, /路径,'+2,0,0,0,'@3,text/plain,\"标题\r\n\"\"样例\"\"\",\"a,b\",样例,'-4,'  ＝5,开始,更新",
    malformed: { contentWords: {} }
  },
  {
    name: 'JS', component: JSFinderView, api: '/jsfinder/list', filename: 'jsfinder_results',
    header: 'VulName,Severity,Target,URL,MatcherName,ExtractedResults,Tags,CreateTime,UpdateTime',
    row: {
      vulName: '=1', severity: '低', authority: '样例', url: 'a,b', matcherName: '\u200b+2',
      extractedResults: ['@值', '第二项'], tags: ['－3', 'a"b'], createTime: '开始', updateTime: '更新'
    },
    line: "'=1,低,样例,\"a,b\",'\u200b+2,\"'@值;第二项\",\"'－3;a\"\"b\",开始,更新",
    malformed: { extractedResults: [{}] }
  },
  {
    name: '漏洞', component: VulView, api: '/vul/list', filename: 'vulnerabilities',
    header: 'VulName,Severity,Target,URL,POC,Tags,Status,Result,CreateTime,UpdateTime',
    row: {
      vulName: '=1', severity: '低', authority: '样例', url: 'a,b', pocFile: '@值', tags: ['＋2', '标签'],
      result: '测试\r\n"样例"', createTime: '开始', updateTime: '更新'
    },
    line: "'=1,低,样例,\"a,b\",'@值,\"'＋2;标签\",open,\"测试\r\n\"\"样例\"\"\",开始,更新",
    malformed: { tags: [false] }
  }
]

let wrapper, confirm, create, revoke, click, success, error
beforeEach(() => {
  request.post.mockReset()
  confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
  error = vi.spyOn(feedback, 'error').mockImplementation(() => {})
  create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:local-csv')
  revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
})

describe.each(views)('$name CSV', ({ component, api, filename, header, row, line, malformed }) => {
  const data = { id: '1', ...row }
  const page = { code: 0, total: 1, list: [data] }
  async function show(total = 1) {
    const list = Array.from({ length: Math.min(10, total) }, (_, i) => ({ ...data, id: String(i + 1) }))
    request.post.mockImplementation(async path => path === api ? { code: 0, total, list } : { code: 0, stat: {} })
    const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
    wrapper = mount(component, {
      props: { syncUrl: false, extraParams: { targetId: 'local-example' } },
      global: { plugins: [i18n, ElementPlus], stubs: { ElTable: true } }
    })
    await flushPromises()
    expect(wrapper.vm.proTableRef.queryReady).toBe(true)
    request.post.mockClear()
    return wrapper.vm
  }

  test('沿用原查询和列顺序，逐列保护公式、引号、分号和多行文本', async () => {
    const vm = await show()
    await vm.handleExport('csv')
    expect(request.post).toHaveBeenCalledOnce()
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({ targetId: 'local-example', page: 1 }))
    expect(create).toHaveBeenCalledOnce()
    const blob = create.mock.calls[0][0]
    expect(blob.type).toBe('text/csv;charset=utf-8')
    const csv = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(await blob.arrayBuffer())
    expect(csv).toBe('\uFEFF' + header + '\r\n' + line + '\r\n')
    expect(click).toHaveBeenCalledOnce()
    expect(click.mock.contexts[0].download).toMatch(new RegExp('^' + filename + '_\\d{4}-\\d{2}-\\d{2}\\.csv$'))
    expect(click.mock.contexts[0].isConnected).toBe(false)
    expect(revoke).toHaveBeenCalledWith('blob:local-csv')
    expect(success).toHaveBeenCalledOnce()
    expect(error).not.toHaveBeenCalled()
  })

  test('非法控制字符、孤立代理码或类型错误均阻止下载', async () => {
    const vm = await show()
    for (const bad of [{ url: 'a\u0000b' }, { url: 'a\u001bb' }, { url: '\ud800' }, malformed]) {
      request.post.mockResolvedValueOnce({ ...page, list: [{ ...data, ...bad }] })
      await vm.handleExport('csv')
    }
    expect(error).toHaveBeenCalledTimes(4)
    expect(create).not.toHaveBeenCalled()
    expect(success).not.toHaveBeenCalled()
  })

  test('CSV 控制字符错误指出记录序号且不回显内容', async () => {
    const vm = await show(2)
    const invalid = { ...data, id: '2', url: 'private-value\u001b' }
    request.post.mockResolvedValueOnce({ code: 0, total: 2, list: [data, invalid] })
    await vm.handleExport('csv')
    expect(error).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('第 2 条'))
    expect(error.mock.calls[0][0]).not.toContain('private-value')
    expect(create).not.toHaveBeenCalled()
    expect(success).not.toHaveBeenCalled()
  })

  test('末页缺失或嵌套业务失败不导出前面的数据', async () => {
    const vm = await show(101)
    const first = Array.from({ length: 100 }, (_, i) => ({ ...data, id: String(i + 1) }))
    for (const last of [{ code: 0, total: 101, list: [] }, { code: 0, data: { code: 403, total: 101, list: [{ ...data, id: '101' }] } }]) {
      request.post.mockResolvedValueOnce({ code: 0, total: 101, list: first }).mockResolvedValueOnce(last)
      await vm.handleExport('csv')
    }
    expect(request.post.mock.calls.map(([path, params]) => [path, params.page])).toEqual([[api, 1], [api, 2], [api, 1], [api, 2]])
    expect(error).toHaveBeenCalledTimes(2)
    expect(create).not.toHaveBeenCalled()
    expect(success).not.toHaveBeenCalled()
  })

  test('取消、等待中更改条件、列表读取失败后均不下载，禁用失效工具栏', async () => {
    const vm = await show()
    const disabled = selector => wrapper.get('.batch-left ' + selector).element.disabled
    expect(disabled('button.el-button--success')).toBe(false)
    confirm.mockRejectedValueOnce('cancel')
    await vm.handleExport('csv')
    expect(request.post).not.toHaveBeenCalled()
    let finish
    request.post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const pending = vm.handleExport('csv')
    await flushPromises()
    vm.proTableRef.searchForm.authority = 'changed'
    await flushPromises()
    expect(disabled('button.el-button--success')).toBe(true)
    if (component !== VulView) {
      expect(wrapper.find('.batch-left button.el-button--primary').exists()).toBe(false)
      expect(wrapper.find('.batch-left .el-input-number').exists()).toBe(false)
    }
    finish(page)
    await pending
    request.post.mockResolvedValue({ code: 403 })
    await vm.proTableRef.loadData()
    await flushPromises()
    expect(disabled('button.el-button--success')).toBe(true)
    request.post.mockClear()
    await vm.handleExport('csv')
    expect(request.post).not.toHaveBeenCalled()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(create).not.toHaveBeenCalled()
    expect(success).not.toHaveBeenCalled()
  })

  test('下载异常后释放链接和对象地址，禁止误报成功', async () => {
    const vm = await show()
    click.mockImplementationOnce(() => { throw new Error('download blocked') })
    await vm.handleExport('csv')
    expect(click.mock.contexts[0].isConnected).toBe(false)
    expect(revoke).toHaveBeenCalledWith('blob:local-csv')
    expect(error).toHaveBeenCalledOnce()
    expect(success).not.toHaveBeenCalled()
  })
})
