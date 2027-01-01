import { createRequire } from 'node:module'
import js from '@eslint/js'
import { defineConfig } from 'eslint/config'
import vue from 'eslint-plugin-vue'
import globals from 'globals'

// Follow the installed package's component catalog, including its subcomponents.
// A prefix wildcard would silently accept typos such as <el-buton>.
const elementTags = Object.keys(createRequire(import.meta.url)('element-plus/tags.json'))
const globalsInTemplates = ['router-link', 'router-view', ...elementTags].flatMap(tag => [
  tag, tag.split('-').map(part => part[0].toUpperCase() + part.slice(1)).join('')
])
const joinedTranslations = {
  selector: "BinaryExpression[operator='+'][left.type='CallExpression'][right.type='CallExpression']" +
    "[left.callee.name=/^\\$?t$/][right.callee.name=/^\\$?t$/]",
  message: '不要直接拼接两条翻译，请使用完整语句和插值参数，保留各语言的词序和间距。'
}
const tokenQuery = '/[?&](access_)?token=/i'
// Menu labels and grouping change independently of the pages using them.
const messageCall = "CallExpression[callee.object.name=/^(feedback|ElMessage(Box)?)$/]"
const breadcrumb = '/[A-Za-z一-龥]{2}\\s*[>›＞]\\s*[A-Za-z一-龥]{2}/'
const menuHint = {
  selector: [
    `${messageCall} > Literal[value=${breadcrumb}]`,
    `${messageCall} > TemplateLiteral > TemplateElement[value.cooked=${breadcrumb}]`
  ].join(', '),
  message: '提示中不要写死菜单层级，请使用本地化提示和页面链接。'
}
const scriptChecks = [joinedTranslations, menuHint, {
  selector: "Property:matches([key.name='dangerouslyUseHTMLString'],[key.value='dangerouslyUseHTMLString']):not([value.type='Literal'][value.raw='false'])",
  message: '弹窗只允许纯文本或 Vue 节点，不要把字符串作为 HTML 渲染。'
}, {
  selector: "CallExpression[callee.object.name='window'][callee.property.name='open'][arguments.1.value=/^_blank$/i]" +
    ":not([arguments.2.value=/(^|,)\\s*noreferrer\\s*(,|$)/i])",
  message: '打开外部页面时请设置 noreferrer，避免泄露当前地址和窗口引用。'
}]
const templateChecks = [joinedTranslations, {
  selector: "VAttribute[directive=true][key.name.name='html']:not([value.expression.type='CallExpression'][value.expression.callee.computed=false][value.expression.callee.object.name='DOMPurify'][value.expression.callee.property.name='sanitize'][value.expression.arguments.length=1])",
  message: '请使用文本插值。确需展示 HTML 时，最后一步必须调用 DOMPurify.sanitize。'
}]
// Both draft forms serialize number inputs to integer fields.
const integerInput = {
  selector: "VElement[rawName=/^(el-input-number|ElInputNumber)$/] > VStartTag" +
    ":not(:has(VAttribute[directive=true][key.name.name='bind'][key.argument.name='precision']" +
    "[value.expression.type='Literal'][value.expression.raw='0']))",
  message: '整数输入框需要显式绑定 :precision="0"，避免小数进入整数配置。'
}
const urlCredential = {
  selector: [
    `Literal[value=${tokenQuery}]`,
    `TemplateElement[value.cooked=${tokenQuery}]`,
    "CallExpression[callee.object.property.name='searchParams'][callee.property.name=/^(set|append)$/][arguments.0.value=/^(access_)?token$/i]",
    "CallExpression[callee.object.type='NewExpression'][callee.object.callee.name='URLSearchParams'][callee.property.name=/^(set|append)$/][arguments.0.value=/^(access_)?token$/i]",
    "Property:matches([key.name='params'],[key.value='params']) > ObjectExpression > Property:matches([key.name=/^(access_)?token$/i],[key.value=/^(access_)?token$/i])",
    "NewExpression[callee.name='URLSearchParams'] > ObjectExpression > Property:matches([key.name=/^(access_)?token$/i],[key.value=/^(access_)?token$/i])"
  ].join(', '),
  message: '不要把登录令牌放进 URL，请使用 Authorization 请求头。'
}

const productionTemplates = [
  ...templateChecks, urlCredential, { ...urlCredential, selector: `VLiteral[value=${tokenQuery}]` }
]

// Only match a loader's direct result. Wrappers, .catch() and try blocks
// can already supply the route's fallback when a chunk disappears.
const routeLoader = "Property:matches([computed=false][key.name='component'],[key.value='component'])" +
  " > :matches(ArrowFunctionExpression, FunctionExpression)"
const bareRouteImport = {
  selector: [routeLoader, `${routeLoader} > BlockStatement > ReturnStatement`]
    .flatMap(parent => [`${parent} > ImportExpression`, `${parent} > AwaitExpression > ImportExpression`]).join(', '),
  message: '路由组件需处理分包加载失败，请使用 lazyLoad 或提供本地恢复逻辑。'
}

// Vitest JSON marks a deliberately failing test as passed. Reject the
// modifiers at their declaration, before list and run share that assumption.
const testRunner = '/^(test|it|describe|suite)$/'
const testModifier = '/^(fails?|only|skip|todo|fixme)$/'
const testOptions = `CallExpression:matches([callee.name=${testRunner}],[callee.object.name=${testRunner}],` +
  `[callee.callee.object.name=${testRunner}],[callee.object.object.name='test'][callee.property.name='configure'])` +
  ' > ObjectExpression > Property'
