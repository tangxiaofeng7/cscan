<template>
  <el-card shadow="never" class="report-index">
    <div v-if="allowed" class="report-toolbar">
      <div class="index-heading">
        <h2 ref="heading" tabindex="-1">{{ t('report.taskReports') }}</h2>
        <span v-if="!failed && !loading && !lost" class="index-total" aria-live="polite">{{ t('report.recordCount', { count: total }) }}</span>
      </div>
      <el-input ref="searchBox" v-model="name" :placeholder="searchLabel" :aria-label="searchLabel" autocomplete="off"
        :maxlength="128" clearable @keydown.enter="onSearchKey" @clear="search">
        <template #append>
          <el-button :icon="Search" :aria-label="t('common.search')" @click="search" />
        </template>
      </el-input>
      <el-select v-model="status" :empty-values="[null, undefined]" :aria-label="t('report.taskStatus')"
        :placeholder="t('task.filterStatus')" @change="search">
        <el-option :label="t('task.filterStatus')" value="" />
        <el-option v-for="state in taskStatusFilters" :key="state" :label="taskStatusText(state, t)" :value="state" />
      </el-select>
      <el-button v-if="filtered && rows.length" @click="clearFilters">{{ t('common.reset') }}</el-button>
    </div>
    <p v-if="allowed && filterNotice" role="status">
      <span class="filter-notice">{{ t(filterNotice) }}</span>
      <el-button v-if="lost" link type="primary" @click="clearFilters">{{ t('report.clearFilter') }}</el-button>
    </p>
    <el-alert v-if="failed" type="warning" show-icon :closable="false" :title="t(failed)">
      <el-button v-if="allowed" link type="primary" @click="load(page, $event.detail === 0)">{{ t('asset.attackSurface.retry') }}</el-button>
    </el-alert>
    <template v-else-if="allowed && !lost">
      <div v-if="!rows.length" class="empty-list" role="status">
        <template v-if="loading">{{ t('report.loadingReport') }}</template>
        <template v-else-if="filtered">
          {{ t('report.noMatches') }}
          <el-button link type="primary" @click="clearFilters">{{ t('report.clearFilter') }}</el-button>
        </template>
        <template v-else>
          <Files :size="28" aria-hidden="true" />
          {{ t(saved ? 'report.noSaved' : 'report.noTasks') }}
        </template>
      </div>
      <table v-else ref="table" :aria-label="t('report.taskReports')">
        <thead>
          <tr>
            <th scope="col">{{ t(saved ? 'report.savedName' : 'report.taskName') }}</th>
            <th scope="col" class="report-status">{{ t('report.taskStatus') }}</th>
            <th v-for="field in metrics" :key="field.key" scope="col" class="metric">{{ t(field.label) }}</th>
            <th scope="col" class="report-time">{{ t(timeLabel) }}</th>
            <th scope="col" class="report-action">{{ t('common.operation') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, index) in rows" :key="row.taskId || index">
            <td v-if="row.invalid" colspan="7" class="invalid-report">{{ t('report.invalidRow') }}</td>
            <template v-else>
              <th scope="row" class="report-title">
                <FileText class="record-icon" :size="17" aria-hidden="true" />
                <div>
                  <span class="task-name" :title="row.taskName">{{ row.taskName }}</span>
                  <span class="task-target" :title="row.target || row.taskId">{{ row.target || row.taskId }}</span>
                </div>
              </th>
              <td class="report-status">
                <el-tag :type="taskStatusType(row.status)" size="small" disable-transitions>{{ taskStatusText(row.status, t) }}</el-tag>
                <span v-if="row.archived" class="archive-label">{{ t('report.archived') }}</span>
              </td>
              <td v-for="field in metrics" :key="field.key" class="metric"
                :class="{ findings: field.key === 'vulCount' && row.vulCount > 0 }">
                <span class="field-label">{{ t(field.label) }}</span>
                {{ row[field.key]?.toLocaleString(locale) ?? '—' }}
              </td>
              <td class="report-time">
                <span class="field-label">{{ t(timeLabel) }}</span>
                <time>{{ row.time || '—' }}</time>
              </td>
              <td class="report-action">
                <el-button type="primary" link class="open-report" :data-task="row.taskId"
                  :aria-label="actionLabel(row, openLabel(row))" @click="open(row, $event)">{{ t(openLabel(row)) }}</el-button>
                <el-button v-if="row.exportable" link class="row-download" :loading="downloading === row.taskId"
                  :disabled="!!downloading" :aria-label="actionLabel(row, row.source === 'current' ? 'report.exportReference' : 'report.exportExcel')"
                  @click="download(row)">
                  <Download :size="15" aria-hidden="true" />{{ t('report.quickExport') }}
                </el-button>
              </td>
            </template>
          </tr>
        </tbody>
      </table>
      <el-pagination v-if="total > pageSize" :current-page="page" :page-size="pageSize" :total="total"
        layout="prev, pager, next" :pager-count="5" @current-change="turnPage" />
    </template>
  </el-card>
</template>

<script setup>
import { computed, nextTick, ref, watch, onBeforeUnmount, shallowRef, toRaw } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Download, Files, FileText, Search } from 'lucide-vue-next'
import { feedback } from '@/utils/feedback'
import { successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useUserStore } from '@/stores/user'
import { getReportHistory, getReportDetail } from '@/api/report'
import { taskStatusFilters, taskStatusText, taskStatusType } from '@/utils/taskStatus'
import { clearTaskFilters, readTaskFilters, saveTaskFilters, unavailableTaskFilters } from '@/utils/taskListQuery'
import { downloadMessage, reportFailure } from './errors'
import { exportVersion } from './exportVersion'
import { reportLabels } from './labels'
import { canExportVersion, matchesPreview } from './preview'
import { reportListQuery, taskReportRow } from './listQuery'

