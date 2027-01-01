<template>
  <div class="task-detail-page">
    <!-- 顶部工具栏 -->
    <div class="detail-toolbar">
      <el-button ref="backButton" @click="goBack">
        <el-icon><ArrowLeft /></el-icon>
        <span>{{ $t('common.back') }}</span>
      </el-button>
      <div class="toolbar-title">
        <h1 class="title-text">{{ $t('task.taskDetail') }}</h1>
        <el-tag v-if="task.id" role="status" :type="taskStatusType(task.status)" effect="dark">
          {{ getStatusText(task) }}
        </el-tag>
        <el-tag v-if="task.archived" type="info">{{ labels.archived }}</el-tag>
        <el-tag v-if="task.id && detailFailed" type="warning">{{ $t('task.detailReadOnly') }}</el-tag>
      </div>
      <div class="toolbar-actions" v-if="task.id">
        <template v-if="task.archived === false && task.status">
          <template v-if="user.isAdmin">
            <el-button v-if="task.status === 'CREATED'" type="success" size="small" :disabled="detailFailed || pendingChanges.has(task.id)" @click="handleStart">
              {{ $t('task.start') }}
            </el-button>
            <el-button v-if="['STARTED', 'PENDING'].includes(task.status)" type="warning" size="small" :disabled="detailFailed" @click="handlePause">
              {{ $t('task.pause') }}
            </el-button>
            <el-button v-if="task.status === 'PAUSED'" type="success" size="small" :disabled="detailFailed || pendingChanges.has(task.id)" @click="handleResume">
              {{ $t('task.resume') }}
            </el-button>
            <el-button
              v-if="['STARTED', 'PAUSED', 'PENDING', 'CREATED'].includes(task.status)"
              type="danger"
              size="small"
              :disabled="detailFailed"
              @click="handleStop"
            >
              {{ $t('task.stop') }}
            </el-button>
            <el-button v-if="isTerminalTaskStatus(task.status)" type="warning" size="small" :disabled="detailFailed" @click="handleRetry">
              {{ $t('task.retry') }}
            </el-button>
          </template>
          <el-button v-if="canEditTask(task, user)" size="small" :disabled="detailFailed" @click="goEdit">{{ $t('task.edit') }}</el-button>
        </template>
        <el-button v-if="user.canAccess('/report')" size="small" @click="viewReport">{{ $t('task.report') }}</el-button>
        <el-button v-if="user.isAdmin" size="small" :disabled="detailFailed || changingArchive || !canArchiveTask(task)"
          :title="canArchiveTask(task) ? '' : labels.archiveHint" @click="handleArchive">
          {{ task.archived ? labels.restore : labels.archive }}
        </el-button>
      </div>
    </div>

    <el-alert v-if="detailFailed && (task.id || !loading)" class="detail-error" :closable="false" show-icon
      :type="task.id ? 'warning' : 'error'"
      :title="detailIssueText">
      <el-button link type="primary" :loading="loading" @click="loadDetail">{{ t('task.reloadDetail') }}</el-button>
    </el-alert>

    <!-- 加载骨架 -->
    <el-card v-if="loading && !task.id" shadow="never" class="section-card">
      <el-skeleton :rows="10" animated />
    </el-card>

    <el-card v-else-if="!taskId || notFound || accessBlocked" shadow="never" class="section-card">
      <el-empty :description="taskId ? taskReadMessage(detailError, t) : $t('task.missingTaskId')">
        <el-button type="primary" @click="goBack">{{ $t('task.backToList') }}</el-button>
      </el-empty>
    </el-card>

    <!-- 详情主体 -->
    <template v-else-if="task.id">
      <el-card class="section-card overview-card" shadow="never" role="region" :aria-label="$t('task.detailOverview')">
        <div class="detail-header">
          <div class="detail-header-main">
            <div class="task-meta">
              <span>{{ $t('task.detailRecordId') }} <code>{{ task.id }}</code></span>
              <time v-if="lastSuccess" :datetime="lastSuccess.toISOString()">{{ $t('task.lastRead', { time: lastUpdated }) }}</time>
            </div>
            <h2 class="task-title">{{ task.name || '—' }}</h2>
            <div class="assessment-line">
              <span>{{ $t('task.assessmentLabel') }}</span>
              <AssessmentNote :task="task" />
            </div>
            <el-alert v-if="task.status === 'PARTIAL'" class="partial-hint" type="warning" :closable="false"
              show-icon :title="partialHint.title" :description="partialHint.description" />
            <el-alert v-else-if="!task.status || task.status === 'COMPLETED'" class="partial-hint" type="warning"
              :closable="false" show-icon :title="$t(task.status ? 'task.legacyHint' : 'task.statusUnverifiedHint')" />
            <el-alert v-if="failureReason" class="failure-hint" type="error" :closable="false" show-icon :title="failureReason" />
          </div>
          <div class="progress-circle-wrapper">
            <el-progress
              v-if="displayProgress != null"
              type="circle"
              :aria-label="$t('task.progress')"
              :percentage="displayProgress"
              :width="80"
              :stroke-width="7"
              :color="getProgressColor(task.status)"
            >
              <template #default="{ percentage }">
                <span class="progress-value">{{ percentage }}%</span>
              </template>
            </el-progress>
            <div v-if="task.subTaskCount > 0" class="subtask-info">
              {{ $t('task.subTask') }} {{ task.subTaskDone ?? '—' }}/{{ task.subTaskCount }}
            </div>
          </div>
        </div>
        <dl class="time-cards">
          <div>
            <dt>{{ $t('common.createTime') }}</dt>
            <dd>{{ task.createTime || '—' }}</dd>
          </div>
          <div>
            <dt>{{ copy.dispatch }}</dt>
            <dd>{{ task.startTime || '—' }}</dd>
          </div>
          <div>
            <dt>{{ $t('task.endTime') }}</dt>
            <dd>{{ isTerminalTaskStatus(task.status) ? (task.endTime || '—') : '—' }}</dd>
          </div>
        </dl>
        <p v-if="user.canAccess('/report')" class="source-hint">{{ $t('task.detailReportSource') }}</p>
      </el-card>

      <el-card class="section-card evidence-card" shadow="never">
        <h2 class="section-title">{{ $t('task.detailEvidence') }}</h2>
        <TaskRegistrationReminder v-if="!detailFailed" :key="reminderRevision" :targets="task.target" task-detail />
        <p v-else class="source-hint">{{ $t('task.detailReadOnly') }}</p>
        <details v-if="task.target" class="read-panel target-panel">
          <summary>{{ $t('task.scanTarget') }}</summary>
          <div class="result-content" tabindex="0" role="region" :aria-label="$t('task.scanTarget')">{{ task.target }}</div>
        </details>
        <details v-if="task.result" class="read-panel result-panel">
          <summary>{{ $t('task.executionResult') }}</summary>
          <div class="result-content" tabindex="0" role="region" :aria-label="$t('task.executionResult')">{{ task.result }}</div>
        </details>
      </el-card>

      <TaskArchiveHistory class="section-card" :history="task.archiveHistory" :archived="task.archived" :stale="detailFailed" />

      <!-- 任务日志 -->
      <details class="read-panel section-card log-panel" @toggle="toggleLogs">
        <summary>{{ $t('task.detailLogs') }}</summary>
        <p class="source-hint">{{ $t('task.detailLogScope') }}</p>
        <LogFilters v-if="!detailFailed" v-model:keyword="logSearch" v-model:level="logLevelFilter"
          class="log-toolbar" @submit="loadTaskLogs" @level-change="loadTaskLogs" />
        <el-alert v-if="logError" type="error" :title="logError" :closable="false" />
        <div v-else-if="detailFailed && !taskLogs.length" class="log-empty">{{ $t('task.detailReadOnly') }}</div>
        <LogViewer v-else class="log-container" :lines="taskLogs" :keyword="logSearch.trim()"
          :label="$t('task.taskLog')" :start-at-end="logPage === 1" :loading="logLoading" :empty-text="logEmpty">
          <template #status>{{ $t('task.totalLogs', { count: logTotal }) }}</template>
        </LogViewer>
        <el-pagination v-if="!detailFailed && logTotal > logPageSize" size="small" :pager-count="5" :total="logTotal" :page-size="logPageSize"
          :current-page="logPage" layout="prev, pager, next" @current-change="changeLogPage" />
      </details>

      <p v-if="!parsedConfig" class="source-hint">{{ $t('task.scanConfig') }} · {{ task.profileName || '' }} {{ copy.configMissing }}</p>
      <details v-if="parsedConfig" class="read-panel section-card config-panel">
        <summary>{{ $t('task.scanConfig') }} <span v-if="task.profileName"> · {{ task.profileName }}</span></summary>
        <ScanWorkflow v-if="enabledModulesCount && task.status && task.status !== 'COMPLETED'" :config="parsedConfig"
          :current-phase="task.currentPhase" :status="task.status" :summary="task.scanSummary" />

        <!-- 策略概览 -->
        <div class="strategy-overview">
          <div class="strategy-card">
            <div class="strategy-header">
              <el-icon class="strategy-icon"><Operation /></el-icon>
              <span class="strategy-title">{{ $t('task.scanStrategy') }}</span>
            </div>
            <div class="strategy-stats">
              <div class="stat-item">
                <span class="stat-label">{{ $t('task.enabledModules') }}</span>
                <span class="stat-value">{{ enabledModulesCount }}/{{ moduleKeys.length }}</span>
                <small v-if="unknownModulesCount">{{ copy.unconfirmed }} {{ unknownModulesCount }}</small>
              </div>
              <div class="stat-item">
                <span class="stat-label">{{ $t('task.taskSplit') }}</span>
                <span class="stat-value">{{ parsedConfig.batchSize > 0 ? parsedConfig.batchSize : $t('task.autoCalc') }}</span>
              </div>
              <div v-if="task.status && !['PARTIAL', 'COMPLETED'].includes(task.status)" class="stat-item">
                <span class="stat-label">{{ $t('task.currentPhase') }}</span>
                <span class="stat-value">{{ displayPhase(task, t) }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- 模块开关状态 -->
        <div class="module-grid">
          <div class="module-card" :class="{ active: parsedConfig.domainscan?.enable === true }">
            <el-icon class="module-icon"><Connection /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.subdomainScan') }}</span>
              <div class="module-details" v-if="parsedConfig.domainscan?.enable === true">
                <span class="detail-item">{{ parsedConfig.domainscan?.subfinder === true ? 'Subfinder' : '' }}</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.domainscan?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.domainscan?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.portscan?.enable === true }">
            <el-icon class="module-icon"><Monitor /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.portScan') }}</span>
              <div class="module-details" v-if="parsedConfig.portscan?.enable === true">
                <span class="detail-item">{{ parsedConfig.portscan?.tool ?? copy.unconfirmed }}</span>
                <span class="detail-item">{{ parsedConfig.portscan?.ports ?? copy.unconfirmed }}</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.portscan?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.portscan?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.portidentify?.enable === true }">
            <el-icon class="module-icon"><Search /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.portIdentify') }}</span>
              <div class="module-details" v-if="parsedConfig.portidentify?.enable === true">
                <span class="detail-item">{{ parsedConfig.portidentify?.tool ?? copy.unconfirmed }}</span>
                <span class="detail-item" v-if="parsedConfig.portidentify?.timeout != null">{{ parsedConfig.portidentify?.timeout }}s</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.portidentify?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.portidentify?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.fingerprint?.enable === true }">
            <el-icon class="module-icon"><Stamp /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.fingerprintScan') }}</span>
              <div class="module-details" v-if="parsedConfig.fingerprint?.enable === true">
                <span class="detail-item">{{ parsedConfig.fingerprint?.tool || copy.unconfirmed }}</span>
                <span class="detail-item" v-if="parsedConfig.fingerprint?.screenshot">{{ $t('task.screenshot') }}</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.fingerprint?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.fingerprint?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.brutescan?.enable === true }">
            <el-icon class="module-icon"><Key /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.weakpassScan') }}</span>
              <div class="module-details" v-if="parsedConfig.brutescan?.enable === true">
                <span class="detail-item" v-if="Array.isArray(parsedConfig.brutescan?.services) && parsedConfig.brutescan.services.length">{{ parsedConfig.brutescan.services.join(', ') }}</span>
                <span class="detail-item" v-else>{{ copy.unconfirmed }}</span>
                <span class="detail-item" v-if="parsedConfig.brutescan?.threads != null">{{ parsedConfig.brutescan?.threads }} {{ $t('task.threads') }}</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.brutescan?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.brutescan?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.pocscan?.enable === true }">
            <el-icon class="module-icon"><WarnTriangleFilled /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.vulScan') }}</span>
              <div class="module-details" v-if="parsedConfig.pocscan?.enable === true">
                <span class="detail-item">Nuclei</span>
                <span class="detail-item">{{ parsedConfig.pocscan?.severity ?? copy.unconfirmed }}</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.pocscan?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.pocscan?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.dirscan?.enable === true }">
            <el-icon class="module-icon"><FolderOpened /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.dirScan') }}</span>
              <div class="module-details" v-if="parsedConfig.dirscan?.enable === true">
                <span class="detail-item">{{ parsedConfig.dirscan?.tool ?? copy.unconfirmed }}</span>
                <span class="detail-item" v-if="parsedConfig.dirscan?.threads != null">{{ parsedConfig.dirscan?.threads }} {{ $t('task.threads') }}</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.dirscan?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.dirscan?.enable) }}
            </el-tag>
          </div>
          <div class="module-card" :class="{ active: parsedConfig.jsfinder?.enable === true }">
            <el-icon class="module-icon"><Connection /></el-icon>
            <div class="module-info">
              <span class="module-name">{{ $t('task.jsfinderScan') }}</span>
              <div class="module-details" v-if="parsedConfig.jsfinder?.enable === true">
                <span class="detail-item">JSFinder</span>
              </div>
            </div>
            <el-tag :type="parsedConfig.jsfinder?.enable === true ? 'success' : 'info'" size="small" effect="plain">
              {{ moduleStatus(parsedConfig.jsfinder?.enable) }}
            </el-tag>
          </div>
        </div>
      </details>
    </template>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import {
  ArrowLeft,
  Connection, Monitor, Stamp, WarnTriangleFilled, FolderOpened,
  Operation, Key, Search
} from '@element-plus/icons-vue'
import ScanWorkflow from '@/components/ScanWorkflow.vue'
import AssessmentNote from '@/components/AssessmentNote.vue'
import LogFilters from '@/components/logs/LogFilters.vue'
import LogViewer from '@/components/logs/LogViewer.vue'
import TaskRegistrationReminder from '@/components/TaskRegistrationReminder.vue'
import TaskArchiveHistory from '@/components/TaskArchiveHistory.vue'
import {
  getTaskDetail, startTask, pauseTask, resumeTask, stopTask,
  retryTask
} from '@/api/task'
import { canArchiveTask, useTaskHistory } from './useTaskHistory'
import { useTaskLogPage } from './useTaskLogPage'
import { useUserStore } from '@/stores/user'
import { sameTaskState, canEditTask, isTerminalTaskStatus, taskForDisplay, taskStatusText, taskStatusType } from '@/utils/taskStatus'
import { coverageDetails, displayPhase, failureMessage, phaseLabels, progressValue, taskPresentation } from '@/utils/taskPresentation'
import { issueMessage } from '@/utils/taskEvidence'
import { isAccessIssue, recordReadIssue, taskReadMessage } from '@/utils/taskRead'
import { successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { clearTaskFilters, taskEditLocation, taskListQuery } from '@/utils/taskListQuery'
import { passTaskFocus, takeTaskFocus } from '@/utils/taskRecordFocus'

const route = useRoute()
const router = useRouter()
const user = useUserStore()
const { t, locale } = useI18n()
const { labels, changingArchive, changeArchive, showRetryResult, pendingChanges, submitOnce } = useTaskHistory()

const task = ref({})
const copy = computed(() => taskPresentation(locale.value))
const failureReason = computed(() => task.value.status === 'FAILURE'
  ? failureMessage(task.value, copy.value, t, issueMessage(task.value.scanSummary, locale.value)) : '')
const displayProgress = computed(() => progressValue(task.value))
const partialHint = computed(() => {
  const { scanSummary, subTaskCount, subTaskDone } = task.value
  const lines = coverageDetails(scanSummary, t)
  const issues = issueMessage(scanSummary, locale.value, lines.length > 0)
  if (!lines.length) return { title: t('task.partialHint'), description: issues }
  const finished = displayProgress.value === 100 && Number.isSafeInteger(subTaskCount) &&
    subTaskCount > 0 && subTaskDone === subTaskCount
  return {
    title: t('task.coverageTitle', { details: lines.join('\n') }),
    description: [issues, finished && t('task.coverageProgress'), t('task.coverageScope')].filter(Boolean).join(' ')
  }
})
const reminderRevision = ref(0)
const loading = ref(false)
const detailError = ref(null)
const notFound = computed(() => ['missing', 'invalidId'].includes(detailError.value))
const accessBlocked = computed(() => isAccessIssue(detailError.value))
const detailFailed = computed(() => ['failed', 'timeout'].includes(detailError.value))
const lastSuccess = ref(null)
const lastUpdated = computed(() => lastSuccess.value?.toLocaleString(locale.value, { hour12: false }))
const detailIssueText = computed(() => {
  const timeout = detailError.value === 'timeout'
  if (!task.value.id) return t(timeout ? 'task.detailLoadTimeout' : 'task.detailLoadFailed')
  return t(timeout ? 'task.refreshTimeout' : 'task.detailRefreshFailed', { time: lastUpdated.value })
})
let detailRequest = 0
let disposed = false
let refreshTimer = null

// 日志状态
const {
  taskLogs, logLoading, logSearch, logLevelFilter, logError, logEmpty,
  logPage, logPageSize, logTotal, changeLogPage, loadTaskLogs, resetLogs
} = useTaskLogPage(computed(() => task.value.taskId))
const logsOpen = ref(false)

function toggleLogs(event) {
  if (disposed || !task.value.id || logsOpen.value === event.currentTarget.open) return
  logsOpen.value = event.currentTarget.open
  if (!logsOpen.value) resetLogs()
  else if (!detailFailed.value) loadTaskLogs()
}

const taskId = computed(() => typeof route.query.id === 'string' ? route.query.id.trim() : '')
const backButton = ref(null)
let origin = takeTaskFocus(user, router.currentRoute?.value)
if (origin) {
  onMounted(() => {
    if (document.activeElement === document.body) backButton.value?.$el.focus()
  })
  watch([taskId, accessBlocked], ([id, blocked]) => {
    if (blocked || (route.path === '/task/detail' && id !== origin?.id)) origin = null
  }, { flush: 'sync' })
  onBeforeUnmount(() => passTaskFocus(origin, user, router.currentRoute?.value, '/task'))
}

// 解析任务配置
const parsedConfig = computed(() => {
  if (!task.value?.config) return null
  try {
    const value = typeof task.value.config === 'string' ? JSON.parse(task.value.config) : task.value.config
    return value && typeof value === 'object' && !Array.isArray(value) ? value : null
  } catch (e) {
    return null
  }
})

const moduleKeys = Object.keys(phaseLabels)
const enabledModulesCount = computed(() => moduleKeys.filter(key => parsedConfig.value?.[key]?.enable === true).length)
const unknownModulesCount = computed(() => moduleKeys.filter(key => typeof parsedConfig.value?.[key]?.enable !== 'boolean').length)
function moduleStatus(value) {
  return typeof value === 'boolean' ? t(value ? 'task.enabled' : 'task.disabled') : copy.value.unconfirmed
}

// 是否需要自动刷新（执行中/等待中）
const shouldAutoRefresh = computed(() => {
  return ['STARTED', 'PENDING'].includes(task.value?.status)
})

function getStatusText(row) {
  return taskStatusText(row?.status, t)
}

function getProgressColor(status) {
  const tone = taskStatusType(status)
  const fallback = { info: '#909399', primary: '#409EFF', success: '#67C23A', warning: '#E6A23C', danger: '#F56C6C' }
  return getComputedStyle(document.documentElement).getPropertyValue('--status-' + tone).trim() || fallback[tone]
}

function clearSnapshot() {
  task.value = {}
  lastSuccess.value = null
  logsOpen.value = false
  resetLogs()
}

async function loadDetail({ refreshReminder = false } = {}) {
  const id = taskId.value
  if (disposed || !id || accessBlocked.value) return
  stopAutoRefresh()
  const request = ++detailRequest
  loading.value = true
  try {
    const res = await getTaskDetail({ id })
    if (request !== detailRequest) return
    if (!successfulResponse(res)) throw res?.code === 0 ? res.data : res
    if (typeof res.data?.id !== 'string' || res.data.id.toLowerCase() !== id.toLowerCase()) {
      throw new Error('Unexpected task record')
    }
    task.value = taskForDisplay(res.data)
    lastSuccess.value = new Date()
    detailError.value = null
    if (refreshReminder) ++reminderRevision.value
    if (logsOpen.value) await loadTaskLogs()
  } catch (error) {
    if (request !== detailRequest) return
    detailError.value = (error?.response?.status ?? error?.code) === 400 ? 'invalidId' : recordReadIssue(error)
    if (accessBlocked.value) clearTaskFilters()
    if (!detailFailed.value) clearSnapshot()
  } finally {
    // 上次详情处于执行中时，刷新失败后仍允许自动恢复。慢请求不会重叠。
    if (request === detailRequest) {
      loading.value = false
      if (shouldAutoRefresh.value) refreshTimer = setTimeout(loadDetail, 5000)
    }
  }
}

usePageRefresh(() => loadDetail({ refreshReminder: true }))

function stopAutoRefresh() {
  if (refreshTimer) {
    clearTimeout(refreshTimer)
    refreshTimer = null
  }
}

function goBack() {
  const query = taskListQuery(route.query)
  if (task.value.archived && route.query.from !== 'records') query.archived = '1'
  router.push({ path: '/task', query })
}

function goEdit() {
  if (detailFailed.value || !canEditTask(task.value, user)) return
  router.push(taskEditLocation(task.value.id, route.query))
}

function viewReport() {
  router.push({ path: '/report', query: {
    taskId: task.value.id, from: 'record-detail', ...taskListQuery(route.query),
    ...(route.query.from === 'records' ? { origin: 'records' } : {})
  } })
}

function submitChange(expectedStatus, send, confirmed) {
  const { id, status, archived } = task.value
  const session = user.loginRevision
  const current = () => !disposed && user.isAdmin && session === user.loginRevision &&
    !accessBlocked.value && task.value.id === id
  if (!current() || detailFailed.value || archived !== false || status !== expectedStatus) return
  return submitOnce(id, send, current, () => confirmed(id))
}

function handleStart() {
  return submitChange('CREATED', startTask, async id => {
    feedback.success(t('task.taskStarted'))
    await loadDetail()
    if (!disposed && task.value.id === id) {
      stopAutoRefresh()
      refreshTimer = setTimeout(loadDetail, 2000)
    }
  })
}

// 确认弹窗打开时，自动刷新可能失败，或用户已切换到另一个任务。
async function confirmTaskChange(message) {
  const { id, status, archived } = task.value
  const snapshot = task.value
  if (!user.isAdmin || !id || !status || archived !== false || detailFailed.value) return false
  const session = user.loginRevision
  try {
    await ElMessageBox.confirm(t(message), t('common.tip'), { type: 'warning' })
  } catch { return false }
  if (disposed || session !== user.loginRevision) return false
  const interrupting = message === 'task.confirmPause' || message === 'task.confirmStop'
  if (user.isAdmin && !detailFailed.value && !loading.value && task.value.id === id && sameTaskState(snapshot, task.value) &&
      (interrupting || task.value === snapshot)) return true
  feedback.warning(t('task.interruptionSkipped'))
  return false
}

async function handlePause() {
  if (!await confirmTaskChange('task.confirmPause')) return
  const res = await pauseTask({ id: task.value.id })
  if (res.code === 0) {
    feedback.success(t('task.taskPaused'))
    await loadDetail()
  } else {
    feedback.error(res.msg || t('common.operationFailed'))
  }
}

function handleResume() {
  return submitChange('PAUSED', resumeTask, () => {
    feedback.success(t('task.taskResumed'))
    return loadDetail()
  })
}

async function handleStop() {
  if (!await confirmTaskChange('task.confirmStop')) return
  const res = await stopTask({ id: task.value.id })
  if (res.code === 0) {
    feedback.success(t('task.taskStopped'))
    await loadDetail()
  } else {
    feedback.error(res.msg || t('common.operationFailed'))
  }
}

async function handleRetry() {
  if (!await confirmTaskChange('task.confirmRetry')) return
  const id = task.value.id
  const res = await retryTask({ id })
  if (!disposed && task.value.id === id) return showRetryResult(res)
}

function handleArchive() {
  const snapshot = task.value
  const current = () => user.isAdmin && !disposed && !detailFailed.value && task.value === snapshot && canArchiveTask(snapshot)
  if (!current()) return
  return changeArchive([task.value], current, loadDetail)
}

// 同一路由的不同查询参数会复用组件。切换任务时不能沿用前一条任务的快照。
watch([taskId, () => user.userId, () => user.token, () => user.role, () => user.canAccess('/task/detail')], () => {
  stopAutoRefresh()
  ++detailRequest
  clearSnapshot()
  detailError.value = user.token === '' ? 'expired' : user.canAccess('/task/detail') ? null : 'denied'
  if (accessBlocked.value) clearTaskFilters()
  loading.value = false
  loadDetail()
}, { immediate: true })

onUnmounted(() => {
  disposed = true
  ++detailRequest
  stopAutoRefresh()
})
</script>

<style lang="scss" scoped>
.task-detail-page {
  container: task-detail / inline-size;
  min-width: 0;
  overflow-wrap: anywhere;

  .detail-error {
    margin-bottom: var(--ui-gap);
  }

  .detail-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: var(--ui-gap);
    flex-wrap: wrap;

    .toolbar-title {
      display: flex;
      align-items: center;
      gap: 10px;
      flex: 1;
      flex-wrap: wrap;
      min-width: min(100%, 175px);

      .title-text {
        margin: 0;
        font-size: 18px;
        font-weight: 600;
        color: var(--el-text-color-primary);
      }
    }

    .toolbar-actions {
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
      min-width: 0;

      .el-button {
        margin-left: 0;
        max-width: 100%;
        white-space: normal;
        height: auto;
        min-height: 30px;
      }
    }
  }

  .section-card {
    margin-bottom: var(--ui-gap);
  }

  .detail-header {
    display: flex;
    align-items: center;
    gap: 12px 24px;
    flex-wrap: wrap;
  }

  .detail-header-main {
    flex: 1 1 280px;
    min-width: 0;
  }

  .task-title {
    margin: 8px 0;
    font-size: 21px;
    line-height: 1.35;
    font-weight: 600;
    color: var(--el-text-color-primary);
  }

  .task-meta,
  .assessment-line {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 12px;
    color: var(--el-text-color-regular);
    font-size: 13px;
  }

  .task-meta,
  .time-cards {
    font-variant-numeric: tabular-nums;
  }

  .assessment-line :deep(.assessment-note) {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--el-text-color-primary);
  }

  .partial-hint {
    margin-top: 12px;
    color: color-mix(in srgb, var(--el-color-warning) 30%, var(--ui-text));
    overflow-wrap: anywhere;
    :deep(.el-alert__title) { line-height: 1.65; white-space: pre-line; }
    :deep(.el-alert__description) { color: var(--ui-text); line-height: 1.6; }
  }

  .failure-hint {
    margin-top: 12px;
    overflow-wrap: anywhere;
    :deep(.el-alert__title) { color: var(--ui-text); line-height: 1.6; }
  }

  .progress-circle-wrapper {
    text-align: center;
    margin-inline: auto;
  }

  .progress-value {
    font-size: 17px;
    font-weight: 600;
    color: var(--el-text-color-primary);
  }

  .subtask-info {
    margin-top: 6px;
    font-size: 13px;
    color: var(--el-text-color-regular);
  }

  .time-cards {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 176px), 1fr));
    gap: 12px;
    margin: 16px 0 0;
    padding-top: 14px;
    border-top: 1px solid var(--ui-border);

    dt {
      font-size: 13px;
      color: var(--el-text-color-regular);
    }
    dd {
      margin: 4px 0 0;
      font-size: 14px;
      color: var(--el-text-color-primary);
    }
  }

  .source-hint {
    margin: 0 0 12px;
    font-size: 13px;
    line-height: 1.6;
    color: var(--el-text-color-regular);
  }

  .overview-card .source-hint { margin: 14px 0 0; }

  .section-title,
  .read-panel > summary {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    line-height: 1.45;
    color: var(--el-text-color-primary);
  }

  .section-title { margin-bottom: 12px; }

  .read-panel {
    min-width: 0;

    > summary {
      cursor: pointer;
      padding-block: 14px;
      &::marker { color: var(--el-color-primary); }
      &:hover { color: var(--el-color-primary); }
    }
  }

  .read-panel.section-card {
    padding-inline: var(--ui-gap);
    background: var(--ui-surface);
    border: 1px solid var(--ui-border);
    border-radius: var(--ui-radius);
    &[open] { padding-bottom: var(--ui-gap); }
  }

  .evidence-card .read-panel {
    border-top: 1px solid var(--ui-border);

    > summary {
      font-size: 14px;
      padding-block: 12px;
    }
    &[open] { padding-bottom: 12px; }
  }

  .read-panel :is(summary, [tabindex="0"]):focus-visible {
    outline: 2px solid var(--el-color-primary);
    outline-offset: 2px;
    border-radius: 4px;
  }

  .result-content {
    max-height: min(360px, 50vh);
    overflow: auto;
    padding: 12px 14px;
    background: var(--el-fill-color-light);
    border-radius: 6px;
    color: var(--el-text-color-regular);
    white-space: pre-wrap;
    font-size: 13px;
    line-height: 1.6;
  }

  .log-toolbar {
    margin-bottom: 12px;
  }

  .log-panel .el-pagination {
    margin-top: 12px;
    flex-wrap: wrap;
  }

  .log-empty {
    padding: 20px 0;
  }

  .log-container {
    max-height: min(480px, 55dvh);
  }

  @container task-detail (max-width: 640px) {
    .toolbar-actions { width: 100%; }
    .time-cards { grid-template-columns: 1fr; gap: 8px; }
    .time-cards > div {
      display: flex;
      justify-content: space-between;
      flex-wrap: wrap;
      gap: 4px 12px;
    }
    .time-cards dd { margin: 0; }
  }

  .strategy-overview {
    margin-bottom: 16px;

    .strategy-card {
      padding: 14px 16px;
      background: var(--el-fill-color-light);
      border-radius: 8px;
      border: 1px solid var(--el-border-color-lighter);

      .strategy-header {
        display: flex;
        align-items: center;
        gap: 8px;
        margin-bottom: 12px;

        .strategy-icon {
          font-size: 18px;
          color: var(--el-color-primary);
        }

        .strategy-title {
          font-weight: 600;
          color: var(--el-text-color-primary);
        }
      }

      .strategy-stats {
        display: flex;
        gap: 28px;
        flex-wrap: wrap;

        .stat-item {
          display: flex;
          flex-direction: column;

          .stat-label {
            font-size: 12px;
            color: var(--el-text-color-secondary);
          }

          .stat-value {
            font-size: 16px;
            font-weight: 600;
            color: var(--el-text-color-primary);
            margin-top: 2px;
          }
        }
      }
    }
  }

  .module-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(260px, 100%), 1fr));
    gap: 12px;

    .module-card {
      display: flex;
      align-items: center;
      gap: 12px;
      padding: 12px 14px;
      background: var(--el-fill-color-light);
      border-radius: 8px;
      border: 1px solid var(--el-border-color-lighter);
      transition: all 0.2s;

      &.active {
        border-color: var(--el-color-primary-light-5);
        background: var(--el-color-primary-light-9);
      }

      .module-icon {
        font-size: 24px;
        color: var(--el-text-color-secondary);
      }

      &.active .module-icon {
        color: var(--el-color-primary);
      }

      .module-info {
        flex: 1;
        min-width: 0;

        .module-name {
          font-size: 14px;
          font-weight: 500;
          color: var(--el-text-color-primary);
        }

        .module-details {
          display: flex;
          gap: 10px;
          margin-top: 4px;
          flex-wrap: wrap;

          .detail-item {
            font-size: 12px;
            color: var(--el-text-color-secondary);
          }
        }
      }
    }
  }
}

</style>
