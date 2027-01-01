<template>
  <div class="targets-view">
    <div class="toolbar">
      <div class="toolbar-left">
        <el-input
          v-model="searchQuery"
          :placeholder="$t('asset.targetView.searchPlaceholder')"
          clearable
          class="search-input"
          @clear="handleSearch"
          @keyup.enter="handleSearch"
        >
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
        <el-select
          v-model="orgFilter"
          class="org-filter"
          filterable
          clearable
          :value-on-clear="''"
          :aria-label="$t('task.organization')"
          :placeholder="$t('common.allOrganizations')"
          :loading="loadingOrgs"
          @visible-change="openOrganizations"
        >
          <template #label>{{ selectedOrg?.name || orgFilter }}</template>
          <el-option v-if="enabledOrgs.length" value="" :label="$t('common.allOrganizations')" />
          <el-option v-for="org in enabledOrgs" :key="org.id" :value="org.id" :label="org.name" />
          <template v-if="orgsUnavailable" #empty>
            <div class="org-error" role="status">
              {{ $t('task.orgUnavailable') }}
              <el-button link type="primary" @click="loadOrganizations">{{ $t('readState.retry') }}</el-button>
            </div>
          </template>
        </el-select>
        <span v-if="orgFilter && !orgBlocked" class="org-hint" role="status">{{ $t('asset.targetView.orgHint') }}</span>
        <template v-if="!orgFilter">
          <TargetTypeFilter v-model="typeFilter" />
          <ScanStatusFilter v-model="statusFilter" />
          <el-checkbox v-model="archived">{{ label('archived') }}</el-checkbox>
        </template>
      </div>

      <div class="toolbar-right">
        <el-button v-if="canManageInventory" @click="$emit('create-target')">
          <el-icon><Plus /></el-icon>
          {{ $t('asset.manualAddAsset') }}
        </el-button>

        <el-button v-if="canCreateTask" type="primary" @click="handleStartScan">
          <el-icon><Plus /></el-icon>
          {{ $t('menu.TaskCreate') }}
        </el-button>

        <el-button
          v-if="canManageInventory"
          :type="selectedRows.length ? 'danger' : 'default'"
          plain
          :disabled="!archiveSelection"
          @click="handleBatchDelete"
        >
          <el-icon><Delete /></el-icon>
          {{ label(viewingArchive ? 'restore' : 'archive') }}{{ selectedRows.length ? ` (${selectedRows.length})` : '' }}
        </el-button>
      </div>
    </div>

    <InventoryArchiveDialog v-if="canManageInventory" :key="workspaceId" ref="archiveDialog"
      @recheck="fetchData(true, captureArchiveAccess())" @done="archiveDone" />
    <el-alert v-if="orgBlocked && !loadingOrgs" class="org-warning" type="warning" :closable="false"
      :title="$t(orgWarning) + ' · ' + orgFilter">
      <el-button link @click="loadOrganizations">{{ $t('readState.retry') }}</el-button>
    </el-alert>
    <el-alert v-else-if="loadFailed" type="error" :closable="false" :title="label('fetchFailed')">
      <el-button link @click="fetchData(true)">{{ $t('asset.attackSurface.retry') }}</el-button>
    </el-alert>
    <!-- Skeleton：首次加载且无数据时显示骨架行（对齐 open-asm DataTable skeleton） -->
    <div v-else-if="loading && list.length === 0" class="table-skeleton">
      <div v-for="i in pageSize > 10 ? 10 : pageSize" :key="i" class="skeleton-row">
        <div class="skeleton-bar" :style="{ width: '34%' }" />
        <div class="skeleton-bar" :style="{ width: '12%' }" />
        <div class="skeleton-bar" :style="{ width: '16%' }" />
        <div class="skeleton-bar" :style="{ width: '14%' }" />
      </div>
    </div>

    <!-- Table -->
    <el-table
      v-else
      ref="tableRef"
      :data="list"
      v-loading="loading"
      class="target-table"
      row-key="id"
      @selection-change="handleSelectionChange"
      @row-click="handleRowClick"
    >
      <el-table-column type="selection" width="42" reserve-selection />

      <el-table-column
        :label="$t('asset.targetView.columnTarget')"
        min-width="320"
      >
        <template #default="{ row }">
          <div class="target-cell">
            <div class="target-main">
              <span
                v-if="row.colorTag"
                class="color-dot"
                :style="{ background: row.colorTag }"
                :title="$t('asset.targetView.colorTag')"
              />
              <button type="button" class="target-value" :title="row.targetValue" @click.stop="handleRowClick(row)">
                {{ row.targetValue }}
              </button>

              <el-tooltip
                v-if="row.source"
                :content="`${$t('asset.targetView.sourceSync')}: ${row.source}`"
                placement="top"
                effect="dark"
                :show-arrow="false"
                popper-class="source-sync-tip"
              >
                <span class="source-icon">
                  <el-icon><Link /></el-icon>
                </span>
              </el-tooltip>

              <span v-if="row.internalNetworkId" class="internal-badge">
                {{ label('linked') }}
              </span>

              <el-tag
                v-for="label in (row.labels || []).slice(0, 3)"
                :key="label"
                size="small"
                type="info"
                :disable-transitions="true"
                class="row-label-tag"
              >
                {{ label }}
              </el-tag>
              <el-tooltip
                v-if="row.labels && row.labels.length > 3"
                :content="row.labels.join(', ')"
                placement="top"
              >
                <span class="labels-more">+{{ row.labels.length - 3 }}</span>
              </el-tooltip>

              <el-tooltip :content="$t('asset.targetView.editTarget')" placement="top">
                <button type="button" class="edit-icon" :aria-label="$t('asset.targetView.editTarget')" @click.stop="emit('edit-target', row.id)">
                  <el-icon><EditPen /></el-icon>
                </button>
              </el-tooltip>
            </div>
            <RegistrationNotice :registration="row.registration" />
            <div v-if="row.memo" class="target-memo" :title="row.memo">
              <el-icon><EditPen /></el-icon>
              <span class="memo-text">{{ row.memo }}</span>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column
        :label="$t('asset.targetView.columnServices')"
        width="140"
      >
        <template #default="{ row }">
          <span class="services-count">
            {{ row.snapshot?.services?.state === 'unavailable' ? '—' : (row.totalAssetServices ?? 0) }}
            {{ $t('asset.targetView.services') }}
          </span>
          <template v-for="(snapshot, key) in row.snapshot" :key="key">
            <div v-if="key === 'services' || snapshot.state !== 'fresh'" class="registry-note">
              {{ label(key) }} {{ label(snapshot.state === 'fresh' ? 'snapshot' : snapshot.state) }}
              <span v-if="snapshot.updatedAt">{{ new Date(snapshot.updatedAt).toLocaleString() }}</span>
            </div>
          </template>
        </template>
      </el-table-column>

      <el-table-column
        :label="$t('asset.targetView.columnLastDiscovery')"
        width="180"
      >
        <template #default="{ row }">
          <span class="muted-text">{{ formatRelativeTime(row.lastScanTime, $i18n.locale) }}</span>
        </template>
      </el-table-column>

      <el-table-column
        :label="label('task')"
        width="170"
      >
        <template #default="{ row }">
          <TargetStatusBadge :status="row.relatedTaskStatus" />
        </template>
      </el-table-column>

      <template #empty>
        <el-empty :image-size="76" :description="$t('asset.targetView.noTargets')" />
      </template>
    </el-table>

    <!-- Pagination -->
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
import { computed, ref, shallowRef, toRaw, onMounted, onUnmounted, watch } from 'vue'
import { useUserStore } from '@/stores/user'
import { successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useRecordOrganizations } from '@/composables/useRecordOrganizations'
import InventoryArchiveDialog from './InventoryArchiveDialog.vue'
import { useArchiveAccess } from './useArchiveAccess'
import RegistrationNotice from './RegistrationNotice.vue'
import { useInventoryText } from '@/i18n/review-inventory'
import { Search, Plus, Link, Delete, EditPen } from '@element-plus/icons-vue'
import TargetTypeFilter from './TargetTypeFilter.vue'
import ScanStatusFilter from './ScanStatusFilter.vue'
import TargetStatusBadge from './TargetStatusBadge.vue'
import { getAssetTargetList } from '@/api/asset'
import { formatRelativeTime } from './targetViewUtils'

