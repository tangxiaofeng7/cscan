<template>
  <div class="scan-template-select">
    <!-- 模板选择区域 -->
    <div class="template-header">
      <span class="template-label">{{ $t('task.scanTemplate') }}</span>
      <el-button type="primary" link @click="showTemplateDialog">
        {{ selectedTemplate ? $t('task.changeTemplate') : $t('task.selectTemplate') }}
      </el-button>
      <el-button v-if="showSaveButton" type="success" link @click="showSaveDialog">
        {{ $t('task.saveAsTemplate') }}
      </el-button>
    </div>
    
    <!-- 已选模板显示 -->
    <div v-if="selectedTemplate" class="selected-template">
      <el-tag :type="getCategoryType(selectedTemplate.category)" effect="light">
        {{ getCategoryLabel(selectedTemplate.category) }}
      </el-tag>
      <span class="template-name">{{ selectedTemplate.name }}</span>
      <span class="template-desc">{{ selectedTemplate.description }}</span>
      <el-button type="danger" link size="small" @click="clearTemplate">
        <el-icon><Close /></el-icon>
      </el-button>
    </div>

    <AppDrawer v-model="dialogVisible" :title="$t('task.selectScanTemplate')" size="900px" destroy-on-close read-only>
      <!-- 筛选区域 -->
      <div class="template-filter">
        <el-input 
          v-model="filter.keyword" 
          :placeholder="$t('task.searchTemplate')" 
          clearable 
          style="width: 200px"
          @input="handleSearch"
        >
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
        <el-select v-model="filter.category" :aria-label="$t('task.category')"
          :placeholder="$t('task.allCategories')" clearable style="width: 140px" @change="loadTemplates">
          <el-option :label="$t('task.quickScan')" value="quick" />
          <el-option :label="$t('task.standardScan')" value="standard" />
          <el-option :label="$t('task.fullScan')" value="full" />
          <el-option :label="$t('task.customTemplate')" value="custom" />
        </el-select>
      </div>

      <!-- 模板列表 -->
      <el-table :data="templateList" v-loading="loading" max-height="400" @row-click="handleSelectTemplate">
        <el-table-column prop="name" :label="$t('task.templateName')" min-width="150">
          <template #default="{ row }">
            <div class="template-name-cell">
              <el-tag v-if="row.isBuiltin" type="info" size="small">{{ $t('task.builtin') }}</el-tag>
              <span>{{ row.restricted ? t('task.restrictedRecord') : row.name }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="category" :label="$t('task.category')" width="100">
          <template #default="{ row }">
            <el-tag :type="getCategoryType(row.category)" size="small">
              {{ getCategoryLabel(row.category) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="description" :label="$t('task.description')" min-width="200" show-overflow-tooltip />
        <el-table-column prop="useCount" :label="$t('task.useCount')" width="80" align="center" />
        <el-table-column :label="$t('common.operation')" width="120" align="center">
          <template #default="{ row }">
            <el-button type="primary" size="small" :disabled="!ready || row.restricted" @click.stop="confirmSelect(row)">{{ $t('common.select') }}</el-button>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="template-pagination">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :total="pagination.total"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
          @size-change="loadTemplates"
          @current-change="loadTemplates"
        />
      </div>
    </AppDrawer>

    <AppDrawer v-model="saveDialogVisible" :title="$t('task.saveAsTemplate')" size="500px" :locked="saving">
      <el-form ref="saveFormRef" :model="saveForm" :rules="saveRules" label-width="100px">
        <el-form-item :label="$t('task.templateName')" prop="name">
          <el-input v-model="saveForm.name" :placeholder="$t('task.pleaseEnterTemplateName')" />
        </el-form-item>
        <el-form-item :label="$t('task.description')">
          <el-input v-model="saveForm.description" type="textarea" :rows="3" />
        </el-form-item>
        <el-form-item :label="$t('task.category')">
          <el-select v-model="saveForm.category" style="width: 100%">
            <el-option :label="$t('task.quickScan')" value="quick" />
            <el-option :label="$t('task.standardScan')" value="standard" />
            <el-option :label="$t('task.fullScan')" value="full" />
            <el-option :label="$t('task.customTemplate')" value="custom" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="saveDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" @click="handleSaveTemplate">
          {{ t(hasFeedbackError('template-save') ? 'feedback.saveAgain' : 'common.save') }}
        </el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { ref, reactive, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { feedback, hasFeedbackError } from '@/utils/feedback'
import { successfulResponse, useTableRead } from '@/composables/useReadState'
import { readTemplateConfig, readTemplatePage } from '@/utils/templatePrivacy'
import { showSaveError } from '@/views/settings/saveFeedback'
import { Search, Close } from '@element-plus/icons-vue'
import { getScanTemplateList, saveScanTemplate, useScanTemplate } from '@/api/task'

const props = defineProps({
  modelValue: { type: Object, default: null },
  showSaveButton: { type: Boolean, default: true },
  currentConfig: { type: Object, default: null }
})

const emit = defineEmits(['update:modelValue', 'select', 'configLoaded'])

const { t } = useI18n()
const dialogVisible = ref(false)
const saveDialogVisible = ref(false)
const saving = ref(false)
const templateList = ref([])
const selectedTemplate = ref(null)
watch(() => props.modelValue, value => {
  selectedTemplate.value = readTemplateConfig(value) ? value : null
}, { immediate: true })
const saveFormRef = ref()

const filter = reactive({
  keyword: '',
  category: ''
})

const pagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

const saveForm = reactive({
  name: '',
  description: '',
  category: 'custom'
})

const saveRules = {
  name: [{ required: true, message: () => t('task.pleaseEnterTemplateName'), trigger: 'blur' }]
}

let searchTimer = null
let selectionSequence = 0
const { loading, ready, invalidate, load } = useTableRead(templateList, pagination)

function clearPage() {
  ++selectionSequence
  clearTimeout(searchTimer)
  invalidate()
  templateList.value = []
  pagination.total = 0
}

watch(dialogVisible, open => {
  if (!open) clearPage()
}, { flush: 'sync' })
onBeforeUnmount(() => clearTimeout(searchTimer))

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

function showTemplateDialog() {
  dialogVisible.value = true
  loadTemplates()
}

function showSaveDialog() {
  saveForm.name = ''
  saveForm.description = ''
  saveForm.category = 'custom'
  saveDialogVisible.value = true
}

function loadTemplates() {
  clearTimeout(searchTimer)
  ++selectionSequence
  templateList.value = []
  return load(() => getScanTemplateList({
    page: pagination.page,
    pageSize: pagination.pageSize,
    keyword: filter.keyword,
    category: filter.category
  }).then(readTemplatePage), ({ list }) => {
    if (list.some(row => row.restricted && row.id === selectedTemplate.value?.id)) clearTemplate()
  })
}

function handleSearch() {
  clearPage()
  searchTimer = setTimeout(() => {
    pagination.page = 1
    loadTemplates()
  }, 300)
}

function handleSelectTemplate(row) {
  confirmSelect(row)
}

async function confirmSelect(template) {
  if (!dialogVisible.value || !ready.value || !templateList.value.includes(template) || template.restricted) return
  const seq = ++selectionSequence
  const current = () => seq === selectionSequence && dialogVisible.value && ready.value &&
    templateList.value.includes(template) && !template.restricted
  try {
    const result = await useScanTemplate({ id: template.id })
    if (!current()) return
    // 仅从当前授权回执取值。服务器若拒绝或省略配置，不能回退到缓存的列表。
    const record = result?.data
    const config = readTemplateConfig(record)
    if (!successfulResponse(result) || record?.id !== template.id || !config) throw new Error('Template unavailable')
    selectedTemplate.value = record
    emit('update:modelValue', record)
    emit('select', record)
    emit('configLoaded', config)
    dialogVisible.value = false
    feedback.announce(t('task.templateSelected'))
  } catch {
    if (!current()) return
    if (selectedTemplate.value?.id === template.id) clearTemplate()
    clearPage()
    feedback.error(t('common.operationFailed'))
  }
}

function clearTemplate() {
  ++selectionSequence
  selectedTemplate.value = null
  emit('update:modelValue', null)
}

async function handleSaveTemplate() {
  if (saving.value || !saveFormRef.value) return
  const valid = await saveFormRef.value.validate().catch(() => false)
  if (!valid || saving.value) return

  if (!props.currentConfig) {
    feedback.warning(t('task.noConfigToSave'), 'template-save')
    return
  }

  saving.value = true
  try {
    // 共享模板不应携带当前任务的名称、目标或已选模板的完整内容。
    const { name, target, template, ...sharedConfig } = props.currentConfig
    const res = await saveScanTemplate({
      name: saveForm.name,
      description: saveForm.description,
      category: saveForm.category,
      config: JSON.stringify(sharedConfig)
    })
    if (successfulResponse(res)) {
      feedback.success(t('task.templateSaved'), 'template-save')
      saveDialogVisible.value = false
    } else {
      feedback.error((res?.code !== 0 && res?.msg) || t('feedback.failed'), 'template-save')
    }
  } catch (error) {
    showSaveError(t, error, { operation: 'template-save', fallback: 'feedback.connectionFailed' })
  } finally {
    saving.value = false
  }
}

</script>

<style scoped>
.scan-template-select {
  margin-bottom: 16px;
}

.template-header {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 8px;
}

.template-label {
  font-weight: 500;
  color: var(--el-text-color-primary);
}

.selected-template {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  background: var(--el-fill-color-light);
  border-radius: 4px;
}

.selected-template .template-name {
  font-weight: 500;
}

.selected-template .template-desc {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.template-filter {
  display: flex;
  gap: 12px;
  margin-bottom: 16px;
}

.template-name-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}

.template-pagination {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.form-hint {
  margin-left: 8px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
