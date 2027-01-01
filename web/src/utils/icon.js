/**
 * Favicon 工具函数
 * 只允许已知图片格式的 base64 渲染为 data URI（白名单模式，防止 HTML/JSON/XML 等被误识别为图片）
 */

const IMAGE_BASE64_PREFIXES = [
  ['iVBOR', 'image/png'],
  ['/9j/', 'image/jpeg'],
  ['R0lG', 'image/gif'],
  ['AAABAA', 'image/x-icon'],
  ['PHN2Zy', 'image/svg+xml'],
  ['Qk0', 'image/bmp'],
  ['UklGR', 'image/webp']
]

/**
 * 将 favicon 的 base64 数据转为可渲染的 data URI
 * @param {string} iconData base64 字符串或完整 data URI
 * @returns {string} data URI，无法识别时返回空字符串
 */
export function getIconDataUrl(iconData) {
  if (typeof iconData !== 'string' || iconData.length === 0) return ''
  const header = /^data:(image\/[a-z0-9.+-]+);base64,/i.exec(iconData)
  const base64Str = iconData.slice(header?.[0].length ?? 0).replace(/\s/g, '')
  if (!/^[a-z0-9+/]+={0,2}$/i.test(base64Str)) return ''
  const remainder = base64Str.length % 4
  if (remainder === 1 || (remainder && base64Str.endsWith('='))) return ''

  const matched = IMAGE_BASE64_PREFIXES.find(([prefix]) => base64Str.startsWith(prefix))
  if (!matched || (header && header[1].toLowerCase() !== matched[1])) return ''
  return `data:${matched[1]};base64,${base64Str}`
}

/**
 * 图标加载失败时隐藏元素，避免出现浏览器默认破图
 * @param {Event} e
 */
export function handleIconError(e) {
  if (e && e.target) {
    e.target.style.opacity = '0'
    e.target.style.width = '16px'
  }
}
