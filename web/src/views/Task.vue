<template>
  <div class="task-page">
    <PageHeading ref="heading" :title="$t('navigation.taskManagement')" :description="$t('task.listDescription')">
      <div v-if="!listBlocked" class="page-actions">
        <el-button v-if="user.canAccess(taskCreationPaths.task)" type="primary" :disabled="listReadOnly" @click="goToCreateTask">
          <el-icon><Plus /></el-icon>{{ $t('task.newTask') }}
        </el-button>
      </div>
    </PageHeading>

    <!-- 数据表格 -->
    <el-card class="table-card" :style="{ '--select-label': JSON.stringify($t('task.selectAll')) }">
      <div v-if="!listBlocked" class="table-toolbar">
        <el-radio-group v-model="archiveView" @change="onArchiveViewChange">
          <el-radio-button :value="false">{{ labels.current }}</el-radio-button>
          <el-radio-button :value="true">{{ labels.archived }}</el-radio-button>
        </el-radio-group>
        <div class="refresh-actions">
          <time v-if="lastSuccess && !listIssue" class="last-read" :datetime="lastSuccess.toISOString()">
            {{ t('task.lastRead', { time: lastSuccess.toLocaleTimeString(locale, { hour12: false }) }) }}
          </time>
          <el-switch v-model="autoRefresh" :aria-label="$t('task.autoRefresh')" :active-text="$t('task.autoRefresh')" inactive-text=""
            @change="handleAutoRefreshChange" />
          <el-button v-if="listIssue" :loading="loading" @click="loadData">{{ t('readState.retry') }}</el-button>
        </div>
      </div>
      <template v-if="!listBlocked">
        <form class="record-filters" role="search" @submit.prevent="applyName">
          <el-input v-model="searchName" class="record-search" :aria-label="t('task.filterName')" clearable
            :placeholder="t('task.filterName')" @clear="applyName">
            <template #append>
              <el-button native-type="submit" :aria-label="t('common.search')" :icon="Search" />
            </template>
          </el-input>
          <el-select v-model="filterStatus" clearable :value-on-clear="''" :aria-label="t('task.status')"
            :placeholder="t('task.filterStatus')" @change="applyFilters">
            <el-option v-for="status in taskStatusFilters" :key="status" :label="taskStatusText(status, t)" :value="status" />
          </el-select>
          <el-select v-model="filterOrg" clearable filterable :value-on-clear="''" :aria-label="t('task.organization')"
            :placeholder="t('task.filterOrg')" :loading="loadingOrgs" @change="applyFilters"
            @visible-change="openOrganizations">
            <el-option v-for="org in organizations" :key="org.id" :label="org.name" :value="org.id" />
          </el-select>
          <el-select v-model="filterTags" multiple filterable :placeholder="t('task.filterByTags')" clearable
            :aria-label="t('task.filterByTags')" collapse-tags collapse-tags-tooltip @change="onTagsChange">
            <el-option v-for="tag in allTags" :key="tag" :label="tag" :value="tag" />
          </el-select>
          <el-button class="filter-reset" @click="resetFilters">{{ t('common.reset') }}</el-button>
        </form>
        <div v-if="filterNotice || tagsUnavailable || orgsUnavailable || namePending" class="filter-hints" role="status">
          <span v-if="filterNotice">{{ t(filterNotice) }}</span>
          <span v-if="orgsUnavailable">{{ t('task.orgUnavailable') }}</span>
          <span v-if="tagsUnavailable">{{ t('task.tagsUnavailable') }}</span>
          <span v-if="namePending">{{ t('task.namePending') }}</span>
        </div>
        <div v-if="user.isAdmin && selectedRows.length" class="selection-bar">
          <span aria-live="polite">{{ t('task.selectionCount', { count: selectedRows.length }) }}</span>
          <el-button size="small" :disabled="changingArchive || listReadOnly" @click="handleArchive(selectedRows)">
            {{ archiveView ? labels.restore : labels.archive }}
          </el-button>
          <el-button link @click="table?.clearSelection()">{{ t('task.deselect') }}</el-button>
        </div>
      </template>
      <el-alert v-if="listIssue" class="task-read-issue" :title="listIssueText"
        :type="lastSuccess ? 'warning' : 'error'" :closable="false" show-icon />
      <template v-if="!listIssue || tableData.length">
        <div v-if="loading && !tableData.length" class="list-loading" role="status">{{ t('common.loading') }}</div>
        <template v-else>
          <el-table ref="table" :data="tableData" row-key="id" v-loading="loading && tableData.length > 0" v-fit-table max-height="var(--list-height, 55dvh)"
            @selection-change="handleSelectionChange">
            <template #empty>
              <el-empty :image-size="76" :description="t(hasFilters ? 'task.noMatchingRows' : archiveView ? 'task.noArchived' : 'task.noRecords')">
                <el-button v-if="hasFilters" @click="resetFilters">{{ t('common.reset') }}</el-button>
              </el-empty>
            </template>
            <el-table-column v-if="user.isAdmin" type="selection" :selectable="selectableTask" width="42" class-name="row-check" />
            <el-table-column prop="name" :label="$t('task.taskName')" min-width="184" class-name="row-name">
              <template #default="{ row }">
                <button v-if="canViewDetail" class="record-name" type="button" @click="showDetail(row, $event, 'name')">
                  {{ row.name || row.id }}
                </button>
                <strong v-else>{{ row.name || row.id }}</strong>
                <el-tag v-if="row.isCron && row.cronRule" type="info" size="small" effect="plain">
                  {{ $t('task.cronTask') }}
                </el-tag>
                <div class="row-target" :title="row.target">{{ row.target }}</div>
              </template>
            </el-table-column>
            <el-table-column prop="status" :label="$t('task.status')" width="146" class-name="row-state">
              <template #default="{ row }">
                <el-tag class="task-status" :type="taskStatusType(row.status)" size="small">{{ getStatusText(row) }}</el-tag>
                <div class="record-progress" role="progressbar" :aria-label="t('task.progress')"
                  :aria-valuenow="progressValue(row)" :class="{ 'is-warning': !row.status || ['PARTIAL', 'FAILURE'].includes(row.status) }"
                  :style="{ '--progress': (progressValue(row) ?? 0) + '%' }">
                  {{ progressValue(row) == null ? '—' : progressValue(row) + '%' }}
                </div>
                <div v-if="row.subTaskCount > 1" class="sub-task-info">
                  {{ $t('task.subTask') }}: {{ row.subTaskDone }}/{{ row.subTaskCount }}
                </div>
              </template>
            </el-table-column>
            <el-table-column :label="$t('task.assessmentLabel')" min-width="128" class-name="row-assessment">
              <template #default="{ row }">
                <span class="assessment-label">{{ $t('task.assessmentLabel') }}</span>
                <AssessmentNote :task="row" />
              </template>
            </el-table-column>
            <el-table-column :label="$t('task.timestamps')" width="235" class-name="row-times">
              <template #default="{ row }">
                <div class="task-times">
                  <span>{{ $t('common.createTime') }}</span><time>{{ row.createTime || '—' }}</time>
                  <template v-if="row.startTime">
                    <span>{{ taskPresentation(locale).dispatch }}</span><time>{{ row.startTime }}</time>
                  </template>
                  <template v-if="row.endTime">
                    <span>{{ $t('task.endTime') }}</span><time>{{ row.endTime }}</time>
                  </template>
                </div>
              </template>
            </el-table-column>
            <el-table-column :label="t('common.operation')" width="176" class-name="task-row-actions">
              <template #default="{ row }">
                <button v-if="canViewDetail" class="row-link detail-link" type="button" @click="showDetail(row, $event, 'detail')">
                  {{ t('task.detail') }}
                </button>
                <button v-if="!listReadOnly && canEditTask(row, user)" class="row-link" type="button" @click="goToEditTask(row)">
                  {{ t('task.edit') }}
                </button>
                <button v-else-if="user.isAdmin" class="row-link" type="button" :disabled="!selectableTask(row) || changingArchive"
                  :title="canArchiveTask(row) ? '' : labels.archiveHint" @click="handleArchive([row])">
                  {{ row.archived ? labels.restore : labels.archive }}
                </button>
                <RowMenu v-slot="{ trigger }" :label="t('common.more')">
                  <el-dropdown-menu>
                    <el-dropdown-item @click="showLogs(row, trigger)">{{ t('task.logs') }}</el-dropdown-item>
                    <el-dropdown-item v-if="user.canAccess('/report')" @click="viewReport(row)">{{ t('task.report') }}</el-dropdown-item>
                    <template v-if="user.isAdmin && row.archived === false && row.status && !listReadOnly">
                      <el-dropdown-item v-if="row.status === 'CREATED'" divided :disabled="pendingChanges.has(row.id)" @click="handleStart(row)">{{ t('task.start') }}</el-dropdown-item>
                      <el-dropdown-item v-if="['STARTED', 'PENDING'].includes(row.status)" divided @click="handlePause(row)">{{ t('task.pause') }}</el-dropdown-item>
                      <el-dropdown-item v-if="row.status === 'PAUSED'" divided :disabled="pendingChanges.has(row.id)" @click="handleResume(row)">{{ t('task.resume') }}</el-dropdown-item>
                      <el-dropdown-item v-if="['STARTED', 'PAUSED', 'PENDING', 'CREATED'].includes(row.status)" @click="handleStop(row)">
                        <span class="stop-label">{{ t('task.stop') }}</span>
                      </el-dropdown-item>
                      <el-dropdown-item v-if="isTerminalTaskStatus(row.status)" divided @click="handleRetry(row)">{{ t('task.retry') }}</el-dropdown-item>
                    </template>
                  </el-dropdown-menu>
                </RowMenu>
              </template>
            </el-table-column>
          </el-table>
        </template>
      </template>
      <el-pagination v-if="lastSuccess" :current-page="pagination.page" :page-size="pagination.pageSize"
        :total="pagination.total" :page-sizes="taskPageSizes" layout="total, sizes, prev, pager, next"
        :pager-count="5" class="pagination" @size-change="changeSize" @current-change="changePage" />
    </el-card>

    <AppDrawer v-model="taskLogPanelVisible" class="task-log-panel-card" size="clamp(720px, 64vw, 1280px)"
      read-only destroy-on-close :show-close="false" @opened="logTitle?.focus({ preventScroll: true })"
      @closed="closeLogPanel">
      <template #header="{ titleId }">
        <div class="log-panel-header">
          <div :id="titleId" ref="logTitle" tabindex="-1" role="heading" aria-level="2" class="log-panel-title">
            <el-icon><Document /></el-icon>
            <span>{{ $t('task.taskLog') }} - {{ currentLogTask?.name }}</span>
            <el-tag :type="taskStatusType(currentLogTask?.status)" size="small">{{
              getStatusText(currentLogTask) }}</el-tag>
          </div>
          <el-button size="small" @click="taskLogPanelVisible = false">{{ $t('common.close') }}</el-button>
        </div>
      </template>
      <LogFilters v-model:keyword="logSearch" v-model:level="logLevelFilter" class="log-panel-actions"
        @submit="loadTaskLogs" @level-change="loadTaskLogs">
        <el-select v-model="logWorkerFilter" :aria-label="$t('task.filterWorker')"
          :placeholder="$t('task.allWorkers')" clearable @change="loadTaskLogs">
          <el-option :label="$t('task.allWorkers')" value="" />
          <el-option v-for="w in logWorkers" :key="w" :label="w" :value="w" />
        </el-select>
      </LogFilters>
      <el-progress v-if="currentLogTask && progressValue(currentLogTask) != null" :percentage="progressValue(currentLogTask)"
        :status="getLogProgressStatus(currentLogTask.status)"
        :stroke-width="8" style="margin-bottom: 10px" />
      <el-alert v-if="logError" type="error" :title="logError" :closable="false" />
      <LogViewer v-else class="log-container" :lines="taskLogs" :keyword="logSearch.trim()"
        :label="$t('task.taskLog')" :start-at-end="logPage === 1" :loading="logLoading" :empty-text="logEmpty">
        <template #status>{{ $t('task.totalLogs', { count: logTotal }) }}</template>
      </LogViewer>
      <el-pagination v-if="!logError && !logLoading && logTotal > logPageSize" class="log-panel-footer"
        size="small" :pager-count="5" :total="logTotal" :page-size="logPageSize"
        :current-page="logPage" layout="prev, pager, next" @current-change="changeLogPage" />
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { vFitTable } from '@/directives/fitTable'
import PageHeading from '@/components/common/PageHeading.vue'
import RowMenu from '@/components/common/RowMenu.vue'
import LogFilters from '@/components/logs/LogFilters.vue'
import LogViewer from '@/components/logs/LogViewer.vue'
import AssessmentNote from '@/components/AssessmentNote.vue'
import { ref, markRaw, computed, nextTick, onBeforeMount, onBeforeUnmount, onUnmounted, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { Document, Plus, Search } from '@element-plus/icons-vue'
import { getTaskList, retryTask, startTask, pauseTask, resumeTask, stopTask } from '@/api/task'
import { canArchiveTask, useTaskHistory } from './useTaskHistory'
import { useTaskLogPage } from './useTaskLogPage'
import { useUserStore } from '@/stores/user'
import { taskCreationPaths } from '@/config/taskNavigation'
import { useTaskListFilters } from './useTaskListFilters'
import { taskEditLocation, taskFilterScope, taskPageSizes } from '@/utils/taskListQuery'
import { matchesTaskFocus, passTaskFocus, takeTaskFocus, taskFocusOrigin } from '@/utils/taskRecordFocus'
import { sameTaskState, canEditTask, isTerminalTaskStatus, isSuccessLikeTaskStatus, taskForDisplay, taskStatusFilters, taskStatusText, taskStatusType } from '@/utils/taskStatus'
import { isAccessIssue, recordReadIssue, taskReadMessage } from '@/utils/taskRead'
import { successfulResponse } from '@/composables/useReadState'
import { useRecordOrganizations } from '@/composables/useRecordOrganizations'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { progressValue, taskPresentation } from '@/utils/taskPresentation'

const router = useRouter()
const user = useUserStore()
const canViewDetail = computed(() => user.canAccess('/task/detail'))
const route = useRoute()
const { labels, changingArchive, changeArchive, showRetryResult, pendingChanges, submitOnce } = useTaskHistory()
let disposed = false
const { t, locale } = useI18n()
// 首次渲染直接显示加载占位，避免先挂载空表、销毁后再挂载整表。
const loading = ref(user.canAccess('/task'))
const taskLogPanelVisible = ref(false)
const logTitle = ref(null)
let logTrigger
const table = ref(null)
const tableData = ref([])
const { enabledOrgs: organizations, loadingOrgs, orgsUnavailable, loadOrganizations, resetOrganizations } = useRecordOrganizations()
const allTags = ref([]) // 所有标签列表
const tagsUnavailable = ref(false)
const listIssue = ref(user.canAccess('/task') ? '' : 'denied')
const listBlocked = computed(() => isAccessIssue(listIssue.value))
const lastSuccess = ref(null)
const listReadOnly = computed(() => loading.value || !!listIssue.value || !lastSuccess.value)
const listIssueText = computed(() => {
  if (listBlocked.value) return taskReadMessage(listIssue.value, t)
  const timeout = listIssue.value === 'timeout'
  if (!lastSuccess.value) return t(timeout ? 'task.listLoadTimeout' : 'task.listLoadFailed')
  const time = lastSuccess.value.toLocaleString(locale.value, { hour12: false })
  return t(timeout ? 'task.refreshTimeout' : 'task.listStale', { time })
})
const selectableTask = row => user.isAdmin && !listReadOnly.value && row.archived === archiveView.value && canArchiveTask(row)
let lastQuery = ''
let listRequest = 0
let activeListRead
function cancelListRead() {
  ++listRequest
  activeListRead?.abort()
  activeListRead = undefined
}
const {
  pagination, archiveView, searchName, filterStatus, filterOrg, filterTags, filterNotice, namePending, hasFilters,
  params: listParams, listQuery, applyName, applyFilters, resetFilters, changePage, changeSize, forgetFilters, syncLocation
} = useTaskListFilters(user, listBlocked, loadData)
const onTagsChange = applyFilters
const heading = ref(null)
const returning = takeTaskFocus(user, router.currentRoute?.value)
let leaving = null

// 只在返回后的第一次读完时复位焦点。等待期间用户已移到其他控件时不抢焦点。
if (returning) watch(loading, async () => {
  // Element Plus 在挂载列后才绘制行，等到当前帧的表格布局完成。
  await new Promise(resolve => { requestAnimationFrame(resolve) })
  if (disposed || loading.value || listBlocked.value || document.activeElement !== document.body ||
      !matchesTaskFocus(returning, user, listQuery.value)) return
  const index = tableData.value.findIndex(row => row.id === returning.id)
  const selector = returning.control === 'name' ? '.record-name' : '.detail-link'
  const button = table.value?.$el.querySelectorAll(selector)[index]
  if (button) return button.focus()
  const title = heading.value?.$el.querySelector('h1')
  if (title) {
    title.tabIndex = -1
    title.focus()
  }
}, { flush: 'post', once: true })

onBeforeUnmount(() => {
  if (!listBlocked.value) passTaskFocus(leaving, user, router.currentRoute?.value, '/task/detail')
})

const selectedRows = ref([])
const autoRefresh = ref(true)
const currentLogTaskId = ref('')
const currentLogTask = ref(null)
const {
  taskLogs, logLoading, logLevelFilter, logWorkerFilter, logSearch, logError, logEmpty,
  logPage, logPageSize, logTotal, changeLogPage, loadTaskLogs, resetLogs
} = useTaskLogPage(currentLogTaskId)
let refreshTimer = null

let createdTimer

// Keep only names already seen in this panel. A filter can hide every row of
// another worker, so deriving the options from the current page loses choices.
const seenLogWorkers = ref(new Set())
watch([currentLogTaskId, logError], ([, error], [previousId]) => {
  if (error || currentLogTaskId.value !== previousId) seenLogWorkers.value.clear()
}, { flush: 'sync' })
watch(taskLogs, rows => {
  for (const row of rows) {
    if (typeof row.workerName === 'string' && row.workerName) seenLogWorkers.value.add(row.workerName)
  }
}, { flush: 'sync' })
const logWorkers = computed(() => [...seenLogWorkers.value].sort())

onBeforeMount(() => {
  if (listBlocked.value) return
  syncLocation()
  loadData()
  if (filterOrg.value) openOrganizations(true)
  if (autoRefresh.value) startAutoRefresh()
  // 从新建任务页跳转回来时，Worker 拉取任务需要短暂时间，
  // 立即刷新只能看到 PENDING（等待执行）状态，延迟再刷新一次让状态更新为执行中
  if (route.query.created) {
    createdTimer = setTimeout(() => loadData(), 2000)
  }
})

onUnmounted(() => {
  disposed = true
  cancelListRead()
  clearTimeout(createdTimer)
  stopAutoRefresh()
})

function handleAutoRefreshChange(val) { val ? startAutoRefresh() : stopAutoRefresh() }
function startAutoRefresh() { stopAutoRefresh(); refreshTimer = setInterval(() => loadData(), 30000) }
function stopAutoRefresh() { if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null } }

