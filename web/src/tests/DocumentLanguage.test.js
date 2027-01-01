import { afterEach, expect, test, vi } from 'vitest'

afterEach(() => {
  localStorage.clear()
  document.documentElement.removeAttribute('lang')
  vi.restoreAllMocks()
})

test.each([
  ['en-GB', null, 'zh-CN'],
  ['en-GB', 'system', 'en-US'],
  ['zh-CN', 'en-US', 'en-US'],
  ['en-US', 'zh-CN', 'zh-CN'],
])('系统语言 %s 与本机选择 %s 在首次加载和刷新后同步到文档', async (system, saved, expected) => {
  vi.spyOn(navigator, 'language', 'get').mockReturnValue(system)
  if (saved) localStorage.setItem('locale', saved)
  for (let index = 0; index < 2; index++) {
    vi.resetModules()
    document.documentElement.lang = 'zh-CN'
    const { setupI18n, getLocale, setLocale } = await import('@/i18n')
    setupI18n({ use: vi.fn() })
    expect(getLocale()).toBe(expected)
    expect(document.documentElement.lang).toBe(expected)
    if (index === 1) {
      setLocale('zh-CN')
      expect(document.documentElement.lang).toBe('zh-CN')
      expect(localStorage.getItem('locale')).toBeNull()
    }
  }
})
