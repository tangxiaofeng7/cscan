import { defineStore } from 'pinia'
import { computed, nextTick, ref, watch } from 'vue'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import { writePreferences } from '@/stores/appearance'
import { successfulResponse } from '@/composables/useReadState'
import { baseColors, themeColors } from '@/config/palettes'
import installDefaults from '@/config/application-defaults.json'

// theme 和 themeStyle 也用于首屏缓存。单独标记本机覆盖的范围，旧缓存仍跟随全站配置。
const overrideKey = 'themeOverride'

// 已保存的 "fantastic" 代表原始黑白色板，不随新安装的默认配置改变。
function classicStyle() {
  return {
    light: { base: 'neutral', color: 'default' },
    dark: { base: 'neutral', color: 'default' },
    sync: true,
    radius: 0.5,
    colorAmblyopia: false
  }
}

// 沿用现有 themeStyle 字符串字段。旧款式和无效配置统一回落到原始色板。
export function parseStyle(value) {
  const result = classicStyle()
  if (typeof value !== 'string' || !value.startsWith('fantastic:')) return result
  let saved
  try {
    saved = JSON.parse(value.slice('fantastic:'.length))
  } catch {
    return result
  }
  if (!saved || typeof saved !== 'object') return result
  for (const key of ['light', 'dark']) {
    const palette = saved[key]
    if (typeof palette?.base === 'string' && Object.hasOwn(baseColors, palette.base)) result[key].base = palette.base
    if (typeof palette?.color === 'string' && Object.hasOwn(themeColors, palette.color)) result[key].color = palette.color
  }
  result.sync = saved.sync !== false
  if (result.sync) result.dark = { ...result.light }
  if ([0, 0.25, 0.5, 0.75, 1].includes(saved.radius)) result.radius = saved.radius
  result.colorAmblyopia = saved.colorAmblyopia === true
  return result
}

