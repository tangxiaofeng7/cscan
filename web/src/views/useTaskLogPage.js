import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getTaskLogs } from '@/api/task'

// 列表面板和详情按相同条件查询已保存的日志。第 1 页是最新一批。
export function useTaskLogPage(logTaskId) {
  const { t, locale } = useI18n()
  const english = computed(() => locale.value.startsWith('en'))
  const logPageSize = 500
  const logPage = ref(1)
  const logTotal = ref(0)
  const taskLogs = ref([])
  const logLoading = ref(false)
  const logSearch = ref('')
  const logLevelFilter = ref('all')
  const logWorkerFilter = ref('')
  const level = computed(() => logLevelFilter.value === 'all_debug' ? 'all' : logLevelFilter.value)
  const errorCode = ref(null)
  let request = 0
  let searchTimer

  const logError = computed(() => {
    switch (errorCode.value) {
      case null: return ''
      case 'missing': return english.value ? 'No log identifier for this task.' : '当前任务缺少日志标识。'
      case 503: return english.value ? 'Log reader unavailable.' : '日志读取服务未就绪。'
      case 403: return english.value ? 'No permission to view these logs.' : '无权查看此任务的日志。'
      case 404: return t('task.taskNotFound')
      default: return english.value ? 'Could not load logs. Please retry.' : '日志读取失败，请重试。'
    }
  })
  const logEmpty = computed(() => logSearch.value.trim() || logWorkerFilter.value || level.value !== 'all'
    ? (english.value ? 'No matching logs.' : '没有匹配的日志。')
    : t('task.noLogs'))

  function resetLogs() {
    ++request
    clearTimeout(searchTimer)
    taskLogs.value = []
    logTotal.value = 0
    logLoading.value = false
    errorCode.value = null
  }

  async function loadTaskLogs() {
    clearTimeout(searchTimer)
    const taskId = logTaskId.value
    if (!taskId) {
      resetLogs()
      errorCode.value = 'missing'
      return
    }
    const seq = ++request
    const current = () => seq === request && taskId === logTaskId.value
    logLoading.value = true
    errorCode.value = null
    try {
      const res = await getTaskLogs({
        taskId, page: logPage.value, limit: logPageSize, search: logSearch.value.trim(),
        level: level.value, worker: logWorkerFilter.value, includeDebug: logLevelFilter.value === 'all_debug'
      })
      if (!current()) return
      if (res.code !== 0 || !Array.isArray(res.list)) {
        errorCode.value = res.code || 500
        return
      }
      logTotal.value = res.total ?? res.list.length
      taskLogs.value = res.list
    } catch (error) {
      if (current()) errorCode.value = error?.response?.status || 500
    } finally {
      if (current()) {
        logLoading.value = false
        if (errorCode.value) {
          taskLogs.value = []
          logTotal.value = 0
        }
      }
    }
  }

  function changeLogPage(page) {
    logPage.value = page
    taskLogs.value = []
    loadTaskLogs()
  }

  watch([logSearch, logLevelFilter, logWorkerFilter], () => {
    resetLogs()
    logPage.value = 1
    if (logTaskId.value) {
      logLoading.value = true
      searchTimer = setTimeout(loadTaskLogs, 300)
    }
  }, { flush: 'sync' })
  watch(logTaskId, () => {
    logSearch.value = ''
    logLevelFilter.value = 'all'
    logWorkerFilter.value = ''
    logPage.value = 1
    resetLogs()
  }, { flush: 'sync' })
  onUnmounted(resetLogs)

  return {
    logPageSize, logPage, logTotal, taskLogs, logLoading, logSearch, logLevelFilter,
    logWorkerFilter, logError, logEmpty, loadTaskLogs, changeLogPage, resetLogs
  }
}
