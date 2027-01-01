import { expect, test, vi } from 'vitest'
import { shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import ScanTemplateSelect from '@/components/ScanTemplateSelect.vue'
import { saveScanTemplate } from '@/api/task'

vi.mock('@/api/task', () => ({
  getScanTemplateList: vi.fn(), useScanTemplate: vi.fn(), saveScanTemplate: vi.fn()
}))

test('另存共享模板时排除任务名称、目标和上级模板，保留原表单', async () => {
  const settings = { display: { name: 'compact', enabled: false }, labels: ['fixture'] }
  const currentConfig = {
    name: 'private-task', target: 'private.example.invalid',
    template: { name: 'private-parent', config: '{"target":"parent.example.invalid"}' },
    ...settings
  }
  const before = structuredClone(currentConfig)
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  saveScanTemplate.mockResolvedValueOnce({ code: 0 })
  const view = shallowMount(ScanTemplateSelect, {
    props: { currentConfig },
    global: { plugins: [ElementPlus, i18n] }
  })
  try {
    const vm = view.vm
    vm.showSaveDialog()
    vm.saveFormRef = { validate: vi.fn().mockResolvedValue(true) }
    vm.saveForm.name = '共享样式'
    vm.saveForm.description = '展示设置'
    await vm.handleSaveTemplate()

    expect(saveScanTemplate).toHaveBeenCalledOnce()
    const [saved] = saveScanTemplate.mock.calls[0]
    expect({ ...saved, config: JSON.parse(saved.config) }).toEqual({
      name: '共享样式', description: '展示设置', category: 'custom', config: settings
    })
    expect(currentConfig).toEqual(before)
  } finally {
    view.unmount()
  }
})
