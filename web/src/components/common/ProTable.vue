<template>
  <el-card class="pro-table-wrapper" shadow="never">
    <div v-if="searchPlaceholder || $slots.search" class="pro-table-top-toolbar">
      <div class="global-search">
        <slot name="search">
          <TableAutocomplete
            v-if="searchPlaceholder"
            v-model="searchQuery"
            :fetch-suggestions="querySearch"
            :aria-label="searchPlaceholder"
            :placeholder="searchPlaceholder"
            clearable
            @keyup.enter="handleSearch"
            class="search-input"
          >
            <template #prefix>
              <el-icon><Search /></el-icon>
            </template>
          </TableAutocomplete>
        </slot>
      </div>

      <div v-if="hasFilters" class="header-actions">
        <el-button v-bind="filterToggle" @click="showFilters = !showFilters">
          <el-icon><Filter /></el-icon>
          {{ $t('asset.assetInventoryTab.filters') || '过滤器' }}
        </el-button>
      </div>
    </div>

    <div v-if="showFilters && hasFilters" :id="filtersId" class="filters-panel">
      <el-form :model="searchForm" :inline="true" size="default">
        <el-form-item
          v-for="item in searchItems"
          :key="item.prop"
          :label="item.label"
        >
          <TableAutocomplete
            v-if="item.type === 'input'"
            v-model="searchForm[item.prop]"
            :aria-label="item.label"
            :placeholder="item.placeholder || `${$t('common.pleaseEnter')} ${item.label}`"
            :type="item.inputType || 'text'"
            clearable
            :fetch-suggestions="(qs, cb) => queryFieldSearch(qs, cb, item.prop)"
            @keyup.enter="handleSearch"
            v-bind="item.props || {}"
          />
          <el-select
            v-else-if="item.type === 'select'"
            v-model="searchForm[item.prop]"
            :placeholder="item.placeholder || `${$t('common.pleaseSelect')} ${item.label}`"
            clearable
            filterable
            :multiple="item.multiple"
            :allow-create="item.allowCreate"
            v-bind="item.props || {}"
          >
            <el-option
              v-for="opt in item.options"
              :key="typeof opt === 'object' ? opt.value : opt"
              :label="typeof opt === 'object' ? opt.label : opt"
              :value="typeof opt === 'object' ? opt.value : opt"
            />
          </el-select>
        </el-form-item>

        <div class="filter-actions-row">
          <el-button type="primary" @click="applyFilters">{{ $t('asset.assetInventoryTab.apply') || '应用' }}</el-button>
          <el-button @click="resetSearch">{{ $t('asset.assetInventoryTab.reset') || '重置' }}</el-button>
        </div>
      </el-form>

      <slot name="stat-panel"></slot>
    </div>

    <!-- Batch Actions & Stats Toolbar -->
    <div class="pro-table-batch-toolbar">
      <div class="batch-left">
        <!-- Batch Delete Button -->
        <el-button
          v-if="batchDeleteApi && canDelete"
          type="danger"
          size="default"
          :disabled="recordBusy || clearing || !queryReady || selectedRows.length === 0"
          :loading="deleting"
          @click="handleBatchDelete"
        >
          {{ $t('common.batchDelete') || '批量删除' }} ({{ selectedRows.length }})
        </el-button>

        <!-- Export Dropdown -->
        <el-dropdown
          v-if="exportApi"
          :disabled="!queryReady"
          @command="handleExport"
        >
          <el-button type="success" size="default">
            {{ $t('common.export') || '导出' }}<el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="selected" :disabled="selectedRows.length === 0">
                {{ $t('common.exportSelected') || '导出选中项' }} ({{ selectedRows.length }})
              </el-dropdown-item>
              <el-dropdown-item divided command="all">
                {{ $t('common.exportAll') || '导出所有' }}
              </el-dropdown-item>
              <el-dropdown-item command="csv">
                {{ $t('common.exportCsv') || '导出 CSV' }}
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>

        <el-button
          v-if="hasFilters && !searchPlaceholder && !$slots.search"
          v-bind="filterToggle"
          @click="showFilters = !showFilters"
        >
          <el-icon><Filter /></el-icon>
          {{ $t('asset.assetInventoryTab.filters') || '过滤器' }}
        </el-button>

        <slot name="toolbar-left"></slot>
      </div>
      <div class="batch-right">
        <!-- Inline stats -->
        <template v-if="statApi && Object.keys(stats).length > 0">
          <el-tag
            v-for="(label, key) in statLabels"
            :key="key"
            type="info"
            effect="plain"
            class="stat-tag"
          >
            {{ label }}: <span class="stat-value">{{ stats[key] ?? '—' }}</span>
          </el-tag>
        </template>

        <span v-else-if="statFailed">{{ $t('asset.attackSurface.statsLoadFailed') }}</span>
        <slot name="toolbar-right"></slot>
      </div>
    </div>

    <el-alert
      v-if="requestStatus === 'forbidden'"
      :title="$t('asset.attackSurface.dataForbidden')"
      type="warning"
      show-icon
      :closable="false"
      class="table-request-state"
    />
    <el-alert
      v-else-if="requestStatus === 'error'"
      :title="$t('asset.attackSurface.loadFailed')"
      type="error"
      show-icon
      :closable="false"
      class="table-request-state"
    >
      <template #default>
        <el-button link type="primary" @click="loadData">{{ $t('asset.attackSurface.retry') }}</el-button>
      </template>
    </el-alert>

    <!-- Main Table -->
    <el-table v-else v-loading="loading" :inert="loading || undefined" :data="tableData" v-bind="$attrs" @selection-change="handleSelectionChange" @sort-change="handleSortChange">
      <el-table-column v-if="selection" type="selection" width="40" />

      <template v-for="(col, index) in columns" :key="index">
        <!-- If column has a slot -->
        <el-table-column v-if="col.slot" v-bind="col">
          <template #default="{ row }">
            <slot :name="col.slot" :row="row"></slot>
          </template>
        </el-table-column>

        <!-- Default rendering -->
        <el-table-column v-else v-bind="col">
          <template #default="{ row }">
            {{ row[col.prop] }}
          </template>
        </el-table-column>
      </template>
    </el-table>

    <!-- Pagination -->
    <div v-if="requestStatus === 'success'" class="pro-table-footer">
      <el-button v-if="allowClear" plain type="danger" class="global-clear" :disabled="recordBusy || deleting" :loading="clearing" @click="clearGlobal">
        {{ english ? 'Global cleanup' : '全局清理' }} · {{ recordLabel }}
      </el-button>
      <slot name="footer">
        <el-pagination
          :current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          :total="pagination.total"
          @size-change="applyFilters"
          @update:current-page="changePage"
        />
      </slot>
    </div>
  </el-card>
