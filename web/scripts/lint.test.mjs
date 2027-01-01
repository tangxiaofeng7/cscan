import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ESLint } from 'eslint'

const eslint = new ESLint()

async function check(source, filePath = 'src/LintFixture.vue') {
  const [file] = await eslint.lintText(source, { filePath })
  assert.equal(file.fatalErrorCount, 0)
  return file.messages.map(message => message.ruleId)
}

test('任务表单的整数输入必须显式限制为零位小数，其他表单仍可使用小数', async () => {
  for (const file of ['src/views/TaskCreate.vue', 'src/views/CronTaskCreate.vue']) {
    for (const tag of ['el-input-number', 'ElInputNumber']) {
      const template = attr => `<template><${tag} ${attr} /></template>`
      assert.deepEqual(await check(template(':precision="0"'), file), [])
      for (const attr of ['', 'precision="0"', ':precision="1"', ':step="1"']) {
        assert.deepEqual(await check(template(attr), file), ['vue/no-restricted-syntax'])
      }
    }
  }
  assert.deepEqual(await check('<template><el-input-number :precision="2" /></template>'), [])
})

test('全局组件及导入的图标可以使用，拼错组件名或遗漏导入必须报错', async () => {
  const valid = `<script setup>
import { Plus } from '@element-plus/icons-vue'
</script>
<template><RouterLink to="/"><el-button><Plus /></el-button></RouterLink><ElInput /></template>`
  assert.deepEqual(await check(valid), [])
  for (const tag of ['Plus', 'el-buton', 'ElButon', 'RouterVew']) {
    assert.deepEqual(await check(`<template><${tag} /></template>`), ['vue/no-undef-components'])
  }
})

test('脚本和模板不能无分隔拼接翻译，整句及插值可以使用', async () => {
  const file = 'src/labels.js'
  const bad = "export const placeholder = t => t('pleaseEnter') + t('apiKey')"
  assert.deepEqual(await check(bad, file), ['no-restricted-syntax'])
  const valid = "export const placeholder = t => t('pleaseEnter', { field: t('apiKey') })"
  assert.deepEqual(await check(valid, file), [])
  const template = "<template><p>{{ $t('pleaseEnter') + $t('apiKey') }}</p></template>"
  assert.deepEqual(await check(template), ['vue/no-restricted-syntax'])
})

test('业务提示使用统一入口，仍允许需要用户决策的确认框', async () => {
  const file = 'src/saveResult.js'
  const direct = "import { ElMessage as toast } from 'element-plus'; export const done = text => toast.success(text)"
  assert.deepEqual(await check(direct, file), ['no-restricted-imports'])
  assert.deepEqual(await check(direct, 'src/tests/saveResult.test.js'), [])
  assert.deepEqual(await check("import { feedback } from '@/utils/feedback'; export const done = text => feedback.success(text, 'save')", file), [])
  assert.deepEqual(await check("import { ElMessageBox } from 'element-plus'; export const ask = text => ElMessageBox.confirm(text)", file), [])
  const breadcrumb = "export const warn = feedback => feedback.warning('Open Settings › Accounts')"
  assert.deepEqual(await check(breadcrumb, file), ['no-restricted-syntax'])
})

test('消息中的固定菜单层级会过时，数值比较与本地化提示仍可使用', async () => {
  const rules = argument => check('export const warn = (ElMessage, t) => ElMessage.warning(' + argument + ')', 'src/message.js')
  for (const value of ["'请先在 系统管理 > AI配置 中配置AI服务地址'", '`Open Settings › Accounts`', "'管理＞用户'"]) {
    assert.deepEqual(await rules(value), ['no-restricted-syntax'])
  }
  assert.deepEqual(await rules("'Count > 100'"), [])
  assert.deepEqual(await rules("t('aiConfig.pleaseConfigBaseUrl')"), [])
})