import { syncShanghaiClock } from './shanghaiDate'

const props = defineProps({
  workspaceId: { type: String, default: '' },
  canCreateTask: Boolean,
})

const emit = defineEmits(['create-target', 'start-scan', 'view-target', 'edit-target'])

const label = useInventoryText()
const archived = ref(false)
const archiveDialog = ref()
const tableRef = ref()
const loadFailed = ref(false)
let requestSeq = 0

const loading = ref(false)
const list = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(10)
const selectedRows = ref([])
const archiveRows = shallowRef(new Map())
const { canArchive: canManageInventory, captureArchiveAccess } = useArchiveAccess(resetAccess)
const user = useUserStore()

const searchQuery = ref('')
const orgFilter = ref('')
const { organizations, enabledOrgs: activeOrgs, loadingOrgs, orgsUnavailable,
  loadOrganizations: readOrganizations, resetOrganizations } = useRecordOrganizations()
const organizationsRequested = ref(false)
const enabledOrgs = computed(() => loadingOrgs.value || orgsUnavailable.value ? [] : activeOrgs.value)
const selectedOrg = computed(() => enabledOrgs.value.find(org => org.id === orgFilter.value))
const orgBlocked = computed(() => !!orgFilter.value && organizationsRequested.value && !selectedOrg.value)
const orgWarning = computed(() => {
  if (orgsUnavailable.value) return 'task.orgUnavailable'
  return organizations.value.some(org => org.id === orgFilter.value && org.status === 'disable')
    ? 'common.disabled' : 'task.reviewOrgUnknown'
})
const viewingArchive = computed(() => !orgFilter.value && archived.value)
const typeFilter = ref('')
const statusFilter = ref('')

