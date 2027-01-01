import { computed, onScopeDispose, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { archiveTasks, restoreTasks } from '@/api/task'
import { useUserStore } from '@/stores/user'
import { isTerminalTaskStatus, recordedTaskStatus } from '@/utils/taskStatus'
import { successfulResponse } from '@/composables/useReadState'

export function canArchiveTask(row) {
  return !!row?.id && isTerminalTaskStatus(recordedTaskStatus(row)) &&
    (row.archived === true || (row.archived === false && row.archivable === true))
}

// 部分写入的数量目前只存在于 409 文案中。仅接受与本批操作一致的固定格式。
function partialArchiveMessage(receipt, restore, total, locale) {
  if (receipt?.code !== 409 || typeof receipt.msg !== 'string') return ''
  const match = /^仅确认(归档|恢复) (0|[1-9]\d*)\/([1-9]\d*) 条任务(，请刷新核对剩余记录)?$/.exec(receipt.msg)
  if (!match || match[1] !== (restore ? '恢复' : '归档') || Number(match[3]) !== total || Number(match[2]) >= total) return ''
  if (locale.startsWith('en')) {
    return `Only ${match[2]} of ${total} tasks were ${restore ? 'restored' : 'archived'}. Refresh to check the remaining records.`
  }
  return `仅确认${match[1]} ${match[2]}/${total} 条任务${match[4] || ''}`
}

export function useTaskHistory() {
  const { locale, t } = useI18n()
  const router = useRouter()
  const user = useUserStore()
  const changingArchive = ref(false)
  // 旧会话和旧详情的确认及回执不能影响新页面，也不能释放新操作的锁。
  let archiveRevision = 0
  function invalidateArchive() {
    archiveRevision++
    changingArchive.value = false
  }
  watch([
    () => user.token, () => user.loginRevision, () => user.loginSessionId, () => user.userId,
    () => user.role, () => user.isAdmin, () => router.currentRoute?.value?.path, () => router.currentRoute?.value?.query?.id
  ], invalidateArchive, { flush: 'sync' })
  onScopeDispose(invalidateArchive)

  const pendingChanges = ref(new Set())
  const labels = computed(() => locale.value.startsWith('en') ? {
    current: 'Current', archived: 'Archived', archive: 'Archive', restore: 'Restore',
    archiveHint: 'A verified end state and archive eligibility are required.',
    confirmArchive: n => `Archive ${n} task(s)? Assets, findings, logs and reports will be kept. You can restore the tasks from Archived.`,
    confirmRestore: n => `Return ${n} task(s) to the task list? This will not start them.`,
    archivedOK: 'Tasks archived', restoredOK: 'Tasks restored to the list',
    unconfirmed: 'Could not confirm the change. Check both task lists.',
    retrySubmitted: 'New task created. Start requested.',
    retryUnconfirmed: 'New task created. Start not confirmed. Check the new task details.'
  } : {
    current: '当前', archived: '已归档', archive: '归档', restore: '恢复',
    archiveHint: '需确认任务已结束且允许归档或恢复',
    confirmArchive: n => `归档选中的 ${n} 条任务？资产、漏洞、日志和报告将保留，可在“已归档”中恢复任务。`,
    confirmRestore: n => `将选中的 ${n} 条任务恢复到任务列表？恢复不会启动任务。`,
    archivedOK: '任务已归档', restoredOK: '已恢复到任务列表',
    unconfirmed: '操作结果未确认，请核对任务列表和已归档列表。',
    retrySubmitted: '新任务已创建，已提交启动请求',
    retryUnconfirmed: '新任务已创建，启动结果未确认，请查看新任务详情。'
  })

  // 在确认前固定这一次的范围，避免自动刷新或切换记录后改动其他任务。
  async function changeArchive(rows, stillCurrent, reload) {
    if (changingArchive.value || !rows.length || !rows.every(canArchiveTask)) return
    const revision = archiveRevision
    const attached = () => revision === archiveRevision && user.isCurrentLogin?.() !== false
    if (!attached()) return
    const restore = !!rows[0].archived
    if (rows.some(row => !!row.archived !== restore)) return
    const ids = rows.map(row => row.id)
    const text = labels.value
    const action = restore ? text.restore : text.archive
    const question = restore ? text.confirmRestore : text.confirmArchive
    changingArchive.value = true
    try {
      const confirmed = await ElMessageBox.confirm(question(ids.length), action, {
        confirmButtonText: action, type: 'info'
      }).then(() => true, () => false)
      if (!confirmed || !attached()) return
      if (!stillCurrent()) {
        feedback.warning(t('task.recordsChanged'))
        return
      }
      let result
      try {
        result = await (restore ? restoreTasks : archiveTasks)(ids)
      } catch (error) {
        if (error?.sessionExpiredHandled) return
        // HTTP 拒绝优先于响应正文，其他中断可能已部分写入。
        if (error?.response?.status === 403) result = { code: 403 }
      }
      if (!attached() || !stillCurrent()) return
      // 接口返回 BaseResp。若外层另包一层成功回执，还需核实内层状态。
      const receipt = result?.code === 0 && result.data !== undefined ? result.data : result
      if (successfulResponse(result) && receipt?.code === 0) {
        feedback.success(restore ? text.restoredOK : text.archivedOK)
      } else if (receipt?.code === 403) {
        feedback.error(t('error.forbidden'))
      } else {
        const partial = partialArchiveMessage(receipt, restore, ids.length, locale.value)
        if (partial) feedback.error(partial)
        else feedback.warning(text.unconfirmed)
      }
      await reload()
    } finally {
      if (revision === archiveRevision) changingArchive.value = false
    }
  }

  function showRetryResult(res) {
    if (!res.id) {
      feedback.error(res.msg || labels.value.unconfirmed)
      return
    }
    if (res.code === 0) feedback.success(labels.value.retrySubmitted)
    else feedback.warning(labels.value.retryUnconfirmed)
    return router.push({ path: '/task/detail', query: { id: res.id } })
  }

  // 列表刷新会替换整行，按记录编号阻止同一页面再次提交。
  async function submitOnce(id, send, current, confirmed) {
    if (!id || pendingChanges.value.has(id)) return
    pendingChanges.value.add(id)
    try {
      let result
      try {
        result = await send({ id })
      } catch {
        // 网络或认证错误已经由请求拦截器处理。
        return
      }
      if (!current()) return
      if (!successfulResponse(result)) {
        const code = result?.code === 0 ? result.data?.code : result?.code
        if (Number.isInteger(code) && code >= 500 && code < 600) {
          feedback.warning(t('task.submissionUnconfirmed'))
        } else {
          feedback.error(t('common.operationFailed'))
        }
        return
      }
      await confirmed()
    } finally {
      pendingChanges.value.delete(id)
    }
  }

  return { labels, changingArchive, changeArchive, showRetryResult, pendingChanges, submitOnce }
}
