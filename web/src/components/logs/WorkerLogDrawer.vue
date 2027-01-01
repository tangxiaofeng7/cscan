<template>
  <AppDrawer v-model="visible" read-only class="log-panel-card" :class="{ expanded }" :size="expanded ? '100%' : 'clamp(720px, 64vw, 1280px)'"
    :show-close="false" destroy-on-close @opened="focusTitle"
    @close="stop" @closed="afterClose">
    <template #header="{ titleId }">
      <div class="drawer-header">
        <h2 :id="titleId" ref="title" class="log-panel-title" tabindex="-1">
          <Server :size="18" aria-hidden="true" />{{ $t('worker.workerLogPanel') }}
        </h2>
        <LogRefresh v-if="canFollow" :state="live" @toggle="toggleLive" />
        <el-button class="refresh-logs" :loading="loading || listing" @click="refresh">
          <RefreshCw v-if="!loading && !listing" :size="15" aria-hidden="true" />{{ $t('common.refresh') }}
        </el-button>
        <button type="button" class="expand-logs" :aria-label="expandLabel" :title="expandLabel"
          :aria-pressed="expanded" @click="expanded = !expanded">
          <component :is="expanded ? Minimize2 : Maximize2" :size="17" aria-hidden="true" />
        </button>
        <button type="button" class="close-logs" :aria-label="$t('worker.closeLogPanel')"
          :title="$t('worker.closeLogPanel')" @click="visible = false">
          <X :size="19" aria-hidden="true" />
        </button>
      </div>
    </template>
    <div class="drawer-content" :class="{ choosing: !worker }">
      <div class="log-scope">
        <span>{{ $t(legacy ? 'worker.logLegacy' : 'worker.logScope', { count: limit }) }}</span>
        <slot />
      </div>
      <ReadFailure v-if="listFailed" @retry="loadWorkers" />
      <template v-else>
        <div v-if="!worker" class="choose-note">
          <Server :size="28" aria-hidden="true" />
          <strong>{{ $t('worker.selectNode') }}</strong>
          {{ $t('worker.chooseLogNode') }}
        </div>
        <div class="drawer-controls">
          <el-select v-model="worker" class="worker-select" filterable :loading="listing"
            :aria-label="$t('worker.selectNode')" :placeholder="$t('worker.selectNode')"
            :no-data-text="$t('worker.noWorkerNodes')" @change="latest">
            <el-option v-for="name in names" :key="name" :label="name" :value="name" />
          </el-select>
          <LogFilters v-if="worker" v-model:keyword="search" v-model:level="level" :maxlength="1024"
            :placeholder="legacy ? '' : $t('worker.logSearch')" @submit="latest" @level-change="latest" />
        </div>
        <p v-if="!worker && !listing && !names.length" role="status">{{ $t('worker.noWorkerNodes') }}</p>
        <div v-if="worker && !legacy" class="log-options">
          <WorkerLogRange v-model="range" @update:model-value="latest" />
          <button v-for="kind in ['crash', 'gap']" :key="kind" type="button" :class="'filter-' + kind"
            :aria-pressed="incident === kind" @click="toggleIncident(kind)">
            <component :is="kind === 'crash' ? OctagonAlert : FileWarning" :size="15" aria-hidden="true" />
            {{ $t(kind === 'crash' ? 'worker.logCrash' : 'worker.logGap') }}
            <strong v-if="counts[kind]" :title="$t('worker.logOnPage', { count: counts[kind] })">{{ counts[kind] }}</strong>
          </button>
          <el-button v-if="hasFilters" link class="clear-filters" @click="clearFilters">{{ $t('logViewer.clear') }}</el-button>
          <el-dropdown class="log-export" :disabled="!canExport" @command="exportLogs">
            <el-button :disabled="!canExport" :loading="exporting">
              <Download v-if="!exporting" :size="15" aria-hidden="true" />
              {{ $t('container.export') }}<ChevronDown :size="14" aria-hidden="true" />
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="txt">{{ $t('worker.logExportPage') }}</el-dropdown-item>
                <el-dropdown-item command="json">{{ $t('worker.logExportMatches') }}</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
        <LogViewer v-if="worker" ref="viewer" live class="worker-log-container"
          :label="$t('worker.workerLogPanel') + ' ' + worker" :lines="filtered" :keyword="search"
          :loading="loading || pending" @follow-change="onFollow"
          :empty-text="$t(partial ? 'worker.logNoMatchYet' : hasFilters ? 'container.noMatches' : 'container.noLogs')">
          <template #status>
            {{ $t('worker.logPage', { page: cursors.length, count: ready ? filtered.length : '—' }) }}
            <span v-if="partial"> · {{ $t('worker.logPartial') }}</span>
            <span v-else-if="rolled"> · {{ $t('worker.logRolled') }}</span>
          </template>
          <template v-if="failed" #error><ReadFailure @retry="fetchLogs" /></template>
          <template #empty>
            <el-button v-if="partial" @click="older">{{ $t('worker.continueSearch') }}</el-button>
            <el-button v-else-if="hasFilters" @click="clearFilters">{{ $t('logViewer.clear') }}</el-button>
          </template>
        </LogViewer>
        <nav v-if="worker && (nextBefore || cursors.length > 1)" class="log-pages" :aria-label="$t('worker.logPages')">
          <el-button class="older" :disabled="!ready || !nextBefore" @click="older">
            <ChevronLeft :size="15" aria-hidden="true" />{{ $t('worker.logOlder') }}
          </el-button>
          <el-button v-if="cursors.length > 2" :disabled="loading" class="newer" @click="newer">
            {{ $t('worker.logNewer') }}<ChevronRight :size="15" aria-hidden="true" />
          </el-button>
          <el-button class="latest" :disabled="loading || cursors.length === 1" @click="latest">
            {{ $t('worker.logLatest') }}<ChevronsRight :size="15" aria-hidden="true" />
          </el-button>
        </nav>
      </template>
    </div>
  </AppDrawer>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown, ChevronLeft, ChevronRight, ChevronsRight, Download, FileWarning, Maximize2, Minimize2, OctagonAlert, RefreshCw, Server, X } from 'lucide-vue-next'
