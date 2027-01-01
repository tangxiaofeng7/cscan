<template>
  <div class="dirscan-view">
    <el-alert v-if="deletionUnknown" type="warning" :title="label('deletionUnknown')" show-icon :closable="false">
      <el-button link type="primary" :loading="deleting" @click="verifyDeletion">{{ t('common.refresh') }}</el-button>
    </el-alert>
    <ProTable
      ref="proTableRef"
      api="/dirscan/result/list"
      global-clear-api="/dirscan/result/clear/review"
      :record-busy="deleting || deletionUnknown"
      :record-label="$t('asset.attackSurface.tabs.dir')"
      rowKey="id"
      :columns="dirColumns"
      :searchItems="dirSearchItems"
      :extra-params="props.extraParams"
      :sync-url="props.syncUrl"
      :searchPlaceholder="$t('dirscan.targetPlaceholder')"
      :searchKeys="['authority']"
      selection
      @data-changed="$emit('data-changed')"
    >
      <template #toolbar-left>
        <el-dropdown :disabled="!proTableRef?.queryReady" @command="handleExport">
          <el-button type="success" size="default" :disabled="!proTableRef?.queryReady">
            {{ $t('common.export') }}<el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="selected-url" :disabled="selectedRows.length === 0">{{ $t('dirscan.exportSelectedUrls', { count: selectedRows.length }) }}</el-dropdown-item>
              <el-dropdown-item command="all-url">{{ $t('dirscan.exportAllUrl') }}</el-dropdown-item>
              <el-dropdown-item command="csv">{{ $t('dirscan.exportCsv') }}</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </template>

      <template #toolbar-right>
        <template v-if="displayStats">
          <el-tag type="info" effect="plain" class="stat-tag">
            {{ t('dirscan.total') }}: <span class="stat-value">{{ displayStats.total }}</span>
          </el-tag>
          <span v-if="displayStats.ungrouped">{{ label('pageCounts') }}</span>
          <el-tag v-for="(count, group) in displayStats.groups" :key="group" type="info" effect="plain" class="stat-tag">
            {{ group === 'other' ? label('otherStatus') : group }}: <span class="stat-value">{{ count }}</span>
          </el-tag>
          <el-tag v-if="displayStats.ungrouped" type="info" effect="plain" class="stat-tag">
            {{ label('otherPages') }}: <span class="stat-value">{{ displayStats.ungrouped }}</span>
          </el-tag>
        </template>
      </template>

      <!-- URL -->
      <template #url="{ row }">
        <a :href="row.url" target="_blank" rel="noopener noreferrer" class="url-link">{{ row.url }}</a>
      </template>

      <!-- 状态码 -->
      <template #statusCode="{ row }">
        <el-tag :type="getStatusType(row.statusCode)" size="small">{{ row.statusCode }}</el-tag>
      </template>

      <!-- 大小 -->
      <template #contentLength="{ row }">
        {{ formatSize(row.contentLength) }}
      </template>

      <!-- 耗时 -->
      <template #duration="{ row }">
        {{ row.duration ? row.duration + 'ms' : '-' }}
      </template>

      <!-- 发现时间 -->
      <template #createTime="{ row }">
        {{ formatResultTime(row.createTime) || '-' }}
      </template>

      <!-- 更新时间 -->
      <template #updateTime="{ row }">
        {{ formatResultTime(row.updateTime || row.scanTime) || '-' }}
      </template>

      <!-- 操作 -->
      <template #operation="{ row }">
        <el-button type="primary" link size="small" @click="showDetail(row)">{{ $t('common.detail') }}</el-button>
        <el-button v-if="canArchive" type="danger" link size="small" :disabled="deleting || deletionUnknown || proTableRef?.bulkBusy || !proTableRef?.queryReady" @click="handleDelete(row)">{{ $t('common.delete') }}</el-button>
      </template>
    </ProTable>

    <!-- 详情侧边栏 -->
    <AppDrawer v-model="detailVisible" :title="$t('dirscan.detailTitle')" size="max(560px, 50vw)" read-only>
      <el-alert v-if="detailError" type="warning" :closable="false"
        :title="detailError === 'forbidden' ? t('asset.attackSurface.dataForbidden') : label('riskDetailError')">
        <el-button link @click="showDetail(currentDetail)">{{ t('asset.attackSurface.retry') }}</el-button>
      </el-alert>
      <RecordDescriptions>
        <el-descriptions-item :label="$t('dirscan.path')" :span="2">{{ currentDetail.path }}</el-descriptions-item>
        <el-descriptions-item label="URL" :span="2">
          <a :href="currentDetail.url" target="_blank" rel="noopener noreferrer" class="url-link">{{ currentDetail.url }}</a>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('dirscan.statusCode')">
          <el-tag :type="getStatusType(currentDetail.statusCode)">{{ currentDetail.statusCode }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('dirscan.target')">{{ currentDetail.authority }}</el-descriptions-item>
        <el-descriptions-item :label="$t('dirscan.contentType')">{{ currentDetail.contentType || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('dirscan.size')">{{ formatSize(currentDetail.contentLength) }}</el-descriptions-item>
        <el-descriptions-item :label="$t('task.contentWords')">{{ currentDetail.contentWords || 0 }}</el-descriptions-item>
        <el-descriptions-item :label="$t('task.contentLines')">{{ currentDetail.contentLines || 0 }}</el-descriptions-item>
        <el-descriptions-item :label="$t('task.duration')">{{ currentDetail.duration ? currentDetail.duration + 'ms' : '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('dirscan.title')" :span="2">{{ currentDetail.title || '-' }}</el-descriptions-item>
        <el-descriptions-item v-if="currentDetail.redirectUrl" :label="$t('dirscan.redirectUrl')" :span="2">{{ currentDetail.redirectUrl }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.createTime')">{{ formatResultTime(currentDetail.createTime) || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.updateTime')">{{ formatResultTime(currentDetail.updateTime || currentDetail.scanTime) || '-' }}</el-descriptions-item>
      </RecordDescriptions>

      <!-- 请求/响应内容 -->
      <template v-if="currentDetail.response || currentDetail.request">
        <el-divider content-position="left">{{ $t('dirscan.requestResponse') }}</el-divider>
        <RecordDescriptions :columns="1">
          <el-descriptions-item v-if="currentDetail.request" :label="$t('dirscan.requestContent')">
            <pre class="result-pre">{{ currentDetail.request }}</pre>
          </el-descriptions-item>
          <el-descriptions-item v-if="currentDetail.response" :label="$t('dirscan.responseContent')">
            <pre class="result-pre">{{ currentDetail.response }}</pre>
          </el-descriptions-item>
        </RecordDescriptions>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import RecordDescriptions from './RecordDescriptions.vue'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { ArrowDown } from '@element-plus/icons-vue'
import request from '@/api/request'
import { getDirScanDetail } from '@/api/dirscan'
import AppDrawer from '@/components/common/AppDrawer.vue'
import ProTable from '@/components/common/ProTable.vue'
import { csvErrorMessage, csvRecords, downloadInventoryCsv } from './inventoryCsv'
import { useInventoryText } from '@/i18n/review-inventory'
import { formatResultTime } from './targetViewUtils'
import { useInventoryDetail } from './useInventoryDetail'
import { useArchiveAccess } from './useArchiveAccess'

const { t } = useI18n()
const label = useInventoryText()
const emit = defineEmits(['data-changed'])
const props = defineProps({
  extraParams: {
    type: Object,
    default: () => ({})
  },
  syncUrl: {
    type: Boolean,
    default: true
  }
})

const proTableRef = ref(null)
const { currentDetail, detailVisible, detailError, showDetail } = useInventoryDetail(getDirScanDetail)
const selectedRows = computed(() => proTableRef.value?.selectedRows || [])

// The legacy statistics endpoint returns global counts irrespective of filters.
// Use the confirmed list response and label page-only groups explicitly.
const displayStats = computed(() => {
  const table = proTableRef.value
  if (!table?.queryReady || !Array.isArray(table.tableData)) return null
  const total = table.pagination.total
  const rows = table.tableData
  const groups = { '2xx': 0, '3xx': 0, '4xx': 0, '5xx': 0 }
  const bucket = code => code >= 200 && code < 600 ? Math.floor(code / 100) + 'xx' : 'other'
  const status = Number(table.searchForm.statusCode)
  if (status && rows.length && rows.every(row => Number(row.statusCode) === status)) {
    groups[bucket(status)] = total
    return { groups, total, ungrouped: 0 }
  }
  for (const row of rows) {
    const key = bucket(row.statusCode)
    groups[key] = (groups[key] || 0) + 1
  }
  return { groups, total, ungrouped: total - rows.length }
})

const dirColumns = computed(() => [
  { label: t('dirscan.target'), prop: 'authority', minWidth: 150 },
  { label: 'URL', prop: 'url', slot: 'url', minWidth: 250, showOverflowTooltip: true },
  { label: t('dirscan.path'), prop: 'path', width: 120, showOverflowTooltip: true },
  { label: t('dirscan.statusCode'), prop: 'statusCode', slot: 'statusCode', width: 80, align: 'center', sortable: 'custom' },
  { label: t('dirscan.size'), prop: 'contentLength', slot: 'contentLength', width: 90, align: 'right', sortable: 'custom' },
  { label: t('task.contentWords'), prop: 'contentWords', width: 70, align: 'right', sortable: 'custom' },
  { label: t('task.duration'), prop: 'duration', slot: 'duration', width: 80, align: 'right', sortable: 'custom' },
  { label: t('dirscan.title'), prop: 'title', minWidth: 120, showOverflowTooltip: true },
  { label: t('common.createTime'), prop: 'createTime', slot: 'createTime', width: 150 },
  { label: t('common.updateTime'), prop: 'updateTime', slot: 'updateTime', width: 150 },
  { label: t('common.operation'), slot: 'operation', width: 130, fixed: 'right', align: 'center' }
])

const dirSearchItems = computed(() => [
  { label: 'URL', prop: 'url', type: 'input', placeholder: t('dirscan.targetPlaceholder') },
  { label: t('dirscan.path'), prop: 'path', type: 'input', placeholder: t('dirscan.pathPlaceholder') },
  {
    label: t('dirscan.statusCode'),
    prop: 'statusCode',
    type: 'select',
    options: [
      { label: '200', value: 200 },
      { label: '301', value: 301 },
      { label: '302', value: 302 },
      { label: '403', value: 403 },
      { label: '404', value: 404 },
      { label: '500', value: 500 }
    ]
  }
])

function getStatusType(code) {
  if (code >= 200 && code < 300) return 'success'
  if (code >= 300 && code < 400) return 'warning'
  if (code >= 400) return 'danger'
  return 'info'
}

function formatSize(bytes) {
  if (!bytes || bytes < 0) return '-'
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / 1024 / 1024).toFixed(1) + ' MB'
}

const deleting = ref(false)
const deletionUnknown = ref(false)
const { canArchive, captureArchiveAccess } = useArchiveAccess(() => {
  deleting.value = deletionUnknown.value = false
})

async function verifyDeletion() {
  const authorized = captureArchiveAccess()
  if (!authorized() || !deletionUnknown.value || deleting.value) return
  deleting.value = true
  try {
    await refresh()
    if (authorized() && proTableRef.value?.queryReady) deletionUnknown.value = false
  } finally {
    if (authorized()) deleting.value = false
  }
}

async function handleDelete(row) {
  const table = proTableRef.value
  if (deleting.value || deletionUnknown.value || !table?.queryReady || table.bulkBusy) return
  const { id, authorized, current } = table.captureRecord(row)
  if (!current()) return
  deleting.value = true
  try {
    const confirmed = await ElMessageBox.confirm(t('dirscan.confirmDelete'), t('common.tip'),
      { type: 'warning', autofocus: false }).then(() => true, () => false)
    if (!confirmed || !authorized()) return
    if (!current() || table.bulkBusy) return feedback.warning(t('common.selectionChanged'))
    const response = await request.post('/dirscan/result/delete', { id }, { silentError: true })
    if (!current()) return
    const res = response?.code === 0 && response.data !== undefined ? response.data : response
    // 目录单条删除仅返回业务状态，若另有数量也必须与本次操作一致。
    if (res?.code === 0 && [res.deleted, res.deletedCount, res.requestedCount].every(n => n === undefined || n === 1)) {
      feedback.success(t('common.deleteSuccess'))
      table.loadData()
      emit('data-changed')
    } else if (res?.code === 404) feedback.error(t('common.deleteMissing'))
    else if (res?.code === 403) feedback.error(t('error.forbidden'))
    else if (Number.isInteger(res?.code) && res.code >= 400 && res.code < 500 && res.code !== 408) feedback.error(t('common.deleteFailed'))
    else deletionUnknown.value = true
  } catch (error) {
    if (!current() || error?.sessionExpiredHandled || error?.response?.status === 401 || error?.code === 401) return
    const status = error?.response?.status
    if (status === 403) feedback.error(t('error.forbidden'))
    else if (status >= 400 && status < 500 && status !== 408) feedback.error(t('common.deleteFailed'))
    else deletionUnknown.value = true
  } finally {
    if (authorized()) deleting.value = false
  }
}

// ==================== 导出 ====================

async function handleExport(command) {
  const table = proTableRef.value
  if (!table?.queryReady) return
  let data
  if (command === 'selected-url') {
    data = selectedRows.value
  } else {
    try {
      data = await table.fetchAllExportRows()
      if (data === null || table !== proTableRef.value || !table.queryReady) return
      if (!Array.isArray(data) || data.length !== table.pagination.total) throw new Error('Incomplete export')
    } catch (e) {
      feedback.error(t('asset.getDataFailed'))
      return
    }
  }
  if (data.length === 0) { feedback.warning(t('asset.noDataToExport')); return }

  if (command === 'csv') {
    try {
      const headers = ['URL', 'Path', 'StatusCode', 'ContentLength', 'ContentWords', 'ContentLines', 'Duration(ms)', 'ContentType', 'Title', 'RedirectUrl', 'Host', 'Port', 'Authority', 'CreateTime', 'UpdateTime']
      const rows = csvRecords(data, row => [
        row.url, row.path, row.statusCode ?? '', row.contentLength ?? 0, row.contentWords ?? 0,
        row.contentLines ?? 0, row.duration ?? 0, row.contentType, row.title, row.redirectUrl,
        row.host, row.port ?? '', row.authority, formatResultTime(row.createTime), formatResultTime(row.updateTime || row.scanTime)
      ])
      downloadInventoryCsv(`dirscan_results_${new Date().toISOString().slice(0, 10)}.csv`, headers, rows)
      feedback.success(t('dirscan.exportSuccess', { count: data.length }))
    } catch (error) {
      feedback.error(csvErrorMessage(t, error))
    }
    return
  }

  if (command === 'selected-url') {
    const urls = selectedRows.value.map(r => r.url).filter(Boolean)
    if (urls.length === 0) { feedback.warning(t('asset.noDataToExport')); return }
    const blob = new Blob([urls.join('\n')], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url; link.download = 'dirscan_urls_selected.txt'
    document.body.appendChild(link); link.click(); document.body.removeChild(link)
    URL.revokeObjectURL(url)
    feedback.success(t('dirscan.exportSuccess', { count: urls.length }))
    return
  }

  // all-url
  const seen = new Set()
  const exportData = []
  for (const row of data) {
    if (row.url && !seen.has(row.url)) { seen.add(row.url); exportData.push(row.url) }
  }
  if (exportData.length === 0) { feedback.warning(t('asset.noDataToExport')); return }
  const blob = new Blob([exportData.join('\n')], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url; link.download = 'dirscan_urls_all.txt'
  document.body.appendChild(link); link.click(); document.body.removeChild(link)
  URL.revokeObjectURL(url)
  feedback.success(t('dirscan.exportSuccess', { count: exportData.length }))
}

function refresh() {
  const table = proTableRef.value
  table?.handleSearch?.cancel?.()
  return table?.loadData()
}

defineExpose({ refresh })
</script>

<style scoped lang="scss">
.dirscan-view {
  height: 100%;

  .url-link {
    color: #409eff;
    text-decoration: none;
    font-family: monospace;
    &:hover { text-decoration: underline; }
  }

  .result-pre {
    margin: 0;
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 400px;
    overflow: auto;
    background: var(--code-bg);
    color: var(--code-text);
    padding: 12px;
    border-radius: 6px;
    font-family: 'Consolas', 'Monaco', monospace;
    font-size: 13px;
    line-height: 1.5;
  }
}
</style>
