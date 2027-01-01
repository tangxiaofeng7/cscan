<template>
  <div class="space-engine-cron-task">
    <!-- 操作栏 -->
    <PageHeading :title="$t('navigation.spaceEngineCronTask')">
      <el-button v-if="!blocked" :disabled="readOnly" type="primary" @click="showCreateDialog">
        <el-icon><Plus /></el-icon>{{ $t('spaceEngineCronTask.newTask') || '新建定时任务' }}
      </el-button>
    </PageHeading>
    <el-card v-if="!blocked" class="action-card" shadow="never">
      <el-button v-if="issue" :loading="loading" @click="loadData">{{ labels.retry }}</el-button>
      <el-button
        v-if="canDelete"
        type="danger"
        :disabled="readOnly || selectedRows.length === 0"
        @click="handleBatchDelete"
      >
        <el-icon><Delete /></el-icon>{{ $t('common.batchDelete') || '批量删除' }}
        <span v-if="selectedRows.length > 0">({{ selectedRows.length }})</span>
      </el-button>

      <!-- 关键字搜索 -->
      <el-input
        v-model="pagination.keyword"
        class="search-input"
        clearable
        :placeholder="$t('common.searchByName') || '按名称/查询语句搜索'"
        @keyup.enter="handleSearch"
        @clear="handleSearch"
      >
        <template #append>
          <el-button :icon="Search" :aria-label="$t('common.search')" @click="handleSearch" />
        </template>
      </el-input>
    </el-card>

    <!-- 数据表格 -->
    <el-card class="table-card" shadow="never">
      <el-alert v-if="issue" class="read-alert" :title="issueText" :type="snapshot ? 'warning' : 'error'" :closable="false" show-icon />
      <el-skeleton v-if="loading && !snapshot" :rows="4" animated />
      <el-table
        v-if="snapshot"
        ref="table"
        :data="tableData"
        v-loading="loading"
        stripe
        @selection-change="handleCronSelectionChange"
      >
        <el-table-column v-if="canDelete" type="selection" :selectable="canDeleteRow" width="50" />
        <el-table-column prop="name" :label="$t('spaceEngineCronTask.taskName') || '任务名称'" min-width="160" show-overflow-tooltip>
          <template #default="{ row }">{{ row.restricted ? t('task.restrictedRecord') : row.name }}</template>
        </el-table-column>
        <el-table-column :label="$t('spaceEngineCronTask.dataSource') || '数据源'" width="110">
          <template #default="{ row }">
            <el-tag :type="platformTagType(row.platform)" effect="light" size="small">
              {{ platformLabel(row.platform) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="query" :label="$t('spaceEngineCronTask.query') || '查询语句'" min-width="240">
          <template #default="{ row }">
            <span v-if="row.restricted">—</span>
            <el-tooltip v-else :content="row.query" placement="top" :show-after="300">
              <code class="query-code">{{ truncate(row.query, 60) }}</code>
            </el-tooltip>
          </template>
        </el-table-column>
        <el-table-column :label="$t('spaceEngineCronTask.scheduleType') || '调度类型'" width="200">
          <template #default="{ row }">
            <span v-if="row.restricted">—</span>
            <div v-else-if="row.scheduleType === 'cron'" class="schedule-cell">
              <el-tag type="primary" size="small">{{ $t('spaceEngineCronTask.cronExec') || '周期执行' }}</el-tag>
              <el-tooltip :content="getCronDescription(row.cronSpec)" placement="top">
                <code class="cron-code">{{ row.cronSpec }}</code>
              </el-tooltip>
            </div>
            <div v-else class="schedule-cell">
              <el-tag type="warning" size="small">{{ $t('spaceEngineCronTask.onceExec') || '定时执行' }}</el-tag>
              <span class="schedule-time">{{ row.scheduleTime }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('spaceEngineCronTask.status') || '状态'" width="90">
          <template #default="{ row }">
            <el-switch
              v-if="row.status === 'enable' || row.status === 'disable'"
              :disabled="readOnly"
              :aria-label="row.name"
              :model-value="row.status"
              :loading="toggling.has(row.id)"
              active-value="enable"
              inactive-value="disable"
              @change="status => changePlanStatus(row, status, toggleCronTask)"
            />
            <span v-else>{{ t('task.unknown') }}</span>
            <ActionMark :show="statusFeedback.has(row.id)" />
          </template>
        </el-table-column>
        <el-table-column prop="nextRunTime" :label="$t('spaceEngineCronTask.nextRunTime') || '下次执行时间'" width="170">
          <template #default="{ row }">
            <span v-if="row.status === 'enable' && row.nextRunTime">{{ row.nextRunTime }}</span>
            <span v-else class="text-muted">-</span>
          </template>
        </el-table-column>
        <el-table-column prop="lastRunTime" :label="$t('spaceEngineCronTask.lastRunTime') || '上次执行时间'" width="170">
          <template #default="{ row }">
            {{ row.lastRunTime || '-' }}
          </template>
        </el-table-column>
        <el-table-column prop="runCount" :label="$t('spaceEngineCronTask.runCount')" width="140" align="center">
          <template #header>
            <el-tooltip :content="locale.startsWith('en') ? 'Count since the temporary counter was last reset. A dash means unavailable.' : '仅统计临时计数器上次重置以来的次数。横线表示计数不可用。'">
              <span>{{ locale.startsWith('en') ? 'Runs since reset' : '重置后执行次数' }}</span>
            </el-tooltip>
          </template>
          <template #default="{ row }">
            <el-tag type="info" size="small">{{ row.runCount ?? '—' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation') || '操作'" width="200" fixed="right">
          <template #default="{ row }">
            <el-button type="success" link size="small" :disabled="readOnly" @click="handleRunNow(row)">
              <el-icon><VideoPlay /></el-icon>{{ $t('spaceEngineCronTask.runNow') || '立即执行' }}
            </el-button>
            <el-button type="primary" link size="small" :disabled="readOnly || row.restricted" @click="handleEdit(row)">
              <el-icon><Edit /></el-icon>{{ $t('common.edit') || '编辑' }}
            </el-button>
            <el-button v-if="canDelete" type="danger" link size="small" :disabled="!canDeleteRow(row)" @click="handleDelete(row)">
              <el-icon><Delete /></el-icon>{{ $t('common.delete') || '删除' }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <el-pagination v-if="snapshot && pagination.total"
        v-model:current-page="pagination.page"
        v-model:page-size="pagination.pageSize"
        :total="pagination.total"
        :page-sizes="[10, 20, 50, 100]"
        layout="total, sizes, prev, pager, next, jumper"
        class="pagination"
      />
    </el-card>

    <AppDrawer
      v-model="dialogVisible"
      :title="isEdit ? ($t('spaceEngineCronTask.editTask') || '编辑定时任务') : ($t('spaceEngineCronTask.newTask') || '新建定时任务')"
      size="640px"
      :locked="submitting"
      @close="handleDialogClose"
    >
      <el-alert v-if="saveIssue" :title="t(saveIssue)" type="warning" :closable="false" show-icon />
      <el-form :disabled="submitting || !!saveIssue || readOnly" ref="formRef" :model="form" :rules="rules" label-width="120px">
        <el-form-item :label="$t('spaceEngineCronTask.taskName') || '任务名称'" prop="name">
          <el-input v-model="form.name" :placeholder="$t('spaceEngineCronTask.enterTaskName') || '请输入任务名称'" maxlength="64" show-word-limit />
        </el-form-item>

        <el-form-item :label="$t('spaceEngineCronTask.dataSource') || '数据源'" prop="platform">
          <el-select v-model="form.platform" :placeholder="$t('spaceEngineCronTask.selectDataSource') || '请选择数据源'" style="width: 100%">
            <el-option label="Fofa" value="fofa">
              <div class="platform-option">
                <el-tag type="danger" size="small">Fofa</el-tag>
                <span class="platform-desc">{{ $t('spaceEngineCronTask.fofaDesc') }}</span>
              </div>
            </el-option>
            <el-option label="Hunter" value="hunter">
              <div class="platform-option">
                <el-tag type="success" size="small">Hunter</el-tag>
                <span class="platform-desc">{{ $t('spaceEngineCronTask.hunterDesc') }}</span>
              </div>
            </el-option>
            <el-option label="Quake" value="quake">
              <div class="platform-option">
                <el-tag type="warning" size="small">Quake</el-tag>
                <span class="platform-desc">{{ $t('spaceEngineCronTask.quakeDesc') }}</span>
              </div>
            </el-option>
          </el-select>
        </el-form-item>

        <el-form-item :label="$t('spaceEngineCronTask.query') || '查询语句'" prop="query">
          <el-input
            v-model="form.query"
            type="textarea"
            :rows="3"
            :placeholder="$t('spaceEngineCronTask.queryPlaceholder') || '请输入空间引擎查询语句，如：ip=&quot;1.1.1.1&quot;'"
          />
          <div class="form-hint">
            <el-button link type="primary" size="small" @click="showHelpDialog">
              <el-icon><QuestionFilled /></el-icon>{{ $t('spaceEngineCronTask.syntaxHelp') || '语法帮助' }}
            </el-button>
            <span class="hint-text">{{ $t('spaceEngineCronTask.queryHint') || '查询语句的语法与所选数据源保持一致' }}</span>
          </div>
          <div v-if="!isEdit" class="hint-text">{{ $t('spaceEngineCronTask.newPlanLimit', { count: newPlanLimit }) }}</div>
        </el-form-item>

        <el-form-item :label="$t('spaceEngineCronTask.scheduleType') || '调度类型'" prop="scheduleType">
          <el-radio-group v-model="form.scheduleType">
            <el-radio label="cron">{{ $t('spaceEngineCronTask.cronExec') || '周期执行' }}</el-radio>
            <el-radio label="once">{{ $t('spaceEngineCronTask.onceExec') || '定时执行' }}</el-radio>
          </el-radio-group>
        </el-form-item>

        <!-- Cron 表达式 -->
        <el-form-item v-if="form.scheduleType === 'cron'" :label="$t('spaceEngineCronTask.cronExpression') || 'Cron 表达式'" prop="cronSpec">
          <el-input v-model="form.cronSpec" :placeholder="$t('spaceEngineCronTask.cronPlaceholder') || '例如：0 0 2 * * *'">
            <template #append>
              <el-button :loading="validatingCron" @click="validateCron">{{ $t('spaceEngineCronTask.validate') || '验证' }}</el-button>
            </template>
          </el-input>
          <div class="cron-help">
            <div class="cron-presets">
              <span class="preset-label">{{ $t('spaceEngineCronTask.quickSelect') || '快捷选择：' }}</span>
              <el-tag
                v-for="preset in cronPresets"
                :key="preset.value"
                size="small"
                class="preset-tag"
                effect="plain"
                @click="applyPreset(preset)"
              >
                {{ preset.label }}
              </el-tag>
            </div>
            <div v-if="cronValidation.valid" class="cron-next-times">
              <div class="next-label">
                <el-icon><CircleCheckFilled /></el-icon>
                {{ $t('spaceEngineCronTask.next5Times') || '未来 5 次执行时间：' }}
              </div>
              <div v-for="(time, index) in cronValidation.nextTimes" :key="index" class="next-time">
                {{ index + 1 }}. {{ time }}
              </div>
            </div>
            <div v-else-if="cronValidation.error" class="cron-error">
              <el-icon><CircleCloseFilled /></el-icon>{{ cronValidation.error }}
            </div>
          </div>
        </el-form-item>

        <!-- 定时执行时间 -->
        <el-form-item v-if="form.scheduleType === 'once'" :label="$t('spaceEngineCronTask.execTime') || '执行时间'" prop="scheduleTime">
          <el-date-picker
            v-model="form.scheduleTimeDate"
            type="datetime"
            :placeholder="$t('common.pleaseSelect') || '请选择'"
            format="YYYY-MM-DD HH:mm:ss"
            value-format="YYYY-MM-DD HH:mm:ss"
            :disabled-date="disabledDate"
            style="width: 100%"
            @change="onScheduleTimeChange"
          />
          <div class="form-hint">{{ $t('spaceEngineCronTask.onceExecHint') || '到达指定时间后任务将只执行一次' }}</div>
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button :disabled="submitting" @click="dialogVisible = false">{{ $t('common.cancel') || '取消' }}</el-button>
        <el-button type="primary" :loading="submitting" :disabled="!!saveIssue || readOnly" @click="handleSubmit">{{ $t('common.confirm') || '确定' }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="helpDialogVisible" :title="$t('spaceEngineCronTask.syntaxHelp') || '查询语法帮助'" size="640px" read-only append-to-body>
      <el-tabs v-model="helpTab">
        <el-tab-pane label="Fofa" name="fofa">
          <div class="syntax-help">
            <p><code>ip="1.1.1.1"</code> - {{ $t('spaceEngineCronTask.syntaxFofaIp') }}</p>
            <p><code>domain="example.com"</code> - {{ $t('spaceEngineCronTask.syntaxFofaDomain') }}</p>
            <p><code>title="admin"</code> - {{ $t('spaceEngineCronTask.syntaxFofaTitle') }}</p>
            <p><code>body="content"</code> - {{ $t('spaceEngineCronTask.syntaxFofaBody') }}</p>
            <p><code>port="80"</code> - {{ $t('spaceEngineCronTask.syntaxFofaPort') }}</p>
            <p><code>icp="ICP名"</code> - {{ $t('spaceEngineCronTask.syntaxFofaIcp') }}</p>
            <p><code>org="公司名"</code> - {{ $t('spaceEngineCronTask.syntaxFofaOrg') }}</p>
            <p>{{ $t('spaceEngineCronTask.syntaxFofaCombined') }}：<code>ip="1.1.1.1" && port="80"</code></p>
          </div>
        </el-tab-pane>
        <el-tab-pane label="Hunter" name="hunter">
          <div class="syntax-help">
            <p><code>ip="1.1.1.1"</code> - {{ $t('spaceEngineCronTask.syntaxFofaIp') }}</p>
            <p><code>domain.suffix="example.com"</code> - {{ $t('spaceEngineCronTask.syntaxHunterDomainSuffix') }}</p>
            <p><code>web.title="admin"</code> - {{ $t('spaceEngineCronTask.syntaxHunterWebTitle') }}</p>
            <p><code>icp.name="公司名"</code> - {{ $t('spaceEngineCronTask.syntaxHunterIcpName') }}</p>
            <p><code>icp.number="京ICP..."</code> - {{ $t('spaceEngineCronTask.syntaxHunterIcpNumber') }}</p>
            <p><code>port="443"</code> - {{ $t('spaceEngineCronTask.syntaxFofaPort') }}</p>
          </div>
        </el-tab-pane>
        <el-tab-pane label="Quake" name="quake">
          <div class="syntax-help">
            <p><code>ip:"1.1.1.1"</code> - {{ $t('spaceEngineCronTask.syntaxFofaIp') }}</p>
            <p><code>domain:"example.com"</code> - {{ $t('spaceEngineCronTask.syntaxFofaDomain') }}</p>
            <p><code>title:"admin"</code> - {{ $t('spaceEngineCronTask.syntaxFofaTitle') }}</p>
            <p><code>service:"http"</code> - {{ $t('spaceEngineCronTask.syntaxQuakeService') }}</p>
            <p><code>port:"80"</code> - {{ $t('spaceEngineCronTask.syntaxFofaPort') }}</p>
            <p><code>country:"CN"</code> - {{ $t('spaceEngineCronTask.syntaxQuakeCountry') }}</p>
          </div>
        </el-tab-pane>
      </el-tabs>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import ActionMark from '@/components/common/ActionMark.vue'
import PageHeading from '@/components/common/PageHeading.vue'
import { ref, reactive, computed, watch, onBeforeUnmount } from 'vue'
import { usePlanRecords } from '@/composables/usePlanRecords'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { isAccessIssue, isRestrictedRecord, recordSaveIssue } from '@/utils/taskRead'
import { successfulResponse } from '@/composables/useReadState'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import {
  Plus,
  Edit,
  Delete,
  VideoPlay,
  Search,
  QuestionFilled,
  CircleCheckFilled,
  CircleCloseFilled
} from '@element-plus/icons-vue'
import {
  getSpaceEngineCronTaskList,
  saveSpaceEngineCronTask,
  toggleCronTask,
  getCronTaskDetail,
  updateSpacePlan,
  runCronTaskNow,
  validateCronSpec
} from '@/api/crontask'

const { t, locale } = useI18n()

const { statusFeedback, toggling, changePlanStatus, loading, table, tableData, selectedRows, snapshot, issue, issueText, labels, blocked, readOnly,
  pagination, loadData, handleSearch, canUseRow, canDelete, canDeleteRow, handleCronSelectionChange, handleDelete, handleBatchDelete, revokeSnapshot } =
  usePlanRecords('/space-engine/cron-task', 'space_engine', getSpaceEngineCronTaskList)

usePageRefresh(loadData)

const saveIssue = ref('')
const newPlanLimit = 100
let original = null
let dialogSequence = 0
let previewSequence = 0
const dialogVisible = ref(false)
const helpDialogVisible = ref(false)
const helpTab = ref('fofa')
const isEdit = ref(false)
const submitting = ref(false)
const validatingCron = ref(false)
const formRef = ref(null)

// 表单默认值
function getDefaultForm() {
  return {
    id: '',
    name: '',
    platform: 'fofa',
    query: '',
    scheduleType: 'cron',
    cronSpec: '0 0 2 * * *',
    scheduleTime: '',
    scheduleTimeDate: null
  }
}

const form = reactive(getDefaultForm())

const rules = {
  name: [
    { required: true, message: t('spaceEngineCronTask.enterTaskName') || '请输入任务名称', trigger: 'blur' }
  ],
  platform: [
    { required: true, message: t('spaceEngineCronTask.selectDataSource') || '请选择数据源', trigger: 'change' }
  ],
  query: [
    { required: true, message: t('spaceEngineCronTask.enterQuery') || '请输入查询语句', trigger: 'blur' }
  ],
  scheduleType: [
    { required: true, message: t('common.pleaseSelect') || '请选择', trigger: 'change' }
  ],
  cronSpec: [
    {
      required: true,
      validator: (rule, value, callback) => {
        if (form.scheduleType === 'cron' && !value) {
          callback(new Error(t('spaceEngineCronTask.cronValidateError') || '请输入 Cron 表达式'))
        } else {
          callback()
        }
      },
      trigger: 'blur'
    }
  ],
  scheduleTime: [
    {
      required: true,
      validator: (rule, value, callback) => {
        if (form.scheduleType === 'once' && !form.scheduleTimeDate) {
          callback(new Error(t('common.pleaseSelect') || '请选择'))
        } else {
          callback()
        }
      },
      trigger: 'change'
    }
  ]
}

// Cron 快捷预设
const cronPresets = computed(() => [
  { label: t('spaceEngineCronTask.everyHour') || '每小时', value: '0 0 * * * *' },
  { label: t('spaceEngineCronTask.everyDay2am') || '每日凌晨 2 点', value: '0 0 2 * * *' },
  { label: t('spaceEngineCronTask.everyMonday') || '每周一凌晨 3 点', value: '0 0 3 * * 1' },
  { label: t('spaceEngineCronTask.everyMonth1st') || '每月 1 号凌晨 3 点', value: '0 0 3 1 * *' },
  { label: t('spaceEngineCronTask.every6hours') || '每 6 小时', value: '0 0 */6 * * *' }
])

const cronValidation = reactive({
  valid: false,
  nextTimes: [],
  error: ''
})

// 数据源标签映射
const PLATFORM_MAP = {
  fofa: { label: 'Fofa', tagType: 'danger' },
  hunter: { label: 'Hunter', tagType: 'success' },
  quake: { label: 'Quake', tagType: 'warning' }
}

function platformLabel(platform) {
  return PLATFORM_MAP[platform]?.label || platform || '-'
}

function platformTagType(platform) {
  return PLATFORM_MAP[platform]?.tagType || 'info'
}

// 截断文本
function truncate(text, maxLen = 60) {
  if (!text) return ''
  const str = String(text)
  if (str.length <= maxLen) return str
  return str.substring(0, maxLen) + '...'
}

// 获取 Cron 描述
function getCronDescription(cronSpec) {
  if (!cronSpec) return ''
  const preset = cronPresets.value.find(p => p.value === cronSpec)
  if (preset) return preset.label
  return t('spaceEngineCronTask.customCron') || '自定义 Cron 表达式'
}

// 禁用过去日期
function disabledDate(time) {
  return time.getTime() < Date.now() - 86400000
}

function onScheduleTimeChange(val) {
  form.scheduleTime = val || ''
}

// 应用预设
function applyPreset(preset) {
  form.cronSpec = preset.value
  cronValidation.valid = false
  cronValidation.nextTimes = []
  cronValidation.error = ''
  validateCron()
}

// 验证 Cron 表达式
async function validateCron() {
  if (!form.cronSpec) {
    cronValidation.valid = false
    cronValidation.error = t('spaceEngineCronTask.cronValidateError') || '请输入 Cron 表达式'
    cronValidation.nextTimes = []
    return
  }

  const seq = ++previewSequence
  validatingCron.value = true
  try {
    const res = await validateCronSpec({ cronSpec: form.cronSpec })
    if (seq !== previewSequence) return
    if (res.code === 0 && res.data) {
      cronValidation.valid = res.data.valid
      if (res.data.valid) {
        cronValidation.error = ''
        cronValidation.nextTimes = res.data.nextTimes || []
      } else {
        cronValidation.error = res.data.message || t('spaceEngineCronTask.cronValidateError') || 'Cron 表达式无效'
        cronValidation.nextTimes = []
      }
    } else {
      cronValidation.valid = false
      cronValidation.error = res.msg || t('spaceEngineCronTask.cronValidateError') || 'Cron 表达式无效'
      cronValidation.nextTimes = []
    }
  } catch (error) {
    if (seq !== previewSequence) return
    cronValidation.valid = false
    cronValidation.error = t('spaceEngineCronTask.validateRequestError') || '验证请求失败'
    cronValidation.nextTimes = []
  } finally {
    if (seq === previewSequence) validatingCron.value = false
  }
}

watch(() => [form.cronSpec, form.scheduleType, dialogVisible.value], () => {
  ++previewSequence
  validatingCron.value = false
  Object.assign(cronValidation, { valid: false, error: '', nextTimes: [] })
}, { flush: 'sync' })

// 立即执行
async function handleRunNow(row) {
  if (!canUseRow(row)) return
  try {
    await ElMessageBox.confirm(
      t('spaceEngineCronTask.confirmRunNow') || '确定立即执行该任务吗？',
      t('common.tip') || '提示',
      { type: 'warning' }
    )
    if (!canUseRow(row)) return
    const res = await runCronTaskNow({ id: row.id })
    if (res.code === 0) {
      feedback.success(t('spaceEngineCronTask.runSuccess'))
      loadData()
    } else {
      feedback.error(t('spaceEngineCronTask.runFailed'))
    }
  } catch (e) {
    // 用户取消
  }
}

// 新建
function showCreateDialog() {
  if (readOnly.value) return
  ++dialogSequence
  saveIssue.value = ''
  original = null
  isEdit.value = false
  Object.assign(form, getDefaultForm())
  helpTab.value = 'fofa'
  cronValidation.valid = false
  cronValidation.nextTimes = []
  cronValidation.error = ''
  dialogVisible.value = true
}

// 打开语法帮助对话框
function showHelpDialog() {
  helpTab.value = form.platform || 'fofa'
  helpDialogVisible.value = true
}

// 从当前详情建立编辑基线。行切换、权限变更和关闭窗口都使旧回执失效。
async function handleEdit(row) {
  if (!canUseRow(row) || row.restricted) return
  const seq = ++dialogSequence
  try {
    const result = await getCronTaskDetail({ id: row.id })
    if (seq !== dialogSequence || !canUseRow(row) || row.restricted) return
    const record = result?.data
    if (!successfulResponse(result) || isRestrictedRecord(record) || record?.id !== row.id ||
        record.taskType !== 'space_engine' || typeof record.editRevision !== 'string' ||
        !/^[a-f0-9]{64}$/.test(record.editRevision)) throw new Error('Unavailable record')
    original = { ...record }
    isEdit.value = true
    saveIssue.value = ''
    Object.assign(form, {
      id: record.id, name: record.name, platform: record.platform || '', query: record.query || '',
      scheduleType: record.scheduleType, cronSpec: record.cronSpec || '',
      scheduleTime: record.scheduleTime || '', scheduleTimeDate: record.scheduleTime || null
    })
    helpTab.value = form.platform
    dialogVisible.value = true
  } catch {
    if (seq === dialogSequence && canUseRow(row)) feedback.error(t('task.reviewPlanCheckFailed'))
  }
}

function handleDialogClose() {
  ++dialogSequence
  original = null
  submitting.value = false
  saveIssue.value = ''
  formRef.value?.clearValidate?.()
  Object.assign(form, getDefaultForm())
}

watch(snapshot, value => {
  if (!dialogVisible.value) return
  if (!value || (original && !value.list.some(row => row.id === original.id && !row.restricted))) {
    dialogVisible.value = false
    handleDialogClose()
  }
}, { flush: 'sync' })
onBeforeUnmount(() => { ++dialogSequence })

function changedFields() {
  const patch = { id: original.id, editRevision: original.editRevision }
  const fields = ['name', 'platform', 'query', 'scheduleType', form.scheduleType === 'once' ? 'scheduleTime' : 'cronSpec']
  for (const key of fields) {
    const value = key === 'name' ? form.name.trim() : form[key]
    if (value !== (original[key] || '')) patch[key] = value
  }
  return patch
}

async function handleSubmit() {
  if (!formRef.value || submitting.value || !dialogVisible.value || saveIssue.value || readOnly.value) return
  const seq = dialogSequence
  const current = () => seq === dialogSequence && dialogVisible.value && !blocked.value
  submitting.value = true
  try {
    const valid = await formRef.value.validate().catch(() => false)
    if (!valid || !current() || readOnly.value) return
    let result
    if (isEdit.value) {
      if (!original || form.id !== original.id) return
      const patch = changedFields()
      if (Object.keys(patch).length === 2) return feedback.info(t('task.reviewNoChanges'), 'space-plan-save')
      result = await updateSpacePlan(patch)
    } else {
      result = await saveSpaceEngineCronTask({
        name: form.name.trim(), platform: form.platform, query: form.query, maxResults: newPlanLimit,
        scheduleType: form.scheduleType,
        cronSpec: form.scheduleType === 'cron' ? form.cronSpec : '',
        scheduleTime: form.scheduleType === 'once' ? form.scheduleTime : ''
      })
    }
    if (!current()) return
    if (result?.code !== 0) throw result
    feedback.success(t(isEdit.value ? 'spaceEngineCronTask.updateSuccess' : 'spaceEngineCronTask.createSuccess'), 'space-plan-save')
    dialogVisible.value = false
    await loadData()
  } catch (error) {
    if (!current()) return
    const failure = recordSaveIssue(error, isEdit.value)
    if (failure === 'conflict') saveIssue.value = 'task.reviewConflict'
    else if (failure === 'missing') saveIssue.value = 'task.reviewPlanMissing'
    else if (failure === 'unconfirmed') saveIssue.value = 'task.reviewUnconfirmed'
    else if (isAccessIssue(failure)) revokeSnapshot(failure)
    else feedback.error(error?.msg || t('common.operationFailed'), 'space-plan-save')
  } finally {
    if (seq === dialogSequence) submitting.value = false
  }
}
</script>

<style lang="scss" scoped>
.space-engine-cron-task {
  .action-card {
    margin-bottom: var(--ui-gap);

    :deep(.el-card__body) {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: 8px;
    }

    .search-input {
      width: min(100%, 280px);
      margin-left: auto;
    }
    .el-button + .el-button {
      margin-left: 0;
    }
    @media (max-width: 820px) {
      .search-input {
        order: -1;
        width: 100%;
      }
      .el-button {
        flex: 1;
        padding-inline: 8px;
      }
    }
  }

  .table-card {
    margin-bottom: 16px;

    .pagination {
      margin-top: 16px;
      justify-content: flex-end;
    }
  }

  .query-code {
    background: var(--el-fill-color-light);
    padding: 2px 6px;
    border-radius: 4px;
    font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
    font-size: 12px;
    color: var(--el-text-color-primary);
    word-break: break-all;
  }

  .schedule-cell {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;

    .cron-code {
      background: var(--el-fill-color-light);
      padding: 2px 6px;
      border-radius: 4px;
      font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
      font-size: 12px;
    }

    .schedule-time {
      font-size: 12px;
      color: var(--el-text-color-regular);
    }
  }

  .text-muted {
    color: var(--el-text-color-placeholder);
  }

  .platform-option {
    display: flex;
    align-items: center;
    gap: 8px;

    .platform-desc {
      font-size: 12px;
      color: var(--el-text-color-secondary);
    }
  }

  .form-hint {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
    line-height: 1.5;

    .hint-text {
      font-size: 12px;
      color: var(--el-text-color-secondary);
    }
  }

  .form-hint-inline {
    margin-left: 12px;
    font-size: 12px;
    color: var(--el-text-color-secondary);
  }

  .cron-help {
    width: 100%;
    margin-top: 8px;

    .cron-presets {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: 6px;
      margin-bottom: 8px;

      .preset-label {
        font-size: 12px;
        color: var(--el-text-color-secondary);
      }

      .preset-tag {
        cursor: pointer;
        transition: all 0.2s;

        &:hover {
          background: var(--el-color-primary);
          color: var(--el-color-white);
          border-color: var(--el-color-primary);
        }
      }
    }

    .cron-next-times {
      background: var(--el-color-success-light-9);
      border: 1px solid var(--el-color-success-light-5);
      border-radius: 4px;
      padding: 8px 12px;
      font-size: 12px;

      .next-label {
        display: flex;
        align-items: center;
        gap: 4px;
        color: var(--el-color-success);
        font-weight: 500;
        margin-bottom: 4px;
      }

      .next-time {
        color: var(--el-text-color-regular);
        line-height: 1.7;
        font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
      }
    }

    .cron-error {
      display: flex;
      align-items: center;
      gap: 4px;
      background: var(--el-color-danger-light-9);
      border: 1px solid var(--el-color-danger-light-5);
      border-radius: 4px;
      padding: 8px 12px;
      color: var(--el-color-danger);
      font-size: 12px;
    }
  }

  .syntax-help {
    p {
      margin: 8px 0;
      line-height: 1.7;
      font-size: 13px;

      code {
        background: var(--el-fill-color-light);
        padding: 2px 6px;
        border-radius: 4px;
        color: var(--el-color-primary);
        font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
        font-size: 12px;
      }
    }
  }
}
</style>
