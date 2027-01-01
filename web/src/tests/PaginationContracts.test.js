import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { parse } from 'vue/compiler-sfc'
import ElementPlus, { ElAutocomplete, ElDropdown, ElMessageBox, ElPagination } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { globSync, readFileSync } from 'node:fs'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import ProTable from '@/components/common/ProTable.vue'
import { taskPageSizes } from '@/utils/taskListQuery'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/table', query: {} }),
  useRouter: () => ({ replace: vi.fn().mockResolvedValue(undefined) })
}))

// model.NormalizePage clamps to 100. A larger UI step loses rows on every page.
test('所有分页控件的可选页长均符合接口上限', () => {
  const checked = []
  function visit(node, file) {
    for (const prop of node.props ?? []) {
      if (!['page-sizes', 'pageSizes'].includes(prop.arg?.content)) continue
      const expr = prop.exp.content
      const sizes = expr === 'taskPageSizes' ? taskPageSizes : JSON.parse(expr)
      const at = file + ':' + prop.loc.start.line
      expect(Array.isArray(sizes) && sizes.length > 0, at).toBe(true)
      for (const size of sizes) {
        expect(Number.isSafeInteger(size) && size > 0 && size <= 100, at + ' ' + size).toBe(true)
      }
      checked.push(file)
    }
    for (const child of node.children ?? []) visit(child, file)
  }
  for (const file of globSync('src/**/*.vue')) {
    const source = readFileSync(file, 'utf8')
    if (!/page-sizes|pageSizes/.test(source)) continue
    const { descriptor } = parse(source, { filename: file })
    visit(descriptor.template.ast, file)
  }
  expect(checked.length).toBeGreaterThan(0)
})

let table
const list = id => ({ code: 0, total: 101, list: [{ id }] })
function mountTable(props) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  table = mount(ProTable, {
    props: { api: '/list', syncUrl: false, ...props },
    global: { plugins: [i18n, ElementPlus], stubs: { ElTable: true } }
  })
}

async function open() {
  request.post.mockImplementation(async path =>
    path === '/list' ? list('first') : { code: 0, stat: { count: 1 } })
  mountTable({ statApi: '/stats', statLabels: { count: '记录' }, extraParams: { targetId: 'A' } })
  await flushPromises()
  request.post.mockClear()
  return table.vm
}

afterEach(() => {
  table?.unmount()
  feedback.closeAll()
  vi.restoreAllMocks()
  vi.useRealTimers()
  request.post.mockReset()
})

test('末页增大页长只请求一次首页', async () => {
  const vm = await open()
  vm.pagination.page = 11
  await flushPromises()
  const pager = table.getComponent(ElPagination).vm
  pager.$emit('update:page-size', 50)
  pager.$emit('size-change', 50)
  await flushPromises()
  expect(request.post.mock.calls.map(([path, data]) => [path, data.page, data.pageSize])).toEqual([
    ['/stats', 1, 50], ['/list', 1, 50]
  ])
  expect(vm.pagination.page).toBe(1)
})

test('刷新统计重建同一筛选后保留页码，切换目标才回到首页', async () => {
  const vm = await open()
  vm.pagination.page = 2
  await vm.loadData()
  await table.setProps({ extraParams: { targetId: 'A' } })
  await flushPromises()
  expect(vm.pagination.page).toBe(2)
  expect(request.post).toHaveBeenCalledTimes(2)
  await table.setProps({ extraParams: { targetId: 'B' } })
  await flushPromises()
  expect(request.post).toHaveBeenCalledTimes(4)
  expect(request.post).toHaveBeenLastCalledWith('/list', expect.objectContaining({ page: 1, targetId: 'B' }))
})

test('最后一条被删除后自动回退到有效末页且只加载一次', async () => {
  const vm = await open()
  vm.pagination.page = 11
  request.post.mockImplementation(async (path, { page }) => path === '/stats'
    ? { code: 0, stat: { count: 100 } }
    : { code: 0, total: 100, list: page === 10 ? [{ id: 'last' }] : [] })
  await vm.loadData()
  await flushPromises()
  expect(request.post.mock.calls.filter(([path]) => path === '/list').map(([, data]) => data.page)).toEqual([11, 10])
  expect(vm.pagination.page).toBe(10)
  expect(vm.tableData).toEqual([{ id: 'last' }])
  expect(vm.queryReady).toBe(true)
})

