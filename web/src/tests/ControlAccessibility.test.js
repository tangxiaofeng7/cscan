import { globSync, readFileSync } from 'node:fs'
import { expect, test } from 'vitest'
import { parse } from 'vue/compiler-sfc'

// A placeholder disappears when a value is selected. Element Plus associates
// the form label with the field only for single-control form items.
const fields = new Set([
  'el-select', 'el-select-v2', 'el-tree-select', 'el-cascader', 'el-switch', 'el-input',
  'el-radio-group', 'el-checkbox-group', 'el-autocomplete', 'el-input-number', 'el-date-picker',
  'el-time-picker', 'el-slider', 'input', 'select', 'textarea'
])
const selects = new Set(['el-select', 'el-select-v2', 'el-tree-select', 'el-cascader', 'select'])
const tag = node => node.tag?.replace(/([a-z])([A-Z])/g, '$1-$2').toLowerCase()
const has = (node, name) => node?.props?.some(prop =>
  (prop.name === name && prop.value?.content.trim()) ||
  (prop.name === 'bind' && prop.arg?.content === name && prop.exp?.content.trim()))

function fieldCount(node) {
  return (node.children ?? []).reduce((count, child) => {
    if (tag(child) === 'el-form-item') return count
    return count + (fields.has(tag(child)) ? 1 : fieldCount(child))
  }, 0)
}

function inspectTemplates(pattern, check) {
  const errors = []
  let visited = 0
  for (const file of globSync('src/**/*.vue')) {
    const source = readFileSync(file, 'utf8')
    if (!pattern.test(source)) continue
    const { descriptor } = parse(source, { filename: file })
    function visit(node, ancestors) {
      const result = check(node, ancestors)
      if (result !== undefined) {
        visited++
        if (!result) errors.push(file + ':' + node.loc.start.line)
      }
      for (const child of node.children ?? []) visit(child, [...ancestors, node])
    }
    if (descriptor.template) visit(descriptor.template.ast, [])
  }
  expect(visited).toBeGreaterThan(0)
  expect(errors).toEqual([])
}

test('下拉框具有独立名称，或由单控件表单项提供标签', () => {
  inspectTemplates(/select|cascader/i, (node, ancestors) => {
    if (!selects.has(tag(node))) return
    if (has(node, 'aria-label') || has(node, 'aria-labelledby')) return true
    const item = ancestors.findLast(parent => tag(parent) === 'el-form-item')
    return ancestors.some(parent => tag(parent) === 'label') ||
      (tag(node) !== 'select' && !!has(item, 'label') && fieldCount(item) === 1)
  })
})

test('上传触发器不嵌套按钮，文件列表和提示插槽保持独立', () => {
  inspectTemplates(/upload/i, (node, ancestors) => {
    if (tag(node) !== 'el-upload') return
    function nested(child) {
      if (child.props?.some(p => p.name === 'slot' && ['tip', 'file'].includes(p.arg?.content))) return false
      if (['button', 'el-button', 'el-link'].includes(tag(child)) || (tag(child) === 'a' && has(child, 'href'))) return true
      return child.props?.some(p => p.name === 'role' && p.value?.content === 'button') ||
        child.children?.some(nested)
    }
    return !node.children.some(nested) && !ancestors.some(parent => ['button', 'el-button'].includes(tag(parent)))
  })
})