test('弹窗禁止将字符串作为 HTML，模板只允许最终经过净化的 HTML', async () => {
  for (const field of [
    'dangerouslyUseHTMLString: true', '"dangerouslyUseHTMLString": true',
    'dangerouslyUseHTMLString: flag', "dangerouslyUseHTMLString: 'false'"
  ]) {
    const rules = await check(`export const config = flag => ({ ${field} })`, 'src/alert.js')
    assert.deepEqual(rules, ['no-restricted-syntax'])
  }
  assert.deepEqual(await check('export const options = { dangerouslyUseHTMLString: false }', 'src/alert.js'), [])
  const vue = expr => `<script setup>
import DOMPurify from 'dompurify'
const raw = 'example'
</script>
<template><pre v-html="${expr}"></pre></template>`
  for (const expr of ['raw', 'DOMPurify.sanitize(raw) + raw', 'DOMPurify.sanitize(raw, {})', 'DOMPurify[sanitize](raw)']) {
    // Other template rules may also flag an undeclared computed property.
    assert.ok((await check(vue(expr))).includes('vue/no-restricted-syntax'))
  }
  assert.deepEqual(await check(vue('DOMPurify.sanitize(raw)')), [])
})

test('缺少返回值的计算属性、无效的执行器返回值和未声明的变量必须报错', async () => {
  const computed = '<script>export default { computed: { title() { this.load() } } }</script>'
  assert.ok((await check(computed)).includes('vue/return-in-computed-property'))
  const script = 'export const result = new Promise(resolve => resolve(missingValue))'
  const rules = await check(script, 'src/lintFixture.js')
  assert.ok(rules.includes('no-promise-executor-return'))
  assert.ok(rules.includes('no-undef'))
})

test('外部链接和动态地址不向新窗口传递来源和窗口引用', async () => {
  for (const href of ['href="https://example.invalid"', ':href="url"']) {
    const link = rel => `<template><a ${href} target="_blank" ${rel}>Open</a></template>`
    for (const rel of ['', 'rel="noopener"']) {
      assert.ok((await check(link(rel))).includes('vue/no-template-target-blank'))
    }
    assert.ok(!(await check(link('rel="noopener noreferrer"'))).includes('vue/no-template-target-blank'))
  }
  const open = options => check(`export const open = url => window.open(url, '_blank'${options})`, 'src/links.js')
  for (const options of ['', ", 'noopener'", ", 'noreferrer=no'", ", 'noreferrerOther'"]) {
    assert.deepEqual(await open(options), ['no-restricted-syntax'])
  }
  assert.deepEqual(await open(", 'noopener,noreferrer'"), [])
  assert.deepEqual(await open(", 'noreferrer, width=500'"), [])
})

test('废弃的局部变量和重复导入会报错，模板中使用的变量保留', async () => {
  for (const file of ['src/helpers.js', 'src/tests/example.test.js', 'e2e/example.spec.js']) {
    assert.deepEqual(await check("import { old } from './data.js'", file), ['no-unused-vars'])
    const repeated = "import { a } from './data.js'; import { b } from './data.js'; export { a, b }"
    assert.deepEqual(await check(repeated, file), ['no-duplicate-imports'])
  }
  const form = 'src/views/Fingerprint.vue'
  assert.deepEqual(await check('<script setup>const orphan = 1</script>', form), ['no-unused-vars'])
  assert.deepEqual(await check('<script setup>const title = 1</script><template>{{ title }}</template>', form), [])
})

test('转换、循环和异常处理中的常见错误在构建前失败', async () => {
  for (const [rule, broken, valid] of [
    ['array-callback-return', 'rows => rows.map(row => { row.id })', 'rows => rows.map(row => row.id)'],
    ['no-unmodified-loop-condition', 'n => { while (n > 0) { Math.random() } }', 'n => { while (n > 0) n-- }'],
    ['no-useless-assignment', '() => { let n = 0; n = 1; return n }', '() => { let n; n = 1; return n }'],
    ['no-eval', 'text => eval(text)', 'text => JSON.parse(text)'],
    ['no-new-func', 'text => new Function(text)', 'text => () => text'],
    ['no-loop-func', '() => { for (var i = 0; i < 3; i++) setTimeout(() => i) }',
      '() => { for (let i = 0; i < 3; i++) setTimeout(() => i) }'],
    ['no-unused-expressions', 'row => { row.id }', 'row => { return row.id }'],
    ['no-implied-eval', '() => setTimeout("refresh()", 5)', 'refresh => setTimeout(refresh, 5)'],
    ['no-script-url', '() => "javascript:void(0)"', '() => "/account"'],
    ['no-template-curly-in-string', 'id => "item-${id}"', 'id => `item-${id}`'],
    ['no-throw-literal', '() => { throw "error" }', '() => { throw new Error("error") }']
  ]) {
    const rules = code => check('export const example = ' + code, 'src/helpers.js')
    assert.ok((await rules(broken)).includes(rule), rule)
    assert.deepEqual(await rules(valid), [], rule)
  }
})