test('分页和统计只使用最后一次请求的响应', async () => {
  const vm = await open()
  const old = Promise.withResolvers()
  const oldStats = Promise.withResolvers()
  request.post.mockImplementation((path, { page }) => {
    if (page === 2) return path === '/list' ? old.promise : oldStats.promise
    return Promise.resolve(path === '/list' ? list('current') : { code: 0, stat: { count: 3 } })
  })
  vm.pagination.page = 2
  const pending = vm.loadData()
  vm.pagination.page = 3
  await vm.loadData()
  old.resolve(list('late'))
  oldStats.resolve({ code: 0, stat: { count: 2 } })
  await pending
  await flushPromises()
  expect(vm.tableData).toEqual([{ id: 'current' }])
  expect(table.get('.stat-value').text()).toBe('3')
  expect(vm.queryReady).toBe(true)
})

test('本地搜索建议不延迟重置高亮，初始没有无效的 ARIA 引用', async () => {
  request.post.mockResolvedValue(list('first'))
  mountTable({ searchPlaceholder: 'Search' })
  await flushPromises()
  const box = table.getComponent(ElAutocomplete)
  expect(box.props('debounce')).toBe(0)
  const field = box.get('input')
  expect(field.attributes('aria-activedescendant')).toBeUndefined()
  expect(field.attributes('aria-controls')).toBe(box.get('[role="combobox"]').attributes('aria-owns'))
  expect(box.get('[role="combobox"]').attributes('aria-label')).toBe('Search')
  expect(field.attributes('aria-label')).toBe('Search')
  await table.setProps({ searchPlaceholder: '搜索清单' })
  await flushPromises()
  expect(box.get('[role="combobox"]').attributes('aria-label')).toBe('搜索清单')
  expect(field.attributes('aria-label')).toBe('搜索清单')
})

test('清单首屏请求十行，连续输入只提交最后一次', async () => {
  vi.useFakeTimers()
  request.post.mockResolvedValue({ code: 0, list: [], total: 0 })
  mountTable({ searchPlaceholder: 'Search' })
  expect(request.post).toHaveBeenCalledWith('/list', { page: 1, pageSize: 10, query: '' })
  const input = table.getComponent(ElAutocomplete)
  for (const query of ['A', 'AB', 'ABC']) {
    input.vm.$emit('update:modelValue', query)
    await vi.advanceTimersByTimeAsync(50)
  }
  expect(request.post).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(500)
  expect(request.post).toHaveBeenCalledTimes(2)
  expect(request.post).toHaveBeenLastCalledWith('/list', { page: 1, pageSize: 10, query: 'ABC' })
})

test('CSV 导出每页沿用筛选条件，忽略操作列并正确引用格式化内容', async () => {
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fixture')
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  const data = Array.from({ length: 101 }, (_, id) => ({ id, tags: ['a', 'b'] }))
  request.post.mockImplementation(async (path, { page, pageSize }) => ({
    code: 0, list: data.slice((page - 1) * pageSize, page * pageSize), total: data.length
  }))
  mountTable({
    exportApi: '/export',
    columns: [{ label: 'ID', prop: 'id' }, { label: 'Action' }, { label: 'Tags', prop: 'tags' }],
    extraParams: { group: 'A' },
    csvFormatter: (row, column) => column.prop === 'id' ? `ID,"${row.id}"` : undefined
  })
  await flushPromises()
  request.post.mockClear()
  table.getComponent(ElDropdown).vm.$emit('command', 'csv')
  await flushPromises()
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining('group = A'), expect.any(String), { type: 'info' })
  expect(request.post.mock.calls).toEqual([1, 2].map(page => [
    '/export', { page, pageSize: 100, group: 'A', query: '' }
  ]))
  expect(create).toHaveBeenCalledOnce()
  const csv = await create.mock.calls[0][0].text()
  expect(csv.replace(/^\uFEFF/, '').trimEnd().split('\r\n')).toEqual([
    'ID,Tags', ...data.map(row => `"ID,""${row.id}""","a; b"`)
  ])
})
