import request from './request'

// 获取支持的通知提供者列表
export function getNotifyProviders() {
  return request.post('/notify/providers', {}, { silentError: true })
}

// 获取通知配置列表
export function getNotifyConfigList() {
  // 页面有独立的读取失败与重试入口，写入失败后回读不重复弹窗。
  return request.post('/notify/config/list', {}, { silentError: true })
}

// 保存通知配置
export function saveNotifyConfig(data) {
  return request.post('/notify/config/save', data, { silentError: true })
}

// 删除通知配置
export function deleteNotifyConfig(id, revision) {
  return request.post('/notify/config/delete', { id, revision }, { silentError: true })
}

// 测试通知配置
export function testNotifyConfig(data) {
  return request.post('/notify/config/test', data, { silentError: true })
}
