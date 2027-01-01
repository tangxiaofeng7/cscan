<template>
  <el-alert v-if="denied" type="warning" :title="$t('auth.accessChanged')" :closable="false" show-icon />
  <div v-else class="container-logs-page">
    <PageHeading :title="$t('container.title')" :description="followToday ? $t(live.paused ? 'container.pausedHint' : 'container.liveHint')
      : $t('container.historyRefreshHint', { action: $t('navigation.refreshPage') })">
      <div class="log-actions">
        <LogRefresh v-if="followToday && !historyError" :state="live" @toggle="live.paused = !live.paused" />
        <el-dropdown :disabled="!canExport" @command="exportLogs">
          <el-button :disabled="!canExport">
            <Download :size="15" aria-hidden="true" />{{ $t('container.export') }}<ChevronDown :size="14" aria-hidden="true" />
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="txt">{{ $t('container.exportTxt') }}</el-dropdown-item>
              <el-dropdown-item command="json">{{ $t('container.exportJson') }}</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <el-button v-if="historyError" type="primary" @click="retryHistory">{{ $t('readState.retry') }}</el-button>
      </div>
    </PageHeading>
    <el-card class="history-layout">
      <aside class="source-sidebar" :aria-label="$t('container.containers')">
        <div class="source-heading">
          {{ $t('container.containers') }}
          <span v-if="historyFiles.length">{{ historyFiles.length }}</span>
        </div>
        <el-input v-if="historyFiles.length > 8" v-model="containerQuery" clearable
          :aria-label="$t('container.searchContainer')" :placeholder="$t('container.searchContainer')">
          <template #prefix><Search :size="15" aria-hidden="true" /></template>
        </el-input>
        <div class="container-list">
          <button v-for="file in visibleFiles" :key="file.name" type="button"
            :aria-pressed="file.name === historyContainer" @click="selectContainer(file.name)">
            <Container :size="16" aria-hidden="true" />
            <span>{{ file.name }}</span>
          </button>
          <p v-if="!visibleFiles.length && !historyLoading && !historyError" role="status">
            {{ $t(historyFiles.length ? 'container.noMatchingContainer' : 'container.noArchive') }}
          </p>
        </div>
      </aside>
      <section class="history-reader" :aria-label="$t('container.title')">
        <div class="output-heading">
          <div class="output-identity">
            <Terminal :size="17" aria-hidden="true" />
            <strong v-if="historyContainer">{{ historyContainer }}</strong>
            <span>{{ $t('container.dockerOutput') }}</span>
          </div>
          <el-button class="open-worker-logs" aria-haspopup="dialog" @click="logDrawer.open('', $event.currentTarget)">
            <Server :size="15" aria-hidden="true" />{{ $t('worker.workerLogPanel') }}
          </el-button>
        </div>
        <div v-if="workerOutput" class="worker-hint">
          <Info :size="15" aria-hidden="true" />
          <span>
            {{ $t('container.workerOutputHint') }}
            <el-button v-if="hiddenDebugCount" link type="primary" class="show-debug" @click="levelFilter = 'all_debug'">
              {{ $t('container.showDebug', { count: hiddenDebugCount }, hiddenDebugCount) }}
            </el-button>
          </span>
        </div>
        <div class="history-controls">
          <div class="history-source">
            <el-select v-model="historyDate" :disabled="!logDates.length" :aria-label="$t('container.selectDate')"
              :placeholder="$t('container.selectDate')" @change="loadHistoryFiles()">
              <template #prefix><CalendarDays :size="16" aria-hidden="true" /></template>
              <el-option v-for="d in logDates" :key="d" :label="d" :value="d" />
            </el-select>
            <el-select v-model="historyContainer" class="container-select" filterable :disabled="!historyFiles.length"
              :aria-label="$t('container.selectContainer')" :placeholder="$t('container.selectContainer')" @change="loadHistoryLogs">
              <template #prefix><Container :size="16" aria-hidden="true" /></template>
              <el-option v-for="f in historyFiles" :key="f.name" :label="f.name" :value="f.name" />
            </el-select>
            <el-select v-model="historyTail" :aria-label="$t('container.lineCount')" :disabled="!historyContainer" @change="loadHistoryLogs">
              <template #prefix><ListOrdered :size="16" aria-hidden="true" /></template>
              <el-option v-for="count in [200, 500, 1000, 5000]" :key="count"
                :label="$t('container.lineLimit', { count })" :value="count" />
            </el-select>
          </div>
          <LogFilters ref="filters" v-model:keyword="searchKeyword" v-model:level="levelFilter" group-errors />
        </div>
        <LogViewer v-model:full="rawMode" class="viewer" :label="$t('container.title') + ' ' + historyContainer"
          raw :live="followToday" :lines="filteredLines" :keyword="searchKeyword" :level="levelFilter" :loading="historyLoading"
          :empty-text="$t(readCount ? 'container.onlyLogReads' : historyLines.length ? 'container.noMatches' : 'container.noLogs')">
          <template #status>
            <div class="history-info">
              <strong class="line-count">{{ $t('container.visibleLines', { count: historyLoading || historyError ? '—' : filteredLines.length }) }}</strong>
              <span v-if="historyTotal" class="history-meta">
                {{ historyTruncated
                  ? $t('container.loadedTail', { total: historyTotal, count: historyLines.length }, historyLines.length)
                  : $t('container.historyTotal', { count: historyTotal }, historyTotal) }}
              </span>
              <el-button v-if="readCount" link type="primary" class="toggle-log-reads" :aria-pressed="showLogReads"
                @click="showLogReads = !showLogReads">
                {{ $t(showLogReads ? 'container.hideLogReads' : 'container.showLogReads', { count: readCount }, readCount) }}
              </el-button>
            </div>
          </template>
          <template v-if="historyError" #error>
            <el-alert class="read-failure" :data-stage="failedStage" type="error"
              :title="historyErrorMessage" :closable="false" show-icon>
              <div v-if="canReloadDates" class="log-directory-recovery">
                <span>{{ $t('container.reloadHint') }}</span>
                <el-button class="reload-log-dates" plain @click="reloadLogDates">{{ $t('container.reloadDates') }}</el-button>
              </div>
            </el-alert>
          </template>
          <template #empty>
            <el-button v-if="historyLines.length && !readCount" @click="showAvailableLogs">
              {{ $t(onlyDebug ? 'container.allWithDebug' : 'logViewer.clear') }}
            </el-button>
          </template>
        </LogViewer>
      </section>
    </el-card>
    <WorkerLogDrawer ref="logDrawer" @denied="revoke" />
  </div>
