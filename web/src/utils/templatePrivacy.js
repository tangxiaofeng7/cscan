import { readList, successfulResponse } from '@/composables/useReadState'
import { isRestrictedRecord, readStoredSettings } from './taskRead'

export function readTemplateConfig(row) {
  return isRestrictedRecord(row) ? null : readStoredSettings(row?.config)
}

// 多处界面从列表直接打开详情。受限记录不进入预览、编辑或选择器的本地缓存。
export function readTemplatePage(response) {
  if (!successfulResponse(response)) throw new Error('Template list unavailable')
  const seen = new Set()
  const list = readList(response).map(row => {
    if (typeof row.id !== 'string' || !row.id.trim() || seen.has(row.id)) throw new Error('Invalid template ID')
    seen.add(row.id)
    if (typeof row.config !== 'string' || !readTemplateConfig(row)) {
      return { id: row.id, isBuiltin: !!row.isBuiltin, restricted: true }
    }
    return row
  })
  return { code: 0, list, total: (response.data ?? response).total }
}

const exportFields = new Set(['name', 'description', 'category', 'tags', 'config'])

export function validTemplateExport(response, count) {
  if (!successfulResponse(response) || typeof response.data !== 'string') return false
  try {
    const items = JSON.parse(response.data)
    return Array.isArray(items) && (!count || count === items.length) && items.every(item =>
      item && typeof item.name === 'string' && typeof item.description === 'string' &&
      typeof item.category === 'string' && (item.tags === null ||
        (Array.isArray(item.tags) && item.tags.every(tag => typeof tag === 'string'))) &&
      Object.keys(item).every(key => exportFields.has(key)) &&
      typeof item.config === 'string' && readTemplateConfig(item))
  } catch {
    return false
  }
}