</template>

<script setup>
import { computed, ref, reactive, watch, onMounted, onUnmounted, useId } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import TableAutocomplete from './TableAutocomplete.vue'
import { feedback } from '@/utils/feedback'
import { ArrowDown, Filter, Search } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'
import request from '@/api/request'
import { cloneDeep, debounce, isEqual } from 'lodash-es'
import { csvCell, downloadInventoryCsv } from '@/components/asset/inventoryCsv'
import { useArchiveAccess } from '@/components/asset/useArchiveAccess'
import { fetchAllPages } from '@/utils/pagedRequest'
import { successfulResponse, readList } from '@/composables/useReadState'

defineOptions({
  name: 'ProTable',
  inheritAttrs: false
})

const props = defineProps({
  searchPlaceholder: {
    type: String,
    default: ''
  },
  api: {
    type: String,
    default: ''
  },
  columns: {
    type: Array,
    default: () => []
  },
  statApi: {
    type: String,
    default: ''
  },
  statLabels: {
    type: Object,
    default: () => ({})
  },
  searchItems: {
    type: Array,
    default: () => []
  },
  batchDeleteApi: {
    type: String,
    default: ''
  },
  batchDeleteConfirm: { type: String, default: 'common.confirmBatchDelete' },
  globalClearApi: String,
  recordLabel: String,
  recordBusy: Boolean,
  formatExportFilter: Function,
  appliedFilters: Object,
  exportApi: {
    type: String,
    default: ''
  },
  csvFormatter: {
    type: Function,
    default: null
  },
  searchKeys: {
    type: Array,
    default: () => []
  },
  rowKey: {
    type: String,
    default: 'id'
  },
  selection: {
    type: Boolean,
    default: false
  },
  // 固定的额外查询参数，会被合并到 loadData 的 payload 中（不写入 URL）。
  // 用于父页面注入服务端固定过滤条件（例如敏感信息页强制 isRisk=true）。
  extraParams: {
    type: Object,
    default: () => ({})
  },
  // 攻击面工作台由父组件管理 URL；关闭后不读取或写入 page/pageSize/筛选参数。
  syncUrl: {
    type: Boolean,
    default: true
  }
})

