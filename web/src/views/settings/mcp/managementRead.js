// 只接受成功回执。网关即便保留了上次响应字段，内层拒绝也不能被当成新数据。
export function managementData(response) {
  if (response?.code !== 0) throw response
  const data = Object.hasOwn(response, 'data') ? response.data : response
  if (!data || typeof data !== 'object' || (Object.hasOwn(data, 'code') && data.code !== 0)) throw data
  return data
}

export const nonnegative = value => Number.isSafeInteger(value) && value >= 0
export const validID = value => typeof value === 'string' && !!value.trim()

export function managementPage(response, page, size) {
  const { list: source, total } = managementData(response)
  const expected = Math.max(0, Math.min(size, total - (page - 1) * size))
  // Go 的空切片可能被编码成 null，只有总数明确证明此页为空时才可视为空列表。
  const list = source === null && expected === 0 ? [] : source
  if (!nonnegative(total) || !Array.isArray(list) || list.length !== expected ||
      list.some(item => !validID(item?.id)) || new Set(list.map(item => item.id)).size !== list.length) {
    throw new Error('Invalid management page')
  }
  return { list, total }
}

// 只保留预设提示键，切换语言时无需重新请求或保留原始异常。
export function readFailureKey(error, fallback = 'loadFail') {
  const status = Number(error?.response?.status ?? error?.code)
  if (status === 403) return 'accessDenied'
  if (status === 401 || error?.message === 'Unauthorized' || error?.message === 'No authentication token') return 'expiredSession'
  return fallback
}
