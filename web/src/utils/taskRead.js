// 接口既可能以业务码返回失败，也可能由 HTTP 拦截器直接拒绝请求。
export function readIssue(error) {
  const code = Number(error?.response?.status ?? error?.code)
  if (code === 401 || error?.message === 'Unauthorized' || error?.message === 'No authentication token') return 'expired'
  if (code === 403) return 'denied'
  if (code === 404 || code === 40001) return 'missing'
  return 'failed'
}

// 仅列表和详情区分超时。先处理权限、会话和记录缺失，保存回执仍按原规则判断。
export function recordReadIssue(error) {
  const issue = readIssue(error)
  const code = error?.response?.status ?? error?.code
  return issue === 'failed' && ['ECONNABORTED', 'ETIMEDOUT', 408, 504, '408', '504'].includes(code)
    ? 'timeout' : issue
}

export function isAccessIssue(issue) {
  return issue === 'denied' || issue === 'expired'
}

// 旧接口没有此标记。字段一旦出现，只有明确的 false 才能按完整记录读取。
export function isRestrictedRecord(record) {
  return record != null && Object.hasOwn(record, 'restricted') && record.restricted !== false
}

// 存量配置可能缺失、属于早期格式或已损坏。无法读成对象时仅允许编辑独立的管理字段。
export function readStoredSettings(value) {
  try {
    const settings = typeof value === 'string' ? JSON.parse(value) : value
    return settings && typeof settings === 'object' && !Array.isArray(settings) ? settings : null
  } catch {
    return null
  }
}

// 保存可能已经到达服务端。超时、服务端异常和缺少明确业务码时，不能直接让用户重试。
export function isSaveUnconfirmed(response) {
  const code = response?.response?.status ?? response?.code
  return !Number.isInteger(code) || code === 408 || (code >= 500 && code < 600)
}

// 草稿和计划使用不同版本字段，但服务端对记录冲突和保存结果的约定相同。
export function recordSaveIssue(response, editing) {
  const issue = readIssue(response)
  if (isAccessIssue(issue) || (editing && issue === 'missing')) return issue
  const code = Number(response?.response?.status ?? response?.code)
  if (editing && (code === 409 || code === 40002)) return 'conflict'
  return isSaveUnconfirmed(response) ? 'unconfirmed' : ''
}

export function taskReadMessage(issue, t) {
  if (issue === 'invalidId') return t('task.invalidTaskId')
  if (issue === 'expired') return t('error.sessionExpired')
  if (issue === 'denied') return t('task.readDenied')
  if (issue === 'missing') return t('task.taskNotFound')
  return t('task.detailLoadFailed')
}
