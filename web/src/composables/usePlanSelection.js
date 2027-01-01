import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { feedback } from '@/utils/feedback'
import request from '@/api/request'
import { isAccessIssue, readIssue } from '@/utils/taskRead'

// 页内选择与跨页核对使用同一份查询。失败、重复或页数变化时不得提交中间结果。
export function usePlanSelection(form, formRef, formLoading, contextValid, orgReady, onAccessIssue) {
  const { t } = useI18n()
  const assetTargetList = ref([])
  const assetTargetLoading = ref(false)
  const isSelectingAllAssets = ref(false)
  const assetTargetTableRef = ref()
  const assetTargetFilter = reactive({ keyword: '' })
  const assetTargetPagination = reactive({ page: 1, pageSize: 20, total: 0 })
  const selectionIssue = ref('')
  const verified = ref(false)
  const incomplete = ref(false)
  const available = computed(() => contextValid() && form.targetMode === 'asset' && !formLoading.value &&
    !assetTargetLoading.value && !isSelectingAllAssets.value && (!form.orgId || (orgReady.value && verified.value)))
  const selectionReady = computed(() => available.value && !selectionIssue.value && !incomplete.value)
  const canSelectAll = computed(() => available.value && !!form.orgId && assetTargetPagination.total > 0 &&
    (!selectionIssue.value || incomplete.value))
  let seq = 0
  let disposed = false
  onBeforeUnmount(() => { disposed = true; ++seq })

  function invalidate() {
    ++seq
    assetTargetLoading.value = isSelectingAllAssets.value = verified.value = false
    assetTargetList.value = []
    assetTargetPagination.total = 0
    selectionIssue.value = ''
    assetTargetTableRef.value?.clearSelection()
  }

  function revoke(issue) {
    invalidate()
    form.assetIds = []
    incomplete.value = false
    selectionIssue.value = t(issue === 'expired' ? 'error.sessionExpired' : 'task.readDenied')
  }
  watch(contextValid, valid => {
    if (!valid) revoke('denied')
  }, { flush: 'sync' })
  watch(orgReady, ready => {
    if (ready || !form.orgId || formLoading.value || form.targetMode !== 'asset' || !contextValid()) return
    invalidate()
    incomplete.value = false
    selectionIssue.value = t('task.scopeBlocked')
  }, { flush: 'sync' })

  function capture() {
    const id = ++seq
    const orgId = form.orgId || ''
    const query = assetTargetFilter.keyword.trim()
    const reviewIds = orgId ? [...form.assetIds] : []
    const current = () => !disposed && id === seq && contextValid() && form.targetMode === 'asset' &&
      orgId === (form.orgId || '') && query === assetTargetFilter.keyword.trim()
    async function read(page, pageSize, expected) {
      const params = { page, pageSize }
      if (query) params.query = query
      if (orgId) params.orgId = orgId
      if (reviewIds.length) params.reviewIds = reviewIds
      if (page === 1 && expected > pageSize) params.reviewTotal = expected
      let data
      try {
        const result = await request.post('/asset/target/list', params)
        if (result?.code !== 0 || !current()) throw result
        data = result.data ?? result
        if (Object.hasOwn(data, 'code') && data.code !== 0) throw data
      } catch (error) {
        const issue = readIssue(error)
        if (current() && isAccessIssue(issue)) {
          revoke(issue)
          onAccessIssue?.(issue)
        }
        throw error
      }
      const { list, total } = data
      if ((orgId && (data.verifiedOrgId !== orgId ||
          ((reviewIds.length || Object.hasOwn(data, 'selectionVerified')) && data.selectionVerified !== true))) ||
          !Number.isSafeInteger(total) || total < 0 || (expected !== undefined && expected !== total) ||
          !Array.isArray(list) || list.length !== Math.max(0, Math.min(pageSize, total - (page - 1) * pageSize)) ||
          list.some(item => typeof item?.id !== 'string' || !item.id.trim() || item.archived ||
            (orgId && item.orgId && item.orgId !== orgId)) || new Set(list.map(item => item.id)).size !== list.length) {
        throw new Error('Invalid inventory page')
      }
      if (Object.hasOwn(data, 'reviewedIds')) {
        const verifiedIds = data.reviewedIds
        if (!params.reviewTotal || data.selectionVerified !== true || !Array.isArray(verifiedIds) ||
            verifiedIds.length !== expected || verifiedIds.some(id => typeof id !== 'string' || !id.trim())) {
          throw new Error('Incomplete verification receipt')
        }
        const ids = new Set(verifiedIds)
        if (ids.size !== expected || list.some(row => !ids.has(row.id))) throw new Error('Invalid verification receipt')
        return { list, total, ids }
      }
      return { list, total }
    }
    return { current, read, orgId }
  }

  function restore() {
    const table = assetTargetTableRef.value
    if (!table) return
    const selected = new Set(form.assetIds)
    table.clearSelection()
    for (const row of assetTargetList.value) {
      if (selected.has(row.id)) table.toggleRowSelection(row, true)
    }
  }

  async function loadAssetTargets() {
    if (disposed || !contextValid() || form.targetMode !== 'asset') return
    const { current, read, orgId } = capture()
    const { page, pageSize } = assetTargetPagination
    assetTargetLoading.value = true
    isSelectingAllAssets.value = verified.value = false
    assetTargetList.value = []
    selectionIssue.value = incomplete.value ? t('task.scopeNoReceipt') : ''
    try {
      if (orgId && !orgReady.value) throw new Error('Unknown organization')
      const { list, total } = await read(page, pageSize)
      if (!current()) return
      if (page > 1 && !list.length) {
        assetTargetPagination.page = 1
        return loadAssetTargets()
      }
      assetTargetList.value = list.map(row => ({ ...row, type: row.targetType || row.type, value: row.targetValue || row.value }))
      assetTargetPagination.total = total
      verified.value = !!orgId
      await nextTick()
      if (current()) restore()
    } catch {
      if (!current()) return
      assetTargetPagination.total = 0
      selectionIssue.value = t(orgId ? 'task.scopeBlocked' : 'task.scopeFailed')
    } finally {
      if (current()) assetTargetLoading.value = false
    }
  }

  function handleAssetSelectionChange(selection) {
    if (!selectionReady.value) return restore()
    const page = new Set(assetTargetList.value.map(row => row.id))
    const ids = form.assetIds.filter(id => !page.has(id))
    for (const row of selection) if (page.has(row.id)) ids.push(row.id)
    form.assetIds = [...new Set(ids)]
    formRef.value?.validateField?.('assetIds', () => {})
  }

  async function selectAllAssets() {
    if (disposed || !canSelectAll.value) return
    const { current, read } = capture()
    const total = assetTargetPagination.total
    if (!total) return
    isSelectingAllAssets.value = true
    const size = 100
    let remaining = total
    try {
      const { list, ids: reviewed } = await read(1, size, total)
      if (!current()) return
      const ids = reviewed ?? new Set(list.map(row => row.id))
      if (!reviewed && total > size) {
        // 旧接口没有跨页快照。只核对下一页以报告缺页或重复，不能拼接不同时刻的数据。
        remaining -= ids.size
        const next = await read(2, size, total)
        if (!current()) return
        if (next.list.some(row => ids.has(row.id))) throw new Error('Duplicate inventory ID')
        incomplete.value = true
        selectionIssue.value = t('task.scopeNoReceipt')
        return
      }
      if (ids.size !== total || assetTargetList.value.some(row => !ids.has(row.id))) {
        throw new Error('Selection no longer matches the visible records')
      }
      form.assetIds = [...ids]
      selectionIssue.value = ''
      incomplete.value = false
      restore()
      formRef.value?.validateField?.('assetIds', () => {})
      feedback.announce(t('cronTask.selectedCount', { count: ids.size }))
    } catch {
      if (!current()) return
      incomplete.value = true
      selectionIssue.value = t('task.scopeIncomplete', { count: remaining })
    } finally {
      if (current()) isSelectingAllAssets.value = false
    }
  }

  function clearAssetSelection() {
    form.assetIds = []
    assetTargetTableRef.value?.clearSelection()
    formRef.value?.clearValidate?.('assetIds')
    return resumeManualSelection()
  }
  function resumeManualSelection() {
    if (disposed || !contextValid()) return
    incomplete.value = false
    return reloadScope()
  }
  function reloadScope() {
    assetTargetPagination.page = 1
    return loadAssetTargets()
  }
  watch(() => assetTargetFilter.keyword, () => {
    invalidate()
    if (!formLoading.value) {
      incomplete.value = false
      selectionIssue.value = t('task.scopeQueryChanged')
    }
  }, { flush: 'sync' })
  watch(() => form.orgId, () => {
    if (formLoading.value || form.targetMode !== 'asset') return
    invalidate()
    clearAssetSelection()
  }, { flush: 'sync' })
  watch(() => form.targetMode, mode => {
    invalidate()
    if (!formLoading.value && mode === 'asset') reloadScope()
  }, { flush: 'sync' })
  return { assetTargetList, assetTargetLoading, assetTargetTableRef, assetTargetFilter, assetTargetPagination,
    selectionIssue, selectionReady, canSelectAll, incomplete, isSelectingAllAssets, loadAssetTargets,
    clearAssetSelection, resumeManualSelection, handleAssetSelectionChange, selectAllAssets, reloadScope }
}
