import { computed, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useActionFeedback } from './useActionFeedback'
import { ElMessageBox } from 'element-plus'
import { clearFeedback, feedback } from '@/utils/feedback'
import { successfulResponse } from './useReadState'
import { isAccessIssue, isRestrictedRecord, recordReadIssue } from '@/utils/taskRead'
import { batchDeleteCronTask, deleteCronTask } from '@/api/crontask'
import { useUserStore } from '@/stores/user'

// 删除接口仅用 0 表示全部删除成功，409 表示部分或全部未删除。
function readDeleteReceipt(result, size) {
  const data = result?.data
  if (![0, 409].includes(result?.code) || !data || typeof data !== 'object' || Array.isArray(data) ||
      !Object.keys(result).every(key => ['code', 'msg', 'data'].includes(key)) ||
      !Object.keys(data).every(key => ['requested', 'deleted', 'missing', 'failed'].includes(key))) return null
  const { requested, deleted, missing, failed } = data
  if (requested !== size || ![deleted, missing, failed].every(n => Number.isSafeInteger(n) && n >= 0) ||
      deleted + missing + failed !== requested || (result.code === 0) !== (deleted === requested)) return null
  return { requested, deleted, missing, failed }
}

export function usePlanRecords(path, taskType, read) {
  const user = useUserStore()
  const { t, locale } = useI18n()
  const statusFeedback = useActionFeedback()
  const toggling = reactive(new Set())
  const loading = ref(false)
  const table = ref(null)
  const tableData = ref([])
  const selectedRows = ref([])
  const snapshot = shallowRef(null)
  const issue = ref('')
  const blocked = computed(() => isAccessIssue(issue.value))
  const deleting = ref(false)
  const canDelete = computed(() => user.canAccess(path, true) === true)
  let deleteRevision = 0
  let confirmingDelete = false
  const readOnly = computed(() => deleting.value || loading.value || !!issue.value || !snapshot.value ||
    snapshot.value.page !== pagination.page || snapshot.value.pageSize !== pagination.pageSize ||
    snapshot.value.keyword !== pagination.keyword)
  let requestId = 0
  let disposed = false
  const pagination = reactive({
    page: 1,
    pageSize: 20,
    keyword: '', total: 0
  })

  const labels = computed(() => {
    const time = snapshot.value?.time.toLocaleString(locale.value)
    return locale.value.startsWith('en') ? {
      retry: 'Retry loading',
      failed: 'Could not load scheduled tasks. Please try again.',
      denied: 'You do not have permission to view scheduled tasks.',
      expired: t('error.sessionExpired'),
      missing: 'The requested list was not found.',
      changed: 'Your access has changed. Reload the list.',
      stale: `Refresh failed. Showing read-only data from ${time}.`
    } : {
      retry: '重试读取',
      failed: '定时计划加载失败，请重试。',
      denied: '无权限查看定时计划。',
      expired: t('error.sessionExpired'),
      missing: '请求的定时计划列表不存在。',
      changed: '账号或权限已变更，请重新读取列表。',
      stale: `刷新失败，当前为只读。上次更新时间 ${time}`
    }
  })

  const issueText = computed(() => {
    if (issue.value !== 'timeout') return snapshot.value ? labels.value.stale : labels.value[issue.value]
    if (!snapshot.value) return t('task.planListLoadTimeout')
    return t('task.refreshTimeout', { time: snapshot.value.time.toLocaleString(locale.value, { hour12: false }) })
  })

  function clearSnapshot() {
    snapshot.value = null
    tableData.value = []
    selectedRows.value = []
    pagination.total = 0
  }

  // 仅同一身份、同一分页的读取失败可以保留上次成功的只读副本。
  async function loadData() {
    if (disposed || blocked.value || !sessionValid()) return
    const id = ++requestId
    const { page, pageSize, keyword } = pagination
    if (snapshot.value && (snapshot.value.page !== page || snapshot.value.pageSize !== pageSize || snapshot.value.keyword !== keyword)) clearSnapshot()
    loading.value = true
    issue.value = ''
    table.value?.clearSelection()
    selectedRows.value = []
    try {
      const res = await read({ page, pageSize, keyword, taskType })
      if (id !== requestId || !sessionValid()) return
      if (res?.code !== 0) throw res
      const data = res.data ?? res
      if (Object.hasOwn(data, 'code') && data.code !== 0) throw data
      const { total } = data
      if (!Array.isArray(data.list)) throw new Error('Invalid list response')
      // 暂时性失败会恢复上次快照，因此在建立快照之前就移除受限字段。
      const list = data.list.map(row => {
        if (!isRestrictedRecord(row)) return row
        return {
          id: row.id, taskType: row.taskType, restricted: true,
          status: ['enable', 'disable'].includes(row.status) ? row.status : '',
          runCount: Number.isSafeInteger(row.runCount) ? row.runCount : undefined
        }
      })
      const offset = (page - 1) * pageSize
      if (!Number.isSafeInteger(total) || total < list.length ||
          (!list.length && total > offset) || list.length > pageSize || (list.length && offset + list.length > total) ||
          new Set(list.map(row => row?.id)).size !== list.length ||
          !list.every(row => typeof row?.id === 'string' && row.id.trim() &&
            (!row.taskType || row.taskType === taskType) && (row.target == null || typeof row.target === 'string'))) {
        throw new Error('Invalid list response')
      }
      if (page > 1 && total <= offset && !list.length) {
        pagination.page = Math.max(1, Math.ceil(total / pageSize))
        return
      }
      snapshot.value = { page, pageSize, keyword, list, time: new Date() }
      tableData.value = list.map(row => ({ ...row }))
      pagination.total = total
    } catch (error) {
      if (id !== requestId) return
      issue.value = recordReadIssue(error)
      if (!['failed', 'timeout'].includes(issue.value)) clearSnapshot()
      else if (snapshot.value) tableData.value = snapshot.value.list.map(row => ({ ...row }))
    } finally {
      if (id === requestId) loading.value = false
    }
  }

  watch(() => [pagination.page, pagination.pageSize], loadData)
  watch(() => pagination.keyword, () => {
    ++requestId
    loading.value = false
    if (!blocked.value) issue.value = ''
    clearSnapshot()
  }, { flush: 'sync' })

  function handleSearch() {
    if (pagination.page !== 1) pagination.page = 1
    else return loadData()
  }
  function revokeSnapshot(reason) {
    ++requestId
    clearSnapshot()
    loading.value = false
    issue.value = reason
  }
  function sessionValid() {
    if (user.isCurrentLogin?.() !== false) return true
    revokeSnapshot('expired')
    return false
  }
  watch([() => user.token, () => user.loginRevision, () => user.loginSessionId, () => user.userId,
    () => user.role, () => user.canAccess(path)], () => {
    revokeSnapshot(!user.token ? 'expired' : user.canAccess(path) ? 'changed' : 'denied')
  }, { flush: 'sync' })
  onBeforeUnmount(() => {
    disposed = true
    ++requestId
    clearSnapshot()
  })

  function canUseRow(row) {
    return !disposed && !readOnly.value && sessionValid() && tableData.value.includes(row)
  }

  // 只读菜单和删除授权独立。撤权后即使立即恢复，旧选择和待确认请求仍要失效。
  watch(canDelete, () => {
    ++deleteRevision
    selectedRows.value = []
    table.value?.clearSelection?.()
  }, { flush: 'sync' })

  function canDeleteRow(row) {
    if (!canDelete.value || !canUseRow(row)) return false
    const index = tableData.value.indexOf(row)
    return snapshot.value.list[index]?.id === row.id
  }

  async function changePlanStatus(row, status, submit) {
    if (!canUseRow(row) || toggling.has(row.id)) return
    const key = path + '/status/' + row.id
    statusFeedback.reset(row.id)
    toggling.add(row.id)
    try {
      const res = await submit({ id: row.id, status })
      if (!canUseRow(row)) return
      if (!successfulResponse(res)) {
        const code = res?.code === 0 ? res.data?.code : res?.code
        feedback.error(t(code === 403 ? 'error.forbidden' : 'feedback.statusFailed'), key)
        return
      }
      await loadData()
      const latest = tableData.value.find(item => item.id === row.id)
      if (!latest || !canUseRow(latest)) return
      if (latest.status !== status) {
        feedback.warning(t('feedback.statusChanged'), key)
        return
      }
      clearFeedback(key)
      statusFeedback.done(row.id, t('feedback.scopeSaved', { name: latest.name }))
    } catch (error) {
      // The interceptor reports transport errors. A local exception still needs feedback.
      if (canUseRow(row) && !error?.config && !error?.sessionExpiredHandled && error?.code !== 401) {
        feedback.error(t('feedback.connectionFailed'), key)
      }
    } finally {
      toggling.delete(row.id)
    }
  }

  function handleCronSelectionChange(val) {
    selectedRows.value = Array.isArray(val) && val.every(canDeleteRow) &&
      new Set(val.map(row => row.id)).size === val.length ? [...val] : []
  }

  onMounted(() => {
    if (!user.token) issue.value = 'expired'
    else if (!user.canAccess(path)) issue.value = 'denied'
    else loadData()
  })

  async function removeRows(rows, batch) {
    if (confirmingDelete || !rows.length || !rows.every(canDeleteRow)) return
    const frozen = Object.freeze(rows.map(row => row.id))
    if (new Set(frozen).size !== frozen.length) return
    const original = snapshot.value
    const selected = selectedRows.value
    const revision = deleteRevision
    const current = () => !disposed && original === snapshot.value && revision === deleteRevision &&
      sessionValid() && user.canAccess(path, true) === true
    const text = batch ? t('cronTask.confirmBatchDelete', { count: rows.length }) : t('cronTask.confirmDelete')
    confirmingDelete = true
    try {
      const action = await ElMessageBox.confirm(text, t('common.tip'), { type: 'warning' })
      if (action !== 'confirm') return
    } catch {
      return
    } finally {
      confirmingDelete = false
    }
    if (!current()) return
    if (!rows.every((row, i) => canDeleteRow(row) && row.id === frozen[i]) ||
        (batch && (selectedRows.value !== selected || selected.length !== rows.length || selected.some((row, i) => row !== rows[i])))) {
      feedback.warning(t('task.recordsChanged'))
      return
    }
    deleting.value = true
    try {
      const result = await (batch ? batchDeleteCronTask({ ids: frozen }) : deleteCronTask({ id: frozen[0] }))
      if (!current()) return
      if (isAccessIssue(recordReadIssue(result))) throw result
      if (isAccessIssue(recordReadIssue(result?.data))) throw result.data
      const receipt = readDeleteReceipt(result, frozen.length)
      if (!receipt) {
        feedback.warning(t('task.deleteUnconfirmed'))
      } else if (result.code === 0) {
        feedback.success(t('cronTask.deleteSuccess'))
      } else {
        feedback.warning(t('task.deleteSummary', receipt))
      }
    } catch (error) {
      if (!current()) return
      const reason = recordReadIssue(error)
      if (isAccessIssue(reason)) revokeSnapshot(reason)
      else feedback.warning(t('task.deleteUnconfirmed'))
    } finally {
      if (current()) await loadData()
      deleting.value = false
    }
  }
  const handleDelete = row => removeRows([row], false)
  const handleBatchDelete = () => removeRows([...selectedRows.value], true)

  return { statusFeedback, toggling, changePlanStatus, loading, table, tableData, selectedRows, snapshot, issue, issueText, labels, blocked, readOnly,
    pagination, loadData, handleSearch, canUseRow, canDelete, canDeleteRow, handleCronSelectionChange, handleDelete, handleBatchDelete, revokeSnapshot }
}
