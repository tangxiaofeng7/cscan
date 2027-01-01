import request from './request'

// ==================== 任务管理 ====================

export function getTaskList(data, signal) {
  return request.post('/task/list', data, signal ? { signal, silentError: true } : {})
}

export function createTask(data) {
  return request.post('/task/create', data)
}

// 一键扫描（T4.1）：仅传目标 + 模式，后端智能选扫描阶段
export function quickCreateTask(data) {
  return request.post('/task/quickCreate', data)
}

export function archiveTasks(ids) {
  return request.post('/task/archive', { ids }, { silentError: true })
}

export function restoreTasks(ids) {
  return request.post('/task/restore', { ids }, { silentError: true })
}

export function retryTask(data) {
  return request.post('/task/retry', data)
}

export function startTask(data) {
  return request.post('/task/start', data)
}

export function pauseTask(data) {
  return request.post('/task/pause', data)
}

export function resumeTask(data) {
  return request.post('/task/resume', data)
}

export function stopTask(data) {
  return request.post('/task/stop', data)
}

export function updateTask(data) {
  return request.post('/task/update', data)
}

export function getTaskDetail(data) {
  return request.post('/task/detail', data)
}

export function getTaskLogs(data) {
  return request.post('/task/logs', data)
}

export function getWorkerList() {
  return request.post('/worker/list')
}

// 用户扫描配置
export function saveScanConfig(data) {
  return request.post('/user/scanConfig/save', data)
}

export function getScanConfig() {
  return request.post('/user/scanConfig/get')
}

// ==================== 扫描配置模板 ====================

// 获取模板列表
export function getScanTemplateList(data) {
  return request.post('/task/template/list', data)
}

// 保存模板
export function saveScanTemplate(data) {
  // Both template editors report write errors in their own save slot.
  return request.post('/task/template/save', data, { silentError: true })
}

// 删除模板
export function deleteScanTemplate(data) {
  return request.post('/task/template/delete', data)
}

// 获取模板详情
export function getScanTemplateDetail(data) {
  return request.post('/task/template/detail', data)
}

// 导出模板
export function exportScanTemplates(data) {
  return request.post('/task/template/export', data)
}

// 导入模板
export function importScanTemplates(data) {
  return request.post('/task/template/import', data, { silentError: true })
}

// 使用模板（增加使用计数）
export function useScanTemplate(data) {
  return request.post('/task/template/use', data)
}
