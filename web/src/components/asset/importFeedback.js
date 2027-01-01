import { validateSingleTarget } from '@/utils/target'

// 手工台账按一行一个主机和端口登记，其他表单允许的地址段不适用于此处。
export function manualTargetIssue(target) {
  const url = /^https?:\/\//.test(target)
  if (!url && /^[a-z][a-z\d+.-]*:\/\//i.test(target)) return 'importHttpOnly'
  const authority = url ? target.replace(/^https?:\/\//, '').split(/[/?#]/, 1)[0] : target
  if (authority.startsWith('[') || authority.split(':').length > 2) return 'importNoIPv6'
  if (/^\d+(?:\.\d+){3}\s*(?:\/|-)/.test(authority)) return 'importNoRange'
  const [host, port] = authority.split(':')
  if (port !== undefined && (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535)) {
    return 'importInvalidPort'
  }
  if (!/^[a-z\d.-]{1,253}$/i.test(host) || validateSingleTarget(target)) return 'importInvalidTarget'
  return ''
}

// Keep presentation separate from the shared validator and the original input rows.
const reasons = [
  [/^保存失败/, 'Could not save the record.'],
  [/^无法核对已有资产/, 'Could not check existing records.'],
  [/^目标不能为空/, 'Enter a target.'],
  [/主机名为空|缺少主机名/, 'The URL needs a hostname.'],
  [/^无效的主机名或IP/, 'Invalid hostname or IP address.'],
  [/^无效的主机名/, 'Invalid hostname.'],
  [/^仅支持 http/, 'Only HTTP and HTTPS URLs are supported.'],
  [/^无效的URL格式/, 'Invalid URL format.'],
  [/^无效的目标格式/, 'Invalid target format.'],
  [/端口超出范围|无效的端口号|端口格式错误/, 'Enter a valid port from 1 to 65535.'],
  [/子网掩码/, 'Invalid subnet mask.'],
  [/CIDR/, 'Invalid CIDR format.'],
  [/IPv6/, 'Invalid IPv6 address.'],
  [/八位组/, 'Invalid IPv4 address.'],
  [/起始IP不能大于/, 'The first IP address must not exceed the last one.'],
  [/起始IP|结束IP|IP范围/, 'Invalid IP range.'],
]

export function importFeedback(row, locale, t, label) {
  if (row.issue) return t('asset.' + row.issue)
  if (row.status === 'pending') return label('importedPending')
  if (row.binding) return t('asset.' + row.binding, { hostname: row.hostname })
  const message = row.message
  if (!message) return label('importFailed')
  if (locale.startsWith('zh')) return message
  const reason = reasons.find(([pattern]) => pattern.test(message))
  return reason?.[1] || (/\p{Script=Han}/u.test(message) ? label('importFailed') : message)
}