const router = useRouter()
const route = useRoute()

// State
const searchQuery = ref('')
const showFilters = ref(false)
const loading = ref(false)
const deleting = ref(false)
const requestStatus = ref('idle')
const tableData = ref([])
const selectedRows = ref([])
const stats = ref({})
const statFailed = ref(false)
const lastQuery = ref(null)
const clearing = ref(false)
const bulkBusy = computed(() => deleting.value || clearing.value)
const isInitialLoad = ref(true)
// 请求序号：快速切换搜索/翻页时旧响应可能晚于新响应返回，丢弃过期响应避免覆盖新数据
let loadDataSeq = 0
let loadStatsSeq = 0
const pagination = reactive({
  page: 1,
  pageSize: 10,
  total: 0
})
const sortState = reactive({
  prop: '',
  order: ''
})

// I18n
const { t, locale } = useI18n()
const english = computed(() => locale.value.startsWith('en'))
const emit = defineEmits(['data-changed', 'filters-applied'])

const hasFilters = computed(() => Boolean(props.searchItems?.length))
const filtersId = useId() + '-filters'
const filterToggle = computed(() => ({
  'aria-expanded': showFilters.value,
  'aria-controls': showFilters.value ? filtersId : undefined
}))

// Placeholder for advanced search form, currently synced with url
const searchForm = reactive({ ...props.appliedFilters })

// Keys that ProTable should never read from or write to URL (managed by parent components)
const EXTERNAL_QUERY_KEYS = new Set(['tab', 'subTab', 'view', 'scope', 'rootDomain', 'ip', 'targetId', 'metric'])

// Get the set of valid search field keys from searchItems prop
function getSearchItemKeys() {
  return new Set((props.searchItems || []).map(item => item.prop))
}

// Initialize state from URL query
function initQueryFromUrl() {
  if (!props.syncUrl) return
  const query = route.query
  if (query.page) pagination.page = parseInt(query.page) || 1
  if (query.pageSize) pagination.pageSize = parseInt(query.pageSize) || 10

  const searchItemKeys = getSearchItemKeys()

  for (const key in query) {
    if (key === 'page' || key === 'pageSize' || EXTERNAL_QUERY_KEYS.has(key)) {
      continue
    }
    if (key === 'query') {
      searchQuery.value = query[key]
    } else if (searchItemKeys.size === 0 || searchItemKeys.has(key)) {
      searchForm[key] = query[key]
    }
  }
}

// Sync ProTable state to URL query, preserving all external params
function syncQueryToUrl() {
  if (!props.syncUrl) return
  const proTableParams = {
    page: pagination.page,
    pageSize: pagination.pageSize,
    query: searchQuery.value,
    ...searchForm
  }

  // Remove empty ProTable values
  Object.keys(proTableParams).forEach(key => {
    if (proTableParams[key] === '' || proTableParams[key] === null || proTableParams[key] === undefined) {
      delete proTableParams[key]
    }
  })

  // Start from current URL query to preserve tab/subTab and any other external params,
  // then override only ProTable-owned keys,
  // and also clean up any stale ProTable keys (e.g. old searchForm fields no longer set)
  const currentQuery = { ...route.query }

  // Remove old ProTable-managed keys from currentQuery before merging
  // (page, pageSize, query, and all searchItems props)
  const searchItemKeys = getSearchItemKeys()
  Object.keys(currentQuery).forEach(key => {
    if (key === 'page' || key === 'pageSize' || key === 'query' || searchItemKeys.has(key)) {
      delete currentQuery[key]
    }
  })

  const finalQuery = { ...currentQuery, ...proTableParams }

  // Clean up empty values
  Object.keys(finalQuery).forEach(key => {
    if (finalQuery[key] === '' || finalQuery[key] === null || finalQuery[key] === undefined) {
      delete finalQuery[key]
    }
  })

  router.replace({ path: route.path, query: finalQuery }).catch(() => {})
}

// Data fetching
function buildRequestPayload() {
  const payload = {
    page: pagination.page,
    pageSize: pagination.pageSize,
    query: searchQuery.value,
    ...searchForm,
    ...(props.extraParams || {})
  }

  if (sortState.prop && sortState.order) {
    payload.sortField = sortState.prop
    payload.sortOrder = sortState.order === 'ascending' ? 'asc' : 'desc'
  }

  if (props.searchItems) {
    props.searchItems.forEach(item => {
      if (item.inputType === 'number' && payload[item.prop] !== undefined && payload[item.prop] !== '') {
        const numVal = Number(payload[item.prop])
        if (!isNaN(numVal)) payload[item.prop] = numVal
      }
    })
  }

  return payload
}