import request from '@/api/request'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useLogRefresh } from '@/composables/useLogRefresh'
import { readList, useReadState } from '@/composables/useReadState'
import { useUserStore } from '@/stores/user'
import { filterLogLines } from '@/utils/logEntry'
import { feedback } from '@/utils/feedback'
import { responseCode, useAdminAccess } from '@/views/settings/saveFeedback'
import { downloadText, exportMatches, readPage } from './workerLogPage'
import WorkerLogRange from './WorkerLogRange.vue'
import LogFilters from './LogFilters.vue'
import LogRefresh from './LogRefresh.vue'
import LogViewer from './LogViewer.vue'

const props = defineProps({ workers: { type: Array, default: null } })
const emit = defineEmits(['denied'])
const { t } = useI18n()
const limit = 500
const visible = ref(false)
const title = ref(null)
const expanded = ref(false)
const expandLabel = computed(() => t(expanded.value ? 'navigation.exitFull' : 'navigation.enterFull'))
let trigger

const worker = ref('')
const directory = shallowRef([])
const names = computed(() => [...new Set((props.workers ?? directory.value).map(row => row.name))])
const { loading: listing, failed: listFailed, run: readWorkers, invalidate: invalidateList } = useReadState()
const search = ref('')
const level = ref('all')
const viewer = ref(null)
const incident = ref('')
const range = ref(null)
const cursors = ref([''])
const nextBefore = ref('')
const partial = ref(false)
const rolled = ref(false)
const legacy = ref(false)
const pending = ref(false)
const exporting = ref(false)
let searchTimer, pageController, exportController
let pausedByScroll = false
const lines = shallowRef([])
const { loading, failed, ready, run: readLogs, invalidate: invalidateLogs } = useReadState()
const filtered = computed(() => legacy.value ? filterLogLines(lines.value, search.value, level.value) : lines.value)
const hasFilters = computed(() => !!(search.value.trim() || level.value !== 'all' || incident.value || range.value))
const counts = computed(() => ({
  crash: lines.value.filter(line => line.incident === 'crash').length,
  gap: lines.value.filter(line => line.incident === 'gap').length
}))
const access = useAdminAccess(useUserStore(), '/worker-logs', () => {
  stop()
  reset()
})
const { active, read, denied } = access
const canFollow = computed(() => visible.value && ready.value && !!worker.value &&
  cursors.value.length === 1 && !range.value?.until && (!partial.value || lines.value.length > 0))
const live = useLogRefresh(() => canFollow.value, poll, access)
const canExport = computed(() => ready.value && !legacy.value && !live.stale && lines.value.length > 0 && !exporting.value)
watch(denied, () => emit('denied'))

watch(search, value => {
  if (!visible.value || !worker.value || legacy.value) return
  cancelRequests()
  invalidateLogs()
  cursors.value = ['']
  nextBefore.value = ''
  partial.value = rolled.value = false
  lines.value = []
  pending.value = true
  searchTimer = setTimeout(latest, value.trim() ? 350 : 0)
}, { flush: 'sync' })