</template>

<script setup>
import { computed, ref, shallowRef, watch } from 'vue'
import { CalendarDays, ChevronDown, Container, Download, Info, ListOrdered, Search, Server, Terminal } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import PageHeading from '@/components/common/PageHeading.vue'
import LogFilters from '@/components/logs/LogFilters.vue'
import LogRefresh from '@/components/logs/LogRefresh.vue'
import LogViewer from '@/components/logs/LogViewer.vue'
import WorkerLogDrawer from '@/components/logs/WorkerLogDrawer.vue'
import { getLogDates, getLogFiles, getLogHistory } from '@/api/container'
import { checkedLogResponse, useLogRefresh } from '@/composables/useLogRefresh'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useUserStore } from '@/stores/user'
import { isLogRead, parseHistoryLine } from '@/utils/containerLog'
import { filterLogLines, stripAnsi } from '@/utils/logEntry'
import { responseCode, useAdminAccess } from './settings/saveFeedback'

const { t } = useI18n()
const logDrawer = ref(null)
const filters = ref(null)
const containerQuery = ref('')
const searchKeyword = ref('')
const levelFilter = ref('all')
const rawMode = ref(false)
const logDates = ref([])
const shanghai = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai' })
const today = () => shanghai.format(new Date())
const followToday = ref(true)
const historyDate = ref('')
const historyFiles = ref([])
const historyContainer = ref('')
const visibleFiles = computed(() => {
  const query = containerQuery.value.trim().toLowerCase()
  return historyFiles.value.filter(file => file.name.toLowerCase().includes(query))
})
const historyTail = ref(500)
const historyLines = shallowRef([])
const historyTotal = ref(0)
const historyTruncated = ref(false)
const historyLoading = ref(true)
const failedStage = ref('')
const historyError = computed(() => !!failedStage.value)
const canReloadDates = computed(() => !historyLoading.value &&
  (failedStage.value === 'files' || failedStage.value === 'history'))
const historyErrorMessage = computed(() => failedStage.value ? t(`container.readError.${failedStage.value}`) : '')
const loadedHistory = ref(null)
const showLogReads = ref(false)
const matchingLines = computed(() => filterLogLines(historyLines.value, searchKeyword.value, levelFilter.value, true))
// 原文和显式检索始终包括日志查询本身，导出与当前可见结果一致。
const withoutReads = computed(() => rawMode.value || searchKeyword.value.trim()
  ? matchingLines.value : matchingLines.value.filter(line => !isLogRead(line)))