async function loadStats(payload) {
  if (!props.statApi) return
  const seq = ++loadStatsSeq
  stats.value = {}
  statFailed.value = false
  try {
    const res = await request.post(props.statApi, payload)
    if (seq !== loadStatsSeq) return
    if (successfulResponse(res)) {
      stats.value = res.data?.stat || res.data || res.stat || res || {}
    } else statFailed.value = true
  } catch {
    if (seq === loadStatsSeq) statFailed.value = true
  }
}

function isForbidden(error) {
  return error?.response?.status === 403 || Number(error?.status || error?.code) === 403
}

function changePage(page) {
  if (page === pagination.page) return
  pagination.page = page
  loadData()
}

async function loadData() {
  if (!props.api) return

  const seq = ++loadDataSeq
  const api = props.api
  const params = JSON.parse(JSON.stringify(buildRequestPayload()))
  if (props.statApi) loadStats(params)
  lastQuery.value = null
  selectedRows.value = []
  loading.value = true
  requestStatus.value = 'loading'

  // Skip URL sync on initial mount to avoid race condition with parent components.
  if (!isInitialLoad.value && props.syncUrl) {
    syncQueryToUrl()
  }
  isInitialLoad.value = false

  try {
    const res = await request.post(api, params)
    if (seq !== loadDataSeq) return
    if (!successfulResponse(res)) throw res?.code === 0 ? res.data : res
    const payload = res.data ?? res
    const rows = readList(res)
    if (!Number.isSafeInteger(payload.total) || payload.total < rows.length ||
        rows.some(row => typeof row !== 'object' || Array.isArray(row))) throw new Error('Invalid table page')
    const lastPage = Math.max(1, Math.ceil(payload.total / params.pageSize))
    if (!rows.length && params.page > lastPage && pagination.page > lastPage) {
      pagination.page = lastPage
      return loadData()
    }
    tableData.value = rows
    pagination.total = payload.total
    lastQuery.value = { api, params, total: pagination.total }
    requestStatus.value = 'success'
  } catch (error) {
    if (seq === loadDataSeq) {
      requestStatus.value = isForbidden(error) ? 'forbidden' : 'error'
      // Do not expose response bodies in console logs or retain related stats.
      ++loadStatsSeq
      stats.value = {}
      statFailed.value = false
    }
  } finally {
    if (seq === loadDataSeq) {
      loading.value = false
      if (!lastQuery.value) {
        tableData.value = []
        pagination.total = 0
      }
    }
  }
}

// Search autocomplete based on current table data
function querySearch(queryString, cb) {
  if (!tableData.value || tableData.value.length === 0) {
    cb([])
    return
  }

  const uniqueValues = new Set()
  tableData.value.forEach(row => {
    const keysToSearch = props.searchKeys && props.searchKeys.length > 0 ? props.searchKeys : Object.keys(row)

    for (const key of keysToSearch) {
      const val = row[key]
      if (val !== undefined && val !== null && val !== '') {
        if (typeof val === 'string' || typeof val === 'number') {
          // Skip long IDs and dates
          const strVal = String(val)
          if (strVal.length < 50 && !strVal.includes('T00:00:00') && key !== 'id') {
            uniqueValues.add(strVal)
          }
        } else if (Array.isArray(val)) {
          val.forEach(v => {
            if (v && typeof v === 'object' && v.ip) uniqueValues.add(String(v.ip))
            else if (v && typeof v === 'object' && v.host) uniqueValues.add(String(v.host))
            else if (typeof v !== 'object') uniqueValues.add(String(v))
          })
        }
      }
    }
  })

  const results = Array.from(uniqueValues).map(v => ({ value: String(v) }))
  if (queryString) {
    const lowerQuery = String(queryString).toLowerCase()
    cb(results.filter(item => item.value.toLowerCase().includes(lowerQuery)).slice(0, 20))
  } else {
    cb(results.slice(0, 20))
  }
}

// Reset and reload helper
const handleSearch = debounce(() => {
  applyFilters()
}, 300)

