import { afterEach, expect, test, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import ProTable from '@/components/common/ProTable.vue'
import zh from '@/i18n/locales/zh-CN.json'

vi.mock('@/api/request', () => ({ default: {} }))
vi.mock('vue-router', () => ({ useRoute: () => ({}), useRouter: () => ({}) }))

let table
function render(props = {}, slots = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  table = mount(ProTable, {
    props: { syncUrl: false, ...props },
    slots,
    global: { plugins: [i18n, ElementPlus], stubs: { ElTable: true } }
  })
}
afterEach(() => table?.unmount())

const fields = [{ type: 'input', prop: 'name', label: '名称' }]

test('筛选字段和搜索框异步出现或撤下时，工具条只保留一个可用的入口', async () => {
  render()
  expect(table.find('.pro-table-top-toolbar').exists()).toBe(false)
  expect(table.find('.batch-left button').exists()).toBe(false)
  await table.setProps({ searchItems: fields })
  expect(table.findAll('.batch-left button')).toHaveLength(1)
  await table.get('.batch-left button').trigger('click')
  const panel = table.get('.filters-panel').element
  await table.setProps({ searchPlaceholder: '搜索名称' })
  expect(table.find('.batch-left button').exists()).toBe(false)
  expect(table.get('.header-actions button').attributes('aria-controls')).toBe(panel.id)
  expect(table.get('.filters-panel').element).toBe(panel)
  await table.setProps({ searchItems: [] })
  expect(table.find('.header-actions button').exists()).toBe(false)
  expect(table.find('.filters-panel').exists()).toBe(false)
  await table.setProps({ searchPlaceholder: '' })
  expect(table.find('.pro-table-top-toolbar').exists()).toBe(false)
})

test.each([
  ['无搜索框', {}, '.batch-left button'],
  ['自定义搜索框', { search: '<input aria-label="名称">' }, '.header-actions button']
])('%s时筛选按钮播报展开状态，收起后清除对已移除面板的引用', async (_, slots, selector) => {
  render({ searchItems: fields }, slots)
  const button = table.get(selector)
  expect(button.attributes('aria-expanded')).toBe('false')
  await button.trigger('click')
  expect(button.attributes('aria-expanded')).toBe('true')
  const panel = table.get('.filters-panel')
  expect(panel.attributes('id')).toBeTruthy()
  expect(button.attributes('aria-controls')).toBe(panel.attributes('id'))
  await button.trigger('click')
  expect(button.attributes('aria-expanded')).toBe('false')
  expect(button.attributes('aria-controls')).toBeUndefined()
  expect(table.find('.filters-panel').exists()).toBe(false)
})