const route = useRoute()
const router = useRouter()
const emit = defineEmits(['open', 'loaded'])
const { t, locale } = useI18n()
const metrics = [
  { key: 'assetCount', label: 'report.summaryAssets' },
  { key: 'vulCount', label: 'report.summaryVulns' },
  { key: 'dirScanCount', label: 'report.summaryPaths' }
]
const user = useUserStore()
const locked = ref(false)
const permitted = computed(() => user.token !== '' && user.canAccess('/report'))
const allowed = computed(() => permitted.value && !locked.value)
const canListTasks = computed(() => user.canAccess('/task'))
const saved = ref(!canListTasks.value)
const searchLabel = computed(() => t(saved.value ? 'report.searchSaved' : 'report.searchTask'))
const timeLabel = computed(() => saved.value ? 'report.generatedAt' : 'report.createdAt')
const searchBox = ref(null)
const heading = ref(null)
const table = ref(null)
const status = ref('')
const name = ref('')
const query = ref('')
const filterRef = ref('')
const filterNotice = ref('')
const loading = ref(false)
const downloading = ref('')
const failed = ref('')
const rows = shallowRef([])
const total = ref(0)
const page = ref(1)
const pageSize = 15
const lost = computed(() => filterNotice.value === 'task.lostFilters')
const filtered = computed(() => !!(query.value || status.value))
let sequence = 0
let disposed = false
let keyboardPagePath = ''

function openLabel(row) {
  if (!row.exportable) return 'report.preview'
  return row.source === 'current' ? 'report.openReference' : 'report.openTask'
}

function actionLabel(row, key) {
  return [t(key), row.taskName, row.taskId].join(' · ')
}

function clearRows() {
  ++sequence
  rows.value = []
  total.value = 0
  downloading.value = ''
  loading.value = false
  failed.value = ''
}

function revoke(expired = false) {
  clearRows()
  emit('loaded', false)
  locked.value = true
  failed.value = expired ? 'error.sessionExpired' : 'report.forbidden'
  query.value = name.value = status.value = filterRef.value = filterNotice.value = ''
  page.value = 1
  clearTaskFilters()
}

function active() {
  if (disposed || !allowed.value || route.path !== '/report') return false
  if (user.isCurrentLogin?.() !== false) return true
  revoke(true)
  return false
}

function onSearchKey(event) {
  if (event.isComposing || event.repeat) return
  event.preventDefault()
  search()
}

function search() {
  if (!active()) return
  query.value = name.value = name.value.trim()
  const token = saveTaskFilters(user, { name: query.value, orgId: '', tags: [] })
  filterRef.value = query.value ? token || unavailableTaskFilters : ''
  load(1)
}

function clearFilters(event) {
  if (!active()) return
  if (event?.detail === 0) searchBox.value?.focus()
  name.value = status.value = ''
  search()
}

function open(row, event) {
  if (!active() || row.invalid || !rows.value.includes(toRaw(row))) return
  const detail = { taskId: row.taskId }
  if (row.versionId) detail.versionId = row.versionId
  emit('open', detail, event.detail === 0)
}

async function download(row) {
  if (!active() || downloading.value || !rows.value.includes(toRaw(row)) || !row.exportable) return
  const id = sequence
  const isCurrent = () => id === sequence && active()
  downloading.value = row.taskId
  try {
    let data = row
    if (!row.versionId) {
      const params = { taskId: row.taskId, refresh: false }
      const result = await getReportDetail(params)
      if (!isCurrent()) return
      if (result?.code !== 0 || !result.data) throw result
      if (!matchesPreview(result.data, params)) throw Object.assign(new Error('Task report mismatch'), { code: 409 })
      data = result.data
      if (!canExportVersion(data) || data.source !== row.source || data.status !== row.status) {
        feedback.warning(t('report.checkBeforeExport'))
        return
      }
    }
    if (await exportVersion(data, isCurrent) && isCurrent()) feedback.success(t('report.exportSuccess'))
  } catch (error) {
    if (!isCurrent()) return
    const issue = reportFailure(error)
    if (issue === 'report.forbidden' || issue === 'error.sessionExpired') revoke(issue === 'error.sessionExpired')
    else if (issue === 'report.versionMismatch' || issue === 'report.notFound') {
      rows.value = rows.value.map(item => item.taskId === row.taskId ? { invalid: true } : item)
      feedback.error(t(issue))
    } else feedback.error(downloadMessage(error, reportLabels(locale.value), t))
  } finally {
    if (id === sequence) downloading.value = ''
  }
}