export const useThemeStore = defineStore('theme', () => {
  const user = useUserStore()
  const preview = ref(new URLSearchParams(window.location.search).get('preview') === 'fantastic')
  const theme = ref(preview.value ? 'light' : installDefaults.theme)
  const settings = ref(preview.value ? classicStyle() : parseStyle(installDefaults.themeStyle))
  const media = window.matchMedia('(prefers-color-scheme: dark)')
  const systemDark = ref(media.matches)
  const isDark = computed(() => theme.value === 'system' ? systemDark.value : theme.value === 'dark')
  const scheme = computed(() => isDark.value ? 'dark' : 'light')
  const palette = computed(() => settings.value[scheme.value])
  const themeStyle = computed(() => {
    const serialized = JSON.stringify(settings.value)
    return serialized === JSON.stringify(classicStyle()) ? 'fantastic' : 'fantastic:' + serialized
  })

  function renderTheme() {
    const root = document.documentElement
    const { base, color } = palette.value
    root.classList.toggle('dark', isDark.value)
    root.classList.toggle('light', !isDark.value)
    root.classList.add('style-fantastic')
    root.dataset.baseColor = base
    root.dataset.theme = color
    root.classList.toggle('color-amblyopia', settings.value.colorAmblyopia)
    root.style.setProperty('--radius', settings.value.radius + 'rem')
    const tokens = { ...baseColors[base][scheme.value], ...themeColors[color][scheme.value] }
    for (const [key, value] of Object.entries(tokens)) root.style.setProperty('--' + key, value)
  }
  watch([themeStyle, isDark], renderTheme, { immediate: true, flush: 'sync' })

  function snapshot() {
    return { theme: theme.value, themeStyle: themeStyle.value }
  }

  function renderSettings(config) {
    theme.value = ['dark', 'system', 'light'].includes(config.theme) ? config.theme : installDefaults.theme
    settings.value = parseStyle(config.themeStyle || installDefaults.themeStyle)
  }

  // 读与写分开失效。取消试色后仍可接收等待中的全站读取。
  let revision = 0
  let writeRevision = 0
  const accessRevision = ref(0)
  watch([() => user.token, () => user.loginRevision, () => user.loginSessionId, () => user.userId,
    () => user.role, () => user.isAdmin], () => {
    writeRevision++
    accessRevision.value++
  }, { flush: 'sync' })

  function canApplyShared() {
    return import.meta.env.VITE_LOCAL_CONSOLE !== '1' && !!user.token && user.isAdmin === true && user.isCurrentLogin()
  }

  let editing = false
  let deferredSettings
  function acceptShared(config) {
    // 请求期间也可能点击明暗切换。保留本机选择，继续接收全站色板。
    try {
      const override = localStorage.getItem(overrideKey)
      if (override === 'all') return
      const mode = override === 'mode' ? localStorage.getItem('theme') : config.theme
      renderSettings({ theme: mode, themeStyle: config.themeStyle })
      writePreferences(snapshot())
    } catch { /* 缓存不可写也不能打断取消试色。 */ }
  }
  async function loadFromServer() {
    try {
      if (preview.value || localStorage.getItem(overrideKey) === 'all') return
      const version = ++revision
      const owner = user.token
      const res = await request.post('/theme/config/get', undefined, { timeout: 4000, silentError: true })
      if (version !== revision || owner !== user.token || (owner && !user.isCurrentLogin()) ||
          !successfulResponse(res) || !res.config) return
      // 未设置时服务端仅返回 system，保留本机选择或安装默认值。
      if (!res.config.themeStyle && res.config.theme === 'system') return
      if (editing) deferredSettings = res.config
      else acceptShared(res.config)
    } catch {
      // 全站配色不可用时保留本机配置，避免与页面的服务故障提示重复。
    }
  }

  function initTheme() {
    if (!preview.value) {
      try {
        renderSettings({ theme: localStorage.getItem('theme'), themeStyle: localStorage.getItem('themeStyle') })
      } catch { /* 无法读取偏好时保留安装默认值。 */ }
      loadFromServer()
    }
    watch(() => user.token, token => {
      revision++
      deferredSettings = undefined
      if (token) loadFromServer()
    })
  }

  function watchSystemTheme() {
    const change = e => { systemDark.value = e.matches }
    media.addEventListener('change', change)
    return () => media.removeEventListener('change', change)
  }

  function setPalette(key, value) {
    const selected = { ...palette.value, [key]: value }
    settings.value[scheme.value] = selected
    if (settings.value.sync) settings.value[isDark.value ? 'light' : 'dark'] = { ...selected }
  }

  function setSync(sync) {
    settings.value.sync = sync
    if (sync) settings.value[isDark.value ? 'light' : 'dark'] = { ...palette.value }
  }

  // 试色时不覆盖预览。取消时接收期间到达的全站配置，明确保存时丢弃旧读取。
  function startEditing() {
    writeRevision++
    editing = true
    return snapshot()
  }

  function restore(config) {
    writeRevision++
    editing = false
    renderSettings(config)
    if (deferredSettings) acceptShared(deferredSettings)
    deferredSettings = undefined
  }

  function commit() {
    writeRevision++
    revision++
    editing = false
    deferredSettings = undefined
    preview.value = false
  }

  function applyLocal(save = writePreferences) {
    // 所有本机偏好写完才能结束试色，否则仍可重试或取消并接收等待中的读取。
    save({ ...snapshot(), [overrideKey]: 'all' })
    commit()
  }

  async function apply(save = writePreferences) {
    if (!canApplyShared()) return false
    const attempt = ++writeRevision
    const current = () => attempt === writeRevision && canApplyShared()
    const submitted = snapshot()
    let res
    try {
      res = await request.post('/theme/config/save', submitted, { silentError: true })
    } catch (error) {
      if (!current()) return false
      throw error
    }
    if (!current()) return false
    if (!successfulResponse(res)) {
      const code = res?.code === 0 ? res.data?.code : res?.code
      throw Object.assign(new Error('Theme save failed'), { code })
    }
    renderSettings(submitted)
    commit()
    // 服务端已确认。本机存储失败不能触发重新提交全站主题。
    try {
      save({ ...snapshot(), [overrideKey]: null })
      return { localSaved: true }
    } catch {
      return { localSaved: false }
    }
  }

  function switchMode() {
    theme.value = isDark.value ? 'light' : 'dark'
    if (preview.value) return
    try {
      const changes = { theme: theme.value }
      if (localStorage.getItem(overrideKey) !== 'all') changes[overrideKey] = 'mode'
      writePreferences(changes)
    } catch { /* 明暗仍可在当前页面内切换。 */ }
  }

  let activeTransition
  function toggleTheme(event) {
    const button = event?.currentTarget
    if (!button || !document.startViewTransition || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      return switchMode()
    }

    const { left, top, width, height } = button.getBoundingClientRect()
    const x = left + width / 2
    const y = top + height / 2
    const radius = Math.hypot(Math.max(x, window.innerWidth - x), Math.max(y, window.innerHeight - y))
    const root = document.documentElement
    // 连续切换时先恢复根元素的截图资格，否则第二次过渡没有旧画面。
    if (activeTransition) root.classList.remove('theme-transition')
    const transition = document.startViewTransition(() => {
      // 被下一次切换跳过的回调仍需更新明暗，但不能再隐藏根元素。
      if (activeTransition === transition) {
        root.classList.add('theme-transition')
        root.style.setProperty('--theme-origin', `${x}px ${y}px`)
        root.style.setProperty('--theme-radius', `${radius}px`)
      }
      switchMode()
      return nextTick()
    })

    // 连点会跳过上一次动画，只有最后一次切换可以清理样式。
    activeTransition = transition
    transition.ready.catch(() => {})
    return transition.finished.finally(() => {
      if (activeTransition !== transition) return
      activeTransition = undefined
      root.classList.remove('theme-transition')
      root.style.removeProperty('--theme-origin')
      root.style.removeProperty('--theme-radius')
    })
  }

  return {
    theme, themeStyle, settings, palette, scheme, isDark, preview,
    initTheme, watchSystemTheme, toggleTheme, setPalette, setSync,
    accessRevision, canApplyShared, startEditing, snapshot, apply, applyLocal, restore, reset: () => renderSettings(installDefaults)
  }
})
