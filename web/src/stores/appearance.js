import { defineStore } from 'pinia'
import { reactive } from 'vue'
import { layout as defaults } from '@/config/application-defaults.json'

// 布局仅属于当前浏览器，不混入全站共享的 themeStyle。
const storageKey = 'cscan:appearance'
export const navModes = ['side-inset', 'top', 'side', 'rail', 'drawer', 'rail-centered', 'top-centered']
export const transitions = ['none', 'fade', 'slide-left', 'slide-right', 'slide-up', 'slide-down']
const choices = {
  navMode: navModes,
  navStyle: ['plain', 'arrow', 'line', 'dot'],
  headerMode: ['static', 'fixed', 'sticky'],
  tabStyle: ['default', 'fashion', 'card', 'block'],
  tabDouble: ['none', 'close', 'refresh'],
  crumbStyle: ['default', 'modern'],
  transition: transitions,
  centerScope: ['inner', 'outer']
}

function readOptions() {
  const result = { ...defaults }
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey))
    if (!saved || typeof saved !== 'object') return result
    for (const [key, fallback] of Object.entries(defaults)) {
      const value = saved[key]
      if (typeof value !== typeof fallback) continue
      if (choices[key] && !choices[key].includes(value)) continue
      if (key === 'tabWidth' && value !== 0 && !(value >= 100 && value <= 260)) continue
      if (key === 'centerWidth' && !(value >= 960 && value <= 1920)) continue
      result[key] = value
    }
  } catch { /* 忽略不可读或旧版本损坏的本机配置。 */ }
  return result
}

function writePreference(key, value) {
  if (value === null) localStorage.removeItem(key)
  else localStorage.setItem(key, value)
}

// Web Storage 没有跨键事务。只撤回本次写入的偏好，保留其他窗口后续写入的值。
export function writePreferences(values, saveLanguage) {
  const written = []
  try {
    for (const key of ['theme', 'themeStyle', 'themeOverride', storageKey]) {
      if (!Object.hasOwn(values, key)) continue
      const previous = localStorage.getItem(key)
      const next = values[key]
      if (previous === next) continue
      writePreference(key, next)
      written.push({ key, previous, next })
    }
    // 语言最后写入。setLocale 仅在写成功后才切换界面语言。
    saveLanguage?.()
  } catch (error) {
    for (const { key, previous, next } of written.reverse()) {
      try {
        if (localStorage.getItem(key) === next) writePreference(key, previous)
      } catch { /* 存储权限可能已撤回，继续尝试恢复其他偏好。 */ }
    }
    throw error
  }
}

export const useAppearanceStore = defineStore('appearance', () => {
  const saved = reactive(readOptions())
  const options = reactive({ ...saved })

  function save(theme = {}, saveLanguage) {
    writePreferences({ ...theme, [storageKey]: JSON.stringify(options) }, saveLanguage)
    Object.assign(saved, options)
  }

  function reset() {
    Object.assign(options, defaults)
  }

  return { options, saved, save, reset }
})
