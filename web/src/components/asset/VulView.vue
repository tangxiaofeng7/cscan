<template>
  <div class="vul-view">
    <!-- T4.3 快速筛选 -->
    <div class="vul-filter-tabs">
      <el-radio-group v-model="activeFilter" size="default" @change="onFilterChange">
        <el-radio-button value="all">{{ t('vul.filterAll') }}</el-radio-button>
        <el-radio-button value="new">{{ t('vul.filterNew') }}</el-radio-button>
        <el-radio-button value="critical">{{ t('vul.critical') }}</el-radio-button>
        <el-radio-button value="high">{{ t('vul.high') }}</el-radio-button>
        <el-radio-button value="medium">{{ t('vul.medium') }}</el-radio-button>
        <el-radio-button value="openHigh">{{ t('dashboard.criticalRisks') }} · {{ t('vul.statusOpen') }}</el-radio-button>
        <el-radio-button value="open">{{ t('vul.statusOpen') }}</el-radio-button>
        <el-radio-button value="fixed">{{ t('vul.filterFixed') }}</el-radio-button>
        <el-radio-button value="marked_fixed">{{ t('vul.statusMarkedFixed') }}</el-radio-button>
        <el-radio-button value="pending">{{ t('vul.pending') }}</el-radio-button>
        <el-radio-button value="ignored">{{ t('vul.statusIgnored') }}</el-radio-button>
        <el-radio-button v-for="state in decisions" :key="state" :value="state">{{ t('vul.' + state) }}</el-radio-button>
      </el-radio-group>
    </div>

    <ProTable
      ref="proTableRef"
      api="/vul/list"
      global-clear-api="/vul/clear/review"
      :record-label="$t('asset.attackSurface.tabs.vuln')"
      statApi="/vul/stat"
      batchDeleteApi="/vul/batchDelete"
      :record-busy="recordBusy"
      batchDeleteConfirm="vul.confirmBatchDelete"
      rowKey="id"
      :columns="vulColumns"
      :searchItems="vulSearchItems"
      :statLabels="statLabels"
      :extraParams="mergedExtraParams"
      :format-export-filter="formatExportFilter"
      :applied-filters="appliedFilters"
      @filters-applied="emit('filters-applied', $event)"
      :sync-url="props.syncUrl"
      selection
      :searchPlaceholder="$t('vul.targetPlaceholder')"
      :searchKeys="['authority', 'url', 'pocFile', 'vulName']"
      @data-changed="$emit('data-changed')"
    >
      <!-- 自定义导出（5种命令） -->
      <template #toolbar-left>
        <el-dropdown :disabled="!proTableRef?.queryReady" @command="handleExport">
          <el-button type="success" size="default" :disabled="!proTableRef?.queryReady">
            {{ $t('common.export') }}<el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="selected-target" :disabled="selectedRows.length === 0">{{ $t('vul.exportSelectedTargets', { count: selectedRows.length }) }}</el-dropdown-item>
              <el-dropdown-item command="selected-url" :disabled="selectedRows.length === 0">{{ $t('vul.exportSelectedUrls', { count: selectedRows.length }) }}</el-dropdown-item>
              <el-dropdown-item divided command="all-target">{{ $t('vul.exportAllTargets') }}</el-dropdown-item>
              <el-dropdown-item command="all-url">{{ $t('vul.exportAllUrls') }}</el-dropdown-item>
              <el-dropdown-item command="csv">{{ $t('common.exportCsv') }}</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </template>

      <!-- 漏洞名称（含新发现标记） -->
      <template #vulName="{ row }">
        <div class="vul-name-cell">
          <el-tag v-if="isNewlyFound(row)" type="danger" size="small" effect="dark" round class="new-vul-tag">
            {{ t('vul.filterNew') }}
          </el-tag>
          <span class="vul-name-text">{{ row.vulName }}</span>
        </div>
      </template>

      <!-- 严重程度 -->
      <template #severity="{ row }">
        <el-tag :type="getSeverityType(row.severity)" size="small">{{ getSeverityLabel(row.severity) }}</el-tag>
      </template>

      <!-- 生命周期状态（T1.3） -->
      <template #status="{ row }">
        <el-tag :type="getStatusType(row)" size="small">{{ displayedStatus(row) }}</el-tag>
        <div v-if="row.disposition?.reviewDate" class="review-date">
          {{ row.status === 'open' ? t('vul.dueForReview') : row.disposition.reviewDate }}
        </div>
      </template>

      <template #reverifyAt="{ row }">
        {{ row.reverifyAt || row.lastVerifiedAt || '-' }}
      </template>

      <!-- 复验状态（单条复验闭环） -->
      <template #reverifyStatus="{ row }">
        <ReverifyTag :result="reverifyResult(row)" />
      </template>

      <!-- POC标签 -->
      <template #tags="{ row }">
        <template v-if="row.tags && row.tags.length">
          <el-tag v-for="tag in row.tags.slice(0, 3)" :key="tag" size="small" class="tag-item">{{ tag }}</el-tag>
          <el-tag v-if="row.tags.length > 3" size="small" type="info">+{{ row.tags.length - 3 }}</el-tag>
        </template>
      </template>

      <!-- 操作：核心按钮 + 更多下拉 -->
      <template #operation="{ row }">
        <div class="operation-cell">
          <el-button type="primary" link size="small" @click="showDetail(row)">{{ $t('common.detail') }}</el-button>
          <el-button type="success" link size="small" :loading="savingStatus.has(row.id)" :disabled="statusBlocked" @click="handleMarkFixed(row)" v-if="canManage && row.status !== 'fixed'">{{ $t('vul.markFixed') }}</el-button>
          <el-button type="info" link size="small" :loading="savingStatus.has(row.id)" :disabled="statusBlocked" @click="handleReopen(row)" v-if="canManage && row.status && row.status !== 'open'">{{ $t('vul.reopen') }}</el-button>
          <el-dropdown trigger="click" @command="(cmd) => handleOperation(cmd, row)">
            <el-button link size="small" type="primary">
              {{ $t('common.more') }}<el-icon class="el-icon--right"><ArrowDown /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-for="state in canManage ? decisions : []" :key="state" :command="state" :disabled="actionBlocked">
                  {{ t('vul.' + state) }}
                </el-dropdown-item>
                <el-dropdown-item command="reverify" :disabled="reverifyBlocked(row)">
                  <el-icon><RefreshRight /></el-icon>{{ $t('vul.reverify') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="canManage" command="delete" divided :disabled="actionBlocked">
                  <span class="dropdown-danger"><el-icon><Delete /></el-icon>{{ $t('common.delete') }}</span>
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </template>
    </ProTable>
    <RiskDecisionDialog ref="decisionDialog" @changed="afterDecision" />

    <!-- 详情侧边栏 -->
    <AppDrawer v-model="detailVisible" :title="$t('vul.vulDetail')" size="max(560px, 50vw)" read-only>
      <el-alert v-if="detailFailed" type="warning" :closable="false" :title="label('riskDetailError')">
        <el-button link @click="showDetail(currentVul)">{{ t('asset.attackSurface.retry') }}</el-button>
      </el-alert>
      <RecordDescriptions>
        <el-descriptions-item :label="$t('vul.vulName')" :span="2">{{ currentVul.vulName }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.severity')">
          <el-tag :type="getSeverityType(currentVul.severity)">{{ getSeverityLabel(currentVul.severity) }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('vul.target')">{{ currentVul.authority }}</el-descriptions-item>
        <el-descriptions-item label="URL" :span="2">{{ currentVul.url }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.pocFile')" :span="2">{{ currentVul.pocFile }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.tags')" :span="2" v-if="currentVul.tags && currentVul.tags.length">
          <el-tag v-for="tag in currentVul.tags" :key="tag" size="small" class="tag-item">{{ tag }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('vul.discoveryTime')">{{ currentVul.createTime }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.updateTime')">{{ currentVul.updateTime }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.status')">
          <el-tag :type="getStatusType(currentVul)" size="small">{{ displayedStatus(currentVul) }}</el-tag>
        </el-descriptions-item>
        <template v-if="currentVul.disposition">
          <el-descriptions-item v-for="field in decisionFields" :key="field.key" :label="t('vul.' + field.label)">
            {{ currentVul.disposition[field.key] }}
          </el-descriptions-item>
        </template>
        <el-descriptions-item :label="$t('vul.fixedAt')" v-if="currentVul.fixedAt">{{ currentVul.fixedAt }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.fixConfirmSource')" v-if="currentVul.fixConfirmSource">{{ currentVul.fixConfirmSource }}</el-descriptions-item>
        <el-descriptions-item v-if="!detailFailed && typeof currentVul.remediation === 'string' && currentVul.remediation.trim()"
          :label="t('vul.remediation')" :span="2">
          <span class="remediation">{{ currentVul.remediation }}</span>
        </el-descriptions-item>
        <!-- 复验信息（单条复验闭环） -->
        <el-descriptions-item :label="$t('vul.reverifyStatus')">
          <ReverifyTag :result="reverifyResult(currentVul)" />
        </el-descriptions-item>
        <el-descriptions-item :label="$t('vul.reverifyAt')" v-if="currentVul.reverifyAt">{{ currentVul.reverifyAt }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.reverifyBy')" v-if="currentVul.reverifyBy">{{ currentVul.reverifyBy }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.reverifyMessage')" :span="2" v-if="currentVul.reverifyMessage">{{ currentVul.reverifyMessage }}</el-descriptions-item>
        <el-descriptions-item :label="$t('vul.verifyResult')" :span="2">
          <pre class="result-pre">{{ currentVul.result }}</pre>
        </el-descriptions-item>
      </RecordDescriptions>
      <!-- JSFinder 专属：匹配规则与风险内容 -->
      <template v-if="currentVul.source === 'jsfinder' && (currentVul.matcherName || (currentVul.extractedResults && currentVul.extractedResults.length))">
        <el-divider content-position="left">{{ $t('jsfinder.matchRuleAndRisk') }}</el-divider>
        <RecordDescriptions :columns="1">
          <el-descriptions-item :label="$t('jsfinder.matcherName')" v-if="currentVul.matcherName">
            <div class="matcher-detail">
              <div class="matcher-name">
                <el-tag type="primary" size="small" effect="dark">{{ currentVul.matcherName }}</el-tag>
              </div>
              <div v-if="getMatcherDetail(currentVul.matcherName)" class="matcher-description">
                <code class="matcher-regex">{{ getMatcherDetail(currentVul.matcherName) }}</code>
              </div>
            </div>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('jsfinder.extractedResults')" v-if="currentVul.extractedResults && currentVul.extractedResults.length">
            <div style="display:flex;flex-wrap:wrap;gap:6px">
              <mark v-for="(r, idx) in currentVul.extractedResults" :key="idx" class="highlight-inline">{{ r }}</mark>
            </div>
          </el-descriptions-item>
        </RecordDescriptions>
      </template>
      <!-- JSFinder 专属：风险标签 -->
      <template v-if="currentVul.source === 'jsfinder' && currentVul.tags && currentVul.tags.length">
        <el-divider content-position="left">{{ $t('jsfinder.riskTags') }}</el-divider>
        <div style="display:flex;flex-wrap:wrap;gap:8px">
          <el-tag v-for="tag in currentVul.tags.filter(t => t !== 'jsfinder')" :key="tag" :type="getJsfinderTagType(tag)" size="default">{{ getJsfinderTagLabel(tag) }}</el-tag>
        </div>
      </template>
      <!-- 证据区块（通用 + JSFinder 证据） -->
      <template v-if="currentVul.evidence || (currentVul.source === 'jsfinder' && (currentVul.matcherName || (currentVul.extractedResults && currentVul.extractedResults.length)))">
        <el-divider content-position="left">{{ $t('vul.evidence') }}</el-divider>
        <el-alert v-if="!detailFailed && currentVul.evidence?.responseTruncated === true"
          type="warning" show-icon :closable="false" :title="t('vul.responseTruncated')" />
        <RecordDescriptions :columns="1">
          <el-descriptions-item :label="$t('vul.requestContent')" v-if="currentVul.evidence?.request">
            <pre class="result-pre">{{ currentVul.evidence.request }}</pre>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('vul.responseContent')" v-if="currentVul.evidence?.response">
            <pre class="result-pre" v-html="DOMPurify.sanitize(highlightExtracted(currentVul.evidence.response, currentVul.source === 'jsfinder' ? currentVul.extractedResults : null))"></pre>
          </el-descriptions-item>
        </RecordDescriptions>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { ref, computed, reactive, watch, onBeforeUnmount } from 'vue'
import DOMPurify from 'dompurify'
import { useI18n } from 'vue-i18n'
import RecordDescriptions from './RecordDescriptions.vue'
import ReverifyTag from './ReverifyTag.vue'
import { useInventoryText } from '@/i18n/review-inventory'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { ArrowDown, RefreshRight, Delete } from '@element-plus/icons-vue'
import RiskDecisionDialog from './RiskDecisionDialog.vue'
import { decisionStatuses as decisions, riskFilters, statuses, reverifyLabels, reverifyOptions } from './riskFilters'
import request from '@/api/request'
import { useRiskDisposition } from './riskDisposition'
import { reverifyVul } from '@/api/vul'
import { getWorkerList } from '@/api/task'
import ProTable from '@/components/common/ProTable.vue'
import { csvErrorMessage, csvRecords, csvList, downloadInventoryCsv } from './inventoryCsv'

const { t } = useI18n()
const label = useInventoryText()
const emit = defineEmits(['data-changed', 'status-change', 'filters-applied'])

// 允许父页面（如敏感信息/敏感目录页）注入固定过滤参数：
// { isRisk: true, riskSource: 'auto:info-leak', keywordAny: [...] }
const props = defineProps({
  initialStatus: { type: String, default: '' },
  appliedFilters: Object,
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
const detailVisible = ref(false)
const currentVul = ref({})
const detailFailed = ref(false)
let detailSequence = 0
watch(detailVisible, open => {
  if (!open) ++detailSequence
}, { flush: 'sync' })

// 单条复验：记录正在复验中的漏洞 id（用于列表与详情的状态展示）
const reverifyingMap = reactive(Object.create(null))
const reverifyTimers = new Map()
const confirming = reactive(new Set())
const stoppedChecks = reactive(new Map())
let disposed = false

function awaitingReverify(row) {
  return row.reverifyStatus === 'reverifying' || !!reverifyingMap[row.id] || stoppedChecks.has(row.id)
}

function reverifyBlocked(row) {
  return disposed || !row.id || awaitingReverify(row) || confirming.has(row.id)
}

function reverifyFinished(row) {
  return row?.reverifyStatus === 'done' || row?.reverifyStatus === 'failed'
}

// 只在重新读取列表或详情后同步，避免把提交前的旧结论当成本次结果。
function syncReverify(row) {
  const id = row.id
  if (row.reverifyStatus === 'reverifying') {
    stoppedChecks.delete(id)
    startReverifyPoll(row)
  } else if (reverifyFinished(row) && awaitingReverify(row)) {
    stoppedChecks.delete(id)
    stopReverifyPoll(id)
    return true
  }
  return false
}

watch(() => proTableRef.value?.tableData, rows => {
  for (const row of rows ?? []) {
    if (syncReverify(row) && detailVisible.value && currentVul.value.id === row.id) showDetail(row)
  }
})

// T4.3: 快速筛选状态
const decisionDialog = ref()
const decisionFields = computed(() => [
  { key: 'owner', label: 'decisionOwner' }, { key: 'remark', label: 'decisionReason' },
  { key: 'approvalRef', label: 'approvalRef' }, { key: 'reviewDate', label: 'reviewDate' }
].filter(field => currentVul.value?.disposition?.[field.key]))
const activeFilter = ref(riskFilters.includes(props.initialStatus) ? props.initialStatus : 'all')
watch(() => props.initialStatus, value => {
  activeFilter.value = riskFilters.includes(value) ? value : 'all'
})
// 新发现窗口（天），与 dashboard/changes 默认窗口一致
const NEW_WINDOW_DAYS = 7

// T4.3: 筛选 tab → 下发参数（与工作台风险变化卡片口径一致）
const filterParams = computed(() => {
  switch (activeFilter.value) {
    case 'new':
      return { isNew: true }
    case 'critical':
      return { severity: 'critical' }
    case 'high':
      return { severity: 'high' }
    case 'medium':
      return { severity: 'medium' }
    case 'openHigh':
      return { status: 'open', criticalOrHigh: true }
    case 'pending':
      return { verifyPending: true }
    default:
      return statuses.includes(activeFilter.value) ? { status: activeFilter.value } : {}
  }
})

// T4.3: 合并父级固定过滤 + 快速筛选 + 默认严重度排序（不破坏敏感信息页既有过滤）
const mergedExtraParams = computed(() => ({
  ...filterParams.value,
  sort: 'severity',
  ...props.extraParams
}))

function onFilterChange() {
  // 清除与快速筛选冲突的高级选项，由 ProTable 在收到新参数后从第一页加载。
  const form = proTableRef.value?.searchForm
  if (form && filterParams.value.status) delete form.status
  if (form && (filterParams.value.severity || filterParams.value.criticalOrHigh)) delete form.severity
  if (form && !reverifyOptions(activeFilter.value).includes(form.reverifyStatus)) delete form.reverifyStatus
  // 快捷切换同时查询当前面板，刷新链接必须记录同一份条件。
  emit('status-change', activeFilter.value === 'all' ? '' : activeFilter.value, form && { ...form })
}

// T4.3: 判断某行是否为"新发现"（first_seen_time 在窗口内，与 riskNewInWindow 口径一致）
function isNewlyFound(row) {
  if (!row || !row.firstSeenTime) return false
  const t = new Date(String(row.firstSeenTime).replace(' ', 'T'))
  if (isNaN(t.getTime())) return false
  const cutoff = Date.now() - NEW_WINDOW_DAYS * 24 * 3600 * 1000
  return t.getTime() >= cutoff
}

const selectedRows = computed(() => proTableRef.value?.selectedRows || [])

const statLabels = computed(() => ({
  total: t('vul.totalVuls'),
  critical: t('vul.critical'),
  high: t('vul.high'),
  medium: t('vul.medium'),
  low: t('vul.low'),
  info: t('vul.info'),
  unknown: t('vul.unknown'),
  open: t('vul.statusOpen'),
  fixed: t('vul.statusFixed'),
  markedFixed: t('vul.statusMarkedFixed'),
  ignored: t('vul.statusIgnored'),
  accepted: t('vul.accepted'), deferred: t('vul.deferred'), falsePositive: t('vul.false_positive')
}))

const vulColumns = computed(() => [
  { label: t('vul.vulName'), prop: 'vulName', slot: 'vulName', minWidth: 220, showOverflowTooltip: false },
  { label: t('vul.severity'), prop: 'severity', slot: 'severity', width: 90 },
  { label: t('vul.status'), prop: 'status', slot: 'status', width: 165 },
  { label: t('vul.firstSeen'), prop: 'firstSeenTime', width: 160, showOverflowTooltip: false },
  { label: t('vul.target'), prop: 'authority', minWidth: 150 },
  { label: 'URL', prop: 'url', minWidth: 250, showOverflowTooltip: false },
  { label: t('vul.discoveryTime'), prop: 'createTime', width: 160, showOverflowTooltip: false },
  { label: t('vul.lastVerifiedAt'), prop: 'lastVerifiedAt', slot: 'reverifyAt', width: 160, showOverflowTooltip: false },
  { label: t('vul.reverifyStatus'), prop: 'reverifyStatus', slot: 'reverifyStatus', width: 150 },
  { label: t('common.updateTime'), prop: 'updateTime', width: 160, showOverflowTooltip: false },
  { label: t('common.operation'), slot: 'operation', width: 210, fixed: 'right' }
])

const vulSearchItems = computed(() => [
  { label: t('vul.target'), prop: 'authority', type: 'input', placeholder: t('vul.targetPlaceholder') },
  {
    label: t('vul.severity'),
    prop: 'severity',
    type: 'select',
    options: [
      { label: t('vul.critical'), value: 'critical' },
      { label: t('vul.high'), value: 'high' },
      { label: t('vul.medium'), value: 'medium' },
      { label: t('vul.low'), value: 'low' },
      { label: t('vul.info'), value: 'info' },
      { label: t('vul.unknown'), value: 'unknown' }
    ]
  },
  {
    label: t('vul.status'),
    prop: 'status',
    type: 'select',
    options: statuses.map(value => ({ label: getStatusLabel(value), value }))
  },
  {
    label: t('vul.reverifyStatus'),
    prop: 'reverifyStatus',
    type: 'select',
    options: reverifyOptions(activeFilter.value).map(value => ({ label: reverifyLabel(value), value }))
  }
].filter(item => !(item.prop in filterParams.value) && !(item.prop === 'severity' && filterParams.value.criticalOrHigh)))

function getSeverityType(severity) {
  const map = { critical: 'danger', high: 'danger', medium: 'warning', low: 'info', info: 'info', unknown: 'info' }
  return map[severity] || 'info'
}

function getSeverityLabel(severity) {
  const map = {
    critical: t('vul.critical'),
    high: t('vul.high'),
    medium: t('vul.medium'),
    low: t('vul.low'),
    info: t('vul.info'),
    unknown: t('vul.unknown')
  }
  return map[severity] || severity
}

// T1.3：生命周期状态展示
function markedFixed(row) {
  return row.status === 'fixed' && (row.verifyPending || awaitingReverify(row) ||
    row.reverifyStatus === 'failed' || (row.reverifyStatus === 'done' && row.reverifyConclusion !== 'fixed'))
}

function displayedStatus(row) {
  return markedFixed(row) ? t('vul.statusMarkedFixed') : getStatusLabel(row.status)
}

function getStatusType(row) {
  if (markedFixed(row)) return 'info'
  const map = { open: 'danger', fixed: 'success', ignored: 'info', false_positive: 'info', deferred: 'warning', accepted: 'warning' }
  return map[row.status] || 'danger' // 缺失 status 视为 open
}

function getStatusLabel(status) {
  if (decisions.includes(status)) return t('vul.' + status)
  const map = {
    open: t('vul.statusOpen'),
    fixed: t('vul.statusFixed'),
    marked_fixed: t('vul.statusMarkedFixed'),
    ignored: t('vul.statusIgnored')
  }
  return map[status] || t('vul.statusOpen') // 缺失 status 视为 open
}

function setDetail(detail) {
  currentVul.value = {
    ...detail,
    matcherName: detail.evidence?.matcherName ?? detail.matcherName,
    extractedResults: detail.evidence?.extractedResults ?? detail.extractedResults,
  }
  detailFailed.value = false
}

async function showDetail(row) {
  const seq = ++detailSequence
  try {
    const res = await request.post('/vul/detail', { id: row.id })
    if (seq !== detailSequence) return
    if (res?.code !== 0 || res.data?.id !== row.id) throw res
    setDetail(res.data)
    if (syncReverify(res.data)) afterDecision()
  } catch (error) {
    if (seq !== detailSequence) return
    if ([401, 403].includes(error?.response?.status || error?.code) || error?.message === 'Unauthorized') {
      currentVul.value = {}
      detailVisible.value = false
      feedback.error(t('asset.attackSurface.dataForbidden'))
      return
    }
    currentVul.value = row
    detailFailed.value = true
  }
  detailVisible.value = true
}

const canManage = computed(() => proTableRef.value?.canDelete === true)
const deleting = ref(false)
const savingStatus = reactive(new Set())
const saveDisposition = useRiskDisposition()
const recordBusy = computed(() => deleting.value || savingStatus.size > 0 || !!decisionDialog.value?.visible)
const statusBlocked = computed(() => !canManage.value || !proTableRef.value?.queryReady ||
  proTableRef.value.bulkBusy || deleting.value || !!decisionDialog.value?.visible)
const actionBlocked = computed(() => statusBlocked.value || savingStatus.size > 0)
let pageVersion = 0
let pendingSaves = 0
let refreshPending
watch(() => proTableRef.value?.queryReady, ready => {
  if (ready) return
  pageVersion++
  deleting.value = false
  savingStatus.clear()
  pendingSaves = 0
  refreshPending = null
}, { flush: 'sync' })

function captureRisk(row) {
  const record = proTableRef.value.captureRecord(row)
  const version = pageVersion
  const status = row?.status
  return { ...record, version, current: () => version === pageVersion && record.current() && row.status === status }
}

async function handleDelete(row) {
  if (actionBlocked.value) return
  const { id, authorized, current, version } = captureRisk(row)
  if (!current()) return
  deleting.value = true
  try {
    const confirmed = await ElMessageBox.confirm(t('vul.confirmDeleteVul'), t('common.tip'),
      { type: 'warning', autofocus: false }).then(() => true, () => false)
    if (!confirmed || !authorized()) return
    if (!current() || proTableRef.value.bulkBusy) return feedback.warning(t('common.selectionChanged'))
    const response = await request.post('/vul/delete', { id }, { silentError: true })
    if (!current()) return
    const res = response?.code === 0 && response.data !== undefined ? response.data : response
    if (res?.code === 0 && res.deletedCount === 1 && res.requestedCount === 1) feedback.success(t('common.deleteSuccess'))
    else if (res?.code === 404) feedback.error(t('common.deleteMissing'))
    else if (res?.code === 403) return feedback.error(t('error.forbidden'))
    else if (res?.code === 400) return feedback.error(t('common.deleteFailed'))
    else feedback.warning(t('common.deleteUnconfirmed'))
  } catch (error) {
    if (!current() || error?.sessionExpiredHandled) return
    if (error?.response?.status === 403) return feedback.error(t('error.forbidden'))
    feedback.warning(t('common.deleteUnconfirmed'))
  } finally {
    if (version === pageVersion) deleting.value = false
  }
  if (current()) await afterDecision()
}

// T1.3：漏洞生命周期状态变更（open / fixed / ignored）
async function handleMarkFixed(row) {
  await changeVulStatus(row, 'fixed')
}

function afterDecision() {
  const refresh = proTableRef.value?.loadData()
  emit('data-changed')
  return refresh
}

async function handleReopen(row) {
  await changeVulStatus(row, 'open')
}

function handleOperation(cmd, row) {
  if (decisions.includes(cmd)) {
    if (actionBlocked.value) return
    return decisionDialog.value.open(row, cmd, captureRisk(row))
  }
  const actions = {
    reverify: handleReverify,
    delete: handleDelete
  }
  actions[cmd]?.(row)
}

async function changeVulStatus(row, status) {
  if (statusBlocked.value || savingStatus.has(row?.id)) return
  const record = captureRisk(row)
  if (!record.current()) return
  savingStatus.add(record.id)
  pendingSaves++
  try {
    if (await saveDisposition(record, { status }) && record.current()) refreshPending = record.current
  } finally {
    // 不同记录可以同时保存，等本页最后一条结束再统一刷新。
    if (record.version === pageVersion && --pendingSaves === 0) {
      savingStatus.clear()
      const refresh = refreshPending
      refreshPending = null
      if (refresh?.()) await afterDecision()
    }
  }
}

async function handleReverify(row) {
  if (reverifyBlocked(row)) return
  const id = row.id
  confirming.add(id)
  const cancelled = () => disposed || row.id !== id || awaitingReverify(row)
  try {
    await confirmReverify(row, cancelled)
  } finally {
    confirming.delete(id)
  }
}

async function confirmReverify(row, cancelled) {
  try {
    await ElMessageBox.confirm(t('vul.confirmReverify'), t('vul.reverify'), { type: 'warning' })
  } catch (e) {
    return // 用户取消
  }
  if (cancelled()) return

  // 检查是否有在线 Worker
  try {
    const workerRes = await getWorkerList()
    const workerData = workerRes.data || workerRes
    const onlineWorkers = (workerData.list || []).filter(w => w.status === 'running')
    if (onlineWorkers.length === 0) {
      feedback.warning(t('vul.noWorkerOnline'))
      return
    }
  } catch (e) {
    feedback.warning(t('vul.noWorkerOnline'))
    return
  }

  try {
    if (cancelled()) return
    const res = await reverifyVul({ ids: [row.id] })
    if (cancelled()) return
    if (res.code !== 0) {
      feedback.error(res.msg || t('vul.reverifyFail'))
      return
    }
    feedback.success(t('vul.reverifyStarted'))
    startReverifyPoll(row)
  } catch (e) {
    feedback.error(t('vul.reverifyFail'))
  }
}

// 只限制本页的等待时间。停止读取不代表后台已结束，也不能据此再次提交。
function startReverifyPoll(row) {
  const id = row.id
  if (!id || disposed || reverifyTimers.has(id) || stoppedChecks.has(id)) return
  const wait = { timer: null, deadline: null }
  reverifyTimers.set(id, wait)
  reverifyingMap[id] = true
  wait.deadline = setTimeout(() => {
    if (reverifyTimers.get(id) !== wait) return
    stopReverifyPoll(id)
    stoppedChecks.set(id, 'reverifyTimeout')
    feedback.warning(t('vul.reverifyWaitExpired'))
  }, 60_000)
  const poll = async () => {
    if (reverifyTimers.get(id) !== wait) return
    let data
    try {
      const res = await request.post('/vul/detail', { id })
      if (res.code === 0 && res.data?.id === id) data = res.data
    } catch {
      // 统一处理网络错误和无有效详情的响应。
    }
    if (reverifyTimers.get(id) !== wait) return
    if (data?.reverifyStatus === 'reverifying') {
      wait.timer = setTimeout(poll, 3000)
      return
    }
    stopReverifyPoll(id)
    if (!reverifyFinished(data)) {
      stoppedChecks.set(id, 'reverifyReadError')
      feedback.warning(t('vul.reverifyQueryFailed'))
      return
    }
    if (detailVisible.value && currentVul.value.id === id) {
      setDetail(data)
    }
    const result = reverifyResult(data)
    if (result.type === 'warning') {
      feedback.warning(t('vul.reverifyPending', { reason: result.label }))
    } else {
      const message = data.status
        ? t('vul.reverifyDone', { conclusion: result.label, status: getStatusLabel(data.status) })
        : result.label
      if (result.type === 'danger') feedback.warning(message)
      else feedback.success(message)
    }
    afterDecision()
  }
  wait.timer = setTimeout(poll, 3000)
}

function stopReverifyPoll(id) {
  const wait = reverifyTimers.get(id)
  if (wait) {
    clearTimeout(wait.timer)
    clearTimeout(wait.deadline)
    reverifyTimers.delete(id)
  }
  delete reverifyingMap[id]
}

function reverifyLabel(value) {
  return t('vul.' + reverifyLabels[value])
}

function reverifyResult(row) {
  const stopped = stoppedChecks.get(row.id)
  if (stopped) return { type: 'warning', label: t('vul.' + stopped) }
  if (reverifyingMap[row.id] || row.reverifyStatus === 'reverifying') {
    return { type: 'warning', label: reverifyLabel('reverifying'), loading: true }
  }
  if (!row.reverifyStatus && !row.verifyPending) return { type: 'info', label: reverifyLabel('idle') }
  if (row.reverifyStatus === 'done' && !row.verifyPending) {
    if (row.reverifyConclusion === 'fixed') return { type: 'success', label: reverifyLabel('fixed') }
    if (row.reverifyConclusion === 'still_vuln') return { type: 'danger', label: reverifyLabel('still_vuln') }
  }
  const reason = ['unreachable', 'reachable_untested'].includes(row.reverifyConclusion) ? row.reverifyConclusion : 'inconclusive'
  return { type: 'warning', label: reverifyLabel(reason), note: row.reverifyMessage }
}

onBeforeUnmount(() => {
  disposed = true
  ++detailSequence
  // 组件卸载时清理复验轮询定时器
  for (const id of reverifyTimers.keys()) stopReverifyPoll(id)
})

function formatExportFilter(key, value) {
  switch (key) {
    case 'status': return getStatusLabel(value)
    case 'reverifyStatus': return t('vul.reverifyStatus') + ' · ' + reverifyLabel(value)
    case 'severity': return getSeverityLabel(value)
    case 'isNew': return t('vul.filterNew')
    case 'criticalOrHigh': return t('dashboard.criticalRisks')
    case 'verifyPending': return t('vul.pending')
    case 'targetId':
    case 'authority': return t('vul.target') + ' · ' + value
    case 'query': return t('common.search') + ' · ' + value
    default: return t('asset.assetInventoryTab.filters') + ' · ' + value
  }
}

async function handleExport(command) {
  const table = proTableRef.value
  if (!table?.queryReady) return
  let data
  let filename

  if (command === 'selected-target' || command === 'selected-url') {
    if (selectedRows.value.length === 0) {
      feedback.warning(t('vul.pleaseSelectVuls'))
      return
    }
    data = selectedRows.value
    filename = command === 'selected-target' ? 'vul_targets_selected.txt' : 'vul_urls_selected.txt'
  } else if (command === 'csv') {
    try {
      data = await table.fetchAllExportRows()
      if (data === null || table !== proTableRef.value || !table.queryReady) return
      if (!Array.isArray(data) || data.length !== table.pagination.total) throw new Error('Incomplete export')
    } catch (e) { feedback.error(t('asset.getDataFailed')); return }

    if (data.length === 0) { feedback.warning(t('asset.noDataToExport')); return }

    try {
      const headers = ['VulName', 'Severity', 'Target', 'URL', 'POC', 'Tags', 'Status', 'Result', 'CreateTime', 'UpdateTime']
      const rows = csvRecords(data, row => [
        row.vulName, row.severity, row.authority, row.url, row.pocFile,
        csvList(row.tags ?? []), row.status || 'open', row.result, row.createTime, row.updateTime
      ])
      downloadInventoryCsv(`vulnerabilities_${new Date().toISOString().slice(0, 10)}.csv`, headers, rows)
      feedback.success(t('asset.exportSuccess', { count: data.length }))
    } catch (error) {
      feedback.error(csvErrorMessage(t, error))
    }
    return
  } else {
    try {
      data = await proTableRef.value.fetchAllExportRows()
      if (!data) return
    } catch (e) { feedback.error(t('asset.getDataFailed')); return }
    filename = command === 'all-target' ? 'vul_targets_all.txt' : 'vul_urls_all.txt'
  }

  if (data.length === 0) { feedback.warning(t('asset.noDataToExport')); return }

  const seen = new Set()
  const exportData = []
  if (command.includes('target')) {
    for (const row of data) {
      if (row.authority && !seen.has(row.authority)) { seen.add(row.authority); exportData.push(row.authority) }
    }
  } else {
    for (const row of data) {
      if (row.url && !seen.has(row.url)) { seen.add(row.url); exportData.push(row.url) }
    }
  }
  if (exportData.length === 0) { feedback.warning(t('asset.noDataToExport')); return }

  const blob = new Blob([exportData.join('\n')], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url; link.download = filename
  document.body.appendChild(link); link.click(); document.body.removeChild(link)
  URL.revokeObjectURL(url)
  feedback.success(t('asset.exportSuccess', { count: exportData.length }))
}

function refresh() {
  const table = proTableRef.value
  table?.handleSearch?.cancel?.()
  return table?.loadData()
}

const jsfinderTagMap = {
  'high-risk': { labelKey: 'vul.tagHighRisk', type: 'danger' },
  'risk': { labelKey: 'vul.tagRisk', type: 'warning' },
  'sensitive': { labelKey: 'vul.tagSensitive', type: 'warning' },
  'info-leak': { labelKey: 'vul.tagInfoLeak', type: 'info' },
  'unauth': { labelKey: 'vul.tagUnauth', type: 'danger' },
  'js-file': { labelKey: 'vul.tagJsFile', type: '' },
  'url-list': { labelKey: 'vul.tagUrlList', type: '' },
  'absurl-list': { labelKey: 'vul.tagAbsurlList', type: '' }
}

// 匹配规则详情映射
const matcherDetailMap = {
  'JS IPv4 Regex': { key: 'vul.matcherIpv4', regex: '\\b(?:25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)(?:\\.(?:25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)){3}\\b' },
  'JS Email Regex': { key: 'vul.matcherEmail', regex: '\\b[A-Za-z0-9._%+\\-]+@[A-Za-z0-9.\\-]+\\.[A-Za-z]{2,}\\b' },
  'JS Phone Number Regex': { key: 'vul.matcherPhone', regex: '\\b1[3-9][0-9]{9}\\b' },
  'JS ID Card Regex': { key: 'vul.matcherIdCard', regex: '\\b[1-9][0-9]{5}(?:19|20)[0-9]{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12][0-9]|3[01])[0-9]{3}[0-9Xx]\\b' },
  'JS JWT Token Regex': { key: 'vul.matcherIpv4', regex: 'eyJ[A-Za-z0-9_\\-]+\\.eyJ[A-Za-z0-9_\\-]+\\.[A-Za-z0-9_\\-]+' },
  'JS Hard-coded Secret Regex': { key: 'vul.matcherSecret', regex: '(?i)(access[_\\-]?key|api[_\\-]?key|secret[_\\-]?key|secret[_\\-]?token|app[_\\-]?key|app[_\\-]?secret|auth[_\\-]?token|access[_\\-]?token|client[_\\-]?secret|private[_\\-]?key|aws[_\\-]?secret)' },
  'JS Relative Path Regex': { key: 'vul.matcherRelPath', regex: '["\'`](\\/[a-zA-Z0-9_\\-/.?=&%~+#@:]{1,256})["\'`]' },
  'JS Absolute URL Regex': { key: 'vul.matcherAbsUrl', regex: 'https?://[a-zA-Z0-9._\\-]+(?::\\d+)?(?:/[a-zA-Z0-9_\\-/.?=&%~+#@:]*)?' },
  'JS Script Src Extractor': { key: 'vul.matcherIpv4', regex: '<script[^>]+src\\s*=\\s*["\']([^"\']+)["\']' },
  'JS API Unauth Check': { key: 'vul.matcherUnauth', keywords: 'Response-based keyword matching' },
  'JS Sensitive Keyword Detection': { key: 'vul.matcherSensitive', keywords: 'password, token, mobile, api_key, secret, phone, email, idcard, jwt, credit_card, AKID, AccessKeyId, etc.' }
}

// 默认敏感关键词列表
const defaultSensitiveKeywords = [
  'password', 'passwd', 'secret', 'token', 'access_token', 'refresh_token',
  'api_key', 'apikey', 'access_key', 'accesskey', 'secret_key', 'secretkey',
  'private_key', 'privatekey', 'client_secret', 'clientsecret',
  'AKID', 'AccessKeyId', 'SecretAccessKey',
  'phone', 'mobile', 'telephone',
  'idcard', 'id_card', 'identity_card', '身份证',
  'email', 'mail',
  'openid', 'unionid',
  'jwt', 'bearer',
  'credit_card', 'creditcard', 'cvv',
  'ssn', 'passport'
]

// 获取匹配规则详情
function getMatcherDetail(matcherName) {
  if (!matcherName) return ''
  // 精确匹配
  if (matcherDetailMap[matcherName]) {
    const detail = matcherDetailMap[matcherName]
    if (detail.regex) {
      return `${t(detail.key)}\n${t('vul.matcherDetailRegex')}: ${detail.regex}`
    } else if (detail.keywords) {
      return `${t(detail.key)}\n${t('vul.matcherDetailKeywords')}: ${detail.keywords}`
    }
  }
  // 模糊匹配（包含关系）
  for (const key of Object.keys(matcherDetailMap)) {
    if (matcherName.includes(key) || key.includes(matcherName)) {
      const detail = matcherDetailMap[key]
      if (detail.regex) {
        return `${t(detail.key)}\n${t('vul.matcherDetailRegex')}: ${detail.regex}`
      } else if (detail.keywords) {
        return `${t(detail.key)}\n${t('vul.matcherDetailKeywords')}: ${detail.keywords}`
      }
    }
  }
  // 如果匹配名称是敏感关键词（如 password, token, mobile）
  if (defaultSensitiveKeywords.includes(matcherName.toLowerCase())) {
    return `${t('vul.matcherSensitive')}\n${t('vul.matcherDetailKeywords')}: ${matcherName}`
  }
  return ''
}

function getJsfinderTagType(tag) {
  return jsfinderTagMap[tag]?.type || ''
}

function getJsfinderTagLabel(tag) {
  const mapped = jsfinderTagMap[tag]
  if (mapped) {
    return t(mapped.labelKey)
  }
  return tag
}

// 对文本中的匹配内容进行高亮处理
function highlightExtracted(text, extractedResults) {
  if (!text) return ''
  // 先转义 HTML 特殊字符，防止 XSS
  let escaped = text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')

  if (!extractedResults || !extractedResults.length) return escaped

  // 按长度降序排列，优先匹配更长的关键词
  const sorted = [...extractedResults]
    .filter(r => r && r.trim())
    .sort((a, b) => b.length - a.length)

  if (sorted.length === 0) return escaped

  // 用占位符替换避免重叠
  const placeholders = []
  for (const keyword of sorted) {
    const escapedKeyword = keyword
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
    const idx = escaped.indexOf(escapedKeyword)
    if (idx !== -1) {
      const placeholder = `\x00HIGHLIGHT_${placeholders.length}\x00`
      escaped = escaped.replace(escapedKeyword, placeholder)
      placeholders.push(escapedKeyword)
    }
  }

  // 将占位符替换为高亮 HTML
  for (let i = 0; i < placeholders.length; i++) {
    const placeholder = `\x00HIGHLIGHT_${i}\x00`
    escaped = escaped.replace(placeholder, `<mark class="highlight-mark">${placeholders[i]}</mark>`)
  }

  return escaped
}

defineExpose({ refresh })
</script>

<style scoped lang="scss">
.remediation {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.vul-view {
  height: 100%;

  .vul-filter-tabs {
    margin-bottom: var(--ui-gap);
    overflow-x: auto;
    scrollbar-width: thin;
    padding-block: 2px;

    .el-radio-group {
      flex-wrap: nowrap;
      width: max-content;
      max-width: none;
    }
  }

  .vul-name-cell {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: nowrap;
  }

  .vul-name-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .new-vul-tag {
    flex-shrink: 0;
    font-weight: 600;
    padding: 0 8px;
    height: 20px;
    line-height: 18px;
  }

  .result-pre {
    margin: 0;
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 300px;
    overflow: auto;
    background: var(--code-bg);
    color: var(--code-text);
    padding: 12px;
    border-radius: 6px;
    font-family: 'Consolas', 'Monaco', monospace;
    font-size: 13px;
    line-height: 1.5;
  }

  .tag-item {
    margin-right: 4px;
    margin-bottom: 2px;
  }

  .operation-cell {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    white-space: nowrap;
  }

  .review-date { font-size: 12px; color: var(--el-text-color-secondary); }

  .dropdown-danger {
    color: var(--el-color-danger);
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .highlight-mark {
    background-color: #e6a23c;
    color: #fff;
    padding: 2px 6px;
    border-radius: 3px;
    font-family: 'Consolas', 'Monaco', monospace;
    font-size: 12px;
    font-weight: 600;
  }

  .highlight-inline {
    background-color: #e6a23c;
    color: #fff;
    padding: 2px 6px;
    border-radius: 3px;
    font-family: 'Consolas', 'Monaco', monospace;
    font-size: 12px;
    font-weight: 600;
  }

  .result-pre :deep(.highlight-mark) {
    background-color: #e6a23c;
    color: #fff;
    padding: 1px 3px;
    border-radius: 2px;
    font-weight: 600;
  }

  .matcher-highlight {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .matcher-detail {
    display: flex;
    flex-direction: column;
    gap: 8px;

    .matcher-name {
      display: flex;
      align-items: center;
    }

    .matcher-description {
      display: flex;
      align-items: flex-start;
      gap: 8px;
      padding: 8px;
      background: hsl(var(--muted) / 0.3);
      border-radius: 4px;
      font-size: 12px;

      .matcher-regex {
        font-family: 'Consolas', 'Monaco', monospace;
        color: hsl(var(--foreground));
        word-break: break-all;
        background: hsl(var(--card));
        padding: 2px 6px;
        border-radius: 3px;
        border: 1px solid hsl(var(--border));
      }
    }
  }
}
</style>