function onArchiveViewChange() {
  return applyFilters()
}

function clearListSnapshot() {
  lastQuery = ''
  lastSuccess.value = null
  tableData.value = []
  tagsUnavailable.value = false
  allTags.value = []
  selectedRows.value = []
  pagination.total = 0
  closeLogPanel()
}

function clearPrivateState() {
  clearTimeout(createdTimer)
  clearListSnapshot()
  resetOrganizations()
  forgetFilters()
}

watch([() => user.token, () => taskFilterScope(user), () => user.canAccess('/task')], () => {
  cancelListRead()
  clearPrivateState()
  loading.value = false
  listIssue.value = !user.token ? 'expired' : user.canAccess('/task') ? '' : 'denied'
  if (listBlocked.value) stopAutoRefresh()
  else {
    syncLocation()
    if (autoRefresh.value) startAutoRefresh()
    loadData()
  }
}, { flush: 'sync' })

async function loadData() {
  if (disposed || listBlocked.value) return
  cancelListRead()
  const seq = listRequest
  const controller = new AbortController()
  activeListRead = controller
  const timeout = setTimeout(() => controller.abort(), 15000)
  loading.value = true
  try {
    const params = listParams.value
    const query = JSON.stringify(params)
    if (query !== lastQuery) {
      clearListSnapshot()
      listIssue.value = ''
    }
    const res = await getTaskList(params, controller.signal)
    if (seq !== listRequest) return
    if (controller.signal.aborted) throw new Error('Timed out')
    if (!successfulResponse(res)) throw res?.code === 0 ? res.data : res
    const offset = (params.page - 1) * params.pageSize
    if (!Array.isArray(res.list) || !res.list.every(item => typeof item?.id === 'string' && item.id.trim() &&
        (typeof item.archived !== 'boolean' || item.archived === params.archived)) ||
      new Set(res.list.map(row => row.id)).size !== res.list.length ||
      !Number.isSafeInteger(res.total) || res.total < 0 || res.list.length > params.pageSize ||
      (res.list.length ? offset + res.list.length > res.total : res.total > offset)) throw new Error('Invalid task list')
    if (params.page > 1 && !res.list.length) {
      return changePage(Math.max(1, Math.ceil(res.total / pagination.pageSize)))
    }
    listIssue.value = ''
    lastQuery = query
    lastSuccess.value = new Date()
    const selected = new Map(selectedRows.value.map(row => [row.id, row.status]))
    // 只读行随每次读取整批替换。选择与变更确认单独维护，避免为深层摘要创建响应式代理。
    tableData.value = res.list.map(item => markRaw(taskForDisplay(item)))
    pagination.total = res.total
    tagsUnavailable.value = !Array.isArray(res.availableTags) || !res.availableTags.every(tag => typeof tag === 'string' && tag.trim())
    const choices = tagsUnavailable.value ? allTags.value : res.availableTags
    allTags.value = [...new Set([...choices, ...filterTags.value])]
    if (selected.size) {
      await nextTick()
      if (seq !== listRequest) return
      for (const row of tableData.value) {
        if (selected.get(row.id) === row.status && row.archived === archiveView.value && canArchiveTask(row)) {
          table.value?.toggleRowSelection(row, true, true)
        }
      }
    }
  } catch (error) {
    if (seq !== listRequest) return
    const issue = controller.signal.aborted ? 'timeout' : recordReadIssue(error)
    // 列表接口的 404 不能当成某条记录已删除，也不能悄悄改用默认查询。
    listIssue.value = issue === 'missing' ? 'failed' : issue
    table.value?.clearSelection()
    selectedRows.value = []
    if (listBlocked.value) {
      clearPrivateState()
      stopAutoRefresh()
    }
  } finally {
    clearTimeout(timeout)
    if (seq === listRequest) {
      activeListRead = undefined
      loading.value = false
    }
  }
}

