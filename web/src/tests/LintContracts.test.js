// @vitest-environment node
import { ESLint } from 'eslint'
import { expect, test } from 'vitest'

const eslint = new ESLint()
const view = 'src/views/Example.vue'
const router = 'src/router/generated.js'

test.each([
  ['vue/no-undef-components', view, '<template><el-icon><Plus /></el-icon></template>'],
  ['vue/no-undef-components', view, '<template><el-buton /></template>'],
  ['vue/no-undef-properties', view, '<script setup>const name = "abc"</script><template>{{ missing }}</template>'],
  ['vue/no-restricted-syntax', view, '<template><div v-html="text" /></template>'],
  ['no-restricted-imports', view, '<script setup>import { ElMessage as toast } from "element-plus"</script>'],
  ['no-restricted-syntax', view, '<script>feedback.success("设置 > 保存")</script>'],
  ['no-restricted-syntax', view, '<script>ElMessageBox.alert(text, title, {dangerouslyUseHTMLString:true})</script>'],
  ['no-restricted-syntax', router, 'export default {component: () => import("./View.vue")}'],
  ['no-restricted-syntax', router, 'export default {component: async () => { return await import("./View.vue") }}'],
  ['no-restricted-syntax', 'src/tests/Example.test.js', 'test.skip("regression", () => {})']
])('%s 拦截 %s 中的 %s', async (rule, filePath, code) => {
  const [result] = await eslint.lintText(code, { filePath })
  expect(result.messages.map(m => m.ruleId)).toContain(rule)
})

test('接受已导入图标、全局组件及消毒后的 HTML', async () => {
  const [result] = await eslint.lintText(`
    <script setup>
    import { Plus } from '@element-plus/icons-vue'
    import DOMPurify from 'dompurify'
    const text = 'hello'
    </script>
    <template>
      <el-button><Plus /></el-button>
      <span v-html="DOMPurify.sanitize(text)" />
    </template>`, { filePath: view })
  expect(result.messages).toEqual([])
})