function queryFieldSearch(queryString, cb, prop) {
  if (!tableData.value || tableData.value.length === 0) {
    cb([])
    return
  }

  const uniqueValues = new Set()
  tableData.value.forEach(row => {
    let val = row[prop]

    if (val !== undefined && val !== null && val !== '') {
      // 针对特殊字段展开数组匹配
      if (Array.isArray(val)) {
        val.forEach(v => {
          if (v && typeof v === 'object' && v.ip) uniqueValues.add(String(v.ip))
          else if (v && typeof v === 'object' && v.host) uniqueValues.add(String(v.host))
          else if (typeof v !== 'object') uniqueValues.add(String(v))
        })
      } else {
        uniqueValues.add(String(val))
      }
    }
  })

  const results = Array.from(uniqueValues).map(v => ({ value: String(v) }))
  if (queryString) {
    const lowerQuery = String(queryString).toLowerCase()
    cb(results.filter(item => item.value.toLowerCase().includes(lowerQuery)).slice(0, 20))
  } else {
    cb(results.slice(0, 20))
  }
}

// Apply filters manually
function applyFilters() {
  handleSearch.cancel()
  if (props.appliedFilters) emit('filters-applied', { ...searchForm })
  pagination.page = 1
  loadData()
}

// 刷新汇总时父组件会重建同一筛选对象，只有筛选内容变化才回到首页。
watch([() => cloneDeep(props.extraParams), () => props.appliedFilters], ([next, form], [previous, oldForm]) => {
  const restore = form && !isEqual(form, oldForm) && !isEqual(form, searchForm)
  if (restore) {
    for (const key in searchForm) delete searchForm[key]
    Object.assign(searchForm, form)
  }
  if (restore || !isEqual(next, previous)) {
    pagination.page = 1
    loadData()
  }
})

// Reset advanced search and global search query
function resetSearch() {
  searchQuery.value = ''
  for (const key in searchForm) {
    delete searchForm[key]
  }
  applyFilters()
}

// Selection changes
function handleSelectionChange(rows) {
  selectedRows.value = rows
}

// Sort changes
function handleSortChange({ prop, order }) {
  sortState.prop = prop
  sortState.order = order
  pagination.page = 1
  loadData()
}

// Only inventory tables with destructive actions need an administrator scope.
const deleteAccess = props.batchDeleteApi || props.globalClearApi !== undefined
  ? useArchiveAccess(resetDeleteAccess) : null
const canDelete = computed(() => deleteAccess?.canArchive.value === true)
const queryReady = computed(() => !!lastQuery.value && lastQuery.value.api === props.api &&
  JSON.stringify(lastQuery.value.params) === JSON.stringify(buildRequestPayload()))

function resetDeleteAccess() {
  ++loadDataSeq
  ++loadStatsSeq
  handleSearch.cancel()
  deleting.value = clearing.value = loading.value = false
  selectedRows.value = []
  lastQuery.value = null
  tableData.value = []
  pagination.total = 0
  stats.value = {}
  statFailed.value = false
  requestStatus.value = 'error'
}

function captureDeletion() {
  const authorized = deleteAccess?.captureArchiveAccess() ?? (() => false)
  const snapshot = lastQuery.value
  const page = tableData.value
  const location = route.fullPath
  const current = () => authorized() && queryReady.value && lastQuery.value === snapshot &&
    tableData.value === page && route.fullPath === location
  return { authorized, current }
}

function visibleRecord(row, id, key) {
  return typeof id === 'string' && id.length > 0 && id.trim() === id &&
    row[key] === id && tableData.value.includes(row) && tableData.value.filter(item => item[key] === id).length === 1
}

function captureRecord(row) {
  const { authorized, current } = captureDeletion()
  const id = row?.id
  return { id, authorized, current: () => current() && visibleRecord(row, id, 'id') }
}

// A nested denial must take precedence over the gateway's outer success.
function deletionReceipt(response) {
  return response?.code === 0 && response.data !== undefined ? response.data : response
}