watch(filterOrg, id => { if (id) openOrganizations(true) })

function openOrganizations(visible) {
  if (!visible || listBlocked.value || loadingOrgs.value || organizations.value.length) return
  return loadOrganizations()
}

usePageRefresh(async () => {
  if (listBlocked.value) return
  const logTaskId = currentLogTaskId.value
  const reloadOrgs = filterOrg.value || organizations.value.length || loadingOrgs.value || orgsUnavailable.value
  await Promise.all([loadData(), reloadOrgs && loadOrganizations()])
  if (!disposed && logTaskId && currentLogTaskId.value === logTaskId) await refreshLogs()
})

function getLogProgressStatus(status) {
  if (!status || status === 'PARTIAL') return 'warning'
  if (isSuccessLikeTaskStatus(status)) return 'success'
  return status === 'FAILURE' ? 'exception' : ''
}

function getStatusText(row) {
  return taskStatusText(row?.status, t)
}

function goToCreateTask() {
  if (listReadOnly.value || !user.canAccess(taskCreationPaths.task)) return
  router.push({ path: taskCreationPaths.task, query: listQuery.value })
}

function goToEditTask(row) {
  if (listReadOnly.value || !canEditTask(row, user)) return
  router.push(taskEditLocation(row.id, listQuery.value))
}

