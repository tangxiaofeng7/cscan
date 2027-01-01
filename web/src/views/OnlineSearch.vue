<template>
  <div class="online-search-page">
    <!-- 常驻导入任务进度条 -->
    <div v-if="persistentTask" class="persistent-task-bar">
      <el-card shadow="hover" class="persistent-task-card">
        <div class="persistent-task-content">
          <div class="persistent-task-info">
            <el-icon :size="18" :class="persistentTask.status === 'running' ? 'rotating' : ''">
              <Loading v-if="persistentTask.status === 'running'" />
              <CircleCheck v-else-if="persistentTask.status === 'completed'" color="#67c23a" />
              <WarningFilled v-else-if="persistentTask.status === 'partial'" color="var(--el-color-warning)" />
              <CircleClose v-else-if="persistentTask.status === 'failed'" color="#f56c6c" />
            </el-icon>
            <span class="persistent-task-title">
              {{ statusText(persistentTask.status) }}
            </span>
            <el-tag size="small" :type="getPlatformTagType(persistentTask.platform)">
              {{ getPlatformLabel(persistentTask.platform) }}
            </el-tag>
            <el-tag size="small" type="info">
              {{ t(persistentTask.importType === 'all' ? 'onlineSearch.importAll' : 'onlineSearch.importCurrent') }}
            </el-tag>
          </div>
          <div v-if="persistentTask.status === 'running'" class="persistent-task-progress">
            <el-progress
              v-if="progress.total"
              :percentage="progress.percent"
              :stroke-width="8"
              style="width: 280px;"
            />
            <span v-if="progress.total" class="persistent-task-stat">
              {{ progress.estimated ? '≈' : '' }}{{ progress.completed }}/{{ progress.total }}
            </span>
            <span v-else class="persistent-task-stat">
              {{ progress.completed === null ? t('onlineSearch.importStatus.unknown') :
                t('onlineSearch.progressUnknown', { count: progress.completed }) }}
            </span>
          </div>
          <div v-else class="persistent-task-result">
            <el-tag type="info" size="small">{{ t('onlineSearch.importInserted', { count: persistentTask.imported }) }}</el-tag>
            <el-tag v-if="persistentTask.repaired" type="info" size="small">{{ t('onlineSearch.importRepaired', { count: persistentTask.repaired }) }}</el-tag>
            <el-tag v-if="persistentTask.skipped" type="info" size="small">{{ t('onlineSearch.importDetails.skipped', { count: persistentTask.skipped }) }}</el-tag>
            <el-tag v-if="persistentTask.status !== 'completed'" :type="resultType(persistentTask.status)" size="small">{{ remainingText(persistentTask) }}</el-tag>
          </div>
          <div class="persistent-task-actions">
            <el-button v-if="['completed', 'partial', 'failed'].includes(persistentTask.status)" type="primary" size="small" @click="showImportResultDialog">
              {{ t('onlineSearch.importDetails.view') }}
            </el-button>
            <el-button type="info" size="small" text @click="dismissPersistentTask">
              <el-icon><Close /></el-icon>
            </el-button>
          </div>
        </div>
        <el-alert
          v-if="pollWarning || persistentTask.errorMsg"
          :title="pollWarning ? t('onlineSearch.pollRetry') : diagnosticText(persistentTask.errorMsg)"
          :type="persistentTask.status === 'failed' ? 'error' : 'warning'"
          :closable="false" show-icon class="import-diagnostic"
        />
      </el-card>
    </div>

    <!-- 搜索区域 -->
    <el-card class="search-card">
      <el-form :model="store.searchForm" label-position="top" class="query-form">
        <el-form-item :label="$t('onlineSearch.dataSource')">
          <el-select v-model="store.searchForm.source" @change="handleSourceChange">
            <el-option label="Fofa" value="fofa" />
            <el-option label="Hunter" value="hunter" />
            <el-option label="Quake" value="quake" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('onlineSearch.queryStatement')" class="query-input">
          <el-input
            v-model="store.searchForm.query"
            :placeholder="$t('onlineSearch.queryPlaceholder')"
            @keyup.enter="handleSearch"
          />
        </el-form-item>
        <el-form-item :label="$t('onlineSearch.quantity')">
          <el-select v-model="store.searchForm.size">
            <el-option v-for="size in pageSizes" :key="size" :value="size" :label="String(size)" />
          </el-select>
        </el-form-item>
        <el-form-item class="query-actions">
          <el-button type="primary" :loading="loading" @click="handleSearch">{{ $t('onlineSearch.search') }}</el-button>
          <el-button @click="handleImport" :disabled="!tableData.length || !canImport(importRevision)" :loading="importLoading">{{ $t('onlineSearch.importCurrent') }}</el-button>
          <el-button @click="handleImportAll" :disabled="!total || !canImport(importRevision)" :loading="importAllLoading">{{ $t('onlineSearch.importAll') }}</el-button>
          <el-button :icon="Timer" @click="openCronDialog" :disabled="!total">{{ $t('onlineSearch.cronDialog.createTaskBtn') }}</el-button>
          <el-button @click="showHelpDialog">{{ $t('onlineSearch.syntaxHelp') }}</el-button>
        </el-form-item>
      </el-form>

      <!-- 快捷查询 -->
      <div class="quick-search">
        <span class="label">{{ $t('onlineSearch.quickQuery') }}</span>
        <el-tag
          v-for="item in quickQueries"
          :key="item.query"
          class="quick-tag"
          @click="applyQuickQuery(item)"
        >
          {{ item.label }}
        </el-tag>
      </div>
    </el-card>

    <!-- 结果表格 -->
    <el-card v-if="stalePagination" class="result-card">
      <span>{{ t('onlineSearch.stalePage') }}</span>
      <el-button class="reset-pagination" link type="primary" @click="resetPagination">{{ t('onlineSearch.resetPage') }}</el-button>
    </el-card>
    <el-card v-else class="result-card">
      <template #header>
        <div class="card-header">
          <span>{{ $t('onlineSearch.searchResult') }}</span>
          <span v-if="total > 0" class="total">{{ $t('onlineSearch.total') }} {{ total }} {{ $t('onlineSearch.items') }}</span>
        </div>
      </template>

      <el-table :data="tableData" v-loading="loading" stripe max-height="500">
        <el-table-column prop="host" :label="$t('onlineSearch.host')" min-width="250" show-overflow-tooltip />
        <el-table-column prop="ip" :label="$t('onlineSearch.ip')" width="140" />
        <el-table-column prop="port" :label="$t('onlineSearch.port')" width="80" />
        <el-table-column prop="protocol" :label="$t('onlineSearch.protocol')" width="80" />
        <el-table-column prop="domain" :label="$t('onlineSearch.domain')" min-width="150" show-overflow-tooltip />
        <el-table-column prop="title" :label="$t('onlineSearch.pageTitle')" min-width="200" show-overflow-tooltip />
        <el-table-column prop="server" :label="$t('onlineSearch.server')" width="120" show-overflow-tooltip />
        <el-table-column prop="product" :label="$t('onlineSearch.product')" width="120" show-overflow-tooltip />
        <el-table-column prop="country" :label="$t('onlineSearch.country')" width="80" />
        <el-table-column prop="city" :label="$t('onlineSearch.city')" width="100" />
        <el-table-column prop="icp" :label="$t('onlineSearch.icpRecord')" width="150" show-overflow-tooltip />
      </el-table>

      <el-pagination
        v-if="total > 0"
        v-model:current-page="store.searchForm.page"
        :page-size="store.searchForm.size"
        :total="total"
        layout="total, prev, pager, next"
        class="pagination"
        @current-change="handleSearch"
      />
    </el-card>

    <!-- 语法帮助对话框 -->
    <AppDrawer v-model="helpDialogVisible" :title="$t('onlineSearch.syntaxHelp')" size="650px" read-only>
      <el-tabs v-model="helpTab">
        <el-tab-pane label="Fofa" name="fofa">
          <div class="syntax-help">
            <p><code>ip="1.1.1.1"</code> - Search by IP</p>
            <p><code>domain="example.com"</code> - Search by domain</p>
            <p><code>title="admin"</code> - Search by title</p>
            <p><code>body="content"</code> - Search by body content</p>
            <p><code>port="80"</code> - Search by port</p>
            <p><code>icp="ICP"</code> - Search by ICP record</p>
            <p><code>org="company"</code> - Search by organization</p>
            <p>Combined: <code>ip="1.1.1.1" && port="80"</code></p>
          </div>
        </el-tab-pane>
        <el-tab-pane label="Hunter" name="hunter">
          <div class="syntax-help">
            <p><code>ip="1.1.1.1"</code> - Search by IP</p>
            <p><code>domain.suffix="example.com"</code> - Search by domain suffix</p>
            <p><code>web.title="admin"</code> - Search by web title</p>
            <p><code>icp.name="company"</code> - Search by ICP name</p>
            <p><code>icp.number="ICP"</code> - Search by ICP number</p>
            <p><code>port="443"</code> - Search by port</p>
          </div>
        </el-tab-pane>
        <el-tab-pane label="Quake" name="quake">
          <div class="syntax-help">
            <p><code>ip:"1.1.1.1"</code> - Search by IP</p>
            <p><code>domain:"example.com"</code> - Search by domain</p>
            <p><code>title:"admin"</code> - Search by title</p>
            <p><code>service:"http"</code> - Search by service</p>
            <p><code>port:"80"</code> - Search by port</p>
            <p><code>country:"CN"</code> - Search by country</p>
          </div>
        </el-tab-pane>
      </el-tabs>
    </AppDrawer>

    <!-- 导入结果对话框 -->
    <AppDrawer v-model="importResultDialogVisible" :title="t('onlineSearch.importDetails.title')" size="600px" read-only>
      <div v-if="importResult" class="import-result">
        <el-descriptions :column="2" border>
          <el-descriptions-item :label="t('onlineSearch.importDetails.status')">
            <el-tag :type="resultType(importResult.status)">{{ statusText(importResult.status) }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="t('onlineSearch.importDetails.platform')">
            {{ getPlatformLabel(importResult.platform) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('onlineSearch.importDetails.type')">
            {{ t(importResult.importType === 'all' ? 'onlineSearch.importAll' : 'onlineSearch.importCurrent') }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('task.startTime')">
            {{ importResult.startTime }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('task.endTime')">
            {{ importResult.endTime || '-' }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('onlineSearch.importDetails.duration')">
            {{ formatDuration(importResult.startTime, importResult.endTime) }}
          </el-descriptions-item>
          <el-descriptions-item :label="t('onlineSearch.importDetails.written')">
            <span>{{ t('onlineSearch.importInserted', { count: importResult.imported }) }}</span>
            <span v-if="importResult.repaired">{{ locale === 'zh-CN' ? '，' : ', ' }}{{ t('onlineSearch.importRepaired', { count: importResult.repaired }) }}</span>
          </el-descriptions-item>
          <el-descriptions-item :label="t('onlineSearch.importDetails.skippedReason')">
            <span class="result-warning">{{ t('onlineSearch.importDetails.records', { count: importResult.skipped }) }}</span>
          </el-descriptions-item>
          <el-descriptions-item v-if="importResult.importType === 'all'" :label="t('onlineSearch.importDetails.fetched')">
            {{ t('onlineSearch.importDetails.records', { count: importResult.totalFetched }) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="importResult.importType === 'all'" :label="t('onlineSearch.importDetails.visited')">
            {{ t('onlineSearch.importDetails.pages', { count: importResult.totalPages }) }}
          </el-descriptions-item>
        </el-descriptions>
        <el-alert v-if="importResult.status !== 'completed'" :type="importResult.status === 'partial' ? 'warning' : 'error'"
          :title="remainingText(importResult)" :description="diagnosticText(importResult.errorMsg)" :closable="false" show-icon class="import-diagnostic" />
      </div>
      <template #footer>
        <el-button @click="importResultDialogVisible = false">{{ t('common.close') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 创建定时任务对话框 -->
    <AppDrawer v-model="cronDialogVisible" :title="$t('onlineSearch.cronDialog.title')" size="560px" :locked="cronSubmitting" @close="resetCronForm">
      <el-form ref="cronFormRef" :model="cronForm" :rules="cronRules" label-width="110px">
        <el-form-item :label="$t('onlineSearch.cronDialog.taskName')" prop="name">
          <el-input v-model="cronForm.name" :placeholder="$t('onlineSearch.cronDialog.enterTaskName')" />
        </el-form-item>
        <el-form-item :label="$t('onlineSearch.cronDialog.dataSource')">
          <el-input :value="platformLabel" disabled />
        </el-form-item>
        <el-form-item :label="$t('onlineSearch.cronDialog.queryStatement')">
          <el-input v-model="cronForm.query" type="textarea" :rows="2" disabled />
        </el-form-item>
        <el-form-item :label="$t('onlineSearch.cronDialog.scheduleType')" prop="scheduleType">
          <el-radio-group v-model="cronForm.scheduleType">
            <el-radio value="cron">{{ $t('onlineSearch.cronDialog.cycleExec') }}</el-radio>
            <el-radio value="once">{{ $t('onlineSearch.cronDialog.onceExec') }}</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="cronForm.scheduleType === 'cron'" :label="$t('onlineSearch.cronDialog.cronExpression')" prop="cronSpec">
          <el-input v-model="cronForm.cronSpec" :placeholder="$t('onlineSearch.cronDialog.cronPlaceholder')" />
          <div class="cron-presets">
            <el-tag
              v-for="preset in cronPresets"
              :key="preset.value"
              class="preset-tag"
              @click="cronForm.cronSpec = preset.value"
            >
              {{ preset.label }}
            </el-tag>
          </div>
        </el-form-item>
        <el-form-item v-if="cronForm.scheduleType === 'once'" :label="$t('onlineSearch.cronDialog.execTime')" prop="scheduleTime">
          <el-date-picker
            v-model="cronForm.scheduleTime"
            type="datetime"
            :placeholder="$t('onlineSearch.cronDialog.selectExecTime')"
            format="YYYY-MM-DD HH:mm:ss"
            value-format="YYYY-MM-DD HH:mm:ss"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item>
          <el-alert type="info" :closable="false" show-icon :title="$t('onlineSearch.cronDialog.infoTip')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="cronSubmitting" @click="cronDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="cronSubmitting" @click="handleCronSubmit">{{ $t('common.confirm') }}</el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { sessionCache } from '@/utils/sessionPrivacy'
import { ref, reactive, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { Timer, Loading, CircleCheck, CircleClose, Close, WarningFilled } from '@element-plus/icons-vue'
import request from '@/api/request'
import { saveSpaceEngineCronTask } from '@/api/crontask'
import { useOnlineSearchStore } from '@/stores/onlineSearch'

const { t, locale, getLocaleMessage } = useI18n()
const store = useOnlineSearchStore()

const loading = ref(false)
const importLoading = ref(false)
const importAllLoading = ref(false)
const helpDialogVisible = ref(false)
const helpTab = ref('fofa')

// ===== 导入任务异步进度 =====
const importTaskRunning = computed(() => {
  return persistentTask.value && persistentTask.value.status === 'running'
})
const persistentTask = ref(null)
// 暂缺总数时只在视图内估算，不回写缓存或参与完成判断。
const progress = computed(previous => {
  const task = persistentTask.value
  if (task?.status !== 'running') return null
  const completed = Number.isSafeInteger(task.completed) && task.completed >= 0 ? task.completed : null
  const missing = task.total == null || task.total === 0
  const total = missing && previous?.task === task ? previous.total : task.total
  if (completed === null || !Number.isSafeInteger(total) || total <= 0 || completed > total) return { completed }
  return { task, completed, total, estimated: missing || task.estimated, percent: Math.min(99, Math.floor(completed / total * 100)) }
})
const importResultDialogVisible = ref(false)
const importResult = ref(null)
let importPollTimer = null
let resultRequest = 0
const pollWarning = ref('')
const importCache = sessionCache('onlineImport')

// 旧回执可能只有状态和行计数。只有可核对的新增、补齐和跳过之和才能证明导入完整。
function checkedReceipt(task) {
  if (task.status !== 'completed') return task
  const { total, imported, skipped = 0, repaired = 0, failed = 0, remaining = 0, failedPage = 0,
    estimated = false, completed = total, errorMsg = '' } = task
  const count = n => Number.isSafeInteger(n) && n >= 0
  const confirmed = [imported, skipped, repaired].every(count) ? imported + skipped + repaired : null
  const known = count(total) && count(confirmed)
  if (known && confirmed === total && completed === total &&
      failed === 0 && remaining === 0 && failedPage === 0 && estimated === false && errorMsg === '') return task
  const gap = Math.max(count(failed) ? failed : 0, count(remaining) ? remaining : 0, known ? total - confirmed : 0)
  return {
    ...task, status: confirmed > 0 ? 'partial' : 'failed', remaining: gap,
    errorMsg: t('onlineSearch.importConflict')
  }
}

function applyReceipt(task, receipt) {
  const { status, total, completed, imported, skipped, failed, failedPage, repaired, estimated, remaining, errorMsg } = receipt
  Object.assign(task, { status, total, completed, imported, skipped, failed, failedPage, repaired, estimated, remaining, errorMsg })
  saveImportTaskToStorage()
}

function statusText(status) {
  const key = ['running', 'completed', 'partial', 'failed'].includes(status) ? status : 'unknown'
  return t('onlineSearch.importStatus.' + key)
}

function feedbackText(message, fallback) {
  if (!message || (locale.value === 'en-US' && /\p{Script=Han}/u.test(message))) return t(fallback)
  return message
}

function diagnosticText(message) {
  if (!message) return ''
  // 缓存里可能保留的是切换语言前生成的本地提示。
  const previous = getLocaleMessage(locale.value === 'en-US' ? 'zh-CN' : 'en-US').onlineSearch
  for (const key of ['importConflict', 'pollExpired']) {
    if (previous?.[key] === message) return t('onlineSearch.' + key)
  }
  return feedbackText(message, 'onlineSearch.importDetails.incomplete')
}

function resultType(status) {
  return status === 'completed' ? 'success' : status === 'partial' ? 'warning' : 'danger'
}

function remainingText(task) {
  if (!(task.remaining > 0)) return t('onlineSearch.importUnknown')
  return t(task.estimated ? 'onlineSearch.importEstimated' : 'onlineSearch.importRemaining', { count: task.remaining })
}

const platformMap = { fofa: 'Fofa', hunter: 'Hunter', quake: 'Quake' }
const platformTagTypeMap = { hunter: 'success', quake: 'warning' }

function getPlatformLabel(platform) {
  return platformMap[platform] || platform
}
function getPlatformTagType(platform) {
  return platformTagTypeMap[platform] || 'primary'
}

function formatDuration(startStr, endStr) {
  if (!startStr || !endStr) return '-'
  // 支持带毫秒的时间格式 "2006-01-02 15:04:05.000" 和不带毫秒的格式
  const parseTime = (s) => {
    const normalized = s.replace(/-/g, '/')
    return new Date(normalized).getTime()
  }
  const start = parseTime(startStr)
  const end = parseTime(endStr)
  const diffMs = end - start
  if (diffMs < 0) return '-'
  if (diffMs < 1000) return t('onlineSearch.importDetails.milliseconds', { ms: diffMs })
  const totalSec = Math.floor(diffMs / 1000)
  const ms = diffMs % 1000
  if (totalSec < 60) {
    return t(ms > 0 ? 'onlineSearch.importDetails.secondsMs' : 'onlineSearch.importDetails.seconds', { sec: totalSec, ms })
  }
  const min = Math.floor(totalSec / 60)
  const sec = totalSec % 60
  if (min < 60) return t('onlineSearch.importDetails.minutesSeconds', { min, sec })
  const hour = Math.floor(min / 60)
  const remMin = min % 60
  return t('onlineSearch.importDetails.hoursMinutes', { hour, min: remMin })
}

function saveImportTaskToStorage() {
  if (persistentTask.value) {
    importCache.set(JSON.stringify(persistentTask.value))
  } else {
    importCache.remove()
  }
}

function loadImportTaskFromStorage() {
  try {
    const saved = importCache.get()
    if (saved) {
      const task = JSON.parse(saved)
      if (typeof task?.taskId === 'string' && task.taskId.trim()) {
        persistentTask.value = checkedReceipt(task)
        if (task.status === 'running') startImportPolling()
      }
    }
  } catch (e) {
    console.error('Load import task from storage failed:', e)
  }
}

function dismissPersistentTask() {
  importResult.value = null
  importResultDialogVisible.value = false
  persistentTask.value = null
  stopImportPolling()
  importCache.remove()
}

function stopImportPolling() {
  clearTimeout(importPollTimer)
  importPollTimer = null
  pollWarning.value = ''
}

function startImportPolling() {
  stopImportPolling()
  const taskId = persistentTask.value.taskId
  const current = () => importPollTimer !== null && persistentTask.value?.taskId === taskId && importCache.isCurrent()
  const poll = async () => {
    if (!current()) return
    try {
      const res = await request.post('/onlineapi/import/progress', { taskId })
      if (!current()) return
      if (res.code === 404) {
        stopImportPolling()
        persistentTask.value.status = 'unknown'
        persistentTask.value.errorMsg = t('onlineSearch.pollExpired')
        importCache.remove()
        return
      }
      if (res.code !== 0 || res.taskId !== taskId || !['running', 'completed', 'partial', 'failed'].includes(res.status)) {
        throw new Error('Invalid import receipt')
      }
      pollWarning.value = ''
      const receipt = checkedReceipt(res)
      applyReceipt(persistentTask.value, receipt)
      const { status } = receipt
      if (status !== 'running') {
        stopImportPolling()
        if (status === 'completed') feedback.success(statusText(status))
        else if (status === 'partial') feedback.warning(statusText(status))
        else feedback.error(statusText(status))
        return
      }
    } catch {
      if (!current()) return
      pollWarning.value = t('onlineSearch.pollRetry')
    }
    importPollTimer = setTimeout(poll, 1500)
  }
  importPollTimer = setTimeout(poll, 1500)
}

async function showImportResultDialog() {
  const task = persistentTask.value
  if (!task?.taskId || !importCache.isCurrent()) return
  const requestId = ++resultRequest
  const current = () => requestId === resultRequest && persistentTask.value === task && importCache.isCurrent()
  try {
    const res = await request.post('/onlineapi/import/result', { taskId: task.taskId }, { silentError: true })
    if (!current()) return
    if (res?.code !== 0 || res.taskId !== task.taskId || !['completed', 'partial', 'failed'].includes(res.status)) {
      feedback.error(t('onlineSearch.importResultUnavailable'))
      return
    }
    const detail = checkedReceipt(res)
    // 同一任务的已知失败不能被另一份成功回执覆盖。
    if (detail.status === 'completed' && task.status !== 'completed') {
      importResult.value = { ...detail, ...task }
    } else {
      applyReceipt(task, detail)
      importResult.value = detail
    }
    importResultDialogVisible.value = true
  } catch (error) {
    if (current() && !error?.sessionExpiredHandled) feedback.error(t('onlineSearch.importResultUnavailable'))
  }
}

// ===== 定时任务对话框 =====
const cronDialogVisible = ref(false)
const cronSubmitting = ref(false)
const cronFormRef = ref(null)

const platformLabel = computed(() => platformMap[store.searchForm.source] || store.searchForm.source)

const cronPresets = computed(() => [
  { label: t('onlineSearch.cronDialog.everyDay3am'), value: '0 0 3 * * ?' },
  { label: t('onlineSearch.cronDialog.everyMonday3am'), value: '0 0 3 ? * MON' },
  { label: t('onlineSearch.cronDialog.everyMonth1st3am'), value: '0 0 3 1 * ?' },
  { label: t('onlineSearch.cronDialog.everyHour'), value: '0 0 * * * ?' },
])

function buildDefaultTaskName() {
  const platform = platformLabel.value
  const q = (store.searchForm.query || '').replace(/\s+/g, ' ').trim()
  const truncated = q.length > 20 ? q.slice(0, 20) + '...' : q
  return `${t('onlineSearch.cronDialog.namePrefix')}-${platform}-${truncated || t('onlineSearch.cronDialog.defaultName')}`
}

const cronForm = reactive({
  name: '',
  query: '',
  scheduleType: 'cron',
  cronSpec: '0 0 3 * * ?',
  scheduleTime: null,
})

const cronRules = {
  name: [{ required: true, message: t('onlineSearch.cronDialog.enterTaskName'), trigger: 'blur' }],
  scheduleType: [{ required: true, message: t('onlineSearch.cronDialog.selectScheduleType'), trigger: 'change' }],
  cronSpec: [
    {
      required: true,
      validator: (_rule, value, callback) => {
        if (cronForm.scheduleType !== 'cron') return callback()
        if (!value) return callback(new Error(t('onlineSearch.cronDialog.enterCronSpec')))
        const parts = value.trim().split(/\s+/)
        if (parts.length < 6 || parts.length > 7) {
          return callback(new Error(t('onlineSearch.cronDialog.cronFormatError')))
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  scheduleTime: [
    {
      required: true,
      validator: (_rule, value, callback) => {
        if (cronForm.scheduleType !== 'once') return callback()
        if (!value) return callback(new Error(t('onlineSearch.cronDialog.selectExecTimeFirst')))
        callback()
      },
      trigger: 'change',
    },
  ],
}

function openCronDialog() {
  if (!total.value) {
    feedback.warning(t('onlineSearch.cronDialog.searchFirst'))
    return
  }
  cronForm.name = buildDefaultTaskName()
  cronForm.query = store.searchForm.query
  cronForm.scheduleType = 'cron'
  cronForm.cronSpec = '0 0 3 * * ?'
  cronForm.scheduleTime = null
  cronDialogVisible.value = true
}

function resetCronForm() {
  cronFormRef.value?.resetFields()
}

async function handleCronSubmit() {
  if (!cronFormRef.value) return
  await cronFormRef.value.validate(async (valid) => {
    if (!valid) return
    cronSubmitting.value = true
    try {
      const payload = {
        name: cronForm.name,
        platform: store.searchForm.source,
        query: store.searchForm.query,
        maxResults: store.searchForm.size,
        scheduleType: cronForm.scheduleType,
        cronSpec: cronForm.scheduleType === 'cron' ? cronForm.cronSpec : undefined,
        scheduleTime: cronForm.scheduleType === 'once' ? cronForm.scheduleTime : undefined,
      }
      const res = await saveSpaceEngineCronTask(payload)
      if (res.code === 0) {
        feedback.success(t('onlineSearch.cronDialog.createSuccess'), 'space-plan-save')
        cronDialogVisible.value = false
      } else {
        feedback.error(res.msg || t('onlineSearch.cronDialog.createFailed'), 'space-plan-save')
      }
    } finally {
      cronSubmitting.value = false
    }
  })
}

// 使用 store 中的数据
const tableData = computed(() => store.tableData)
const total = computed(() => store.total)
const pageSizes = [10, 50, 100]
const stalePagination = ref(store.searchForm.page > 1)

function resetPagination() {
  store.tableData = []
  store.total = 0
  store.searchForm.page = 1
  stalePagination.value = false
}

// 只允许确认本页本轮的列表。即使改回原值，也不能沿用旧确认。
let searchRevision = 0
const importRevision = ref(0)
function invalidateImports() {
  searchRevision++
  importRevision.value = 0
}
watch([
  () => store.searchForm.source, () => store.searchForm.query, () => store.searchForm.size
], ([, , size], [, , oldSize]) => {
  invalidateImports()
  if (store.searchForm.page > 1 || (size !== oldSize && total.value > 0)) stalePagination.value = true
}, { flush: 'sync' })
watch(() => store.searchForm.page, invalidateImports, { flush: 'sync' })
// 共享列表被其他入口替换后，旧确认不能沿用。
watch([tableData, total], () => { importRevision.value = 0 }, { flush: 'sync', deep: true })

function canImport(revision) {
  return revision !== 0 && revision === importRevision.value && !importTaskRunning.value && importCache.isCurrent()
}

const quickQueries = computed(() => [
  { label: t('onlineSearch.ipSearch'), query: 'ip="1.1.1.1"' },
  { label: t('onlineSearch.domainSearch'), query: 'domain="example.com"' },
  { label: t('onlineSearch.titleSearch'), query: 'title="admin"' },
  { label: t('onlineSearch.icpSearch'), query: 'icp="ICP"' },
  { label: t('onlineSearch.portSearch'), query: 'port="3389"' },
])

async function handleSearch() {
  if (loading.value || !importCache.isCurrent()) return
  if (!pageSizes.includes(store.searchForm.size)) {
    feedback.warning(t('onlineSearch.pageSizeExceeded'))
    return
  }
  if (stalePagination.value) {
    feedback.warning(t('onlineSearch.stalePage'))
    return
  }
  if (typeof store.searchForm.query !== 'string' || !store.searchForm.query.trim()) {
    feedback.warning(t('onlineSearch.enterQuery'))
    return
  }

  invalidateImports()
  const revision = searchRevision
  loading.value = true
  try {
    const res = await request.post('/onlineapi/search', {
      platform: store.searchForm.source,
      query: store.searchForm.query,
      page: store.searchForm.page,
      pageSize: store.searchForm.size
    })
    if (revision !== searchRevision || !importCache.isCurrent()) return
    if (res.code === 0) {
      store.saveState(store.searchForm, res.list || [], res.total || 0)
      if (revision === searchRevision) importRevision.value = revision
    } else {
      feedback.error(feedbackText(res.msg, 'onlineSearch.searchFailed'))
    }
  } finally {
    loading.value = false
  }
}

function applyQuickQuery(item) {
  store.searchForm.query = item.query
}

// 数据源切换时，如果当前数量超过限制则自动调整
function handleSourceChange() {
  if (store.searchForm.source !== 'fofa' && store.searchForm.size > 100) {
    store.searchForm.size = 100
  }
}

function handleImport() {
  const revision = importRevision.value
  if (!tableData.value.length || !canImport(revision)) return
  ElMessageBox.confirm(t('onlineSearch.confirmImportCurrent', { count: tableData.value.length }), t('common.tip'))
    .then(async () => {
      if (!tableData.value.length || !canImport(revision)) return
      importLoading.value = true
      try {
        const res = await request.post('/onlineapi/import', {
          assets: tableData.value,
          platform: store.searchForm.source
        })
        if (res.code === 0 && res.taskId) {
          // 初始化常驻任务
          persistentTask.value = {
            taskId: res.taskId,
            status: 'running',
            total: tableData.value.length,
            completed: 0,
            imported: 0,
            skipped: 0,
            platform: store.searchForm.source,
            importType: 'current',
          }
          saveImportTaskToStorage()
          startImportPolling()
          feedback.success(feedbackText(res.msg, 'onlineSearch.importSubmitted'))
        } else {
          feedback.error(feedbackText(res.msg, 'onlineSearch.importFailed'))
        }
      } finally {
        importLoading.value = false
      }
    })
    .catch(() => {})
}

function handleImportAll() {
  if (!store.searchForm.query) {
    feedback.warning(t('onlineSearch.enterQueryFirst'))
    return
  }

  const revision = importRevision.value
  if (!total.value || !canImport(revision)) return
  const estimatedCount = total.value

  ElMessageBox.confirm(
    t('onlineSearch.confirmImportAll', { count: estimatedCount }),
    t('onlineSearch.importAllTitle'),
    { type: 'warning' }
  )
    .then(async () => {
      if (!total.value || !canImport(revision)) return
      importAllLoading.value = true
      try {
        const res = await request.post('/onlineapi/importAll', {
          expectedTotal: estimatedCount,
          platform: store.searchForm.source,
          query: store.searchForm.query,
          pageSize: store.searchForm.source === 'fofa' ? 500 : 100,
          maxPages: 0
        })
        if (res.code === 0 && res.taskId) {
          // 初始化常驻任务
          persistentTask.value = {
            taskId: res.taskId,
            status: 'running',
            total: estimatedCount,
            completed: 0,
            imported: 0,
            skipped: 0,
            platform: store.searchForm.source,
            importType: 'all',
          }
          saveImportTaskToStorage()
          startImportPolling()
          feedback.success(feedbackText(res.msg, 'onlineSearch.importSubmitted'))
        } else {
          feedback.error(feedbackText(res.msg, 'onlineSearch.importFailed'))
        }
      } finally {
        importAllLoading.value = false
      }
    })
    .catch(() => {})
}

function showHelpDialog() {
  helpDialogVisible.value = true
}

onMounted(() => {
  loadImportTaskFromStorage()
})

onBeforeUnmount(() => {
  invalidateImports()
  resultRequest++
  stopImportPolling()
})
</script>

<style lang="scss" scoped>
@use "./settings/lists";

.online-search-page {
  @include lists.progress;

  .import-diagnostic { margin-top: 12px; overflow-wrap: anywhere; }

  .search-card {
    margin-bottom: var(--ui-gap);

    .query-form {
      display: grid;
      grid-template-columns: 150px minmax(0, 1fr) 124px;
      gap: 14px;
      .el-form-item { margin: 0; min-width: 0; }
      .query-actions {
        grid-column: 1 / -1;
        :deep(.el-form-item__content) { gap: 8px; }
        .el-button { margin-left: 0; }
      }

      @media (max-width: 760px) {
        grid-template-columns: repeat(2, minmax(0, 1fr));
        gap: 12px;
        .query-input { grid-row: 2; grid-column: 1 / -1; }
        .query-actions .el-button { flex: 1; padding-inline: 10px; }
      }
    }

    .quick-search {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 8px;
      margin-top: 16px;
      padding-top: 14px;
      border-top: 1px solid var(--el-border-color);

      .label {
        color: var(--el-text-color-regular);
        font-size: 13px;
      }

      .quick-tag {
        cursor: pointer;
        max-width: 100%;

        &:hover {
          background: var(--el-color-primary);
          color: var(--el-color-white);
        }
      }
    }
  }

  .result-card {
    margin-bottom: 20px;

    .card-header {
      display: flex;
      justify-content: space-between;
      align-items: center;
      flex-wrap: wrap;
      gap: 8px;

      .total {
        color: var(--el-text-color-secondary);
        font-size: 14px;
      }
    }

    .pagination {
      margin-top: 20px;
      justify-content: flex-end;
    }
  }

  .syntax-help {
    p {
      overflow-wrap: anywhere;
      margin: 8px 0;
      line-height: 1.6;

      code {
        background: var(--el-fill-color-light);
        padding: 2px 6px;
        border-radius: 4px;
        color: var(--el-color-primary);
      }
    }
  }

  .cron-presets {
    margin-top: 8px;

    .preset-tag {
      cursor: pointer;
      margin-right: 8px;
      margin-bottom: 4px;

      &:hover {
        background: var(--el-color-primary);
        color: var(--el-color-white);
      }
    }
  }

  .import-result {
    .result-warning {
      color: var(--el-color-warning);
      font-weight: 600;
    }
  }
}
</style>
