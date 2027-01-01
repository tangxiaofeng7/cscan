<template>
  <div class="cron-task-page">
    <!-- 操作栏 -->
    <PageHeading :title="$t('cronTask.title')">
      <el-button v-if="!blocked && user.canAccess(taskCreationPaths.plan)" type="primary" :disabled="readOnly" @click="goCreate">
        <el-icon><Plus /></el-icon>{{ $t('cronTask.newCronTask') }}
      </el-button>
    </PageHeading>

    <!-- 数据表格 -->
    <el-card class="table-card" :style="{ '--select-label': JSON.stringify($t('cronTask.selectAll')) }">
      <div v-if="!blocked && (snapshot || issue)" class="table-toolbar">
        <el-button v-if="canDelete && selectedRows.length" type="danger" plain
          :disabled="readOnly"
          @click="handleBatchDelete"
        >
          <el-icon><Delete /></el-icon>{{ $t('common.batchDelete') }} {{ selectedRows.length > 0 ? `(${selectedRows.length})` : '' }}
        </el-button>
        <time v-if="snapshot && !issue" class="last-read" :datetime="snapshot.time.toISOString()">
          {{ $t('task.lastRead', { time: snapshot.time.toLocaleString(locale, { hour12: false }) }) }}
        </time>
        <el-button v-if="issue" :loading="loading" @click="loadData">{{ labels.retry }}</el-button>
      </div>
      <el-alert v-if="issue" class="read-alert" show-icon :closable="false"
        :type="snapshot ? 'warning' : 'error'" :title="issueText" />
      <p v-if="snapshot" class="plan-notice">{{ $t('cronTask.planNotice') }}</p>
      <el-skeleton v-if="loading && !snapshot" :rows="5" animated />
      <el-table
        v-if="snapshot && (!issue || tableData.length)"
        ref="table"
        :data="tableData"
        v-loading="loading"
        @selection-change="handleCronSelectionChange"
      >
        <template #empty><el-empty v-if="!loading && !issue" :image-size="76" :description="$t('common.noData')" /></template>
        <el-table-column v-if="canDelete" type="selection" :selectable="canDeleteRow" width="42" class-name="plan-check" />
        <el-table-column prop="name" :label="$t('cronTask.cronTaskName')" min-width="184" class-name="plan-name">
          <template #default="{ row }">
            <strong class="plan-title">{{ row.restricted ? t('task.restrictedRecord') : row.name || '—' }}</strong>
            <div v-if="!row.restricted" class="plan-source">
              <el-tag v-if="row.targetMode === 'asset' || (row.assetIds && row.assetIds.length)" type="success" size="small">{{ $t('cronTask.targetSourceAsset') }}</el-tag>
              <el-tag v-else-if="row.taskType === 'space_engine' || row.targetMode === 'space_engine'" type="warning" size="small">{{ $t('cronTask.targetSourceSpaceEngine') }}</el-tag>
              <el-tag v-else type="info" size="small">{{ $t(row.targetMode === 'manual' ? 'cronTask.targetSourceManual' : 'task.unknown') }}</el-tag>
              <span v-if="row.targetMode === 'asset' || (row.assetIds && row.assetIds.length)">
                {{ $t('cronTask.selectedAssets', { count: (row.assetIds && row.assetIds.length) || 0 }) }}
              </span>
              <span v-else>{{ truncateTarget(row.target) }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('cronTask.planStatus')" width="126" class-name="plan-status">
          <template #default="{ row }">
            <span class="compact-label">{{ $t('cronTask.planStatus') }}</span>
            <div v-if="row.status === 'enable' || row.status === 'disable'" class="plan-switch">
              <el-switch
                :model-value="row.status"
                :loading="toggling.has(row.id)"
                :aria-label="[$t('cronTask.planStatus'), row.name].join(' · ')"
                :disabled="readOnly"
                active-value="enable"
                inactive-value="disable"
                @change="status => changePlanStatus(row, status, toggleCronTask)"
              />
              <span>{{ statusFeedback.has(row.id) ? t('feedback.saved') : t(row.status === 'enable' ? 'cronTask.planEnabled' : 'cronTask.disabled') }}</span>
            </div>
            <span v-else>{{ $t('task.unknown') }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('cronTask.scheduleType')" width="150" class-name="plan-rule">
          <template #default="{ row }">
            <span class="compact-label">{{ $t('cronTask.scheduleType') }}</span>
            <div v-if="row.scheduleType === 'cron'" class="plan-cadence">
              <el-tag type="primary" size="small">{{ $t('cronTask.cronExec').split(' ')[0] }}</el-tag>
              <el-tooltip :content="getCronDescription(row.cronSpec)" placement="top">
                <code class="cron-code">{{ row.cronSpec }}</code>
              </el-tooltip>
            </div>
            <div v-else-if="row.scheduleType === 'once'" class="plan-cadence">
              <el-tag type="warning" size="small">{{ $t('cronTask.onceExec').split(' ')[0] }}</el-tag>
              <span class="schedule-time">{{ row.scheduleTime }}</span>
            </div>
            <span v-else>{{ $t('task.unknown') }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('cronTask.planTiming')" width="245" class-name="plan-timing">
          <template #default="{ row }">
            <dl class="plan-times">
              <div>
                <dt>{{ $t('cronTask.lastRunTime') }}</dt>
                <dd>{{ row.lastRunTime || '—' }}</dd>
              </div>
              <div>
                <dt>{{ $t('cronTask.nextRunTime') }}</dt>
                <dd>{{ row.status === 'enable' && row.nextRunTime ? row.nextRunTime : '—' }}</dd>
              </div>
              <div>
                <dt>{{ $t('cronTask.temporaryCount') }}</dt>
                <dd>{{ row.runCount ?? '—' }}</dd>
              </div>
            </dl>
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation')" width="152" class-name="plan-actions">
          <template #default="{ row }">
            <el-button type="success" link size="small" :disabled="readOnly" @click="handleRunNow(row)">
              <el-icon><VideoPlay /></el-icon>{{ $t('cronTask.runNow') }}
            </el-button>
            <el-button v-if="user.canAccess('/cron-task/edit/:id')" type="primary" link size="small" :disabled="readOnly || row.restricted" @click="goEdit(row)">
              <el-icon><Edit /></el-icon>{{ $t('common.edit') }}
            </el-button>
            <el-button v-if="canDelete" type="danger" link size="small" :disabled="!canDeleteRow(row)" @click="handleDelete(row)">
              <el-icon><Delete /></el-icon>{{ $t('common.delete') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <p v-if="snapshot && tableData.length" class="counter-note">{{ $t('cronTask.temporaryCountHint') }}</p>
      <el-pagination
        v-if="snapshot && pagination.total"
        v-model:current-page="pagination.page"
        v-model:page-size="pagination.pageSize"
        :total="pagination.total"
        :page-sizes="[20, 50, 100]"
        :pager-count="5"
        layout="total, sizes, prev, pager, next"
        class="pagination"
      />
    </el-card>
  </div>
</template>

<script setup>
import PageHeading from '@/components/common/PageHeading.vue'
import { usePlanRecords } from '@/composables/usePlanRecords'
import { successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useUserStore } from '@/stores/user'
import { taskCreationPaths } from '@/config/taskNavigation'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { Plus, Edit, Delete, VideoPlay } from '@element-plus/icons-vue'
import { 
  getCronTaskList, 
  toggleCronTask, 
  runCronTaskNow
} from '@/api/crontask'

const router = useRouter()
const user = useUserStore()
const { t, locale } = useI18n()
const { statusFeedback, toggling, changePlanStatus, loading, table, tableData, selectedRows, snapshot, issue, issueText, labels, blocked, readOnly,
  pagination, loadData, canUseRow, canDelete, canDeleteRow, handleCronSelectionChange, handleDelete, handleBatchDelete } =
  usePlanRecords('/cron-task', 'scan', getCronTaskList)

usePageRefresh(loadData)

// 立即执行
async function handleRunNow(row) {
  if (!canUseRow(row)) return
  try {
    await ElMessageBox.confirm(t('cronTask.confirmRunNow'), t('common.tip'), { type: 'warning' })
    if (!canUseRow(row)) return
    const res = await runCronTaskNow({ id: row.id })
    if (successfulResponse(res)) {
      feedback.info(t('cronTask.requestSubmitted'))
      loadData()
    } else {
      feedback.error(t('cronTask.runFailed'))
    }
  } catch {}
}

// 跳转到新建页
function goCreate() {
  if (readOnly.value || !user.canAccess(taskCreationPaths.plan)) return
  router.push(taskCreationPaths.plan)
}

// 跳转到编辑页
function goEdit(row) {
  if (!canUseRow(row) || row.restricted || !user.canAccess('/cron-task/edit/:id')) return
  router.push(`/cron-task/edit/${row.id}`)
}

// 获取Cron表达式的中文描述（简单映射）
function getCronDescription(cronSpec) {
  if (!cronSpec) return ''
  const presets = [
    { label: t('cronTask.everyHour'), value: '0 0 * * * *' },
    { label: t('cronTask.everyDay2am'), value: '0 0 2 * * *' },
    { label: t('cronTask.everyMonday'), value: '0 0 3 * * 1' },
    { label: t('cronTask.every6hours'), value: '0 0 */6 * * *' }
  ]
  const preset = presets.find(p => p.value === cronSpec)
  if (preset) return preset.label
  return t('cronTask.customCron')
}

// 截取目标显示
function truncateTarget(target, maxLen = 40) {
  if (!target) return ''
  const firstLine = target.split('\n')[0]
  if (firstLine.length > maxLen) {
    return firstLine.substring(0, maxLen) + '...'
  }
  return firstLine
}

</script>

<style lang="scss" scoped>

.table-card {
  container: plan-list / inline-size;
  overflow-wrap: anywhere;
}

.read-alert {
  margin-bottom: var(--ui-gap);
}

.table-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: var(--ui-gap);
}


.table-toolbar .el-button {
  margin-left: 0;
}

.last-read,
.plan-notice,
.counter-note,
.plan-source,
.compact-label {
  font-size: 13px;
  line-height: 1.55;
  color: var(--el-text-color-regular);
}

.plan-notice { margin: 0 0 12px; }
.counter-note { margin: 12px 0 0; }
.last-read { margin-inline-start: auto; font-variant-numeric: tabular-nums; }
.compact-label { display: none; }

.plan-title {
  display: block;
  font-size: 14px;
  line-height: 1.5;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.plan-switch,
.plan-cadence,
.plan-source,
:deep(.plan-actions .cell) {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 8px;
}

.plan-switch,
.plan-cadence { font-size: 13px; }
.plan-source { margin-top: 6px; }
.plan-source :deep(.el-tag) {
  max-width: 100%;
  height: auto;
  white-space: normal;
  padding-block: 3px;
  line-height: 1.4;
}

:deep(.el-table .cell) {
  word-break: normal;
  overflow-wrap: anywhere;
}

:deep(.plan-actions .el-button) {
  margin-left: 0;
  padding: 0;
  min-height: 28px;
  font-size: 13px;
}

.plan-times {
  margin: 0;
  font-size: 13px;
  line-height: 1.7;
  font-variant-numeric: tabular-nums;

  > div {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 2px 8px;
    flex-wrap: wrap;
  }
  dt { color: var(--el-text-color-regular); }
  dd { margin: 0; color: var(--el-text-color-primary); }
}

.pagination {
  margin-top: var(--ui-gap);
  justify-content: flex-end;
}

.cron-code {
  background: var(--el-fill-color-light);
  padding: 2px 6px;
  border-radius: 4px;
  font-family: monospace;
  font-size: 12px;
}

.schedule-time {
  font-size: 12px;
  color: var(--el-text-color-regular);
}

// 复用表格行和选择框，缩放时保持同一份数据和键盘焦点。
@container plan-list (max-width: 938px) {
  :deep(.el-table .el-scrollbar__view),
  :deep(.el-table__body),
  :deep(.el-table__header),
  :deep(.el-table__empty-block) { width: 100% !important; }
  :deep(.el-table colgroup), :deep(.el-table__header th:not(.plan-check)) { display: none; }
  :deep(.el-table__header .plan-check .cell) {
    display: flex;
    align-items: center;
    gap: 8px;
    &::after { content: var(--select-label); }
  }
  :deep(.el-table__body), :deep(.el-table__body tbody) { display: block; }
  :deep(.el-table__row) {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 10px;
    align-items: baseline;
    padding: 14px 10px;
    border-bottom: 1px solid var(--ui-border);
  }
  :deep(.el-table .el-table__row td.el-table__cell) {
    display: block;
    grid-column: 1 / -1;
    border: none;
    min-width: 0;
    padding: 0;
    .cell { padding: 0; }
    &.plan-check { grid-column: 1; }
    &.plan-name { grid-column: 2; }
  }
  .compact-label { display: inline; }
  :deep(.plan-status .cell), :deep(.plan-rule .cell) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 4px 12px;
    flex-wrap: wrap;
  }
  :deep(.plan-actions .cell) { gap: 6px 16px; }
}

@container plan-list (min-width: 640px) and (max-width: 938px) {
  :deep(.el-table__row) {
    grid-template-columns: auto minmax(0, 1fr) 240px;
    column-gap: 18px;
    align-items: center;
  }
  :deep(.el-table .el-table__row td.el-table__cell) {
    &.plan-check { grid-area: 1 / 1; }
    &.plan-name { grid-area: 1 / 2; }
    &.plan-status { grid-area: 1 / 3; }
    &.plan-rule { grid-area: 2 / 2; }
    &.plan-timing { grid-area: 2 / 3; }
    &.plan-actions { grid-area: 3 / 2 / 4 / 4; }
  }
}

@container plan-list (max-width: 560px) {
  .last-read { margin-left: 0; flex-basis: 100%; order: 1; }
  .pagination { justify-content: center; }
}
</style>