function showDetail(row, event, control) {
  leaving = event?.detail === 0 ? taskFocusOrigin(user, listQuery.value, row.id, control) : null
  router.push({ path: '/task/detail', query: { id: row.id, from: 'records', ...listQuery.value } })
}

function handleSelectionChange(rows) { selectedRows.value = rows }

function handleArchive(rows) {
  const view = archiveView.value
  const snapshot = lastSuccess.value
  const current = () => user.isAdmin && !disposed && !listReadOnly.value && lastSuccess.value === snapshot && archiveView.value === view &&
    rows.every(row => tableData.value.some(item =>
      canArchiveTask(item) && item.id === row.id && item.status === row.status && item.archived === view))
  if (!current()) return
  return changeArchive(rows, current, loadData)
}

async function handleRetry(row) {
  if (!await confirmTaskChange(row, 'task.confirmRetry')) return
  const res = await retryTask({ id: row.id })
  if (!disposed) return showRetryResult(res)
}

// 弹窗在页面变更或刷新期间可能仍打开。仅当前快照中的原记录可以继续提交。
function canStillChange(row) {
  return user.isAdmin && !disposed && !listReadOnly.value && !!row?.status && row.archived === false &&
    !archiveView.value && tableData.value.includes(row)
}

function submitChange(row, expectedStatus, send, confirmed) {
  if (!canStillChange(row) || row.status !== expectedStatus) return
  const session = user.loginRevision
  const current = () => !disposed && user.isAdmin && session === user.loginRevision &&
    !listBlocked.value && tableData.value.some(item => item.id === row.id)
  return submitOnce(row.id, send, current, confirmed)
}

