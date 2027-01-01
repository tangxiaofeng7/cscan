import { afterEach, expect, test } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { createRequire } from 'node:module'
import TaskRecordFields from '@/components/TaskRecordFields.vue'
import { focusFirstInvalidField } from '@/utils/formFocus'
import zhCN from '@/i18n/locales/zh-CN.json'

// 直接由 Node 加载时，用 Element Plus 的 CJS 入口匹配 async-validator 的默认导出。
const ElementPlus = createRequire(import.meta.url)('element-plus')
let wrapper
afterEach(() => wrapper?.unmount())

test.each([false, true])('公共名称字段沿用原表单校验，提交失败聚焦首错，附带组织栏 %s', async paired => {
  const form = reactive({ name: '', orgId: 'org', tags: ['已存'] })
  wrapper = mount({
    components: { TaskRecordFields },
    setup: () => ({ form, paired }),
    template: `<el-form :model="form" :rules="{name: [{required:true, message:'请输入名称'}]}" ref="record">
      <TaskRecordFields v-model="form.name" label="名称" placeholder="输入名称" :dirty="!!form.name">
        <template v-if="paired" #organization><el-form-item label="组织">{{ form.orgId }}</el-form-item></template>
      </TaskRecordFields>
    </el-form>`
  }, {
    attachTo: document.body,
    global: { plugins: [ElementPlus, createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })] }
  })
  await flushPromises()
  expect(wrapper.find('.paired').exists()).toBe(paired)
  const record = wrapper.vm.$refs.record
  expect(record.fields.map(field => field.prop)).toContain('name')
  const nameField = record.fields.find(field => field.prop === 'name')
  expect(nameField.fieldValue).toBe('')
  await expect(nameField.validate('')).rejects.toHaveProperty('name')
  await expect(record.validate()).rejects.toHaveProperty('name')
  await focusFirstInvalidField(record)
  const input = wrapper.get('input')
  expect(document.activeElement).toBe(input.element)
  await input.setValue('新名称')
  await flushPromises()
  expect(form).toEqual({ name: '新名称', orgId: 'org', tags: ['已存'] })
  expect(wrapper.get('[role="status"]').text()).toBe('有未保存的更改')
  expect(await record.validate()).toBe(true)
})
