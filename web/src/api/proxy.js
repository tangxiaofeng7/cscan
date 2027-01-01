import request from './request'

export function getProxyConfig() {
  return request.post('/proxy/config/get', {}, { silentError: true })
}

export function saveProxyConfig(config) {
  return request.post('/proxy/config/save', config, { silentError: true })
}

export function importProxies(revision, content) {
  return request.post('/proxy/import', { revision, content }, { silentError: true })
}

export function getProxyRequests(kind = 'admin') {
  return request.post('/proxy/pool/request-logs', { kind }, { silentError: true })
}

export function getProxyHistory({ page, pageSize, outcome }) {
  return request.post('/proxy/config/history', { page, pageSize, outcome }, { silentError: true })
}

export function getProxyStatus() {
  return request.post('/proxy/status/get', {}, { silentError: true })
}

// 检测会经每个出口分别访问国内与海外的探测目标，出口不可达时要等到超时，因此放宽请求时限。
export function checkProxyNodes(nodeIds) {
  return request.post('/proxy/status/check', { nodeIds }, { silentError: true, timeout: 90000 })
}
