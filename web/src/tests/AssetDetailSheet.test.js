import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElImage } from 'element-plus'
import { i18n } from '@/i18n'
import { getAssetDetail, getAssetTargetCerts } from '@/api/asset'
import AssetDetailSheet from '@/components/asset/AssetDetailSheet.vue'

vi.mock('@/api/asset', () => ({ getAssetDetail: vi.fn(), getAssetTargetCerts: vi.fn() }))

const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII='
const pngURL = 'data:image/png;base64,' + png
const gifURL = 'data:image/gif;base64,R0lGODlhAQABAAD/ACwAAAAAAQABAAACADs='
const detail = (id, screenshot) => ({ code: 0, data: { id, host: 'fixture', port: 80, title: id, screenshot } })

let sheet
function open(props = {}) {
  sheet = mount(AssetDetailSheet, {
    props: { modelValue: true, assetId: 'first', ...props },
    global: {
      plugins: [ElementPlus, i18n],
      stubs: { AppDrawer: { template: '<div v-if="$attrs.modelValue"><slot /></div>' } }
    }
  })
}

afterEach(() => {
  sheet?.unmount()
  vi.resetAllMocks()
})

test('详情和预览直接显示已保存的 PNG，不等待附加信息', async () => {
  const certs = Promise.withResolvers()
  getAssetTargetCerts.mockReturnValue(certs.promise)
  getAssetDetail.mockResolvedValue(detail('first', png))
  open({ targetId: 'A' })
  await flushPromises()
  expect(getAssetDetail).toHaveBeenCalledExactlyOnceWith({ id: 'first' })
  expect(sheet.get('.screenshot-wrap img').attributes('src')).toBe(pngURL)
  expect(sheet.getComponent(ElImage).props('previewSrcList')).toEqual([pngURL])
  await sheet.get('.screenshot-hover-trigger').trigger('mouseenter')
  expect(document.querySelector('.screenshot-hover-preview img')?.src).toBe(pngURL)
  certs.reject(new Error('unavailable'))
  await flushPromises()
  expect(sheet.get('.screenshot-wrap img').attributes('src')).toBe(pngURL)
})

test('切换详情后拒绝旧条目及旧分组迟到的响应', async () => {
  const certs = Promise.withResolvers()
  getAssetDetail.mockResolvedValueOnce(detail('first', png)).mockResolvedValueOnce(detail('second', gifURL))
  getAssetTargetCerts.mockReturnValueOnce(certs.promise)
    .mockResolvedValueOnce({ code: 0, list: [{ host: 'fixture', port: 80, sans: [], issuerOrg: 'Current' }] })
  open({ modelValue: false, targetId: 'A' })
  await sheet.setProps({ modelValue: true })
  await flushPromises()
  expect(getAssetTargetCerts).toHaveBeenCalledWith(expect.objectContaining({ targetId: 'A' }))
  await sheet.setProps({ assetId: 'second', targetId: 'B' })
  await flushPromises()
  expect(getAssetDetail).toHaveBeenLastCalledWith({ id: 'second' })
  expect(sheet.get('.screenshot-wrap img').attributes('src')).toBe(gifURL)
  certs.resolve({ code: 0, list: [{ host: 'fixture', port: 80, sans: [], issuerOrg: 'Old issuer' }] })
  await flushPromises()
  expect(sheet.get('.screenshot-wrap img').attributes('src')).toBe(gifURL)
  expect(sheet.text()).toContain('Current')
  expect(sheet.text()).not.toContain('Old issuer')
})

test('关闭后重开同一条目，不用旧响应覆盖明确无截图的结果', async () => {
  const first = Promise.withResolvers()
  getAssetDetail.mockReturnValueOnce(first.promise).mockResolvedValueOnce(detail('first', ''))
  open()
  await sheet.setProps({ modelValue: false })
  await sheet.setProps({ modelValue: true })
  await flushPromises()
  first.resolve(detail('first', png))
  await flushPromises()
  expect(sheet.text()).toContain(i18n.global.t('asset.noScreenshot'))
  expect(sheet.findComponent(ElImage).exists()).toBe(false)
})

test('失败或错配的详情不能显示截图，重试可恢复', async () => {
  getAssetDetail.mockResolvedValueOnce({ ...detail('first', png), code: 404 })
    .mockResolvedValueOnce(detail('other', png))
    .mockResolvedValueOnce(detail('first', pngURL))
  open()
  for (let i = 0; i < 2; i++) {
    await flushPromises()
    expect(sheet.findComponent(ElImage).exists()).toBe(false)
    expect(sheet.text()).toContain(i18n.global.t('common.loadFailed'))
    await sheet.get('.el-alert button').trigger('click')
  }
  await flushPromises()
  expect(sheet.get('.screenshot-wrap img').attributes('src')).toBe(pngURL)
})