function handleStart(row) {
  return submitChange(row, 'CREATED', startTask, async () => {
    feedback.success(t('task.taskStarted'))
    const refresh = loadData()
    // 延迟再刷新一次，等待 Worker 拉取任务后状态更新
    setTimeout(() => loadData(), 2000)
    await refresh
  })
}

async function confirmTaskChange(row, label) {
  if (!canStillChange(row)) return false
  const session = user.loginRevision
  const query = lastQuery
  try {
    await ElMessageBox.confirm(t(label), t('common.tip'), { type: 'warning' })
  } catch { return false }
  if (disposed || session !== user.loginRevision) return false
  const current = tableData.value.find(item => item.id === row.id)
  // Retry creates a new record. A replacement snapshot needs a fresh confirmation.
  if (lastQuery === query && canStillChange(current) && sameTaskState(row, current) &&
      (label !== 'task.confirmRetry' || current === row)) return true
  feedback.warning(t('task.interruptionSkipped'))
  return false
}

async function handlePause(row) {
  if (!await confirmTaskChange(row, 'task.confirmPause')) return
  const res = await pauseTask({ id: row.id })
  if (res.code === 0) {
    feedback.success(t('task.taskPaused'))
    loadData()
  } else {
    feedback.error(res.msg || t('common.operationFailed'))
  }
}