function turnPage(next) {
  const trigger = document.activeElement
  return load(next, trigger?.matches('.report-index .el-pagination :focus-visible'))
}

function load(next, keyboard = false) {
  if (!active()) return
  clearRows()
  const params = reportListQuery({ page: String(next), status: status.value, reportFilters: filterRef.value })
  filterNotice.value = filterRef.value === unavailableTaskFilters ? 'task.temporaryFilters' : ''
  const path = router.resolve({ query: params }).fullPath
  if (path === route.fullPath) return fetchRows(next, keyboard)
  keyboardPagePath = keyboard ? path : ''
  return router.replace({ query: params })
}

usePageRefresh(() => {
  if (!active()) return
  if (lost.value) return load(1)
  clearRows()
  return fetchRows(page.value)
})

async function fetchRows(next, keyboard = false) {
  if (!active()) return
  const id = sequence
  page.value = next
  loading.value = true
  try {
    const result = await getReportHistory({
      kind: 'task', byTask: true, page: next, pageSize,
      ...(query.value && { keyword: query.value }), ...(status.value && { status: status.value })
    })
    if (id !== sequence || !active()) return
    if (!successfulResponse(result)) throw result?.code === 0 ? result.data : result
    const { scope, list, total: count } = result.data ?? result
    if (scope === 'tasks' && !canListTasks.value) return revoke()
    if (!['saved', 'tasks'].includes(scope) || !Array.isArray(list) || list.length > pageSize ||
        !Number.isSafeInteger(count) || count < list.length ||
        (count > (next - 1) * pageSize && !list.length)) throw new Error('Invalid report list')
    const last = Math.max(1, Math.ceil(count / pageSize))
    if (next > last) return load(last, keyboard)
    saved.value = scope === 'saved'
    const items = list.map(row => taskReportRow(row, saved.value))
    const ids = items.filter(row => !row.invalid).map(row => row.taskId)
    if (new Set(ids).size !== ids.length) throw new Error('Duplicate task report')
    rows.value = items
    total.value = count
  } catch (error) {
    if (id !== sequence || !active()) return
    const issue = reportFailure(error)
    if (issue === 'report.forbidden' || issue === 'error.sessionExpired') revoke(issue === 'error.sessionExpired')
    else failed.value = issue
  } finally {
    if (id === sequence) {
      loading.value = false
      emit('loaded', !failed.value)
      // 分页和重试控件随旧结果卸载。用户已移到别处时不要抢回焦点。
      if (keyboard) {
        await nextTick()
        if (id === sequence && active() && document.activeElement === document.body) {
          const target = table.value?.querySelector('.open-report') || heading.value
          target?.focus()
        }
      }
    }
  }
}

watch([() => user.token, () => user.userId, () => user.loginSessionId, () => user.loginRevision,
  () => user.role, permitted, canListTasks], () => revoke(user.token === ''), { flush: 'sync' })
watch(() => route.fullPath, () => {
  const keyboard = keyboardPagePath === route.fullPath
  keyboardPagePath = ''
  if (locked.value) return
  clearRows()
  const raw = route.query
  if (!active() || 'taskId' in raw || 'versionId' in raw || 'search' in raw) return
  const params = reportListQuery(raw)
  status.value = params.status || ''
  const token = params.reportFilters
  const temporary = token === unavailableTaskFilters && token === filterRef.value && !!query.value
  const stored = token && readTaskFilters(user, token)
  const restored = stored && !stored.orgId && !stored.tags.length && stored.name.trim()
  if (!temporary) query.value = name.value = restored || ''
  filterRef.value = query.value ? token : ''
  filterNotice.value = temporary ? 'task.temporaryFilters' : ''
  if ('reportFilters' in raw && !query.value) {
    page.value = 1
    filterNotice.value = 'task.lostFilters'
    return
  }
  fetchRows(Number(params.page || 1), keyboard)
}, { immediate: true })
onBeforeUnmount(() => { disposed = true; sequence++ })
</script>

