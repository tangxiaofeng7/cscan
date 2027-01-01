import request from './request'

// AI生成POC
export function generatePoc(data) {
  return request.post('/ai/generatePoc', data)
}

// AI配置（按工作空间隔离）
export function getAIConfig({ silentError = false } = {}) {
  return request.post('/ai/config/get', undefined, { silentError })
}

export function saveAIConfig(data) {
  return request.post('/ai/config/save', data, { silentError: true })
}

// 保存的密钥只在服务端使用。模型可另选，配置身份及版本必须来自同一次读取。
export function getSavedAIModels({ id, revision, protocol, baseUrl, model }) {
  return request.post('/ai/config/models', { id, revision, protocol, baseUrl, model }, { silentError: true })
}

export function testSavedAIConnection({ id, revision, protocol, baseUrl, model }) {
  return request.post('/ai/config/test', { id, revision, protocol, baseUrl, model }, { silentError: true })
}