const readCount = computed(() => matchingLines.value.length - withoutReads.value.length)
const filteredLines = computed(() => showLogReads.value ? matchingLines.value : withoutReads.value)
// 部署名和任务前缀只用于显示级别说明，不用于关联或查询节点。
const workerOutput = computed(() => /(?:^|[._-])worker(?:[._-]|$)/i.test(historyContainer.value) ||
  historyLines.value.some(line => line.body.includes('[Task:')))
const hiddenDebugCount = computed(() => levelFilter.value === 'all'
  ? filterLogLines(historyLines.value, searchKeyword.value, 'DEBUG').length : 0)
const onlyDebug = computed(() => historyLines.value.every(line => line.level === 'DEBUG'))
let historySeq = 0
let lastContainer = ''

function showAvailableLogs(event) {
  if (event.detail === 0) filters.value?.focusSearch()
  searchKeyword.value = ''
  levelFilter.value = onlyDebug.value ? 'all_debug' : 'all'
}

function selectContainer(name) {
  if (!active() || name === historyContainer.value) return
  historyContainer.value = name
  return loadHistoryLogs()
}

function resetHistory() {
  ++historySeq
  loadedHistory.value = null
  historyLines.value = []
  historyTotal.value = 0
  historyTruncated.value = false
  historyLoading.value = false
  failedStage.value = ''
}

watch(historyDate, date => {
  followToday.value = !date || date === today()
  historyContainer.value = ''
  historyFiles.value = []
  resetHistory()
}, { flush: 'sync' })
watch(historyContainer, name => {
  if (name) lastContainer = name
  showLogReads.value = false
  resetHistory()
}, { flush: 'sync' })
watch(historyTail, () => { if (historyContainer.value) resetHistory() }, { flush: 'sync' })
// 权限或登录批次变化后，连同筛选条件和目录一起清理，不复用原页面。
const access = useAdminAccess(useUserStore(), '/worker-logs', () => {
  resetHistory()
  logDates.value = []
  historyDate.value = ''
  historyFiles.value = []
  historyContainer.value = ''
  lastContainer = ''
  containerQuery.value = ''
  historyTail.value = 500
  searchKeyword.value = ''
  levelFilter.value = 'all'
  rawMode.value = false
})
const { denied, active, revoke } = access
const live = useLogRefresh(() => followToday.value && !historyError.value && !denied.value &&
  !historyLoading.value && (!historyContainer.value || !!loadedHistory.value), poll, access, () => logDrawer.value?.visible)

function completeResponse(stage, meta, payload) {
  if (meta.partial) return false
  if (stage !== 'history') {
    return !meta.hasMore && (meta.total === undefined || meta.total === payload[stage]?.length)
  }
  const count = payload.lines?.length
  return (meta.total === undefined || meta.total === payload.total) &&
    (meta.returned === undefined || meta.returned === count) &&
    (meta.truncated === undefined || meta.truncated === (payload.total > count))
}

function payloadFor(stage, res) {
  const payload = checkedLogResponse(res)
  if (!completeResponse(stage, res, payload) ||
      (res !== payload && !completeResponse(stage, payload, payload))) {
    throw new TypeError('Incomplete logs')
  }
  return payload
}

async function readHistory(stage, fetchData, apply) {
  if (!active()) return
  resetHistory()
  const seq = historySeq
  historyLoading.value = true
  try {
    const res = await fetchData()
    if (seq !== historySeq || !active()) return
    await apply(payloadFor(stage, res))
  } catch (error) {
    if (seq !== historySeq || !active()) return
    if ([401, 403].includes(responseCode(error))) return revoke()
    failedStage.value = stage
  } finally {
    if (seq === historySeq) historyLoading.value = false
  }
}

function retryHistory() {
  if (historyLoading.value) return
  if (!historyDate.value) return loadLogDates()
  if (!historyContainer.value) return loadHistoryFiles()
  return loadHistoryLogs()
}

function reloadLogDates() {
  if (canReloadDates.value) return loadLogDates()
}

function validDate(value) {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return false
  const date = new Date(value + 'T00:00:00Z')
  return Number.isFinite(date.getTime()) && date.toISOString().slice(0, 10) === value
}

function sortedDates({ dates }) {
  if (!Array.isArray(dates) || !dates.every(validDate) ||
      new Set(dates).size !== dates.length) throw new TypeError('Invalid log dates')
  return [...dates].sort().reverse()
}

