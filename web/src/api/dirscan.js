import request from './request'

// 目录扫描字典列表
export function getDirScanDictList(data) {
  return request.post('/dirscan/dict/list', data)
}

// 保存目录扫描字典
export function saveDirScanDict(data) {
  return request.post('/dirscan/dict/save', data)
}

// 删除目录扫描字典
export function deleteDirScanDict(data) {
  return request.post('/dirscan/dict/delete', data)
}

// 清空目录扫描字典（非内置）
export function clearDirScanDict() {
  return request.post('/dirscan/dict/clear')
}

// 获取启用的目录扫描字典列表（用于任务创建时选择）
export function getDirScanDictEnabledList() {
  return request.post('/dirscan/dict/enabled')
}

// 目录扫描详情（含request/response大字段）
export function getDirScanDetail(data) {
  return request.post('/dirscan/result/detail', data)
}
