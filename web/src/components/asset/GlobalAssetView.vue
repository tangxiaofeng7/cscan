<template>
  <div class="global-asset-view">
    <div class="toolbar">
      <div class="toolbar-left">
        <el-input
          v-model="filters.query"
          :aria-label="$t('asset.globalView.searchPlaceholder')"
          :placeholder="$t('asset.globalView.searchPlaceholder')"
          clearable
          class="search-input"
          @clear="handleFilterChange"
          @keyup.enter="handleFilterChange"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
      </div>

      <div class="toolbar-right">
        <el-select
          v-model="filters.ports"
          :aria-label="$t('asset.targetView.subPorts')"
          multiple
          collapse-tags
          clearable
          filterable
          :placeholder="$t('asset.targetView.subPorts')"
          class="filter-select"
          @change="handleFilterChange"
        >
          <el-option v-for="p in filterOptions.ports" :key="p" :value="p" :label="String(p)" />
        </el-select>

        <el-select
          v-model="filters.statusCodes"
          :aria-label="$t('asset.targetView.subStatusCode')"
          multiple
          collapse-tags
          clearable
          filterable
          :placeholder="$t('asset.targetView.subStatusCode')"
          class="filter-select"
          @change="handleFilterChange"
        >
          <el-option v-for="s in filterOptions.statusCodes" :key="s" :value="s" :label="String(s)" />
        </el-select>

        <el-select
          v-model="filters.technologies"
          :aria-label="$t('asset.targetView.subTechnologies')"
          multiple
          collapse-tags
          clearable
          filterable
          :placeholder="$t('asset.targetView.subTechnologies')"
          class="filter-select filter-select-lg"
          @change="handleFilterChange"
        >
          <el-option v-for="tech in filterOptions.technologies" :key="tech" :value="tech" :label="tech" />
        </el-select>

        <el-select
          v-model="filters.labels"
          :aria-label="$t('asset.targetView.labels')"
          multiple
          collapse-tags
          clearable
          filterable
          :placeholder="$t('asset.targetView.labels')"
          class="filter-select"
          @change="handleFilterChange"
        >
          <el-option v-for="label in filterOptions.labels" :key="label" :value="label" :label="label" />
        </el-select>

        <el-button link @click="handleReset">{{ $t('asset.targetView.filterReset') }}</el-button>

        <el-button type="primary" plain :loading="exporting" :disabled="!canExport" @click="handleExport">
          <el-icon><Download /></el-icon>
          <template v-if="exporting && verifying">{{ label('verifying') }} {{ exportProgress }} / {{ total }}</template>
          <template v-else>{{ exporting ? $t('asset.globalView.exporting', { done: exportProgress }) : $t('common.export') }}</template>
        </el-button>
        <el-button v-if="exporting" link @click="cancelExport">{{ label('cancelExport') }}</el-button>
      </div>
    </div>
    <p v-if="currentRows" class="export-scope">{{ label('exportScope') }}</p>

    <el-alert
      v-if="requestStatus === 'forbidden'"
      :title="$t('asset.attackSurface.dataForbidden')"
      type="warning"
      show-icon
      :closable="false"
    />
    <el-alert
      v-else-if="['error', 'timeout', 'changed'].includes(requestStatus)"
      :title="failureMessage"
      type="error"
      show-icon
      :closable="false"
    >
      <template #default>
        <span v-if="list.length">{{ label('snapshot') }} · {{ snapshotTime }} · {{ label('readonly') }}</span>
        <el-button link type="primary" @click="fetchData">{{ $t('asset.attackSurface.retry') }}</el-button>
      </template>
    </el-alert>

    <el-table v-if="requestStatus === 'loading' || requestStatus === 'success' || list.length"
      :inert="requestStatus !== 'success' || undefined"
      :data="list"
      v-loading="loading"
      class="global-table row-clickable"
      @row-click="openAssetDetail"
    >
      <el-table-column :label="$t('asset.globalView.colSubdomain')" min-width="220">
        <template #default="{ row }">
          <div class="endpoint-cell">
            <a class="endpoint-host" :href="serviceUrl(row)" target="_blank" rel="noopener noreferrer" @click.stop>{{ row.host || '-' }}</a>
            <div v-if="row.title" class="endpoint-title">{{ row.title }}</div>
            <div v-if="row.domain && row.domain !== row.host" class="endpoint-meta">{{ row.domain }}</div>
            <div v-if="row.cname" class="endpoint-meta">CNAME: {{ row.cname }}</div>
          </div>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.globalView.colPort')" width="115">
        <template #default="{ row }">
          <div class="port-cell">
            <strong>{{ row.port || '-' }}</strong>
            <span>{{ row.service || '-' }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.globalView.colIp')" min-width="160">
        <template #default="{ row }">
          <div v-if="row.ips && row.ips.length" class="ip-list">
            <span v-for="ip in row.ips.slice(0, 2)" :key="ip" class="ip-badge">{{ ip }}</span>
            <span v-if="row.ips.length > 2" class="muted">+{{ row.ips.length - 2 }}</span>
          </div>
          <span v-else class="muted">{{ row.ip || '-' }}</span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.globalView.colApplication')" min-width="200">
        <template #default="{ row }">
          <div v-if="row.technologies && row.technologies.length" class="tech-list">
            <TechTag v-for="tech in row.technologies.slice(0, 4)" :key="tech" :tech="tech" class="tech-tag" />
            <span v-if="row.technologies.length > 4" class="tech-more">+{{ row.technologies.length - 4 }}</span>
          </div>
          <span v-else class="muted">-</span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.globalView.colStatus')" width="100" align="center">
        <template #default="{ row }">
          <span
            v-if="getStatusCodeText(row.status)"
            class="status-badge"
            :class="getStatusCodeClass(row.status)"
          >{{ getStatusCodeText(row.status) }}</span>
          <span v-else class="muted">-</span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.globalView.colTls')" min-width="220">
        <template #default="{ row }">
          <span v-if="row.tls?.status === 'unavailable'" class="muted">{{ label('certUnknown') }}</span>
          <div v-else-if="row.tls" class="tls-cell">
            <div class="tls-heading">
              <el-tag :type="tlsTagType(row.tls.status)" size="small">{{ tlsStatusLabel(row.tls.status) }}</el-tag>
              <el-button link type="primary" @click.stop="showCertificates(row)">{{ $t('asset.globalView.viewCertificate') }}</el-button>
            </div>
            <div class="tls-subject">{{ row.tls.subjectCn || '-' }}</div>
            <div v-if="row.tls.issuerOrg" class="tls-meta">{{ row.tls.issuerOrg }}</div>
            <div v-if="row.tls.notAfter" class="tls-meta">{{ $t('asset.globalView.tlsExpires', { date: formatCertificateExpiry(row.tls.notAfter) }) }}</div>
          </div>
          <span v-else class="muted">-</span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.globalView.colScreenshot')" width="112" align="center">
        <template #default="{ row }">
          <ScreenshotHoverPreview
            v-if="row.screenshot"
            :src="formatScreenshotUrl(row.screenshot)"
            :alt="row.title || row.host"
          >
            <el-image
              :src="formatScreenshotUrl(row.screenshot)"
              fit="cover"
              lazy
              class="screenshot-thumb"
            >
              <template #error>
                <div class="screenshot-fallback"><el-icon><Picture /></el-icon></div>
              </template>
            </el-image>
          </ScreenshotHoverPreview>
          <span v-else class="muted">-</span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.targetView.labels')" min-width="150">
        <template #default="{ row }">
          <div v-if="row.labels && row.labels.length" class="tech-list">
            <el-tag v-for="label in row.labels.slice(0, 4)" :key="label" size="small" class="label-tag">{{ label }}</el-tag>
            <span v-if="row.labels.length > 4" class="tech-more">+{{ row.labels.length - 4 }}</span>
          </div>
          <span v-else class="muted">-</span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('asset.targetView.colUpdateTime')" width="160">
        <template #default="{ row }">
          <span class="muted">{{ row.updatedAtMs ? formatRelativeTime(row.updatedAtMs, $i18n.locale) : row.lastUpdatedFull || '-' }}</span>
        </template>
      </el-table-column>

      <template #empty>
        <el-empty :image-size="76" :description="$t('asset.targetView.noData')" />
      </template>
    </el-table>

    <AppDrawer
      read-only
      v-model="certDrawerVisible"
      :title="$t('asset.globalView.certificateDrawer', { target: certTarget })"
      size="min(100vw, max(640px, 58vw))"
    >
      <el-alert v-if="certFailed" type="warning" :closable="false" :title="label('certUnknown')" />
      <el-table v-else :data="certList" v-loading="certLoading">
        <el-table-column :label="$t('asset.globalView.colService')" min-width="180">
          <template #default="{ row }">
            <span class="mono">{{ row.host }}:{{ row.port }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('asset.globalView.certificateSubject')" min-width="220">
          <template #default="{ row }">{{ row.subjectCn || row.subjectDn || '-' }}</template>
        </el-table-column>
        <el-table-column :label="$t('asset.globalView.certificateIssuer')" min-width="220">
          <template #default="{ row }">{{ row.issuerOrg || row.issuerDn || '-' }}</template>
        </el-table-column>
        <el-table-column :label="$t('asset.globalView.certificateExpiry')" min-width="170">
          <template #default="{ row }">{{ row.notAfter ? formatCertificateExpiry(row.notAfter) : '-' }}</template>
        </el-table-column>
        <template #empty>
          <div class="empty-wrap">{{ $t('asset.globalView.certificateEmpty') }}</div>
        </template>
      </el-table>
    </AppDrawer>

    <AssetDetailSheet
      v-model="assetSheetOpen"
      :asset-id="assetSheetId"
      :target-id="targetId"
      :expected-tls="list.find(row => row.id === assetSheetId)?.tls"
    />

    <div v-if="total > 0" class="pagination-wrap">
      <el-pagination
        :current-page="page"
        :page-size="pageSize"
        :page-sizes="[10, 20, 50, 100]"
        :total="total"
        layout="total, sizes, prev, pager, next"
        @current-change="handlePageChange"
        @size-change="handleSizeChange"
      />
    </div>
  </div>
</template>

<script setup>
import { computed, ref, reactive, shallowRef, onMounted, onBeforeUnmount, watch } from 'vue'
import { feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { Search, Download, Picture } from '@element-plus/icons-vue'
import { getAssetInventory, getAssetFilterOptions, getAssetTargetCerts } from '@/api/asset'
import { InventoryChangedError, readExportRows, readInventoryPage } from './inventoryPage'
import { downloadInventoryCsv, inventoryRowCsv } from './inventoryCsv'
import { useInventoryText } from '@/i18n/review-inventory'
import { formatRelativeTime, getStatusCodeClass, getStatusCodeText } from './targetViewUtils'
import { formatScreenshotUrl } from '@/utils/screenshot'
import ScreenshotHoverPreview from '@/components/common/ScreenshotHoverPreview.vue'
import AppDrawer from '@/components/common/AppDrawer.vue'
import AssetDetailSheet from './AssetDetailSheet.vue'
import TechTag from '@/components/common/TechTag.vue'

const { t } = useI18n()
const label = useInventoryText()

const props = defineProps({
  scopeQuery: {
    type: String,
    default: ''
  },
  targetId: {
    type: String,
    default: ''
  },
  metricFilters: {
    type: Object,
    default: () => ({})
  }
})

const loading = ref(false)
const list = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(10)
const requestStatus = ref('idle')
const failureMessage = computed(() => {
  if (requestStatus.value === 'changed') return label('exportChanged')
  if (requestStatus.value === 'timeout') return label('timedOut')
  return t('asset.attackSurface.loadFailed')
})
const loaded = shallowRef(null)
const snapshotTime = ref('')
const currentRows = computed(() => requestStatus.value === 'success' && list.value.length > 0 &&
  loaded.value?.key === JSON.stringify(buildParams(page.value, pageSize.value)))
const canExport = computed(() => currentRows.value && !exporting.value)

const emptyOptions = () => ({ ports: [], statusCodes: [], technologies: [], labels: [] })
const filters = reactive({ query: props.scopeQuery, ...emptyOptions() })
const filterOptions = ref(emptyOptions())

const exporting = ref(false)
const verifying = ref(false)
const exportProgress = ref(0)
const certDrawerVisible = ref(false)
const certLoading = ref(false)
const certFailed = ref(false)
const certTarget = ref('')
const certList = ref([])
const assetSheetOpen = ref(false)
const assetSheetId = ref('')

let queryDebounce = null
let dataRequestSeq = 0
let activeExport = null
let filterOptionsRequestSeq = 0
let certRequestSeq = 0
let needOptions = false

function buildParams(requestPage, requestPageSize) {
  return {
    page: requestPage,
    pageSize: requestPageSize,
    targetId: props.targetId || undefined,
    query: filters.query || undefined,
    ports: filters.ports.length ? filters.ports : undefined,
    statusCodes: filters.statusCodes.length ? filters.statusCodes : undefined,
    technologies: filters.technologies.length ? filters.technologies : undefined,
    labels: filters.labels.length ? filters.labels : undefined,
    ...(props.metricFilters || {}),
  }
}

function isForbidden(error) {
  return [401, 403].includes(Number(error?.response?.status || error?.status || error?.code)) || error?.message === 'Unauthorized'
}

async function fetchData() {
  clearTimeout(queryDebounce)
  queryDebounce = null
  cancelExport()
  const seq = ++dataRequestSeq
  const retryOptions = needOptions
  const key = JSON.stringify(buildParams(page.value, pageSize.value))
  const params = JSON.parse(key)
  const previous = loaded.value
  if (previous?.key !== key) clearRows()
  else closeDetails()
  loading.value = true
  requestStatus.value = 'loading'
  try {
    const res = await getAssetInventory(params)
    if (seq !== dataRequestSeq) return
    const payload = readInventoryPage(res, params)
    list.value = payload.list
    total.value = payload.total
    snapshotTime.value = new Date().toLocaleString()
    loaded.value = { params, key, total: payload.total, list: payload.list }
    requestStatus.value = 'success'
    if (retryOptions && needOptions) fetchFilterOptions()
  } catch (err) {
    if (seq !== dataRequestSeq) return
    const timeout = ['ECONNABORTED', 'ETIMEDOUT'].includes(err?.code)
    requestStatus.value = isForbidden(err) ? 'forbidden' : timeout ? 'timeout' : 'error'
    if (requestStatus.value === 'forbidden') clearAccess()
  } finally {
    if (seq === dataRequestSeq) loading.value = false
  }
}

function closeDetails() {
  certRequestSeq++
  certDrawerVisible.value = false
  certList.value = []
  certTarget.value = ''
  assetSheetOpen.value = false
  assetSheetId.value = ''
}

function clearRows() {
  cancelExport()
  loaded.value = null
  list.value = []
  total.value = 0
  snapshotTime.value = ''
  closeDetails()
}

function clearAccess() {
  dataRequestSeq++
  filterOptionsRequestSeq++
  clearRows()
  filterOptions.value = emptyOptions()
  needOptions = true
  Object.assign(filters, emptyOptions())
  page.value = 1
  loading.value = false
  requestStatus.value = 'forbidden'
}

async function fetchFilterOptions() {
  const seq = ++filterOptionsRequestSeq
  needOptions = false
  filterOptions.value = emptyOptions()
  try {
    const res = await getAssetFilterOptions({ targetId: props.targetId || undefined })
    if (seq !== filterOptionsRequestSeq) return
    const data = res?.data ?? res
    // 旧接口可能忽略 targetId 并返回全局筛选值。仅接收能核对同一范围的结果。
    if (res?.code !== 0 || (data.code != null && data.code !== 0) ||
        (data.targetId ?? '') !== props.targetId) throw new Error('Invalid filter scope')
    filterOptions.value = data
  } catch {
    if (seq === filterOptionsRequestSeq) needOptions = true
  }
}

function handleFilterChange() {
  page.value = 1
  fetchData()
}

function handleReset() {
  filters.query = ''
  filters.ports = []
  filters.statusCodes = []
  filters.technologies = []
  filters.labels = []
  handleFilterChange()
}

function handlePageChange(newPage) {
  page.value = newPage
  fetchData()
}

function handleSizeChange(newSize) {
  pageSize.value = newSize
  page.value = 1
  fetchData()
}

function serviceUrl(row) {
  const scheme = row.service === 'https' || row.port === 443 ? 'https' : 'http'
  return `${scheme}://${row.host}:${row.port}`
}

function openAssetDetail(row) {
  if (!currentRows.value || !row?.id || !list.value.includes(row)) return
  assetSheetId.value = row.id
  assetSheetOpen.value = true
}

function tlsTagType(status) {
  if (status === 'expired') return 'danger'
  if (status === 'expiring') return 'warning'
  return status === 'valid' ? 'success' : 'info'
}

function tlsStatusLabel(status) {
  return ['expired', 'expiring', 'valid'].includes(status) ? t(`asset.globalView.tlsStatus.${status}`) : label('unknown')
}

function formatCertificateExpiry(value) {
  const date = new Date(Number(value))
  return Number.isNaN(date.getTime()) ? '-' : date.toLocaleDateString()
}

async function showCertificates(row) {
  if (!currentRows.value || !list.value.includes(row)) return
  const seq = ++certRequestSeq
  certTarget.value = `${row.host}:${row.port}`
  certDrawerVisible.value = true
  certLoading.value = true
  certFailed.value = false
  certList.value = []
  try {
    const res = await getAssetTargetCerts({ targetId: props.targetId, host: row.host, port: row.port, page: 1, pageSize: 100 })
    if (seq !== certRequestSeq) return
    const records = res?.data?.list ?? res?.list
    if (res?.code !== 0 || !Array.isArray(records) || !records.length ||
        records.some(cert => cert?.host !== row.host || cert.port !== row.port)) throw new Error('Certificate unavailable')
    certList.value = records
  } catch {
    if (seq === certRequestSeq) certFailed.value = true
  } finally {
    if (seq === certRequestSeq) certLoading.value = false
  }
}

function resetExport() {
  activeExport = null
  exporting.value = false
  verifying.value = false
  exportProgress.value = 0
}

// Retire the operation before aborting. Even a transport that responds after
// cancellation must not update the next export or discard its visible rows.
function cancelExport() {
  const controller = activeExport
  resetExport()
  controller?.abort()
}

async function handleExport() {
  if (!canExport.value) return
  const snapshot = loaded.value
  const seq = dataRequestSeq
  const controller = new AbortController()
  activeExport = controller
  const current = () => activeExport === controller && !controller.signal.aborted &&
    seq === dataRequestSeq && loaded.value === snapshot && currentRows.value
  const fetchPage = params => getAssetInventory(params, { signal: controller.signal })
  const progress = (n, verify = false) => {
    if (!current()) return
    verifying.value = verify
    exportProgress.value = n
  }
  exporting.value = true
  progress(0)
  try {
    const rows = await readExportRows(snapshot, fetchPage, current, progress, inventoryRowCsv)
    if (!current()) return

    const header = [
      t('asset.globalView.csvHost'),
      t('asset.globalView.csvPort'),
      t('asset.globalView.csvIp'),
      t('asset.globalView.csvService'),
      t('asset.globalView.csvStatus'),
      t('asset.globalView.csvTitle'),
      t('asset.globalView.csvTech'),
      t('asset.globalView.csvLabels'),
      t('asset.globalView.csvDomain'),
      t('asset.globalView.csvFirstSeen'),
      t('asset.globalView.csvLastUpdated'),
    ]

    const ts = new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')
    downloadInventoryCsv(`assets-${ts}.csv`, header, rows)
    feedback.success(t('asset.globalView.exportSuccess', { count: rows.length }))
  } catch (err) {
    if (!current()) return
    if (isForbidden(err)) {
      clearAccess()
      return
    }
    if (err instanceof InventoryChangedError) {
      closeDetails()
      requestStatus.value = 'changed'
      return
    }
    feedback.error(t('asset.globalView.exportFailed'))
  } finally {
    if (activeExport === controller) resetExport()
  }
}

watch(currentRows, available => {
  if (!available && activeExport) cancelExport()
}, { flush: 'sync' })

watch(() => props.scopeQuery, value => {
  if (filters.query === value) return
  filters.query = value || ''
  page.value = 1
})

watch(
  () => [props.targetId, props.metricFilters],
  ([target], [previous]) => {
    page.value = 1
    if (target !== previous) Object.assign(filters, emptyOptions())
    fetchFilterOptions()
    fetchData()
  },
  { deep: true }
)

watch(certDrawerVisible, visible => {
  if (!visible) {
    certRequestSeq += 1
    certLoading.value = false
  }
})

watch(() => filters.query, () => {
  // Retire the previous page immediately, including any pending refresh.
  // Only the network request waits for the end of typing.
  dataRequestSeq++
  clearRows()
  loading.value = true
  requestStatus.value = 'loading'
  clearTimeout(queryDebounce)
  queryDebounce = setTimeout(handleFilterChange, 500)
}, { flush: 'sync' })

function refresh() {
  if (queryDebounce) page.value = 1
  return Promise.all([fetchFilterOptions(), fetchData()])
}

onMounted(refresh)
defineExpose({ refresh })

onBeforeUnmount(() => {
  cancelExport()
  loaded.value = null
  if (queryDebounce) clearTimeout(queryDebounce)
  dataRequestSeq += 1
  filterOptionsRequestSeq += 1
  certRequestSeq += 1
})
</script>

<style scoped lang="scss">
.global-asset-view {
  display: flex;
  flex-direction: column;
  gap: var(--ui-gap);
  container-type: inline-size;
}

.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;

  .toolbar-left {
    flex: 1 1 196px;
    min-width: 0;
  }

  .toolbar-right {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    flex: 2 1 632px;
    min-width: 0;

    .el-button {
      margin-left: 0;
    }
  }
}

.search-input {
  width: 100%;
}

.export-scope {
  margin: 0;
  color: var(--ui-muted);
  font-size: 13px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.filter-select {
  flex: 1 1 108px;
  min-width: 0;
}

.filter-select-lg {
  flex-grow: 1.4;
}

@container (max-width: 735px) {
  .filter-select {
    flex-basis: calc(50% - 4px);
  }
}

.global-table {
  width: 100%;
}

.row-clickable {
  :deep(.el-table__body tr) {
    cursor: pointer;
  }

  :deep(.el-table__body tr:hover > td.el-table__cell) {
    background: var(--el-fill-color-light);
  }
}

.endpoint-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.endpoint-host {
  font-weight: 500;
  font-size: 14px;
  color: var(--el-color-primary);
  text-decoration: none;
  word-break: break-all;

  &:hover {
    text-decoration: underline;
  }
}

.endpoint-title,
.endpoint-meta,
.tls-meta {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.port-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;

  span {
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }
}

.ip-list {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;

  .ip-badge {
    display: inline-flex;
    padding: 1px 6px;
    border-radius: 3px;
    font-size: 11px;
    line-height: 16px;
    background: var(--el-fill-color);
    color: var(--el-text-color-regular);
    border: 1px solid var(--el-border-color-lighter);
  }
}

.status-badge {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 500;
  line-height: 16px;

  &.status-2xx { background: rgba(103, 194, 58, 0.1); color: #67c23a; }
  &.status-3xx { background: rgba(64, 158, 255, 0.1); color: #409eff; }
  &.status-4xx { background: rgba(230, 162, 60, 0.1); color: #e6a23c; }
  &.status-5xx { background: rgba(245, 108, 108, 0.1); color: #f56c6c; }
  &.status-other { background: rgba(144, 147, 153, 0.1); color: #909399; }
}

.tech-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;

  .tech-more {
    font-size: 11px;
    color: var(--el-text-color-secondary);
  }
}

.tls-cell {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 4px;
}

.tls-heading {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tls-subject {
  overflow: hidden;
  font-size: 13px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.screenshot-thumb {
  width: 72px;
  height: 48px;
  cursor: default;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 4px;
}

.screenshot-fallback,
.screenshot-hover-error {
  display: grid;
  color: var(--el-text-color-secondary);
  place-items: center;
  background: var(--el-fill-color-light);
}

.screenshot-fallback {
  width: 72px;
  height: 48px;
}

.screenshot-hover-preview,
.screenshot-hover-error {
  width: min(50vw, 960px);
  height: min(50vh, 620px);
  max-width: calc(100vw - 32px);
  max-height: calc(100vh - 32px);
}

.label-tag {
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
}

.muted {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.mono {
  font-family: var(--el-font-family-mono, monospace);
}

.empty-wrap {
  padding: 32px 0;
  color: var(--el-text-color-secondary);
}

.pagination-wrap {
  display: flex;
  justify-content: flex-end;
  padding-top: 4px;
}
</style>
