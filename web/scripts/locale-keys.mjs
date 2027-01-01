import { AST, parseForESLint } from 'vue-eslint-parser'

function* stringKeys(node) {
  if (node?.type === 'ConditionalExpression') {
    yield* stringKeys(node.consequent)
    yield* stringKeys(node.alternate)
  } else if (node?.type === 'Literal' && typeof node.value === 'string') {
    yield node.value
  } else if (node?.type === 'TemplateLiteral' && !node.expressions.length) {
    yield node.quasis[0].value.cooked
  }
}

// Use the same template and script traversal for the current checkout and
// the historical examples. A union of the two catalogs misses shared gaps.
export function localeKeys(source, filePath) {
  const { ast } = parseForESLint(source, { filePath, sourceType: 'module', ecmaVersion: 'latest' })
  const keys = []
  for (const tree of [ast, ast.templateBody].filter(Boolean)) {
    AST.traverseNodes(tree, {
      enterNode(node) {
        if (node.type !== 'CallExpression') return
        const fn = node.callee.name ?? node.callee.property?.name
        if (fn !== 't' && fn !== '$t') return
        for (const key of stringKeys(node.arguments[0])) {
          // Components also define local t('title') helpers without a namespace.
          if (key.includes('.')) keys.push({ key, line: node.loc.start.line })
        }
      },
      leaveNode() {}
    })
  }
  return keys
}