function handleResume(row) {
  return submitChange(row, 'PAUSED', resumeTask, () => {
    feedback.success(t('task.taskResumed'))
    return loadData()
  })
}

async function handleStop(row) {
  if (!await confirmTaskChange(row, 'task.confirmStop')) return
  const res = await stopTask({ id: row.id })
  if (res.code === 0) {
    feedback.success(t('task.taskStopped'))
    loadData()
  } else {
    feedback.error(res.msg || t('common.operationFailed'))
  }
}

function viewReport(row) {
  router.push({ path: '/report', query: { taskId: row.id, from: 'records', ...listQuery.value } })
}

async function showLogs(row, trigger) {
  logTrigger = trigger
  currentLogTaskId.value = row.taskId
  currentLogTask.value = { ...row }
  resetLogs()
  taskLogPanelVisible.value = true
  await refreshLogs()
}

async function refreshLogs() {
  const task = tableData.value.find(t => t.id === currentLogTask.value?.id && t.taskId === currentLogTaskId.value)
  if (task) currentLogTask.value = { ...task }
  await loadTaskLogs()
}

function closeLogPanel() {
  const trigger = logTrigger
  logTrigger = null
  taskLogPanelVisible.value = false
  currentLogTaskId.value = ''
  currentLogTask.value = null
  resetLogs()
  if (trigger) nextTick(() => {
    if (!taskLogPanelVisible.value && trigger.isConnected) trigger.focus({ preventScroll: true })
  })
}
</script>