function reportBatchDeletion(receipt, total) {
  if (isForbidden(receipt)) return feedback.error(t('error.forbidden'))
  if (receipt?.code === 404) return feedback.error(t('common.deleteMissing'))
  if (receipt?.code === 400) return feedback.error(t('common.deleteFailed'))
  let { deletedCount: deleted, requestedCount: requested } = receipt || {}
  // Older partial receipts contain the two counts only in a fixed message.
  if (deleted === undefined && requested === undefined && typeof receipt?.msg === 'string') {
    const match = /^(?:部分记录已不存在，已删除|清理中断，已确认删除|已确认删除) (\d+)\/(\d+) 条，请(?:刷新核对剩余记录|刷新核对|核对)$/.exec(receipt.msg)
    if (match && [207, 500].includes(receipt.code)) {
      deleted = Number(match[1])
      requested = Number(match[2])
    }
  }
  if (Number.isSafeInteger(deleted) && deleted >= 0 && deleted <= total && requested === total) {
    if (receipt.code === 0 && deleted === total) return feedback.success(t('common.deleteSuccess'))
    if (receipt.code === 207 && deleted > 0 && deleted < total) return feedback.warning(t('common.deletePartial', { deleted, requested }))
    if (receipt.code === 500) return feedback.warning(t('common.deleteInterrupted', { deleted, requested }))
  }
  feedback.warning(t('common.deleteUnconfirmed'))
}

async function handleBatchDelete() {
  if (!canDelete.value || bulkBusy.value || props.recordBusy || !queryReady.value || !selectedRows.value.length || !props.batchDeleteApi) return
  const { authorized, current } = captureDeletion()
  const api = props.batchDeleteApi
  const rowKey = props.rowKey
  const rows = [...selectedRows.value]
  const keys = rows.map(row => row?.[rowKey])
  const sameView = () => current() && api === props.batchDeleteApi && rowKey === props.rowKey
  // Once submitted, a later checkbox change cannot cancel the write or its reread.
  const stillValid = () => sameView() && !props.recordBusy &&
    rows.length === selectedRows.value.length && new Set(keys).size === keys.length &&
    keys.every((key, i) => rows[i] === selectedRows.value[i] && visibleRecord(rows[i], key, rowKey))
  if (!stillValid()) return
  let submitted = false
  deleting.value = true
  try {
    const confirmed = await ElMessageBox.confirm(
      t(props.batchDeleteConfirm, { count: keys.length }), t('common.tip'),
      { type: 'warning', autofocus: false }
    ).then(() => true, () => false)
    if (!confirmed || !authorized()) return
    if (!stillValid()) return feedback.warning(t('common.selectionChanged'))
    submitted = true
    const result = await request.post(api, { [rowKey + 's']: keys, ids: keys }, { silentError: true })
    if (sameView()) reportBatchDeletion(deletionReceipt(result), keys.length)
  } catch (error) {
    if (error?.sessionExpiredHandled) submitted = false
    if (!sameView() || error?.sessionExpiredHandled) return
    if (isForbidden(error)) feedback.error(t('error.forbidden'))
    else feedback.warning(t('common.deleteUnconfirmed'))
  } finally {
    if (authorized()) deleting.value = false
    if (submitted && sameView()) {
      loadData()
      emit('data-changed')
    }
  }
}

function filters(params) {
  return Object.entries(params).filter(([key, value]) =>
    !['page', 'pageSize', 'sort', 'sortOrder', 'sortField'].includes(key) &&
    value != null && value !== '' && (!Array.isArray(value) || value.length))
}

const allowClear = computed(() => canDelete.value && props.globalClearApi && queryReady.value &&
  route.query.view === 'global' && Object.keys(route.query).every(key => ['view', 'tab', 'page', 'pageSize'].includes(key)) &&
  !selectedRows.value.length && !filters(lastQuery.value.params).length)