function open(name, button) {
  if (!active()) return
  trigger = button
  live.paused = false
  worker.value = name
  visible.value = true
  return refresh()
}
defineExpose({ open, visible })

function focusTitle() {
  // 用户可能在抽屉入场动画结束前就已展开节点选择器。
  const dialog = title.value?.closest('[role="dialog"]')
  const focused = document.activeElement
  if (dialog?.contains(focused) && focused.tabIndex >= 0) return
  title.value?.focus({ preventScroll: true })
}

function stop() {
  visible.value = false
  cancelRequests()
  invalidateList()
  invalidateLogs()
}

function reset() {
  expanded.value = false
  worker.value = ''
  search.value = ''
  level.value = 'all'
  incident.value = ''
  range.value = null
  cursors.value = ['']
  nextBefore.value = ''
  partial.value = rolled.value = legacy.value = pausedByScroll = false
  lines.value = []
  directory.value = []
}

function afterClose() {
  reset()
  if (trigger?.isConnected) trigger.focus({ preventScroll: true })
  trigger = null
}

// 容器归档按服务名聚合，不能用文件名推断节点。只在用户打开抽屉后读取节点列表。
function loadWorkers() {
  return read(readWorkers, () => request.post('/worker/list', {}, { silentError: true }), res => {
    const rows = readList(res)
    if (rows.some(row => typeof row.name !== 'string' || !row.name.trim())) throw new TypeError('Invalid worker')
    directory.value = rows
  }, () => { directory.value = [] })
}

function refresh() {
  if (!visible.value) return
  return worker.value ? fetchLogs() : loadWorkers()
}
usePageRefresh(refresh)

function cancelRequests() {
  clearTimeout(searchTimer)
  pending.value = false
  pageController?.abort()
  exportController?.abort()
  exporting.value = false
}

function clearFilters() {
  search.value = ''
  level.value = 'all'
  incident.value = ''
  range.value = null
  latest()
}

function toggleIncident(kind) {
  incident.value = incident.value === kind ? '' : kind
  latest()
}

function logQuery() {
  return {
    paged: true, worker: worker.value, limit,
    level: ['all', 'all_debug'].includes(level.value) ? '' : level.value,
    includeDebug: ['all_debug', 'DEBUG'].includes(level.value),
    search: legacy.value ? '' : search.value.trim(),
    incident: incident.value,
    startTime: range.value?.from ? new Date(range.value.from).toISOString() : '',
    endTime: range.value?.until ? new Date(range.value.until).toISOString() : ''
  }
}

function latest() {
  cursors.value = ['']
  return fetchLogs()
}

function older() {
  if (!ready.value || !nextBefore.value) return
  cursors.value.push(nextBefore.value)
  return fetchLogs()
}

function newer() {
  if (cursors.value.length <= 1 || loading.value) return
  cursors.value.pop()
  return fetchLogs()
}

function display(page) {
  nextBefore.value = page.nextBefore || ''
  partial.value = !!page.partial
  legacy.value = page.legacy
  lines.value = page.lines
}

function fetchLogs() {
  if (!visible.value || !worker.value) return
  cancelRequests()
  if (pausedByScroll) onFollow(true)
  const query = { ...logQuery(), before: cursors.value.at(-1) }
  lines.value = []
  nextBefore.value = ''
  partial.value = rolled.value = false
  pageController = new AbortController()
  const signal = pageController.signal
  return read(readLogs, () => readPage(query, signal), res => display(res.page), () => { lines.value = [] })
}

// Scrolling into history freezes the window. A manual pause survives scrolling.
function onFollow(atEnd) {
  if (atEnd && pausedByScroll) {
    pausedByScroll = false
    live.paused = false
  } else if (!atEnd && canFollow.value && !live.paused) {
    pausedByScroll = true
    live.paused = true
  }
}

function toggleLive() {
  const resume = live.paused
  pausedByScroll = false
  live.paused = !resume
  if (resume) viewer.value?.jumpToBottom()
}

async function poll(signal) {
  const { page } = await readPage(logQuery(), signal)
  return () => {
    const previous = lines.value
    if (page.nextBefore === nextBefore.value && page.partial === partial.value &&
        page.lines.length === previous.length && page.lines.every((row, i) =>
          row.id === previous[i].id && row.time === previous[i].time && row.level === previous[i].level &&
          row.taskId === previous[i].taskId && row.incident === previous[i].incident && row.body === previous[i].body)) return
    if (page.nextBefore && previous.at(-1)?.id && !page.lines.some(row => row.id === previous.at(-1).id)) rolled.value = true
    display(page)
  }
}

