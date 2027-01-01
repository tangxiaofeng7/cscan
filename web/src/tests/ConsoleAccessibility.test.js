import { expect, test } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { vSyncNumberDisabled } from '@/directives/syncNumberDisabled'
import en from '@/i18n/locales/en-US.json'
import zh from '@/i18n/locales/zh-CN.json'

test('数字框随表单解锁、单项禁用和再次锁定同步读屏状态', async () => {
  const wrapper = mount({
    directives: { syncNumberDisabled: vSyncNumberDisabled },
    data: () => ({ locked: true, visible: false, localLock: false }),
    template: `<div v-sync-number-disabled="[locked, localLock]">
      <el-form :disabled="locked">
        <el-input-number :model-value="1" />
        <el-input-number v-if="visible" :model-value="2" :disabled="localLock || undefined" />
        <el-input />
      </el-form>
    </div>`
  }, { attachTo: document.body, global: { plugins: [ElementPlus] } })
  try {
    async function check(state, disabled) {
      await wrapper.setData(state)
      const inputs = wrapper.findAll('input[role="spinbutton"]')
      expect(inputs.map(input => input.element.disabled)).toEqual(disabled)
      expect(inputs.map(input => input.attributes('aria-disabled'))).toEqual(disabled.map(String))
      expect(wrapper.get('input:not([role="spinbutton"])').attributes('aria-disabled')).toBeUndefined()
    }
    await check({}, [true])
    await check({ locked: false }, [false])
    await check({ visible: true, localLock: true }, [false, true])
    await check({ localLock: false }, [false, false])
    await check({ locked: true }, [true, true])
  } finally {
    wrapper.unmount()
  }
})

test.each([['en-US', '500 lines'], ['zh-CN', '500 行']])('%s 日志行数和不可撤销的清空警告', (locale, lineLimit) => {
  const { t } = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } }).global
  expect(t('container.lineLimit', { count: 500 })).toBe(lineLimit)
  for (const key of ['confirmClear', 'confirmClearActive']) {
    expect(t('fingerprint.' + key)).toContain(locale === 'en-US' ? 'cannot be undone' : '不可恢复')
  }
})