async function clearGlobal() {
  if (!allowClear.value || bulkBusy.value || props.recordBusy) return
  const { authorized, current } = captureDeletion()
  const api = props.globalClearApi
  const sameView = () => current() && props.globalClearApi === api
  const stillValid = () => sameView() && allowClear.value && !props.recordBusy
  if (!stillValid()) return
  let submitted = false
  clearing.value = true
  try {
    const preview = deletionReceipt(await request.post(api, { scope: 'global', preview: true }, { silentError: true }))
    if (!stillValid()) return
    if (isForbidden(preview)) return feedback.error(t('error.forbidden'))
    const { count, previewId, retainedEvents } = preview || {}
    if (preview?.code !== 0 || !Number.isSafeInteger(count) || count < 0 ||
        (preview.deletedCount !== undefined && preview.deletedCount !== 0) ||
        (retainedEvents !== undefined && (!Number.isSafeInteger(retainedEvents) || retainedEvents < 0)) ||
        (count > 0 && (typeof previewId !== 'string' || !/^[a-f0-9]{64}$/.test(previewId)))) {
      return feedback.error(english.value ? 'Could not verify the cleanup preview. Please refresh.' : '无法核对清理预览，请刷新重试。')
    }
    if (!count) return feedback.info(t('common.noData'))
    const prompt = english.value
      ? `Permanently delete ${preview.count} records of “${props.recordLabel}” across ALL targets? This cannot be undone.`
      : `将永久删除全部目标的「${props.recordLabel}」记录，预计 ${preview.count} 条。清理后无法恢复，确认继续吗？`
    const retention = props.globalClearApi === '/vul/clear/review' && Number.isSafeInteger(preview.retainedEvents)
      ? (english.value ? ` Retains ${preview.retainedEvents} decisions (status, date and actor) for historical counts.`
        : ` 保留 ${preview.retainedEvents} 条处置事件的状态、时间和操作人，用于历史统计。`) : ''
    await ElMessageBox.confirm(prompt + retention, english.value ? 'Global cleanup' : '全局清理', {
      type: 'error', confirmButtonText: english.value ? 'Delete across all targets' : '确认全局清理',
      cancelButtonText: t('common.cancel'), autofocus: false
    })
    if (!stillValid()) return
    submitted = true
    const result = await request.post(api, {
      scope: 'global', confirm: true, expectedCount: count, previewId
    }, { silentError: true })
    if (!sameView()) return
    const receipt = deletionReceipt(result)
    if (isForbidden(receipt)) return feedback.error(t('error.forbidden'))
    const deleted = receipt?.deletedCount
    const valid = Number.isSafeInteger(deleted) && deleted >= 0 && deleted <= count &&
      (receipt.count === undefined || receipt.count === deleted)
    if (valid && receipt.code === 0 && deleted === count) {
      feedback.success(english.value ? `Deleted ${deleted} records.` : `已清理 ${deleted} 条记录。`)
    } else if (valid && receipt.code === 409 && deleted > 0 && deleted < count) {
      feedback.error(t('common.deleteInterrupted', { deleted, requested: count }))
    } else {
      feedback.warning(t('common.deleteUnconfirmed'))
    }
  } catch (error) {
    if (error?.sessionExpiredHandled) submitted = false
    if (!sameView() || error?.sessionExpiredHandled || error === 'cancel' || error === 'close') return
    if (isForbidden(error)) feedback.error(t('error.forbidden'))
    else if (submitted) feedback.warning(t('common.deleteUnconfirmed'))
    else feedback.error(t('asset.getDataFailed'))
  } finally {
    if (authorized()) clearing.value = false
    if (submitted && sameView()) {
      applyFilters()
      emit('data-changed')
    }
  }
}

async function fetchAllExportRows() {
  if (!queryReady.value) return null
  const snapshot = lastQuery.value
  const { params, total } = snapshot
  const scope = filters(params).map(([key, value]) =>
    props.formatExportFilter?.(key, value) ?? `${key} = ${value}`).join(' · ') ||
    (english.value ? 'All targets' : '全部目标')
  const message = english.value
    ? `Export ${total} matching records from all pages? Scope · ${scope}`
    : `即将导出全部页面中匹配的 ${total} 条记录。查询范围为「${scope}」。`
  try {
    await ElMessageBox.confirm(message, t('common.export'), { type: 'info' })
  } catch {
    return null
  }
  const current = () => queryReady.value && lastQuery.value === snapshot
  if (!current()) return null
  const rows = await fetchAllPages(props.exportApi || props.api, (page, pageSize) => {
    if (!current()) throw new Error('Query changed')
    return { ...params, page, pageSize }
  })
  if (!current()) return null
  if (rows.length !== total) throw new Error('Result count changed')
  return rows
}