const disabledTest = {
  selector: [
    `MemberExpression:matches([object.name=${testRunner}],[object.object.name=${testRunner}],[object.callee.object.name=${testRunner}])` +
      `:matches([computed=false][property.name=${testModifier}],[property.value=${testModifier}])`,
    testOptions + ":matches([key.name='fails'],[key.value='fails']):not([value.type='Literal'][value.raw='false'])",
    testOptions + ":matches([key.name=/^(retry|retries)$/],[key.value=/^(retry|retries)$/]):not([value.type='Literal'][value.raw='0'])"
  ].join(', '),
  message: '回归用例需要一次通过，请移除聚焦、跳过、重试或预期失败标记。'
}

const unusedBindings = { args: 'none', caughtErrors: 'none', ignoreRestSiblings: true, varsIgnorePattern: '^_' }

export default defineConfig([
  js.configs.recommended,
  ...vue.configs['flat/essential'],
  {
    rules: {
      // CSV 和日志清理需要匹配控制字符。
      'no-control-regex': 'off',
      'no-empty': ['error', { allowEmptyCatch: true }],
      'no-useless-escape': ['error', { allowRegexCharacters: ['['] }],
      'no-unused-vars': ['error', unusedBindings],
      'no-duplicate-imports': 'error',
      'array-callback-return': 'error',
      'no-unmodified-loop-condition': 'error',
      'no-eval': 'error',
      'no-implied-eval': 'error',
      'no-new-func': 'error',
      'no-script-url': 'error',
      'no-constructor-return': 'error',
      'no-promise-executor-return': 'error',
      'no-unreachable-loop': 'error',
      'no-self-compare': 'error',
      'no-restricted-syntax': ['error', ...scriptChecks],
      'vue/no-restricted-syntax': ['error', ...templateChecks],
      'vue/multi-word-component-names': 'off',
      'vue/return-in-computed-property': 'error',
      'vue/no-template-target-blank': 'error',
      // Element Plus 与 Vue Router 在 main.js 全局注册，图标需单独导入。
      'vue/no-undef-components': ['error', {
        ignorePatterns: [`^(?:${globalsInTemplates.join('|')})$`]
      }],
      'vue/no-undef-properties': 'error'
    }
  },
  {
    files: ['src/**/*.{js,mjs,vue}'],
    languageOptions: { globals: { ...globals.browser, __APP_VERSION__: 'readonly' } }
  },
  {
    files: ['src/**/*.{js,mjs,vue}'],
    ignores: ['src/tests/**', 'src/**/*.{spec,test}.{js,mjs}'],
    rules: {
      'no-template-curly-in-string': 'error',
      'no-throw-literal': 'error',
      'no-loop-func': 'error',
      'no-unused-expressions': ['error', { allowShortCircuit: true, allowTernary: true }],
      'no-restricted-imports': ['error', { paths: [{
        name: 'element-plus', importNames: ['ElMessage'],
        message: '请通过 @/utils/feedback 显示短提示，统一去重、时长和读屏反馈。'
      }] }],
      'no-restricted-syntax': ['error', ...scriptChecks, urlCredential],
      'vue/no-restricted-syntax': ['error', ...productionTemplates]
    }
  },
  {
    // This legacy form retains four preset callbacks, including one
    // exercised through the test wrapper. Flag any that gain a template
    // caller so the corresponding exception can be retired.
    files: ['src/views/Fingerprint.vue'],
    rules: {
      'no-unused-vars': ['error', {
        ...unusedBindings, reportUsedIgnorePattern: true,
        varsIgnorePattern: '^(?:resetWebPortsToDefault|addCommon(?:Http|Https|NonHttp)Ports)$'
      }]
    }
  },
  {
    files: ['src/router/**/*.{js,mjs,vue}'],
    rules: { 'no-restricted-syntax': ['error', ...scriptChecks, urlCredential, bareRouteImport] }
  },
  {
    files: ['src/**/{TaskCreate,CronTaskCreate}.vue'],
    rules: {
      'vue/no-restricted-syntax': ['error', ...productionTemplates, integerInput]
    }
  },
  {
    files: ['*.config.js'],
    languageOptions: { globals: globals.node }
  },
  {
    files: ['e2e/**/*.{js,mjs}', 'scripts/**/*.{js,mjs}'],
    languageOptions: { globals: { ...globals.node, ...globals.browser } }
  },
  {
    files: ['scripts/measure-task-list.mjs'],
    // 临时构建目录不符合预期时必须在清理前中止。
    rules: { 'no-unsafe-finally': 'off' }
  },
  {
    files: ['src/tests/**/*.{js,mjs}', 'src/**/*.{test,spec}.{js,mjs}'],
    languageOptions: { globals: { ...globals.node, ...globals.vitest } },
    rules: { 'no-irregular-whitespace': ['error', { skipTemplates: true }] }
  },
  {
    files: ['src/tests/**/*.{js,mjs}', 'src/**/*.{test,spec}.{js,mjs}', 'e2e/**/*.{js,mjs}'],
    rules: { 'no-restricted-syntax': ['error', ...scriptChecks, disabledTest] }
  }
])
