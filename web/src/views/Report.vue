<template>
  <div ref="reportPage" class="report-page">
    <PageHeading :title="t(pageTitle)" :description="isList && validLink && !detached ? t(listHint) : ''">
      <el-button v-if="!detached && (!isList || !validLink)" ref="backButton" @click="backToList">
        <ArrowLeft :size="16" aria-hidden="true" />{{ t(backLabel) }}
      </el-button>
    </PageHeading>
    <el-alert v-if="detached" class="report-notice" type="warning" show-icon :closable="false" :title="t('report.sessionChanged')">
      <a href="/report">{{ t('report.reopen') }}</a>
    </el-alert>
    <template v-else>
    <el-alert v-if="!validLink" type="warning" class="report-notice" show-icon :closable="false" :title="t('report.invalidLink')" />
    <template v-else>
    <ReportIndex v-if="isList" @open="navigate" @loaded="restoreTaskFocus" />
    <el-alert v-if="failure" type="warning" show-icon :closable="false" class="report-notice" :title="t(failure)">
      <el-button v-if="mayRetry" type="primary" link @click="retry">{{ t('asset.attackSurface.retry') }}</el-button>
      <el-button v-if="current && mayRetry" link @click="switchLedger">{{ labels.back }}</el-button>
    </el-alert>
    <el-alert v-if="notice" type="warning" show-icon :closable="false" class="report-notice"
      :title="notice" />
    <el-alert v-if="reportData && ((!ready && !blocked && !unknownSource) || reportData.unavailable?.length)" type="warning" show-icon :closable="false" class="report-notice"
      :title="t('report.incomplete')">
      <span>{{ missingLabels }}</span>
      <el-button v-if="mayRetry" type="primary" link @click="retry">{{ t('asset.attackSurface.retry') }}</el-button>
    </el-alert>

    <!-- 报告头部 -->
    <el-card class="report-header" v-if="reportData">
      <div class="header-content">
        <div class="title-section">
          <h2>{{ reportData.taskName }}</h2>
          <el-tag :type="taskStatusType(reportData.status)" disable-transitions>
            {{ taskStatusText(reportData.status, t) }}
          </el-tag>
          <div v-if="taskId && !versionId" class="report-context">
            <strong v-if="current">{{ labels.current }}</strong>
            <el-button link :disabled="exporting" @click="switchLedger">{{ current ? labels.back : labels.current }}</el-button>
          </div>
        </div>
        <div class="action-section">
          <el-button v-if="!current" type="primary" @click="handleExport" :disabled="!ready" :loading="exporting">
            <el-icon><Download /></el-icon>{{ t(reference ? 'report.exportReference' : 'report.exportExcel') }}
          </el-button>
        </div>
      </div>
      <el-alert v-if="!current && reportData.status === 'PARTIAL'" class="partial-hint" type="warning" show-icon
        :title="$t('task.partialHint')" :closable="false" />
      <p v-if="current" class="ledger-hint">{{ labels.ledger }}</p>
      <p v-if="!current" class="report-conclusion">
        {{ snapshot ? labels.originalConclusion : labels.conclusion }} · <strong>{{ reportConclusion(reportData, labels) }}</strong>
        <span v-if="snapshot" class="snapshot-limit">
          {{ labels.snapshotLimit }} {{ zeroFindings ? labels.zeroRecords : '' }}
        </span>
      </p>
      <dl class="report-facts task-info">
        <div><dt>{{ $t('report.scanTarget') }}</dt><dd class="target-text" :title="reportData.target">{{ reportData.target }}</dd></div>
        <div><dt>{{ $t('common.createTime') }}</dt><dd>{{ reportData.createTime }}</dd></div>
        <div><dt>{{ $t('report.assetCount') }}</dt><dd class="stat-number">{{ count('assets', reportData.assetCount) }}</dd></div>
        <div><dt>{{ $t('report.vulCount') }}</dt><dd class="stat-number danger">{{ count('vuls', reportData.vulCount) }}</dd></div>
        <div><dt>{{ $t('report.dirScanCount') }}</dt><dd class="stat-number info">{{ count('dirScans', reportData.dirScanCount) }}</dd></div>
      </dl>
      <ReportVersionInfo v-if="reportData.versionId || snapshot" :data="reportData"
        :source="snapshot || reference ? sourceTitle : ''" :hint="notice ? '' : sourceHint" :ended="snapshot ? reportData.evidenceAt : ''" />
    </el-card>

    <!-- Tab页切换展示 -->
    <el-tabs v-model="activeTab" class="report-tabs" v-if="reportData">
      <!-- 概览Tab -->
      <el-tab-pane :label="$t('report.overview')" name="overview">
        <div class="stats-row">
          <!-- 漏洞统计 -->
          <section class="stat-group">
            <h3>{{ $t('report.vulLevelDistribution') }}</h3>
            <span v-if="missing('vuls')" class="empty-hint">{{ t('dashboard.unavailable') }}</span>
            <SeverityBreakdown v-else :stats="severityStats" :interactive="hasVuls" :hide-zeros="hideZeros"
              @select="selectSeverity" />
          </section>
          <section v-for="group in topGroups" :key="group.title" class="stat-group">
            <h3>{{ group.title }}</h3>
            <span v-if="missing('assets')" class="empty-hint">{{ t('dashboard.unavailable') }}</span>
            <div v-else-if="group.items.length" class="top-list">
              <div v-for="item in group.items" :key="item.name" class="top-item">
                <span class="name" :title="item.name">{{ item.name || '-' }}</span>
                <span class="count">{{ item.count }}</span>
              </div>
            </div>
            <span v-else class="empty-hint">{{ $t('common.noData') }}</span>
          </section>
        </div>

        <!-- 目录扫描统计 -->
        <div class="dirscan-stat-row" v-if="!missing('dirScans') && reportData.dirScanCount > 0">
          <div class="stat-card-small">
            <div class="stat-value">{{ reportData.dirScanStat?.total || 0 }}</div>
            <div class="stat-label">{{ $t('report.dirScanTotal') }}</div>
          </div>
          <div class="stat-card-small status-2xx">
            <div class="stat-value">{{ reportData.dirScanStat?.status_2xx || 0 }}</div>
            <div class="stat-label">2xx</div>
          </div>
          <div class="stat-card-small status-3xx">
            <div class="stat-value">{{ reportData.dirScanStat?.status_3xx || 0 }}</div>
            <div class="stat-label">3xx</div>
          </div>
          <div class="stat-card-small status-4xx">
            <div class="stat-value">{{ reportData.dirScanStat?.status_4xx || 0 }}</div>
            <div class="stat-label">4xx</div>
          </div>
          <div class="stat-card-small status-5xx">
            <div class="stat-value">{{ reportData.dirScanStat?.status_5xx || 0 }}</div>
            <div class="stat-label">5xx</div>
          </div>
        </div>
      </el-tab-pane>

      <!-- 资产列表Tab -->
      <el-tab-pane :label="$t('report.assetList')" name="assets" :disabled="missing('assets')" lazy>
        <div class="tab-header">
          <span class="total-info">{{ resultCount(filteredAssets.length, reportData.assets?.length) }}</span>
          <el-input v-model="assetSearch" :placeholder="t('report.searchAsset')" :aria-label="t('report.searchAsset')" clearable />
        </div>
        <el-table :data="visibleAssets" stripe max-height="500">
          <el-table-column prop="authority" :label="$t('report.address')" min-width="200">
            <template #default="{ row }">
              <div class="asset-cell">
                <span class="authority" :title="row.authority">{{ row.authority }}</span>
                <el-tag v-if="current && row.manual" size="small" type="info">{{ labels.manual }}</el-tag>
                <el-tag v-if="row.httpStatus" size="small" :type="getHttpStatusType(row.httpStatus)">
                  {{ row.httpStatus }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="service" :label="$t('report.service')" width="100" />
          <el-table-column prop="title" :label="$t('report.pageTitle')" min-width="200" show-overflow-tooltip />
          <el-table-column :label="$t('report.app')" min-width="200">
            <template #default="{ row }">
              <div class="app-tags">
                <el-tooltip v-for="app in (row.app || [])" :key="app" :content="getAppSource(app)" placement="top">
                  <TechTag :tech="app" :type="getAppTagType(app)" class="app-tag" />
                </el-tooltip>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="server" label="Server" width="120" show-overflow-tooltip />
          <el-table-column :label="$t('report.screenshot')" width="136">
            <template #default="{ row }">
              <el-image v-if="row.screenshot" :src="formatScreenshotUrl(row.screenshot)"
                :preview-src-list="[formatScreenshotUrl(row.screenshot)]" :z-index="9999" :preview-teleported="true"
                fit="cover" lazy style="width: 60px; height: 40px; cursor: pointer; border-radius: 4px">
                <template #error><div class="image-error">{{ t('report.imageError') }}</div></template>
              </el-image>
              <span v-else>{{ t('report.noImage') }}</span>
            </template>
          </el-table-column>
        </el-table>
        <el-pagination v-model:current-page="assetPage" :page-size="pageSize" :total="filteredAssets.length"
          hide-on-single-page layout="prev, pager, next" :pager-count="5" />
      </el-tab-pane>

      <!-- 漏洞列表Tab -->
      <el-tab-pane :label="$t('report.vulList')" name="vuls" v-if="hasVuls" lazy>
        <div class="tab-header">
          <span class="total-info" aria-live="polite">{{ resultCount(filteredVuls.length, reportData.vuls.length) }}</span>
          <el-input v-model="vulSearch" :placeholder="t('report.searchVul')" :aria-label="t('report.searchVul')" clearable />
          <el-select ref="severityFilter" v-model="vulSeverity" :empty-values="[null, undefined]"
            :placeholder="t('report.allSeverities')" :aria-label="t('report.level')">
            <el-option :label="t('report.allSeverities')" value="" />
            <el-option v-for="level in grades" :key="level" :label="t('dashboard.' + level)" :value="level" />
          </el-select>
        </div>
        <el-table :data="visibleVuls" stripe max-height="500">
          <el-table-column v-if="current" :label="labels.disposition" min-width="170">
            <template #default="{ row }">{{ labels.statuses[row.status] || labels.absent }}</template>
          </el-table-column>
          <el-table-column prop="severity" :label="$t('report.level')" width="100">
            <template #default="{ row }">
              <el-tag :type="getSeverityType(findingSeverity(row))" size="small">{{ t('dashboard.' + findingSeverity(row)) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="authority" :label="$t('report.target')" width="180" show-overflow-tooltip />
          <el-table-column prop="url" label="URL" min-width="250" show-overflow-tooltip />
          <el-table-column prop="pocFile" label="POC" min-width="200" show-overflow-tooltip />
          <el-table-column prop="result" :label="$t('report.result')" min-width="200" show-overflow-tooltip />
          <el-table-column prop="createTime" :label="$t('report.discoveryTime')" width="160" />
        </el-table>
        <el-pagination v-model:current-page="vulPage" :page-size="pageSize" :total="filteredVuls.length"
          hide-on-single-page layout="prev, pager, next" :pager-count="5" />
      </el-tab-pane>

      <!-- 目录扫描Tab -->
      <el-tab-pane :label="$t('report.dirScan')" name="dirscan" v-if="hasDirScans" lazy>
        <div class="tab-header">
          <span class="total-info">{{ $t('common.total') }} {{ Object.keys(groupedDirScans).length }} {{ $t('report.targets') }}，{{ reportData.dirScans?.length || 0 }} {{ $t('report.records') }}</span>
          <div class="tab-actions">
            <el-button size="small" @click="expandAllDirScan">{{ $t('report.expandAll') }}</el-button>
            <el-button size="small" @click="collapseAllDirScan">{{ $t('report.collapseAll') }}</el-button>
            <el-button type="success" size="small" :disabled="!ready" @click="exportDirScanUrls">{{ $t('report.exportUrl') }}</el-button>
          </div>
        </div>
        <el-collapse v-model="dirScanActiveNames" class="target-collapse">
          <el-collapse-item v-for="(items, authority) in groupedDirScans" :key="authority" :name="authority">
            <template #title>
              <div class="collapse-title">
                <span class="target-name">{{ authority }}</span>
                <el-badge :value="items.length" :max="999" type="primary" style="margin-left: 10px" />
              </div>
            </template>
            <el-table v-if="dirScanActiveNames.includes(authority)" :data="items" stripe size="small" max-height="400">
              <el-table-column prop="url" label="URL" min-width="300" show-overflow-tooltip>
                <template #default="{ row }">
                  <a v-if="/^https?:\/\//i.test(row.url)" :href="row.url" target="_blank" rel="noopener noreferrer" class="url-link">{{ row.url }}</a>
                  <span v-else>{{ row.url }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="path" :label="$t('report.path')" min-width="120" show-overflow-tooltip />
              <el-table-column prop="statusCode" :label="$t('report.statusCode')" width="90">
                <template #default="{ row }">
                  <el-tag :type="getDirScanStatusType(row.statusCode)" size="small">{{ row.statusCode }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="contentLength" :label="$t('report.size')" width="90">
                <template #default="{ row }">{{ formatSize(row.contentLength) }}</template>
              </el-table-column>
              <el-table-column prop="title" :label="$t('report.pageTitle')" min-width="120" show-overflow-tooltip />
              <el-table-column prop="createTime" :label="$t('report.discoveryTime')" width="150" />
            </el-table>
          </el-collapse-item>
        </el-collapse>
        <el-empty v-if="Object.keys(groupedDirScans).length === 0" :description="$t('report.noDirScanData')" />
      </el-tab-pane>
    </el-tabs>

    <!-- 加载状态 -->
    <div v-if="loading" class="loading-container">
      <el-icon class="is-loading" :size="40"><Loading /></el-icon>
      <p>{{ $t('report.loadingReport') }}</p>
    </div>

    <!-- 无数据状态 -->
    <div v-if="ready && zeroFindings && reportData.assetCount === 0 && reportData.dirScanCount === 0" class="empty-container">
      <el-empty :description="$t('report.noScanResult')">
        <template #description>
          <p>{{ $t('report.noScanResult') }}</p>
          <p class="empty-hint">{{ labels.zeroRecords }}</p>
        </template>
      </el-empty>
    </div>
    </template>
    </template>
  </div>
</template>

<script setup>
import { ref, computed, shallowRef, watch, nextTick, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { feedback } from '@/utils/feedback'
import { Download, Loading } from '@element-plus/icons-vue'
import { ArrowLeft } from 'lucide-vue-next'
import PageHeading from '@/components/common/PageHeading.vue'
import { downloadMessage, reportFailure } from '@/components/report/errors'
import { exportVersion } from '@/components/report/exportVersion'
import { reportListQuery } from '@/components/report/listQuery'
import { useReportSession } from '@/components/report/useReportSession'
import { useUserStore } from '@/stores/user'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { canExportVersion, isReference, matchesPreview, validReportLink } from '@/components/report/preview'
import { clearTaskFilters, taskListQuery } from '@/utils/taskListQuery'
import { taskStatusText, taskStatusType } from '@/utils/taskStatus'
import ReportIndex from '@/components/report/ReportIndex.vue'
import ReportVersionInfo from '@/components/report/ReportVersionInfo.vue'
import SeverityBreakdown from '@/components/report/SeverityBreakdown.vue'
import { findingCounts, findingSeverity, grades, isCompletionSnapshot, reportLabels, reportConclusion } from '@/components/report/labels'
import { downloadFile } from '@/components/report/download'
import { getReportDetail } from '@/api/report'
import { formatScreenshotUrl } from '@/utils/screenshot'
import TechTag from '@/components/common/TechTag.vue'

const { t, locale } = useI18n()
const labels = computed(() => reportLabels(locale.value))
const current = ref(false)
const route = useRoute()
const router = useRouter()
const user = useUserStore()
const sectionTitles = {
  assets: 'report.assetList', vuls: 'report.vulList', dirScans: 'report.dirScan', snapshot: 'report.version'
}
const loading = ref(false)
const exporting = ref(false)
const reportData = shallowRef(null)
const failure = ref('')
const assetSearch = ref('')
const vulSearch = ref('')
const vulSeverity = ref('')
const severityFilter = ref(null)
const activeTab = ref('overview')
const dirScanActiveNames = ref([])
const versionId = computed(() => route.query.versionId)
const taskId = computed(() => route.query.taskId)
const validLink = computed(() => validReportLink(route.query))
const isList = computed(() => !taskId.value && !versionId.value)
const pageTitle = computed(() => detached.value || isList.value || !validLink.value ? 'navigation.reportManagement' : 'report.taskReport')
const listHint = computed(() => user.canAccess('/task') ? 'report.listHint' : 'report.savedHint')
const legacy = computed(() => reportData.value?.status === 'COMPLETED')
const reference = computed(() => isReference(reportData.value))
const sourceTitle = computed(() => reference.value ? labels.value.reference : snapshot.value ? labels.value.evidence : t('report.taskReport'))
const snapshot = computed(() => isCompletionSnapshot(reportData.value))
const unknownSource = computed(() => !!reportData.value?.versionId && !reportData.value.unavailable?.length &&
  !reference.value && !snapshot.value)
const zeroFindings = computed(() => snapshot.value && reportData.value.vulCount === 0 && !reportData.value.vuls?.length)
const sourceHint = computed(() => snapshot.value ? labels.value.captured : t('report.sourceHint'))
const blocked = computed(() => current.value || !!reportData.value && (
  !['SUCCESS', 'PARTIAL'].includes(reportData.value.status) ||
  reportData.value.evidenceState === 'incomplete' ||
  reportData.value.evidenceState === 'unverified' && !reportData.value.versionId
))
const diagnostic = computed(() => ['STOPPED', 'FAILURE', 'REVOKED'].includes(reportData.value?.status))
const notice = computed(() => {
  if (unknownSource.value) return t('report.unknownSource')
  if (!reportData.value || current.value) return ''
  if (legacy.value) return labels.value.legacy
  if (reportData.value.evidenceState === 'incomplete') return labels.value.incomplete
  if (reference.value || reportData.value.evidenceState === 'unverified') return labels.value.unverified
  return blocked.value ? t(diagnostic.value ? 'report.diagnostic' : 'report.previewOnly') : ''
})
const ready = computed(() => !detached.value && !blocked.value && canExportVersion(reportData.value))
const mayRetry = computed(() => !['report.forbidden', 'report.notFound', 'report.versionMismatch'].includes(failure.value))
const missing = key => reportData.value?.unavailable?.includes(key)
const hasVuls = computed(() => !missing('vuls') && reportData.value?.vuls?.length > 0)
const severityStats = computed(() => reportData.value.vulStats ?? findingCounts(reportData.value.vuls || []))
const hideZeros = computed(() => !reference.value && ['unverified', 'incomplete'].includes(reportData.value?.evidenceState))
const hasDirScans = computed(() => !missing('dirScans') && reportData.value?.dirScanCount > 0)
const missingLabels = computed(() => (reportData.value?.unavailable || [])
  .map(key => t(sectionTitles[key] || 'dashboard.unavailable')).join(' / '))
function count(key, n) {
  if (missing(key) || !Number.isFinite(n) || (hideZeros.value && !n)) return '—'
  return n.toLocaleString(locale.value)
}
function resultCount(matched, total = 0) {
  return matched === total ? t('report.recordCount', { count: total }) : t('report.matches', { matched, total })
}
async function selectSeverity(level) {
  if (!hasVuls.value) return
  vulSearch.value = ''
  vulSeverity.value = level
  vulPage.value = 1
  activeTab.value = 'vuls'
  await nextTick()
  severityFilter.value?.focus()
}

const reportPage = ref(null)
const backButton = ref(null)
// 同名任务和重跑后的任务都按主任务 ID 恢复键盘焦点。
let keyboardOrigin = null
function navigate(detail, keyboard) {
  if (!sessionValid()) return
  const source = reportListQuery(route.query)
  keyboardOrigin = keyboard ? { ...detail, context: JSON.stringify(source) } : null
  router.push({ path: '/report', query: { ...source, from: 'reports', ...detail } })
}

watch(() => route.fullPath, async () => {
  const origin = keyboardOrigin
  if (!origin) return
  if (!validLink.value || origin.context !== JSON.stringify(reportListQuery(route.query)) || !sessionValid()) {
    keyboardOrigin = null
    return
  }
  if (isList.value) return
  if (route.query.from !== 'reports' || taskId.value !== origin.taskId || versionId.value !== origin.versionId) {
    keyboardOrigin = null
    return
  }
  await nextTick()
  if (origin === keyboardOrigin && sessionValid() && document.activeElement === document.body) backButton.value?.$el.focus()
})

async function restoreTaskFocus(success) {
  const origin = keyboardOrigin
  keyboardOrigin = null
  if (!origin || !success) return
  const path = route.fullPath
  await nextTick()
  if (!reportPage.value || !sessionValid() || route.fullPath !== path || document.activeElement !== document.body) return
  const entries = [...reportPage.value.querySelectorAll('.open-report')].filter(button =>
    button.dataset.task === origin.taskId)
  if (entries.length === 1) return entries[0].focus()
  const heading = reportPage.value.querySelector('h1')
  if (heading) {
    heading.tabIndex = -1
    heading.focus()
  }
}
const returnSource = computed(() => {
  const { from } = route.query
  if (from === 'records' && !user.canAccess('/task')) return null
  if (from === 'record-detail' && (!user.canAccess('/task/detail') || typeof taskId.value !== 'string')) return null
  return from
})
const backLabel = computed(() => {
  if (returnSource.value === 'records') return 'task.backToList'
  if (returnSource.value === 'record-detail') return 'task.backDetail'
  return 'report.backList'
})

function backToList() {
  if (!sessionValid()) return
  const from = returnSource.value
  if (from === null || !validLink.value) return router.push({ path: '/report' })
  if (from === 'records') return router.push({ path: '/task', query: taskListQuery(route.query) })
  if (from === 'record-detail') {
    const query = { id: taskId.value }
    if (user.canAccess('/task')) {
      Object.assign(query, taskListQuery(route.query))
      if (route.query.origin === 'records') query.from = 'records'
    }
    return router.push({ path: '/task/detail', query })
  }
  router.push({ path: '/report', query: reportListQuery(route.query) })
}

const topGroups = computed(() => ['topPorts', 'topServices', 'topApps'].map(key => ({
  title: t(`report.${key}`),
  items: (reportData.value?.[key] || []).slice(0, 5)
})))

const filteredAssets = computed(() => {
  const assets = reportData.value?.assets || []
  if (!assetSearch.value) return assets
  const keyword = assetSearch.value.toLowerCase()
  return assets.filter(a =>
    a.authority?.toLowerCase().includes(keyword) ||
    a.title?.toLowerCase().includes(keyword) ||
    a.service?.toLowerCase().includes(keyword) ||
    (a.app || []).some(app => app.toLowerCase().includes(keyword))
  )
})

const filteredVuls = computed(() => {
  const vuls = reportData.value?.vuls || []
  const keyword = vulSearch.value.trim().toLowerCase()
  if (!keyword && !vulSeverity.value) return vuls
  return vuls.filter(v => (!vulSeverity.value || findingSeverity(v) === vulSeverity.value) && (!keyword ||
    v.authority?.toLowerCase().includes(keyword) ||
    v.url?.toLowerCase().includes(keyword) ||
    v.pocFile?.toLowerCase().includes(keyword) ||
    v.result?.toLowerCase().includes(keyword) ||
    findingSeverity(v).includes(keyword) ||
    t('dashboard.' + findingSeverity(v)).toLowerCase().includes(keyword)
  ))
})

// Search the complete report before slicing. Keep the user's page on refresh
// when it still exists, including while the previous preview is detached.
const pageSize = 50
function useReportRows(rows, search) {
  const page = ref(1)
  watch(search, () => { page.value = 1 })
  watch(rows, items => {
    if (reportData.value) page.value = Math.min(page.value, Math.max(1, Math.ceil(items.length / pageSize)))
  })
  const visible = computed(() => rows.value.slice((page.value - 1) * pageSize, page.value * pageSize))
  return { page, visible }
}
const { page: assetPage, visible: visibleAssets } = useReportRows(filteredAssets, assetSearch)
const { page: vulPage, visible: visibleVuls } = useReportRows(filteredVuls, [vulSearch, vulSeverity])

// 按目标分组目录扫描结果
const groupedDirScans = computed(() => {
  const dirScans = reportData.value?.dirScans || []
  const groups = Object.create(null)
  for (const item of dirScans) {
    const key = item.authority || 'unknown'
    if (!groups[key]) groups[key] = []
    groups[key].push(item)
  }
  return groups
})

let sequence = 0
function resetPreview(keepFilters = false) {
  sequence++
  reportData.value = null
  failure.value = ''
  loading.value = false
  exporting.value = false
  if (keepFilters) return
  assetPage.value = 1
  vulPage.value = 1
  assetSearch.value = ''
  vulSearch.value = ''
  vulSeverity.value = ''
  activeTab.value = 'overview'
  dirScanActiveNames.value = []
}
const { detached, sessionValid, invalidate } = useReportSession(() => {
  keyboardOrigin = null
  resetPreview()
  current.value = false
})
watch([versionId, taskId, validLink], () => {
  current.value = false
  resetPreview()
  if (validLink.value && (versionId.value || taskId.value)) loadPreview()
}, { immediate: true })
onBeforeUnmount(() => { sequence++ })

usePageRefresh(() => {
  if (isList.value || exporting.value) return
  return loadPreview({ keepFilters: true })
})

function retry() {
  if (!mayRetry.value) return
  loadPreview()
}
function switchLedger() {
  if (!sessionValid() || !mayRetry.value) return
  resetPreview()
  current.value = !current.value
  loadPreview()
}
async function loadPreview({ keepFilters = false } = {}) {
  if (!validLink.value || isList.value || loading.value || !sessionValid() || !mayRetry.value) return
  resetPreview(keepFilters)
  const requestId = sequence
  loading.value = true
  const params = versionId.value ? { versionId: versionId.value, ...(taskId.value ? { taskId: taskId.value } : {}) }
    : current.value ? { taskId: taskId.value, current: true } : { taskId: taskId.value, refresh: false }
  try {
    const result = await getReportDetail(params)
    if (requestId !== sequence || !sessionValid()) return
    if (result?.code !== 0 || !result.data) throw result
    if (!matchesPreview(result.data, params)) {
      showFailure({ code: 409 })
      return
    }
    reportData.value = result.data
    if (keepFilters) {
      if ((activeTab.value === 'assets' && missing('assets')) ||
          (activeTab.value === 'vuls' && !hasVuls.value) ||
          (activeTab.value === 'dirscan' && !hasDirScans.value)) activeTab.value = 'overview'
      dirScanActiveNames.value = dirScanActiveNames.value.filter(name => Object.hasOwn(groupedDirScans.value, name))
    } else {
      const first = Object.keys(groupedDirScans.value)[0]
      if (first) dirScanActiveNames.value = [first]
    }
  } catch (error) {
    if (requestId === sequence && sessionValid()) showFailure(error)
  } finally {
    if (requestId === sequence) loading.value = false
  }
}

function showFailure(error, download = false) {
  const issue = reportFailure(error)
  if (issue === 'error.sessionExpired') return invalidate()
  if (download && !['report.forbidden', 'report.notFound', 'report.versionMismatch'].includes(issue)) {
    feedback.error(downloadMessage(error, labels.value, t))
    return
  }
  resetPreview()
  if (['report.forbidden', 'report.notFound', 'report.versionMismatch'].includes(issue)) current.value = false
  if (issue === 'report.forbidden') {
    keyboardOrigin = null
    clearTaskFilters()
  }
  failure.value = issue
}

async function handleExport() {
  if (!sessionValid() || !ready.value || exporting.value) return
  const id = sequence
  const isCurrent = () => id === sequence && sessionValid()
  const data = reportData.value
  exporting.value = true
  try {
    if (await exportVersion(data, isCurrent) && isCurrent()) feedback.success(t('report.exportSuccess'))
  } catch (error) {
    if (isCurrent()) showFailure(error, true)
  } finally {
    if (id === sequence) exporting.value = false
  }
}

function expandAllDirScan() { dirScanActiveNames.value = Object.keys(groupedDirScans.value) }
function collapseAllDirScan() { dirScanActiveNames.value = [] }

function exportDirScanUrls() {
  if (!sessionValid() || !ready.value) return
  const dirScans = reportData.value?.dirScans || []
  if (dirScans.length === 0) {
    feedback.warning(t('report.noDataToExport'))
    return
  }
  const seen = new Set()
  const exportData = []
  for (const row of dirScans) {
    if (row.url && !seen.has(row.url)) {
      seen.add(row.url)
      exportData.push(row.url)
    }
  }
  const blob = new Blob([exportData.join('\n')], { type: 'text/plain;charset=utf-8' })
  downloadFile(blob, 'dirscan_urls_' + reportData.value.versionId + '.txt')
  feedback.success(t('report.exportSuccessCount', { count: exportData.length }))
}

function getHttpStatusType(status) {
  if (status?.startsWith('2')) return 'success'
  if (status?.startsWith('3')) return 'warning'
  if (status?.startsWith('4') || status?.startsWith('5')) return 'danger'
  return 'info'
}

function getSeverityType(severity) {
  const map = { critical: 'danger', high: 'danger', medium: 'warning', low: 'info', info: '', unknown: 'info' }
  return map[severity?.toLowerCase()] || 'info'
}

function getDirScanStatusType(code) {
  if (code >= 200 && code < 300) return 'success'
  if (code >= 300 && code < 400) return 'warning'
  if (code >= 400 && code < 500) return 'danger'
  if (code >= 500) return 'danger'
  return 'info'
}

function formatSize(bytes) {
  if (!bytes || bytes < 0) return '-'
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / 1024 / 1024).toFixed(1) + ' MB'
}

function getAppSource(app) {
  if (!app) return ''
  const match = app.match(/\[([^\]]+)\]$/)
  if (!match) return labels.value.unknownSource
  const { sources, customCount } = labels.value
  return match[1].split('+').map(part => {
    const ids = part.match(/^custom\(([^)]+)\)$/)
    if (ids) return customCount(ids[1].split(',').length)
    return Object.hasOwn(sources, part) ? sources[part] : part
  }).join(' + ')
}

function getAppTagType(app) {
  if (!app) return 'info'
  if (app.includes('[httpx+wappalyzer+custom(')) return 'danger'
  if (app.includes('[httpx+wappalyzer]')) return 'primary'
  if (app.includes('[httpx]') || app.includes('[wappalyzer]')) return 'success'
  if (app.includes('[builtin]')) return 'warning'
  if (app.includes('custom(')) return 'danger'
  return 'info'
}
</script>

<style lang="scss" scoped>
.report-page {
  min-width: 0;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;

  .report-context {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .report-context { font-size: 13px; }
  .report-context .el-button { color: var(--el-color-primary); }
  .report-notice { margin-bottom: var(--ui-gap); }
  // 浅色底上的状态文字单独提高对比度，保留标签背景和图标的语义色。
  :deep(.report-status .el-tag), .title-section .el-tag {
    color: color-mix(in srgb, var(--ui-text) 62%, var(--el-tag-text-color));
  }
  :deep(.el-alert .el-alert__title) { color: var(--ui-text); }
  .report-conclusion, .ledger-hint { margin: var(--ui-gap) 0 0; font-size: 14px; line-height: 1.6; color: var(--ui-muted); }
  .report-conclusion strong { color: var(--ui-text); }
  .snapshot-limit { display: block; margin-top: 4px; color: var(--ui-text); }
  .report-notice a { text-decoration: underline; color: var(--ui-text); }
  .report-header {
    margin-bottom: var(--ui-gap);
    container-type: inline-size;
  }

  .report-facts {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 116px), 1fr));
    gap: var(--ui-gap);
    margin: var(--ui-gap) 0 0;
    > div { min-width: 0; }

    dt { color: var(--ui-muted); font-size: 13px; }
    dd { margin: 6px 0 0; font-size: 14px; line-height: 1.6; }
  }

  .report-header {
    .partial-hint { margin-top: var(--ui-gap); }

    .task-info {
      border-top: 1px solid var(--ui-border);
      padding-top: var(--ui-gap);
    }

    .header-content {
      display: flex;
      justify-content: space-between;
      align-items: center;
      flex-wrap: wrap;
      gap: 12px;
      .title-section {
        display: flex;
        align-items: center;
        flex-wrap: wrap;
        gap: 10px;
        h2 { margin: 0; font-size: 18px; font-weight: 600; }
      }
      .action-section { display: flex; flex-wrap: wrap; gap: 8px; }
      .action-section .el-button { margin: 0; }
    }
    .target-text {
      max-height: 5em;
      overflow-y: auto;
      white-space: pre-wrap;
    }
    .stat-number {
      font-size: 20px;
      font-weight: 600;
      color: var(--ui-text);
      line-height: 1.2;
      &.danger { color: color-mix(in srgb, var(--el-color-danger), var(--ui-text) 18%); }
    }
  }

  .report-tabs {
    container-type: inline-size;
    border: 1px solid var(--ui-border);
    border-radius: var(--ui-radius);
    overflow: hidden;
    background: var(--ui-surface);
    padding: 0 var(--ui-gap) var(--ui-gap);

    :deep(.el-tabs__item) { height: 50px; }
    :deep(.el-tabs__header) { margin-bottom: var(--ui-gap); }
  }

  .tab-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 15px;
    .total-info { color: var(--ui-muted); font-size: 14px; margin-inline-end: auto; }
    .el-input { width: min(100%, 250px); }
    .el-select { width: min(100%, 148px); }
    .tab-actions { display: flex; flex-wrap: wrap; gap: 10px; }
  }

  .stats-row {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: var(--ui-gap) calc(2 * var(--ui-gap));
  }

  .stat-group {
    display: flex;
    flex-direction: column;
    font-size: 14px;
    min-width: 0;

    h3 {
      margin: 0 0 12px;
      font-size: 15px;
      font-weight: 600;
      color: var(--ui-text);
    }

    .empty-hint {
      flex: 1;
      display: grid;
      place-items: center;
      min-height: 72px;
      color: var(--ui-muted);
      font-size: 13px;
      background: var(--el-fill-color-lighter);
      border-radius: 6px;
    }
  }

  .top-item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-block: 8px;
    color: var(--el-text-color-regular);

    & + * { border-top: 1px solid var(--ui-border); }
    .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .count { margin-inline-start: auto; font-weight: 500; color: var(--ui-text); }
  }

  .dirscan-stat-row {
    display: grid;
    margin-top: var(--ui-gap);
    border-top: 1px solid var(--ui-border);
    padding-top: var(--ui-gap);
    grid-template-columns: repeat(5, minmax(0, 1fr));
    gap: 10px;
    .stat-card-small {
      text-align: center;
      .stat-value { font-size: 20px; font-weight: 600; color: var(--ui-text); }
      .stat-label { color: var(--ui-muted); margin-top: 5px; font-size: 13px; }
    }
  }

  @container (max-width: 790px) {
    .stats-row { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  }

  @container (max-width: 480px) {
    .stats-row { grid-template-columns: minmax(0, 1fr); }
    .dirscan-stat-row { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .stat-card-small:first-child { grid-column: 1 / -1; }
    .tab-header .el-input, .tab-header .el-select { width: 100%; }
    .el-pagination { overflow: auto; max-width: 100%; }
  }

  @container (max-width: 680px) {
    .report-header .task-info {
      grid-template-columns: repeat(6, minmax(0, 1fr));

      > div { grid-column: span 2; }
      > div:nth-child(-n+2) { grid-column: span 3; }
      > div:nth-child(n+3) {
        display: flex;
        flex-direction: column;
        dt { flex: 1; }
      }
    }
  }

  .target-collapse {
    .collapse-title {
      display: flex;
      align-items: center;
      .target-name { font-weight: 500; color: var(--el-color-primary); }
    }
  }

  .url-link {
    color: var(--el-color-primary);
    text-decoration: none;
    &:hover { text-decoration: underline; }
  }

  .asset-cell {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
    .authority {
      flex: 0 0 100%;
      min-width: 0;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      font-family: monospace;
    }
    .el-tag { flex-shrink: 0; }
  }

  .app-tags { display: flex; flex-wrap: wrap; gap: 4px; }
  .app-tag { margin: 0; flex-shrink: 0; }

  .image-error {
    width: 60px;
    height: 40px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--el-fill-color-light);
    border-radius: 4px;
    color: var(--el-text-color-secondary);
  }

  .loading-container {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    height: 300px;
    color: var(--el-text-color-secondary);
  }

  .empty-container {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    padding: 60px 0;
  }

  .empty-hint {
    color: var(--ui-muted);
    line-height: 1.6;
    font-size: 13px;
  }
}
</style>