let searchDebounce = null
let orgRequest = 0

function clearRows() {
  ++requestSeq
  resetSelection()
  list.value = []
  total.value = 0
  loadFailed.value = false
  loading.value = loadingOrgs.value
}

function resetAccess() {
  ++orgRequest
  resetOrganizations()
  searchQuery.value = ''
  clearTimeout(searchDebounce)
  searchDebounce = null
  page.value = 1
  clearRows()
}

// 只读用户失去菜单时管理员操作权限不会变化，仍需撤下旧列表并使在途查询失效。
watch(() => user.canAccess?.('/asset-management/space-search'), allowed => {
  if (!allowed) resetAccess()
}, { flush: 'sync' })

function openOrganizations(visible) {
  if (visible) return loadOrganizations()
}

async function loadOrganizations() {
  const seq = ++orgRequest
  organizationsRequested.value = true
  const pending = readOrganizations()
  // 组织可能已更名、停用或移除。核对期间保留筛选编号，撤下旧结果和勾选。
  if (orgFilter.value) clearRows()
  await pending
  if (seq !== orgRequest || !orgFilter.value) return
  return fetchData(true)
}

// force=true 时携带 refresh 参数，后端强制重算当页的统计快照
async function fetchData(force = false, current) {
  if (orgBlocked.value) {
    clearRows()
    return false
  }
  const seq = ++requestSeq
  loadFailed.value = false
  loading.value = true
  try {
    // 按组织只核对当前台账和关键词，其他筛选保留到清空组织后恢复。
    const orgId = orgFilter.value
    const filters = orgId ? { orgId } : {
      archived: archived.value,
      targetType: typeFilter.value || undefined,
      scanStatus: statusFilter.value || undefined,
    }
    const params = {
      workspaceId: props.workspaceId,
      ...filters,
      page: page.value,
      pageSize: pageSize.value,
      query: searchQuery.value || undefined,
      refresh: force || undefined,
    }

    // 响应拦截器返回 {code,msg,total,list}（顶层无 data 包裹）
    const res = await getAssetTargetList(params)
    if (seq !== requestSeq) return false
    if (current && !current()) throw new Error('Inventory access changed')
    const payload = res?.data ?? res
    if (!successfulResponse(res) || !Array.isArray(payload?.list) ||
        !Number.isSafeInteger(payload.total) || payload.total < payload.list.length ||
        payload.list.some(row => typeof row?.id !== 'string' || !row.id || row.id.trim() !== row.id) ||
        new Set(payload.list.map(row => row.id)).size !== payload.list.length) throw new Error('invalid inventory response')
    if (orgId && (payload.verifiedOrgId !== orgId || payload.selectionVerified !== true ||
        payload.list.some(row => row.archived || (row.orgId && row.orgId !== orgId)))) {
      throw new Error('unverified inventory organization')
    }
    syncShanghaiClock(payload.serverTime)
    const lastPage = Math.max(1, Math.ceil(payload.total / params.pageSize))
    if (!payload.list.length && params.page > lastPage) {
      page.value = lastPage
      return fetchData(force, current)
    }
    rememberArchiveRows(payload.list, params.page, lastPage)
    list.value = payload.list
    total.value = payload.total
    return true
  } catch {
    if (seq !== requestSeq) return false
    resetSelection()
    loadFailed.value = true
    list.value = []
    total.value = 0
    return false
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function resetSelection() {
  archiveRows.value = new Map()
  tableRef.value?.clearSelection()
  selectedRows.value = []
}

function sameTarget(entry, row) {
  return row.targetValue === entry.name && row.targetType === entry.type &&
    row.archived === entry.archived && row.orgId === entry.orgId
}

// 表格按编号跨页保留勾选。仅保留本页和仍被勾选的其他页快照，不能借用新行的编号。
function rememberArchiveRows(rows, loadedPage, lastPage) {
  const next = new Map()
  for (const row of rows) {
    next.set(row.id, {
      source: toRaw(row), page: loadedPage, name: row.targetValue, type: row.targetType,
      archived: row.archived, orgId: row.orgId
    })
  }
  const unchanged = selectedRows.value.every(row => {
    const old = archiveRows.value.get(row?.id)
    if (!old || old.source !== toRaw(row) || !sameTarget(old, row)) return false
    const fresh = next.get(row.id)
    return fresh ? sameTarget(old, fresh.source) : old.page !== loadedPage && old.page <= lastPage
  })
  if (!unchanged) resetSelection()
  selectedRows.value = selectedRows.value.map(row => {
    if (!next.has(row.id)) next.set(row.id, archiveRows.value.get(row.id))
    return next.get(row.id).source
  })
  archiveRows.value = next
}

const archiveSelection = computed(() => {
  if (!canManageInventory.value || loading.value || loadFailed.value || !selectedRows.value.length) return null
  const seen = new Set()
  for (const row of selectedRows.value) {
    const entry = archiveRows.value.get(row?.id)
    if (!entry || entry.source !== toRaw(row) || seen.has(row.id) || !sameTarget(entry, row) ||
        entry.archived !== viewingArchive.value || typeof entry.name !== 'string' || !entry.name.trim()) return null
    seen.add(row.id)
  }
  return selectedRows.value
})

watch(archiveSelection, (_, previous) => {
  if (previous) archiveDialog.value?.cancelReview?.()
}, { flush: 'sync' })

function handleSearch() {
  clearTimeout(searchDebounce)
  searchDebounce = null
  resetSelection()
  page.value = 1
  fetchData()
}

function handlePageChange(newPage) {
  if (page.value === newPage) return
  page.value = newPage
  fetchData()
}

function handleSizeChange(newSize) {
  resetSelection()
  pageSize.value = newSize
  page.value = 1
  fetchData()
}

function handleRowClick(row) {
  emit('view-target', row.id)
}

function handleSelectionChange(rows) {
  selectedRows.value = Array.isArray(rows) ? [...rows] : []
}

function handleStartScan() {
  const targetIds = selectedRows.value.map(row => row.id)
  emit('start-scan', targetIds)
}

function handleBatchDelete() {
  if (archiveSelection.value) archiveDialog.value?.open(archiveSelection.value, viewingArchive.value)
}

async function archiveDone(successes) {
  const done = new Set(successes)
  for (const row of [...selectedRows.value]) {
    if (done.has(row.id)) tableRef.value?.toggleRowSelection(row, false)
  }
  selectedRows.value = selectedRows.value.filter(row => !done.has(row.id))
  await fetchData(true, captureArchiveAccess())
}

// 搜索输入防抖 500ms（对齐 open-asm useDebounce(500)）
watch(searchQuery, () => {
  ++requestSeq
  resetSelection()
  loading.value = true
  clearTimeout(searchDebounce)
  searchDebounce = setTimeout(handleSearch, 500)
}, { flush: 'sync' })

watch([orgFilter, () => props.workspaceId], () => {
  list.value = []
  total.value = 0
  handleSearch()
}, { flush: 'sync' })

watch([typeFilter, statusFilter, archived], handleSearch, { flush: 'sync' })

onMounted(() => {
  fetchData()
})

onUnmounted(() => {
  ++orgRequest
  ++requestSeq
  if (searchDebounce) clearTimeout(searchDebounce)
})

usePageRefresh(() => {
  if (searchDebounce) {
    clearTimeout(searchDebounce)
    searchDebounce = null
    page.value = 1
  }
  resetSelection()
  if (organizationsRequested.value && orgFilter.value) return loadOrganizations()
  return Promise.all([fetchData(true), organizationsRequested.value && loadOrganizations()])
})

// 手动添加资产后由父页面重读列表。
defineExpose({ refresh: current => fetchData(true, current) })
</script>

<style scoped lang="scss">
.registry-note { display: flex; gap: 3px 10px; flex-wrap: wrap; font-size: 12px; color: var(--ui-muted); }

// source 图标 tooltip：深浅主题统一深色气泡 + 白字，隐藏箭头避免多余方块
:global(.source-sync-tip.el-popper) {
  color: #ffffff !important;
  background: #1a1a1a !important;

  .el-popper__arrow {
    display: none !important;
  }
}

.targets-view {
  display: flex;
  flex-direction: column;
  container-type: inline-size;
  gap: var(--ui-gap);
  padding: var(--ui-gap);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
  background: var(--ui-surface);
}

.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;

  .toolbar-left,
  .toolbar-right {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    max-width: 100%;
  }

  .toolbar-left {
    flex: 1 1 820px;
    min-width: 0;
  }

  .toolbar-right .el-button {
    margin-left: 0;
  }
}

.search-input {
  flex: 1 1 160px;
  max-width: 304px;
  min-width: 0;
}

.org-filter {
  width: 160px;
  min-width: 0;
}

.org-hint, .org-error {
  font-size: 13px;
  line-height: 1.5;
  color: var(--ui-muted);
}

.org-hint { flex: 1 1 250px; }
.org-error { padding: 10px 12px; text-align: center; }
.org-warning { overflow-wrap: anywhere; }

@container (max-width: 819px) {
  .toolbar .search-input, .toolbar .org-filter {
    flex: 1 1 calc(50% - 4px);
    max-width: none;
  }

  .toolbar-left .target-filter-select {
    flex: 1 1 104px;
    min-width: 0;
  }
}

@container (max-width: 610px) {
  .toolbar .toolbar-right {
    display: grid;
    align-items: stretch;
    width: 100%;
    grid-template-columns: minmax(0, 1.3fr) minmax(0, 1fr) minmax(0, .85fr);
  }

  .toolbar-right .el-button {
    height: auto;
    min-height: 34px;
    padding-inline: 8px;
    line-height: 1.35;
    white-space: normal;
  }
}

@container (max-width: 440px) {
  .toolbar-left .target-filter-select, .toolbar-left .el-checkbox {
    flex-basis: calc(50% - 4px);
  }
}

@container (max-width: 340px) {
  .toolbar-right .el-button {
    font-size: 12px;
    padding-inline: 4px;
  }
}

.table-skeleton {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  padding: 4px 0;

  .skeleton-row {
    display: flex;
    align-items: center;
    gap: 16px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--el-border-color-extra-light);

    &:last-child {
      border-bottom: none;
    }

    .skeleton-bar {
      height: 14px;
      border-radius: 4px;
      background: var(--el-fill-color);
      animation: skeleton-pulse 1.5s ease-in-out infinite;
    }
  }
}