<style scoped lang="scss">
.report-index { container: report-index / inline-size; }
.report-toolbar, .index-heading { display: flex; align-items: center; gap: 10px; }
.report-toolbar { flex-wrap: wrap; margin-bottom: var(--ui-gap); }
.index-heading { margin-inline-end: auto; }
.index-total, .filter-notice, .empty-list, .invalid-report {
  color: var(--ui-muted);
  font-size: 13px;
  line-height: 1.6;
}
h2 { margin: 0; font-size: 15px; font-weight: 600; color: var(--ui-text); }
.report-toolbar .el-input { width: min(100%, 300px); }
.report-toolbar .el-select { width: 155px; }
.report-toolbar :deep(.el-input-group__append .el-button) { padding-inline: 12px; }
.empty-list { display: grid; justify-items: center; gap: 12px; padding-block: 56px; }
table {
  width: 100%;
  table-layout: fixed;
  border-spacing: 0;
  color: var(--ui-text);
  font-size: 14px;
  line-height: 1.5;
}
th, td {
  box-sizing: border-box;
  padding: 12px;
  border-bottom: 1px solid var(--ui-border);
  text-align: start;
  font-weight: 400;
}
thead th {
  padding-block: 10px;
  font-weight: 500;
  font-size: 13px;
  background: var(--el-fill-color-light);
  color: var(--el-text-color-regular);
}
tbody tr:hover { background: var(--el-fill-color-lighter); }
thead .report-status { width: 155px; }
thead .metric { width: 8.5%; }
thead .report-time { width: 184px; }
thead .report-action { width: 208px; }
.metric { text-align: end; padding-inline: 7px; }
td.metric { font-weight: 500; }
.findings { color: color-mix(in srgb, var(--el-color-danger), var(--ui-text) 27%); }
.report-time { padding-inline-start: 18px; font-size: 13px; }
td.report-time { color: var(--el-text-color-regular); }
.report-action { text-align: end; }
.report-action .el-button { min-height: 32px; padding-inline: 2px; }
.report-action .el-button + .el-button { margin-inline-start: 10px; }
.row-download :deep(span) { gap: 5px; }
.index-heading h2:focus-visible, .open-report:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
tbody tr:focus-within { background: var(--el-fill-color-light); }
.field-label { display: none; }
.record-icon { float: left; margin-top: 2px; color: var(--ui-ink); }
.report-title div { margin-inline-start: 26px; }
.task-name, .task-target { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.task-name { font-weight: 550; }
.task-target, .archive-label { font-size: 12px; color: var(--ui-muted); margin-top: 3px; }
.archive-label { display: block; }
.el-pagination { margin-top: var(--ui-gap); justify-content: end; max-width: 100%; overflow: auto; }

// Reflow the same controls so changing viewport does not move keyboard focus.
@container report-index (max-width: 930px) {
  table, tbody { display: block; }
  thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(100%); }
  tbody tr {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr)) minmax(182px, 1fr);
    align-items: center;
    gap: 9px 0;
    padding: 14px 4px;
    border-top: 1px solid var(--ui-border);
  }
  tbody tr > :is(th, td) {
    display: block;
    min-width: 0;
    width: auto;
    border: none;
    padding: 0;
  }
  .report-title, .report-time { grid-column: 1 / 4; padding-inline: 0; }
  .invalid-report { grid-column: 1 / -1; }
  .report-status, .report-action { grid-column: 4; text-align: end; }
  .report-action { grid-row: 2; }
  .metric { text-align: start; padding-inline: 0; }
  .field-label { display: inline; margin-inline-end: 5px; font-size: 12px; color: var(--ui-muted); font-weight: 400; }
  .el-pagination { flex-wrap: wrap; justify-content: center; }
}
@container report-index (max-width: 755px) {
  .report-toolbar { gap: 8px; }
  .index-heading { flex-basis: 100%; }
  .report-toolbar .el-input { flex: 1 1 240px; width: auto; }
  .report-toolbar .el-button { margin-left: 0; }
  .report-toolbar .el-select { flex: 1 0 135px; }
}
@container report-index (max-width: 585px) {
  tbody tr { grid-template-columns: repeat(3, minmax(0, 1fr)); padding-inline: 0; }
  .report-title { grid-column: 1 / 3; padding-inline-end: 8px; }
  .report-status { grid-column: 3; }
  .report-status :deep(.el-tag) {
    height: auto;
    min-height: 20px;
    max-width: 100%;
    white-space: normal;
    line-height: 1.35;
    text-align: center;
  }
  .report-action { grid-column: 1 / -1; grid-row: auto; text-align: start; }
  .report-action .el-button { min-height: 36px; }
  .record-icon { display: none; }
  .report-title div { margin: 0; }
  .task-name { overflow-wrap: anywhere; white-space: normal; }
  td.metric { align-self: stretch; background: var(--el-fill-color-lighter); padding: 6px 8px; }
  .metric .field-label { display: block; }
}
</style>
