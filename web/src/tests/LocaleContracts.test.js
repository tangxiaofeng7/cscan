import { readdirSync, readFileSync } from 'node:fs'
import { join, sep } from 'node:path'
import { createI18n } from 'vue-i18n'
import { expect, test } from 'vitest'
import { localeKeys } from '../../scripts/locale-keys.mjs'

const catalogs = import.meta.glob('../i18n/locales/*.json', { eager: true, import: 'default' })

function* leaves(messages, prefix = '') {
  for (const [key, value] of Object.entries(messages)) {
    const path = prefix + key
    if (value && typeof value === 'object') yield* leaves(value, path + '.')
    else yield [path, value]
  }
}

// Test each message as raw input, including dotted legacy keys that cannot
// be resolved as nested paths. Syntax errors otherwise surface on first use.
test('每条翻译都能由 vue-i18n 编译', () => {
  for (const [file, messages] of Object.entries(catalogs)) {
    const locale = file.split('/').pop().replace('.json', '')
    const i18n = createI18n({ legacy: false, locale }).global
    for (const [key, message] of leaves(messages)) {
      expect(() => i18n.rt(message), file + ' ' + key).not.toThrow()
    }
  }
})

// Checking key parity alone misses the case where both translations are absent.
test('脚本与模板直接引用的分组翻译键在各语言包中存在', () => {
  const languages = Object.entries(catalogs).map(([file, messages]) => [
    file, createI18n({ legacy: false, locale: 'test', messages: { test: messages } }).global
  ])
  expect(languages.length).toBeGreaterThan(0)
  const missing = new Set()
  for (const path of readdirSync('src', { recursive: true })) {
    const name = path.split(sep).join('/')
    if (!/\.(vue|m?js)$/.test(name) || /(^|\/)tests?\/|\.(test|spec)\./.test(name)) continue
    const source = readFileSync(join('src', path), 'utf8')
    for (const { key, line } of localeKeys(source, name)) {
      for (const [file, lang] of languages) {
        if (!lang.te(key)) missing.add(`${name}:${line} ${key} (${file})`)
      }
    }
  }
  expect([...missing]).toEqual([])
}, 30000)