@keyframes skeleton-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.4; }
}

.target-table {
  cursor: pointer;

  :deep(.el-table__row) {
    transition: background-color 0.15s ease;

    &:hover {
      background-color: var(--el-fill-color-light);
    }
  }
}

.target-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;

  .target-main {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 8px;
    min-width: 0;
  }

  .target-value,
  .edit-icon {
    border: 0;
    background: transparent;
    padding: 0;
    cursor: pointer;
    font: inherit;

    &:hover {
      color: var(--ui-primary);
    }
  }

  .color-dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    flex-shrink: 0;
    border: 1px solid var(--el-border-color);
  }

  .target-value {
    max-width: 100%;
    font-weight: 500;
    font-size: 14px;
    color: var(--el-text-color-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .row-label-tag {
    --el-tag-border-color: transparent;
    --el-tag-text-color: var(--ui-muted);
    --el-tag-bg-color: var(--el-fill-color-light);
    flex-shrink: 0;
    max-width: 110px;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .labels-more {
    font-size: 12px;
    color: var(--el-text-color-secondary);
    flex-shrink: 0;
    cursor: default;
  }

  .edit-icon {
    display: inline-flex;
    justify-content: center;
    align-items: center;
    width: 24px;
    height: 24px;
    border-radius: 6px;
    color: var(--el-text-color-secondary);
    font-size: 14px;
    flex-shrink: 0;
    transition: color 0.15s ease, background 0.15s ease;
    &:hover, &:focus-visible { background: var(--el-fill-color-light); }
  }

  .target-memo {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    font-size: 12px;
    color: var(--el-text-color-secondary);

    .el-icon {
      font-size: 12px;
      flex-shrink: 0;
    }

    .memo-text {
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
  }

  .source-icon {
    display: inline-flex;
    align-items: center;
    color: var(--el-text-color-secondary);
    font-size: 14px;
    cursor: help;
    flex-shrink: 0;

    // 深色模式下图标本身用前景色，保证可见
    html.dark &,
    :global(html.dark) & {
      color: var(--el-text-color-primary);
    }
  }

  .internal-badge {
    display: inline-flex;
    align-items: center;
    padding: 1px 6px;
    border-radius: 3px;
    font-size: 11px;
    line-height: 16px;
    background: var(--el-fill-color);
    color: var(--el-text-color-regular);
    border: 1px solid var(--el-border-color);
    white-space: nowrap;
    flex-shrink: 0;
  }
}

.services-count {
  font-weight: 500;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}

@container (max-width: 310px) {
  .target-cell .target-main { max-width: calc(100cqi - 66px); }
}

.muted-text {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.pagination-wrap {
  display: flex;
  justify-content: flex-end;
  padding-top: 4px;
}
</style>
