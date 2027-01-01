const prefix = '/static/avatars/'
const file = /^[a-z0-9_-]{1,128}\.(?:jpe?g|png|gif|webp)$/i

// 与后端 validAvatar 一致。仅限制显示来源，保留旧资料原值供表单比较。
export function localAvatarSrc(value) {
  if (typeof value !== 'string' || !value.startsWith(prefix)) return undefined
  return file.test(value.slice(prefix.length)) ? value : undefined
}