// Export handling
async function handleExport(command) {
  if (!props.exportApi || !queryReady.value) return

  let data
  let filename

  if (command === 'selected') {
    if (selectedRows.value.length === 0) {
      feedback.warning(t('common.pleaseSelect') || 'Please select items first')
      return
    }
    data = selectedRows.value
    filename = `export_selected_${new Date().getTime()}.txt`
  } else if (command === 'csv') {
    try {
      data = await fetchAllExportRows()
      if (!data) return
    } catch (e) {
      feedback.error(t('common.getDataFailed') || 'Failed to get data')
      return
    }

    if (data.length === 0) {
      feedback.warning(t('common.noDataToExport') || 'No data to export')
      return
    }

    const exportColumns = props.columns.filter(c => c.label && c.prop)
    const headers = exportColumns.map(c => c.label)
    try {
      const csvRows = data.map(row => {
        const values = exportColumns.map(c => {
          let val = row[c.prop]
          if (props.csvFormatter) {
            const formatted = props.csvFormatter(row, c)
            if (formatted !== undefined) val = formatted
          }
          if (Array.isArray(val)) val = val.join('; ')
          else if (typeof val === 'object' && val !== null) val = JSON.stringify(val)
          return csvCell(typeof val === 'boolean' ? String(val) : val)
        })
        return values.join(',')
      })
      downloadInventoryCsv(`export_${new Date().toISOString().slice(0, 10)}.csv`, headers, csvRows)
    } catch {
      feedback.error(t('common.getDataFailed'))
      return
    }

    feedback.success(t('common.exportSuccess', { count: data.length }) || `Exported ${data.length} items`)
    return
  } else {
    // Export All (TXT)
    try {
      data = await fetchAllExportRows()
      if (!data) return
    } catch (e) {
      feedback.error(t('common.getDataFailed') || 'Failed to get data')
      return
    }
    filename = `export_all_${new Date().getTime()}.txt`
  }

  if (data.length === 0) {
    feedback.warning(t('common.noDataToExport') || 'No data to export')
    return
  }

  const seen = new Set()
  const exportData = []
  for (const row of data) {
    const keyVal = row[props.rowKey]
    if (keyVal && !seen.has(keyVal)) {
      seen.add(keyVal)
      exportData.push(keyVal)
    }
  }

  if (exportData.length === 0) {
    feedback.warning(t('common.noDataToExport') || 'No data to export')
    return
  }

  const blob = new Blob([exportData.join('\n')], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)

  feedback.success(t('common.exportSuccess', { count: exportData.length }) || `Exported ${exportData.length} items`)
}

onMounted(() => {
  initQueryFromUrl()
  // 恢复链接中的关键词不属于用户输入，避免重复读取及重置链接页码。
  watch(searchQuery, () => handleSearch(), { flush: 'sync' })
  loadData()
})

onUnmounted(() => {
  lastQuery.value = null
  loadDataSeq += 1
  loadStatsSeq += 1
  handleSearch.cancel?.()
})

// Expose methods and state to parent component
defineExpose({
  tableData,
  selectedRows,
  loading,
  pagination,
  searchForm,
  sortState,
  queryReady,
  canDelete,
  bulkBusy,
  captureRecord,
  fetchAllExportRows,
  loadData,
  handleSearch
})
</script>

<style scoped lang="scss">
.pro-table-wrapper {
  min-width: 0;
  max-width: 100%;
  display: flex;
  flex-direction: column;
  height: 100%;

  :deep(> .el-card__body) {
    display: flex;
    flex-direction: column;
    padding: var(--ui-gap);
    min-width: 0;
    overflow: auto;
    height: 100%;
    box-sizing: border-box;
  }
}


.pro-table-top-toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 16px;
  align-items: center;

  .global-search {
    flex: 1 1 220px;
    min-width: 0;
    max-width: 500px;

    .search-input {
      width: 100%;
    }
  }

  .header-actions {
    display: flex;
    gap: 8px;
  }
}

.filters-panel {
  background: hsl(var(--muted));
  border: 1px solid hsl(var(--border));
  border-radius: 8px;
  padding: 16px;
  margin-bottom: 16px;

  :deep(.el-form--inline) {
    display: grid;
    gap: 14px;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 225px), 1fr));
  }

  :deep(.el-form-item) {
    display: flex;
    flex-direction: column;
    margin: 0;
    min-width: 0;
  }

  :deep(.el-form-item__label) { justify-content: flex-start; line-height: 24px; height: 26px; }
  :deep(.el-autocomplete), :deep(.el-select) { width: 100%; min-width: 0; }

  .filter-actions-row {
    align-self: end;
  }
}

.pro-table-batch-toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 16px;

  .batch-left, .batch-right {
    display: flex;
    flex-wrap: wrap;
    min-width: 0;
    max-width: 100%;
    align-items: center;
    gap: 8px;
    &:empty { display: none; }
    :deep(.el-button + .el-button) { margin-inline-start: 0; }
    :deep(.el-button-group) { display: flex; flex-wrap: wrap; }
    :deep(.el-input), :deep(.el-select) { max-width: 100%; }
  }
}

.pro-table-footer {
  margin-top: 16px;
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  justify-content: flex-end;

  .global-clear { margin-right: auto; }
}

@media (max-width: 767px) {
  .pro-table-wrapper :deep(.el-table) { flex: none; }
  .pro-table-footer { justify-content: center; }
  .filters-panel { padding: 12px; }
}
</style>
