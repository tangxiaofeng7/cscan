import { expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElPagination } from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import GlobalAssetView from '@/components/asset/GlobalAssetView.vue'
import { getAssetInventory } from '@/api/asset'
import { validateTargets } from '@/utils/target'

vi.mock('@/api/asset', () => ({
  getAssetInventory: vi.fn(),
  getAssetFilterOptions: vi.fn().mockResolvedValue({ code: 0, data: {} })
}))

test('多行域名逐项校验，只标记格式错误的域名和所在行', () => {
  const input = [
    'm.example.test, store-front.example.test',
    'one.test two.test',
    'ok.test,bad-.test',
    '-bad.test other.test',
    'first.test;second.test'
  ].join('\n')
  expect(validateTargets(input).map(({ line, target }) => [line, target])).toEqual([
    [3, 'bad-.test'], [4, '-bad.test']
  ])
})

test('按截图筛选的清单每页默认十行，翻到末页保留筛选和页长', async () => {
  const rows = Array.from({ length: 11 }, (_, index) => ({
    id: String(index), host: `row-${index}.invalid`, screenshot: 'fixture.png'
  }))
  getAssetInventory
    .mockResolvedValueOnce({ code: 0, list: rows.slice(0, 10), total: 11, page: 1, pageSize: 10 })
    .mockResolvedValueOnce({ code: 0, list: rows.slice(10), total: 11, page: 2, pageSize: 10 })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  const view = shallowMount(GlobalAssetView, {
    props: { metricFilters: { hasScreenshot: true } },
    global: { plugins: [i18n, ElementPlus] }
  })
  try {
    await flushPromises()
    expect(getAssetInventory).toHaveBeenCalledExactlyOnceWith({ hasScreenshot: true, page: 1, pageSize: 10 })
    const pages = view.getComponent(ElPagination)
    expect(pages.props('pageSize')).toBe(10)
    pages.vm.$emit('current-change', 2)
    await flushPromises()
    expect(getAssetInventory).toHaveBeenLastCalledWith({ hasScreenshot: true, page: 2, pageSize: 10 })
    expect(view.vm.list).toEqual(rows.slice(10))
  } finally {
    view.unmount()
  }
})
