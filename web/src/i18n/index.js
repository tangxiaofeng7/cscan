import { createI18n } from 'vue-i18n'
import { locale as defaultLocale } from '@/config/application-defaults.json'

// 导入语言文件
import zhCN from './locales/zh-CN.json'
import enUS from './locales/en-US.json'

export const SUPPORT_LOCALES = ['zh-CN', 'en-US']
export const DEFAULT_LOCALE = 'zh-CN'

function resolveLocale(preference) {
  if (SUPPORT_LOCALES.includes(preference)) return preference
  return navigator.language.startsWith('zh') ? 'zh-CN' : 'en-US'
}

// 创建 i18n 实例
export const i18n = createI18n({
  legacy: false,
  locale: resolveLocale(localStorage.getItem('locale') || defaultLocale),
  fallbackLocale: DEFAULT_LOCALE,
  globalInjection: true,
  messages: {
    'zh-CN': zhCN,
    'en-US': enUS,
  },
})

// 切换语言
export function setLocale(locale) {
  const language = resolveLocale(locale)
  if (locale === defaultLocale) localStorage.removeItem('locale')
  else localStorage.setItem('locale', locale)
  i18n.global.locale.value = language
  document.documentElement.lang = language
}

// 获取当前语言
export function getLocale() {
  return i18n.global.locale.value
}

// 安装插件
export function setupI18n(app) {
  document.documentElement.lang = getLocale()
  app.use(i18n)
}

export default i18n