function checkedFiles({ files }, date) {
  if (!Array.isArray(files) ||
      files.some(file => typeof file?.name !== 'string' || !file.name.trim() ||
        (file.date !== undefined && file.date !== date)) ||
      new Set(files.map(file => file.name)).size !== files.length) throw new TypeError('Invalid log files')
  return files
}

async function loadLogDates(preferredDate = '', preferredContainer = '') {
  logDates.value = []
  historyDate.value = ''
  return readHistory('dates', getLogDates, res => {
    logDates.value = sortedDates(res)
    if (logDates.value.length) {
      historyDate.value = logDates.value.includes(preferredDate) ? preferredDate : logDates.value[0]
      return loadHistoryFiles(historyDate.value === preferredDate ? preferredContainer : '')
    }
  })
}

async function loadHistoryFiles(preferredContainer = lastContainer) {
  containerQuery.value = ''
  historyContainer.value = ''
  historyFiles.value = []
  if (!historyDate.value) return
  const date = historyDate.value
  return readHistory('files', () => getLogFiles(date), res => {
    historyFiles.value = checkedFiles(res, date)
    if (historyFiles.value.length) {
      historyContainer.value = historyFiles.value.find(file => file.name === preferredContainer)?.name ?? historyFiles.value[0].name
      return loadHistoryLogs()
    }
  })
}

async function loadHistoryLogs() {
  if (!historyDate.value || !historyContainer.value) return
  const query = { date: historyDate.value, name: historyContainer.value, tail: historyTail.value }
  return readHistory('history', () => getLogHistory(query), res => applyHistory(prepareHistory(query, res)))
}

function prepareHistory(query, { lines, total }) {
  if (!Array.isArray(lines) || !lines.every(line => typeof line === 'string') ||
      !Number.isSafeInteger(total) || total < lines.length || (total > 0 && !lines.length) ||
      lines.length > query.tail) throw new TypeError('Invalid log history')
  const entries = lines.map((source, index) => ({
    ...parseHistoryLine(source, query.name),
    number: total - lines.length + index + 1,
    source: stripAnsi(source)
  }))
  return { query, entries, total }
}

function applyHistory({ query, entries, total }) {
  historyLines.value = entries
  historyTotal.value = total
  historyTruncated.value = total > entries.length
  loadedHistory.value = query
}

// 归档正文可能跨多个分片。先检查目录，有变化才重读，不用文本去重。
async function poll(signal) {
  const date = today()
  const rollover = date !== historyDate.value
  let dates = logDates.value
  if (rollover) {
    dates = sortedDates(payloadFor('dates', await getLogDates(signal)))
    if (!dates.includes(date) || signal.aborted || !active()) return
  }
  const files = checkedFiles(payloadFor('files', await getLogFiles(date, signal)), date)
  if (signal.aborted || !active()) return
  const name = historyContainer.value || files[0]?.name
  const file = files.find(item => item.name === name)
  if (!file) {
    if (!rollover && name) throw new Error('Log archive unavailable')
    return () => { logDates.value = dates }
  }
  const previous = historyFiles.value.find(item => item.name === name)
  if (!rollover && previous && loadedHistory.value && Number.isSafeInteger(file.size) &&
      file.size === previous.size && file.modTime && file.modTime === previous.modTime) {
    return () => { historyFiles.value = files }
  }
  const query = { date, name, tail: historyTail.value }
  // 跨日切换会清空旧窗口，必须先完整校验新日期的正文。
  const snapshot = prepareHistory(query, payloadFor('history', await getLogHistory(query, signal)))
  return () => {
    logDates.value = dates
    historyDate.value = date
    historyContainer.value = name
    applyHistory(snapshot)
    historyFiles.value = files
  }
}

const canExport = computed(() => !!loadedHistory.value && !historyError.value && !live.stale &&
  !historyLoading.value && filteredLines.value.length > 0)