<style lang="scss" scoped>
.task-page {

  .page-actions,
  .table-toolbar,
  .selection-bar,
  .filter-hints,
  .refresh-actions {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
    min-width: 0;

    .el-button {
      margin-left: 0;
    }
  }

  .table-card { container: task-list / inline-size; }
  .list-loading {
    height: clamp(260px, 55dvh, 520px);
    color: var(--ui-muted);
    font-size: 13px;
    line-height: 40px;
    background: repeating-linear-gradient(var(--ui-soft) 0 30px, transparent 30px 54px) 0 40px / 100% 100% no-repeat;
  }
  .record-name {
    appearance: none;
    background: none;
    border: none;
    padding: 0;
    color: var(--ui-text);
    font: inherit;
    font-weight: 550;
    text-align: start;
    overflow-wrap: anywhere;
    cursor: pointer;
    &:hover, &:focus-visible { color: var(--el-color-primary); text-decoration: underline; }
    &:focus-visible { outline-offset: -1px; }
  }
  .record-filters {
    display: grid;
    grid-template-columns: minmax(200px, 1.6fr) repeat(3, minmax(140px, 1fr)) auto;
    gap: 10px;
    margin-bottom: var(--ui-gap);
    > * { min-width: 0; }
    :deep(.el-input-group__append) { padding-inline: 14px; color: var(--ui-text); }
    :deep(.el-input-group__append .el-button) { margin-inline: -14px; padding-inline: 14px; }
  }
  .filter-hints {
    margin: -6px 0 12px;
    font-size: 13px;
    color: var(--ui-muted);
  }
  .selection-bar {
    background: var(--el-color-primary-light-9);
    padding: 8px 12px;
    border-radius: var(--el-border-radius-base);
    margin-bottom: 8px;
    font-size: 13px;
    :last-child { margin-left: auto; }
  }
  @container task-list (max-width: 810px) {
    .record-filters {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      .record-search { grid-column: span 2; }
      .filter-reset { grid-row: 1; grid-column: 3; }
    }
  }
  @container task-list (max-width: 570px) {
    .record-filters {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 8px;
      .filter-reset { grid-row: auto; grid-column: auto; }
    }
  }
  .task-read-issue { margin-bottom: var(--ui-gap); }
  .last-read { color: var(--ui-muted); font-size: 12px; font-variant-numeric: tabular-nums; }
  .assessment-label { display: none; }
  :deep(.row-assessment .assessment-note) { margin: 0; font-size: 13px; color: var(--ui-text); }
  .row-target {
    font-size: 13px;
    color: var(--ui-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .record-name:focus-visible ~ .row-target { white-space: normal; overflow-wrap: anywhere; }
  .task-times {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 0 12px;
    font-size: 13px;
    line-height: 1.7;
    font-variant-numeric: tabular-nums;
    span { color: var(--ui-muted); }
  }
  .record-progress {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--ui-text);
    margin-top: 6px;
    font-size: 13px;
    line-height: 1.2;
    &::before {
      content: '';
      flex: 1;
      height: 5px;
      min-width: 24px;
      border-radius: 4px;
      background: linear-gradient(to right, var(--bar, var(--ui-ink)) var(--progress), var(--el-fill-color-darker) var(--progress));
    }
    &.is-warning { --bar: var(--el-color-warning); }
  }
  .task-status {
    max-width: 100%;
    height: auto;
    padding-block: 4px;
    :deep(.el-tag__content) { white-space: normal; line-height: 1.4; }
    --el-tag-border-color: transparent;
    --el-tag-text-color: color-mix(in srgb, var(--el-tag-hover-color), var(--ui-text) 35%);

    &.el-tag--success { --el-tag-hover-color: #109766; }
  }

  .table-toolbar { margin-bottom: 14px; }

  .refresh-actions {
    gap: 16px;
    margin-left: auto;

    :deep(.el-switch__label) {
      font-weight: 400;
      color: var(--ui-muted);
    }
  }

  :deep(.task-row-actions .cell) {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 12px;

    .row-link {
      background: none;
      border: none;
      padding: 0;
      font: inherit;
      font-size: 13px;
      line-height: 1.6;
      color: var(--ui-text);
      cursor: pointer;
      &.detail-link { color: var(--ui-ink); }
      &:enabled:hover, &:focus-visible { text-decoration: underline; }
      &:disabled { opacity: .5; cursor: not-allowed; }
    }
  }

  // 窄屏复用表格中的选择框，避免切换分辨率时丢失选择。
  @container task-list (max-width: 938px) {
    .last-read { font-size: 12px; }
    .assessment-label { display: block; font-size: 12px; color: var(--ui-muted); }
    :deep(.el-table), :deep(.el-table .el-scrollbar__wrap) { max-height: none !important; }
    :deep(.el-table .el-scrollbar__view),
    :deep(.el-table__body), :deep(.el-table__header),
    :deep(.el-table__empty-block) { width: 100% !important; }
    :deep(.el-table colgroup), :deep(.el-table__header th:not(.row-check)) { display: none; }
    :deep(.el-table__header .row-check .cell) {
      display: flex;
      align-items: center;
      gap: 8px;
      &::after { content: var(--select-label); }
    }
    :deep(.el-table__body), :deep(.el-table__body tbody) { display: block; }
    :deep(.el-table__row) {
      display: grid;
      grid-template-columns: auto minmax(0, 1fr);
      gap: 10px;
      align-items: baseline;
      padding: 16px 12px;
      border-bottom: 1px solid var(--ui-border);
    }
    :deep(.el-table .el-table__row td.el-table__cell) {
      display: block;
      grid-column: 1 / -1;
      border: none;
      min-width: 0;
      padding: 0;
      .cell { padding: 0; overflow-wrap: anywhere; }
      &.row-check { grid-column: 1; }
      &.row-name { grid-column: 2; }
    }
    .task-times { grid-template-columns: auto auto; justify-content: space-between; gap: 0 6px; font-size: 12px; }
    .task-status { float: left; margin-right: 14px; }
    .task-status + .record-progress { margin-top: 3px; }
  }

  @container task-list (min-width: 650px) and (max-width: 938px) {
    :deep(.el-table__row) {
      grid-template-columns: auto minmax(0, 1fr) 240px;
      align-items: center;
      column-gap: 16px;
    }
    :deep(.el-table .el-table__row td.el-table__cell) {
      &.row-check { grid-area: 1 / 1; }
      &.row-name { grid-area: 1 / 2; }
      &.row-state { grid-area: 1 / 3; }
      &.row-times { grid-area: 2 / 2; }
      &.row-assessment { grid-area: 2 / 3; }
      &.task-row-actions { grid-area: 3 / 2 / 4 / 4; }
    }
    .task-times { justify-content: start; column-gap: 14px; }
  }

  .pagination {
    margin-top: var(--ui-gap);
    justify-content: flex-end;
  }

  @media (max-width: 767px) {
    :deep(.page-label p) { display: none; }
    .last-read { flex-basis: 100%; order: 1; }
    .refresh-actions { flex-basis: 100%; justify-content: space-between; gap: 8px; }
    .pagination { justify-content: center; }
  }

  @media (max-width: 380px) {
    .refresh-actions .el-switch { flex: 1 1 120px; min-width: 0; height: auto; }
    .refresh-actions :deep(.el-switch__label) { height: auto; line-height: 1.4; white-space: normal; }
  }

  .sub-task-info {
    font-size: 11px;
    color: var(--el-text-color-secondary);
    margin-top: 2px;
  }

}
.stop-label { color: var(--el-color-danger); }

.task-page :deep(.task-log-panel-card .el-drawer__body) {
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  > :not(.log-container) { flex: none; }
}

.log-panel-header {
  display: flex;
  width: 100%;
  min-width: 0;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  .el-button { flex: none; }
}

.log-panel-title {
  display: flex;
  min-width: 0;
  max-height: 18dvh;
  overflow-y: auto;
  flex-wrap: wrap;
  overflow-wrap: anywhere;
  align-items: center;
  gap: 8px;
  font-size: 15px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.log-panel-actions {
  margin-bottom: 10px;
}

.log-container {
  flex: 1;
  min-height: 120px;
}

.log-panel-footer {
  justify-content: flex-end;
  flex-wrap: wrap;
  margin-top: 10px;
}

</style>
