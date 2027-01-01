<template>
  <div class="scan-template-page">
    <PageHeading :title="$t('task.scanTemplate')">
      <el-button type="primary" @click="showCreateDialog">
        <el-icon><Plus /></el-icon>{{ $t('task.createTemplate') }}
      </el-button>
    </PageHeading>
    <el-card>
      <!-- 工具栏 -->
      <div class="toolbar">
        <div class="toolbar-left">
          <el-input 
            v-model="filter.keyword" 
            :placeholder="$t('task.searchTemplate')" 
            clearable 
            style="width: 200px"
            @input="handleSearch"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-select v-model="filter.category" :aria-label="$t('task.category')" :placeholder="$t('task.allCategories')" clearable style="width: 140px" @change="loadTemplates">
            <el-option :label="$t('task.quickScan')" value="quick" />
            <el-option :label="$t('task.standardScan')" value="standard" />
            <el-option :label="$t('task.fullScan')" value="full" />
            <el-option :label="$t('task.customTemplate')" value="custom" />
          </el-select>
        </div>
        <div class="toolbar-right">
          <el-button @click="showImportDialog">
            <el-icon><Upload /></el-icon>{{ $t('common.import') }}
          </el-button>
          <el-button @click="handleExport" :disabled="!canExport">
            <el-icon><Download /></el-icon>{{ $t('common.export') }}
          </el-button>
        </div>
      </div>

      <!-- 模板列表 -->
      <ReadFailure v-if="failed" @retry="loadTemplates" />
      <el-table v-else :data="templateList" v-loading="loading" @selection-change="handleSelectionChange">
        <template #empty><el-empty v-if="!loading" :image-size="76" :description="$t('common.noData')" /></template>
        <el-table-column type="selection" width="45" :selectable="available" />
        <el-table-column prop="name" :label="$t('task.templateName')" min-width="180">
          <template #default="{ row }">
            <div class="template-name-cell">
              <el-tag v-if="row.isBuiltin" type="info" size="small">{{ $t('task.builtin') }}</el-tag>
              <span v-if="row.restricted">{{ t('task.restrictedRecord') }}</span>
              <el-tooltip v-else :content="row.name" :trigger="['focus', 'hover']" :trigger-keys="[]" popper-class="full-text-tip">
                <span class="name-text" tabindex="0">{{ row.name }}</span>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="category" :label="$t('task.category')" :width="locale === 'en-US' ? 164 : 120">
          <template #default="{ row }">
            <el-tag :type="getCategoryType(row.category)" size="small">
              {{ getCategoryLabel(row.category) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="description" :label="$t('task.description')" min-width="200" show-overflow-tooltip />
        <el-table-column prop="useCount" :label="$t('task.useCount')" width="100" align="center" />
        <el-table-column prop="createTime" :label="$t('common.createTime')" width="160" />
        <el-table-column :label="$t('common.operation')" width="180" align="center" fixed="right">
          <template #default="{ row }">
            <el-button type="primary" link size="small" :disabled="!available(row)" @click="showDetailDialog(row)">{{ $t('common.view') }}</el-button>
            <el-button v-if="!row.isBuiltin" type="primary" link size="small" :disabled="!available(row)" @click="showEditDialog(row)">{{ $t('common.edit') }}</el-button>
            <el-button v-if="!row.isBuiltin" type="danger" link size="small" @click="handleDelete(row)">{{ $t('common.delete') }}</el-button>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div v-if="!failed" class="pagination-wrapper">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :total="pagination.total"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="loadTemplates"
          @current-change="loadTemplates"
        />
      </div>
    </el-card>

    <AppDrawer v-model="editDialogVisible" :title="editForm.id ? $t('task.editTemplate') : $t('task.createTemplate')"
      size="700px" destroy-on-close :locked="saving">
      <el-form ref="editFormRef" :model="editForm" :rules="editRules" label-width="100px">
        <el-form-item :label="$t('task.templateName')" prop="name">
          <el-input v-model="editForm.name" :placeholder="$t('task.pleaseEnterTemplateName')" />
        </el-form-item>
        <el-form-item :label="$t('task.description')">
          <el-input v-model="editForm.description" type="textarea" :rows="2" />
        </el-form-item>
        <el-form-item :label="$t('task.category')">
          <el-select v-model="editForm.category" style="width: 100%">
            <el-option :label="$t('task.quickScan')" value="quick" />
            <el-option :label="$t('task.standardScan')" value="standard" />
            <el-option :label="$t('task.fullScan')" value="full" />
            <el-option :label="$t('task.customTemplate')" value="custom" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('task.scanConfig')" prop="config">
          <el-input 
            v-model="editForm.config" 
            type="textarea" 
            :rows="12" 
            :placeholder="$t('task.configJsonPlaceholder')"
            font-family="monospace"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="editDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" @click="handleSave">
          {{ t(hasFeedbackError('template-save') ? 'feedback.saveAgain' : 'common.save') }}
        </el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="detailDialogVisible" :title="$t('task.templateDetail')" size="700px" read-only>
      <el-descriptions :column="2" border>
        <el-descriptions-item :label="$t('task.templateName')">{{ detailData.name }}</el-descriptions-item>
        <el-descriptions-item :label="$t('task.category')">
          <el-tag :type="getCategoryType(detailData.category)" size="small">
            {{ getCategoryLabel(detailData.category) }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('task.description')" :span="2">{{ detailData.description || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('task.useCount')">{{ detailData.useCount }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.createTime')">{{ detailData.createTime }}</el-descriptions-item>
      </el-descriptions>
      <div class="config-section">
        <div class="config-title">{{ $t('task.scanConfig') }}</div>
        <pre class="config-content">{{ formatConfig(detailData.config) }}</pre>
      </div>
    </AppDrawer>

    <!-- 导入对话框 -->
    <AppDrawer v-model="importDialogVisible" :title="$t('task.importTemplate')" size="600px" :locked="importing">
      <el-form label-width="100px">
        <el-form-item :label="$t('task.templateData')">
          <el-input 
            v-model="importData" 
            :disabled="importing"
            @input="importReceipt = null"
            type="textarea" 
            :rows="15" 
            :placeholder="$t('task.pasteTemplateJson')"
          />
        </el-form-item>
        <el-form-item :label="$t('task.importOption')">
          <el-checkbox v-model="skipExisting" :disabled="importing">{{ $t('task.skipExistingTemplate') }}</el-checkbox>
        </el-form-item>
      </el-form>
      <div v-if="importReceipt" role="status" class="import-receipt">
        {{ $t('task.' + importReceipt.key, importReceipt) }}
        <div v-for="issue in importReceipt.issues" :key="issue.index">
          {{ $t('task.' + issue.key, { index: issue.index }) }}
        </div>
      </div>
      <template #footer>
        <el-button :disabled="importing" @click="importDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="importing" @click="handleImport">{{ $t('common.import') }}</el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { successfulResponse, useTableRead } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { scanTemplateReceipt } from '@/utils/templateImport'
import { readTemplatePage, validTemplateExport } from '@/utils/templatePrivacy'
import PageHeading from '@/components/common/PageHeading.vue'
import { computed, ref, reactive, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback, hasFeedbackError } from '@/utils/feedback'
import { responseCode, showSaveError } from '@/views/settings/saveFeedback'
import { Search, Plus, Upload, Download } from '@element-plus/icons-vue'
import { 
  getScanTemplateList, 
  saveScanTemplate, 
  deleteScanTemplate,
  exportScanTemplates,
  importScanTemplates
} from '@/api/task'

const { t, locale } = useI18n()
const saving = ref(false)
const importing = ref(false)
const templateList = ref([])
const selectedRows = ref([])
const editDialogVisible = ref(false)
const detailDialogVisible = ref(false)
const importDialogVisible = ref(false)
const editFormRef = ref()
const importData = ref('')
const importReceipt = ref(null)
const skipExisting = ref(true)

const filter = reactive({
  keyword: '',
  category: ''
})

const pagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

const editForm = reactive({
  id: '',
  name: '',
  description: '',
  category: 'custom',
  tags: [],
  config: ''
})

const detailData = ref({})

const editRules = {
  name: [{ required: true, message: () => t('task.pleaseEnterTemplateName'), trigger: 'blur' }],
  config: [{ required: true, message: () => t('task.pleaseEnterConfig'), trigger: 'blur' }]
}

let searchTimer = null

function getCategoryType(category) {
  const map = { quick: 'success', standard: 'primary', full: 'warning', custom: 'info' }
  return map[category] || 'info'
}

function getCategoryLabel(category) {
  const map = { 
    quick: t('task.quickScan'), 
    standard: t('task.standardScan'), 
    full: t('task.fullScan'), 
    custom: t('task.customTemplate') 
  }
  return map[category] || category
}

function formatConfig(config) {
  if (!config) return ''
  try {
    return JSON.stringify(JSON.parse(config), null, 2)
  } catch (e) {
    return ''
  }
}

const { loading, failed, ready, load, invalidate } = useTableRead(templateList, pagination)
let editSource = null
let editSequence = 0

function available(row) {
  return ready.value && templateList.value.includes(row) && !row.restricted
}

// 空选择会请求导出全部，不能将一组不可导出的选择过滤成空数组。
const canExport = computed(() => ready.value && (selectedRows.value.length
  ? selectedRows.value.every(available)
  : !templateList.value.some(row => row.restricted)))

function clearRecordViews() {
  selectedRows.value = []
  detailDialogVisible.value = false
  detailData.value = {}
  if (editSource) {
    ++editSequence
    editSource = null
    editDialogVisible.value = false
    Object.assign(editForm, { id: '', name: '', category: '', description: '', tags: [], config: '' })
  }
}

function loadTemplates() {
  clearTimeout(searchTimer)
  clearRecordViews()
  templateList.value = []
  return load(() => getScanTemplateList({
    page: pagination.page,
    pageSize: pagination.pageSize,
    keyword: filter.keyword,
    category: filter.category
  }).then(readTemplatePage))
}

onUnmounted(() => {
  ++editSequence
  clearTimeout(searchTimer)
})

function clearPage() {
  invalidate()
  templateList.value = []
  pagination.total = 0
  clearRecordViews()
}

function handleSearch() {
  clearPage()
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    pagination.page = 1
    loadTemplates()
  }, 300)
}

function handleSelectionChange(rows) {
  selectedRows.value = rows
}

function showCreateDialog() {
  ++editSequence
  editSource = null
  Object.assign(editForm, {
    id: '',
    name: '',
    description: '',
    category: 'custom',
    tags: [],
    config: '{\n  "portscan": {\n    "enable": true,\n    "ports": "top100"\n  },\n  "fingerprint": {\n    "enable": true,\n    "screenshot": true,\n    "cert": true\n  }\n}'
  })
  editDialogVisible.value = true
}

function showEditDialog(row) {
  if (!available(row) || row.isBuiltin) return
  ++editSequence
  editSource = row
  Object.assign(editForm, {
    id: row.id,
    name: row.name,
    description: row.description,
    category: row.category,
    tags: row.tags || [],
    config: formatConfig(row.config)
  })
  editDialogVisible.value = true
}

function showDetailDialog(row) {
  if (!available(row)) return
  detailData.value = row
  detailDialogVisible.value = true
}

async function handleSave() {
  const seq = editSequence
  const current = () => seq === editSequence && editDialogVisible.value &&
    (editSource ? available(editSource) && !editSource.isBuiltin && editForm.id === editSource.id : !editForm.id)
  if (saving.value || !editFormRef.value || !current()) return
  const valid = await editFormRef.value.validate().catch(() => false)
  if (!valid || saving.value || !current()) return

  // 验证JSON格式
  try {
    JSON.parse(editForm.config)
  } catch (e) {
    feedback.error(t('task.invalidJsonFormat'), 'template-save')
    return
  }

  saving.value = true
  try {
    const res = await saveScanTemplate({
      id: editForm.id || undefined,
      name: editForm.name,
      description: editForm.description,
      category: editForm.category,
      tags: editForm.tags,
      config: editForm.config
    })
    if (!current()) return
    if (successfulResponse(res)) {
      feedback.success(t('common.saveSuccess'), 'template-save')
      editDialogVisible.value = false
      loadTemplates()
    } else {
      throw res
    }
  } catch (error) {
    if (!current()) return
    if ([401, 403].includes(responseCode(error))) clearPage()
    showSaveError(t, error, { operation: 'template-save' })
  } finally {
    saving.value = false
  }
}

async function handleDelete(row) {
  const id = row.id
  const stillCurrent = () => ready.value && row.id === id && !row.isBuiltin && templateList.value.includes(row)
  if (!stillCurrent()) return
  try {
    await ElMessageBox.confirm(
      t('task.confirmDeleteTemplate', { name: row.restricted ? t('task.restrictedRecord') : row.name }),
      t('common.warning'),
      { type: 'warning' }
    )
  } catch (e) { return }

  try {
    if (!stillCurrent()) return
    const res = await deleteScanTemplate({ id })
    if (res.code === 0) {
      feedback.success(t('common.deleteSuccess'))
      loadTemplates()
    } else {
      feedback.error(res.msg || t('common.operationFailed'))
    }
  } catch (e) {
    feedback.error(t('common.operationFailed'))
  }
}

async function handleExport() {
  if (!canExport.value) return
  const page = templateList.value
  const selected = selectedRows.value
  const current = () => canExport.value && page === templateList.value && selected === selectedRows.value
  try {
    const ids = selected.map(r => r.id)
    const res = await exportScanTemplates({ ids: ids.length > 0 ? ids : undefined })
    if (!current()) return
    if (!validTemplateExport(res, ids.length)) throw res
    const blob = new Blob([res.data], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    try {
      const a = document.createElement('a')
      a.href = url
      a.download = `scan-templates-${new Date().toISOString().slice(0, 10)}.json`
      a.click()
      feedback.success(t('common.exportSuccess'))
    } finally {
      URL.revokeObjectURL(url)
    }
  } catch (e) {
    if (!current()) return
    if ([401, 403].includes(responseCode(e))) clearPage()
    feedback.error(t('common.operationFailed'))
  }
}

function showImportDialog() {
  importReceipt.value = null
  importData.value = ''
  skipExisting.value = true
  importDialogVisible.value = true
}

async function handleImport() {
  if (importing.value) return
  if (!importData.value.trim()) {
    feedback.warning(t('task.pleaseEnterImportData'))
    return
  }

  let items
  try {
    items = JSON.parse(importData.value)
    if (!Array.isArray(items) || !items.length) throw new TypeError()
  } catch (e) {
    feedback.error(t('task.invalidJsonFormat'))
    return
  }

  importing.value = true
  importReceipt.value = null
  try {
    const res = await importScanTemplates({
      data: importData.value,
      skipExisting: skipExisting.value
    })
    const receipt = scanTemplateReceipt(res, items.length)
    if (receipt.key === 'importResult') {
      feedback.success(t('task.importResult', receipt))
      importDialogVisible.value = false
    } else {
      importReceipt.value = receipt
    }
    if (receipt.imported > 0) loadTemplates()
  } catch {
    importReceipt.value = scanTemplateReceipt(null, items.length)
  } finally {
    importing.value = false
  }
}

onMounted(loadTemplates)
usePageRefresh(loadTemplates)
</script>

<style scoped>
.import-receipt {
  max-height: 10rem;
  overflow: auto;
  color: var(--el-text-color-primary);
  line-height: 1.6;
}


.toolbar,
.toolbar-left,
.toolbar-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.toolbar {
  justify-content: space-between;
  gap: 12px;
  margin-bottom: var(--ui-gap);
}


.toolbar-left {
  flex: 1 1 300px;
  max-width: 480px;
}

.toolbar-left .el-input {
  flex: 1.5 1 132px;
  min-width: 0;
}

.toolbar-left .el-select {
  flex: 1 1 115px;
  min-width: 0;
}

.toolbar-right .el-button {
  margin-left: 0;
}

.template-name-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}

.template-name-cell .name-text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 500;
}

.pagination-wrapper {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.config-section {
  margin-top: 16px;
}

.config-title {
  font-weight: 500;
  margin-bottom: 8px;
  color: var(--el-text-color-primary);
}

.config-content {
  background: var(--el-fill-color-light);
  padding: 12px;
  border-radius: 4px;
  font-family: monospace;
  font-size: 12px;
  max-height: 300px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