function exportLogs(fmt) {
  if (!active() || !canExport.value) return
  const lines = filteredLines.value
  let blob, filename
  const baseName = `${loadedHistory.value.date}_${loadedHistory.value.name}`
  if (fmt === 'json') {
    const entries = lines.map(({ preview, source, number, ...entry }) => entry)
    blob = new Blob([JSON.stringify(entries, null, 2)], { type: 'application/json' })
    filename = `${baseName}.json`
  } else {
    const keyword = searchKeyword.value.trim().toLowerCase()
    blob = new Blob([lines.map(l => {
      if (rawMode.value) return l.source
      const parts = [l.timestamp || l.time, l.level ? `[${l.level}]` : '', l.body]
      const formatted = parts.filter(Boolean).join(' ')
      return keyword && !formatted.toLowerCase().includes(keyword) && l.source.toLowerCase().includes(keyword)
        ? l.source : formatted
    }).join('\n')], { type: 'text/plain' })
    filename = `${baseName}.txt`
  }
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

usePageRefresh(() => loadLogDates(historyDate.value, historyContainer.value))
loadLogDates()
</script>

<style scoped lang="scss">
.container-logs-page {
  display: flex;
  flex-direction: column;
  gap: var(--ui-gap);
  height: 100%;
  min-height: 470px;

  .page-heading { margin-bottom: 0; }
  .history-layout, :deep(.el-card__body) {
    display: flex;
    flex: 1;
    min-width: 0;
    min-height: 0;
  }
  .history-layout { container-type: inline-size; }
  :deep(.el-card__body) { padding: 0; }
}
.source-sidebar, .history-reader {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}
.source-sidebar {
  width: clamp(185px, 19%, 260px);
  padding: 14px 10px;
  border-right: 1px solid var(--ui-border);
  background: var(--el-fill-color-lighter);
}
.source-heading, .output-heading, .output-identity, .worker-hint, .container-list button {
  display: flex;
  align-items: center;
  gap: 8px;
  svg { flex: none; }
}
.source-heading {
  min-height: 32px;
  padding-inline: 8px;
  font-weight: 600;
  span { font-size: 12px; font-weight: 400; color: var(--ui-muted); }
}
.container-list {
  overflow-y: auto;
  overscroll-behavior: contain;
  p { padding: 0 8px; color: var(--ui-muted); }
  button {
    width: 100%;
    min-height: 40px;
    padding: 8px 10px;
    margin-bottom: 3px;
    text-align: left;
    background: transparent;
    border: 0;
    border-radius: var(--el-border-radius-base);
    cursor: pointer;
    font: 13px/1.6 var(--style-font-mono, monospace);
    color: var(--ui-text);
    overflow-wrap: anywhere;
    &:hover { background: var(--ui-soft); }
    &:focus-visible { outline: 2px solid var(--ui-ink); outline-offset: -2px; }
    &[aria-pressed=true] {
      background: var(--el-color-primary-light-9);
      color: var(--ui-ink);
      box-shadow: inset 3px 0 var(--ui-primary);
      font-weight: 600;
    }
  }
}
.history-reader { flex: 1; padding: 14px; }
.output-heading { flex-wrap: wrap; justify-content: space-between; }
.output-identity {
  flex-wrap: wrap;
  min-width: 0;
  overflow-wrap: anywhere;
  strong { font: 600 14px/1.5 var(--style-font-mono, monospace); }
  span { font-size: 12px; color: var(--ui-muted); }
}
.worker-hint {
  align-items: flex-start;
  color: var(--ui-muted);
  font-size: 13px;
  line-height: 1.6;
  svg { margin-top: 3px; }
  .show-debug { vertical-align: baseline; font-size: inherit; }
}
.log-actions, .log-directory-recovery, .history-info {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 12px;
}
.line-count { color: var(--el-text-color-primary); }
.toggle-log-reads { font-size: inherit; }
.history-controls, .history-source {
  display: grid;
  align-items: center;
  gap: 8px;
}
.history-controls { grid-template-columns: 300px minmax(0, 1fr); }
.history-source {
  grid-template-columns: 158px minmax(0, 1fr);
  .el-select { min-width: 0; }
  .container-select { display: none; }
}
.viewer { flex: 1; min-height: 180px; }
.viewer .read-failure {
  align-items: flex-start;
  overflow-y: auto;
  overflow-wrap: anywhere;
}
.log-directory-recovery { line-height: 1.6; }
@container (max-width: 925px) {
  .history-controls { grid-template-columns: minmax(0, 1fr); }
}
@container (max-width: 800px) {
  .source-sidebar { display: none; }
  .history-source {
    grid-template-columns: 158px minmax(0, 1fr) 134px;
    .container-select { display: block; }
  }
  .output-identity strong { display: none; }
}
@container (max-width: 540px) {
  .history-reader { padding: 10px; gap: 8px; }
  .history-source {
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
    .container-select { grid-column: 1 / -1; grid-row: 2; }
  }
}
@container (max-width: 332px) {
  .history-source :deep(.el-select__prefix) { display: none; }
  .output-identity svg { display: none; }
  .open-worker-logs { padding-inline: 7px; }
}
@media (max-width: 768px) {
  .container-logs-page { min-height: 620px; }
}
</style>