test('链接和查询参数不得包含登录令牌，认证请求头不受影响', async () => {
  const file = 'src/download.js'
  for (const snippet of [
    "export const link = '/report?token=' + encodeURIComponent('secret')",
    'export const link = id => `/report?id=${id}&access_token=${id}`',
    "export const params = new URLSearchParams({ token: 'secret' })",
    "export const options = token => ({ params: { token } })",
    "export const options = { 'params': { 'access_token': 'secret' } }",
    "export const add = token => new URLSearchParams().set('token', token)",
    "export const add = url => url.searchParams.append('TOKEN', 'secret')"
  ]) {
    assert.ok((await check(snippet, file)).includes('no-restricted-syntax'))
  }
  assert.deepEqual(await check("export const headers = token => ({ Authorization: 'Bearer ' + token })", file), [])
  assert.deepEqual(await check("export const link = '/report?tokenId=public-id'", file), [])
  assert.deepEqual(await check("export const options = { params: { tokenId: 'public-id' } }", file), [])
  const template = '<template><a href="/download?token=secret">Download</a></template>'
  assert.ok((await check(template)).includes('vue/no-restricted-syntax'))
})

test('路由组件直接返回动态导入时必须处理分包加载失败', async () => {
  const file = 'src/router/account/routes.js'
  const route = field => "export const page = (lazyLoad, fallback) => ({ " + field + " })"
  for (const field of [
    "component: () => import('./Page.vue')",
    "'component': async () => (await import('./Page.vue'))",
    "component: () => { return (import('./Page.vue')) }",
    "component: function () { return import('./Page.vue') }",
    "async component() { return await import('./Page.vue') }"
  ]) assert.deepEqual(await check(route(field), file), ['no-restricted-syntax'])
  for (const field of [
    "component: lazyLoad(() => import('./Page.vue'))",
    "component: () => import('./Page.vue').catch(fallback)",
    "async component() { try { return await import('./Page.vue') } catch { return fallback } }",
    "helper: () => import('./Page.vue')"
  ]) assert.deepEqual(await check(route(field), file), [])
  assert.deepEqual(await check(route("component: () => import('./Page.vue')"), 'src/example.js'), [])
  assert.deepEqual(await check("export const url = '/account?token=private'", file), ['no-restricted-syntax'])
})

test('回归用例不能跳过、聚焦、重试或把断言失败标记为通过', async () => {
  for (const source of [
    "test.fails('case', () => {})", "it.concurrent.fails('case', () => {})",
    "test('case', { fails: true }, () => {})", "it('case', { 'fails': flag }, run)",
    "it.each([1])('case %d', { fails: true }, run)", "it.for([1])('case %d', { retry: 2 }, run)",
    "test('case', { retry: 1 }, run)", "describe('suite', { 'retry': flag }, run)",
    "it.skipIf(false).fails('case', run)", "test.describe.configure({ retries: 1 })",
    "describe.skip('group', () => {})", "test['only']('case', () => {})",
    "test.describe.fixme('group', () => {})", "test.fail()", "test.todo('later')"
  ]) {
    for (const file of ['src/tests/example.test.js', 'e2e/example.spec.js']) {
      assert.ok((await check(source, file)).includes('no-restricted-syntax'), source)
    }
  }
  for (const source of [
    "test.each([1])('case %i', n => expect(n).toBe(1))",
    "test.each([{ retry: 2 }])('case', () => {})", "it('case', { retry: 0 }, () => {})",
    "test.describe.configure({ retries: 0 })",
    "test('case', { fails: false }, () => expect(true).toBe(true))",
    "const result = { fails: true }; test('case', () => expect(result.fails).toBe(true))"
  ]) assert.deepEqual(await check(source, 'src/tests/example.test.js'), [])
})