async function exportLogs(format) {
  if (!active() || !canExport.value) return
  exportController = new AbortController()
  const { signal } = exportController
  exporting.value = true
  try {
    if (format === 'txt') return downloadText(worker.value, lines.value)
    const { count, truncated } = await exportMatches(logQuery(), signal)
    if (signal.aborted || !active()) return
    if (truncated) feedback.warning(t(count ? 'worker.logExportPartial' : 'worker.logExportNone', { count }))
    else if (!count) feedback.info(t('container.noMatches'))
  } catch (error) {
    if (signal.aborted || !active()) return
    if ([401, 403].includes(responseCode(error))) access.revoke()
    else feedback.error(t('container.exportFailed'))
  } finally {
    if (!signal.aborted) exporting.value = false
  }
}
</script>

<style scoped lang="scss">
.drawer-header, .log-panel-title, .drawer-header button, .log-scope, .drawer-controls, .log-options, .log-pages {
  display: flex;
  align-items: center;
  gap: 8px;
}
.drawer-header {
  width: 100%;
  flex-wrap: wrap;
  gap: 4px;
  .log-panel-title {
    margin: 0 auto 0 0;
    font-size: 17px;
    color: var(--ui-text);
    font-weight: 600;
  }
  .refresh-logs { margin-right: 6px; }
  button:not(.el-button) {
    justify-content: center;
    border: none;
    background: transparent;
    color: var(--ui-muted);
    width: 34px;
    height: 34px;
    border-radius: var(--el-border-radius-base);
    cursor: pointer;
    &:hover { background: var(--ui-soft); color: var(--ui-text); }
  }
}
.drawer-content {
  display: flex;
  flex-direction: column;
  gap: 10px;
  height: 100%;
  min-height: 320px;
  container-type: inline-size;
}
.log-scope, .choose-note, .choosing p {
  font-size: 13px;
  line-height: 1.6;
  color: var(--ui-muted);
}
.log-scope { flex-wrap: wrap; justify-content: space-between; }
.log-options, .log-pages {
  flex-wrap: wrap;
  gap: 6px;
  color: var(--ui-muted);
  font-size: 13px;
  .el-button { margin: 0; }
}
.log-options {
  > button:not(.el-button) {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    border: 1px solid var(--el-border-color);
    border-radius: var(--el-border-radius-base);
    background: var(--el-bg-color);
    color: var(--ui-text);
    min-height: 32px;
    padding: 5px 10px;
    font: inherit;
    cursor: pointer;
    &:hover, &[aria-pressed="true"], &[aria-expanded="true"] {
      color: var(--ui-ink);
      border-color: var(--el-color-primary);
      background: var(--el-color-primary-light-9);
    }
    strong { font-variant-numeric: tabular-nums; }
    &.filter-crash strong { color: var(--el-color-danger); }
    &.filter-gap strong { color: var(--el-color-warning-dark-2); }
  }
  .log-export { margin-inline-start: auto; }
}
.log-pages {
  justify-content: flex-end;
  .older { margin-inline-end: auto; }
}
.worker-select { width: clamp(190px, 32%, 360px); }
.log-filters, .worker-log-container { flex: 1; }
.worker-log-container { min-height: 180px; }
.choosing {
  .choose-note {
    display: grid;
    justify-items: center;
    gap: 8px;
    margin: auto auto 0;
    max-width: 380px;
    text-align: center;
  }
  strong { color: var(--ui-text); font-size: 16px; }
  .drawer-controls { width: min(100%, 340px); margin: 0 auto auto; }
  .worker-select { width: 100%; }
  p { text-align: center; }
}
@container (max-width: 610px) {
  .drawer-controls { flex-direction: column; align-items: stretch; }
  .worker-select { width: 100%; }
  .log-options > button:not(.el-button), .log-pages .el-button { font-size: 12px; padding-inline: 6px; }
  .log-scope { gap: 2px; }
  .log-options .log-export .el-button { padding-inline: 8px; }
}
@media (max-width: 720px) {
  .drawer-header .log-refresh { order: 1; flex-basis: 100%; margin-top: 4px; }
  .drawer-header .expand-logs { display: none; }
  :global(html .el-drawer.log-panel-card.rtl) { width: 100vw !important; }
}
:global(html .el-drawer.log-panel-card.expanded) { width: 100vw !important; }
</style>
