<template>
  <div class="jsfinder-view">
    <ProTable
      ref="proTableRef"
      api="/jsfinder/list"
      :global-clear-api="props.mode === 'js' ? '/jsfinder/clear/review' : ''"
      :record-label="$t('asset.attackSurface.tabs.js')"
      rowKey="id"
      :columns="jsfinderColumns"
      :searchItems="jsfinderSearchItems"
      :extra-params="props.extraParams"
      :format-export-filter="formatExportFilter"
      :sync-url="props.syncUrl"
      selection
      :searchPlaceholder="$t('jsfinder.searchPlaceholder')"
      :searchKeys="['authority', 'url', 'vulName']"
      @data-changed="$emit('data-changed')"
    >
      <!-- 自定义导出 -->
      <template #toolbar-left>
        <el-dropdown :disabled="!proTableRef?.queryReady" @command="handleExport">
          <el-button type="success" size="default" :disabled="!proTableRef?.queryReady">
            {{ $t('common.export') }}<el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="selected-url" :disabled="selectedRows.length === 0">{{ $t('jsfinder.exportSelectedUrls', { count: selectedRows.length }) }}</el-dropdown-item>
              <el-dropdown-item command="all-url">{{ $t('jsfinder.exportAllUrls') }}</el-dropdown-item>
              <el-dropdown-item command="csv">{{ $t('common.exportCsv') }}</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </template>

      <!-- 严重程度 -->
      <template #severity="{ row }">
        <el-tag :type="getSeverityType(row.severity)" size="small">{{ getSeverityLabel(row.severity) }}</el-tag>
      </template>

      <!-- 风险标签 -->
      <template #tags="{ row }">
        <template v-if="row.tags && row.tags.length">
          <el-tag
            v-for="tag in getDisplayTags(row.tags)"
            :key="tag.value"
            size="small"
            :type="tag.type"
            class="tag-item"
          >{{ tag.label }}</el-tag>
          <el-tag v-if="row.tags.length > 4" size="small" type="info">+{{ row.tags.length - 4 }}</el-tag>
        </template>
      </template>

      <!-- 匹配规则 -->
      <template #matcherName="{ row }">
        <span class="matcher-text">{{ row.matcherName || '-' }}</span>
      </template>

      <template #createTime="{ row }">{{ formatResultTime(row.createTime) || '-' }}</template>
      <template #updateTime="{ row }">{{ formatResultTime(row.updateTime) || '-' }}</template>

      <!-- 操作 -->
      <template #operation="{ row }">
        <el-button type="primary" link size="small" @click="showDetail(row)">{{ $t('common.detail') }}</el-button>
      </template>
    </ProTable>

    <!-- 详情侧边栏 -->
    <AppDrawer v-model="detailVisible" :title="$t('jsfinder.detailTitle')" size="max(560px, 50vw)" read-only>
      <el-alert v-if="detailError" type="warning" :closable="false"
        :title="detailError === 'forbidden' ? t('asset.attackSurface.dataForbidden') : label('riskDetailError')">
        <el-button link @click="showDetail(currentVul)">{{ t('asset.attackSurface.retry') }}</el-button>
      </el-alert>
      <RecordDescriptions>
        <el-descriptions-item :label="$t('jsfinder.vulName')" :span="2">{{ currentVul.vulName }}</el-descriptions-item>
        <el-descriptions-item :label="$t('jsfinder.severity')">
          <el-tag :type="getSeverityType(currentVul.severity)">{{ getSeverityLabel(currentVul.severity) }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('jsfinder.target')">{{ currentVul.authority }}</el-descriptions-item>
        <el-descriptions-item label="URL" :span="2">
          <a :href="currentVul.url" target="_blank" rel="noopener noreferrer" class="url-link">{{ currentVul.url }}</a>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('jsfinder.source')">{{ currentVul.source }}</el-descriptions-item>
        <el-descriptions-item :label="$t('jsfinder.discoveryTime')">{{ formatResultTime(currentVul.createTime) || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.updateTime')">{{ formatResultTime(currentVul.updateTime) || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('jsfinder.verifyResult')" :span="2">
          <pre class="result-pre">{{ formatScriptResult(currentVul) }}</pre>
        </el-descriptions-item>
      </RecordDescriptions>

      <!-- 匹配规则与风险内容 -->
      <template v-if="currentVul.matcherName || (currentVul.extractedResults && currentVul.extractedResults.length)">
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
            <div class="extracted-results">
              <div v-for="(item, idx) in currentVul.extractedResults" :key="idx" class="extracted-item">
                <el-tag size="small" type="info" style="margin-right: 8px;">#{{ idx + 1 }}</el-tag>
                <code class="extracted-content">{{ item }}</code>
              </div>
            </div>
          </el-descriptions-item>
        </RecordDescriptions>
      </template>

      <!-- 风险标签 -->
      <template v-if="currentVul.tags && currentVul.tags.length">
        <el-divider content-position="left">{{ $t('jsfinder.riskTags') }}</el-divider>
        <div class="risk-tags-container">
          <el-tag
            v-for="tag in getDisplayTags(currentVul.tags)"
            :key="tag.value"
            :type="tag.type"
            class="risk-tag"
          >{{ tag.label }}</el-tag>
        </div>
      </template>

      <!-- 证据链 -->
      <template v-if="currentVul.request || currentVul.response">
        <el-divider content-position="left">{{ $t('jsfinder.evidence') }}</el-divider>
        <RecordDescriptions :columns="1">
          <el-descriptions-item :label="$t('jsfinder.requestContent')" v-if="currentVul.request">
            <pre class="result-pre">{{ currentVul.request }}</pre>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('jsfinder.responseContent')" v-if="currentVul.response">
            <pre class="result-pre" v-html="DOMPurify.sanitize(highlightExtracted(currentVul.response, currentVul.extractedResults))"></pre>
          </el-descriptions-item>
        </RecordDescriptions>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import DOMPurify from 'dompurify'
import { useI18n } from 'vue-i18n'
import { useInventoryText } from '@/i18n/review-inventory'
import RecordDescriptions from './RecordDescriptions.vue'
import { feedback } from '@/utils/feedback'
import { ArrowDown } from '@element-plus/icons-vue'
import { getJSFinderDetail } from '@/api/jsfinder'
import AppDrawer from '@/components/common/AppDrawer.vue'
import ProTable from '@/components/common/ProTable.vue'
import { csvErrorMessage, csvRecords, csvList, downloadInventoryCsv } from './inventoryCsv'
import { formatResultTime, formatScriptResult } from './targetViewUtils'
import { useInventoryDetail } from './useInventoryDetail'

const { t } = useI18n()
const label = useInventoryText()
defineEmits(['data-changed'])
const props = defineProps({
  extraParams: {
    type: Object,
    default: () => ({})
  },
  syncUrl: {
    type: Boolean,
    default: true
  },
  // 组件模式: 'js'(JS菜单,默认) 或 'sensitive'(敏感信息页面)
  mode: {
    type: String,
    default: 'js'
  }
})

const proTableRef = ref(null)
const { currentDetail: currentVul, detailVisible, detailError, showDetail } = useInventoryDetail(getJSFinderDetail)

const selectedRows = computed(() => proTableRef.value?.selectedRows || [])

const jsfinderColumns = computed(() => [
  { label: t('jsfinder.vulName'), prop: 'vulName', minWidth: 200, showOverflowTooltip: true },
  { label: t('jsfinder.severity'), prop: 'severity', slot: 'severity', width: 100 },
  { label: t('jsfinder.target'), prop: 'authority', minWidth: 150 },
  { label: 'URL', prop: 'url', minWidth: 250, showOverflowTooltip: true },
  { label: t('jsfinder.matcherName'), prop: 'matcherName', slot: 'matcherName', minWidth: 180, showOverflowTooltip: true },
  { label: t('jsfinder.tags'), prop: 'tags', slot: 'tags', minWidth: 150 },
  { label: t('jsfinder.discoveryTime'), prop: 'createTime', slot: 'createTime', width: 160 },
  { label: t('common.updateTime'), prop: 'updateTime', slot: 'updateTime', width: 160 },
  { label: t('common.operation'), slot: 'operation', width: 96, fixed: 'right', align: 'center' }
])

const jsfinderSearchItems = computed(() => {
  const items = [
    { label: t('jsfinder.target'), prop: 'authority', type: 'input', placeholder: t('jsfinder.targetPlaceholder') },
    {
      label: t('jsfinder.severity'),
      prop: 'severity',
      type: 'select',
      options: [
        { label: t('jsfinder.critical'), value: 'critical' },
        { label: t('jsfinder.high'), value: 'high' },
        { label: t('jsfinder.medium'), value: 'medium' },
        { label: t('jsfinder.low'), value: 'low' },
        { label: t('jsfinder.info'), value: 'info' },
        { label: t('jsfinder.unknown'), value: 'unknown' }
      ]
    },
  ]
  if (props.mode === 'js') {
    items.push({
      label: t('jsfinder.riskTag'),
      prop: 'tags',
      type: 'select',
      options: [
        { label: t('jsfinder.tagHighRisk'), value: 'high-risk' },
        { label: t('jsfinder.tagRisk'), value: 'risk' },
        { label: t('jsfinder.tagSensitive'), value: 'sensitive' },
        { label: t('jsfinder.tagInfoLeak'), value: 'info-leak' },
        { label: t('jsfinder.tagUnauth'), value: 'unauth' },
        { label: t('jsfinder.tagJsFile'), value: 'js-file' }
      ]
    })
  }
  items.push({
    label: t('jsfinder.matcherName'),
    prop: 'matcherName',
    type: 'select',
    options: [
      { label: 'IPv4', value: 'JS IPv4 Regex' },
      { label: t('jsfinder.matcherEmail'), value: 'JS Email Regex' },
      { label: t('jsfinder.matcherPhone'), value: 'JS Phone Number Regex' },
      { label: t('jsfinder.matcherIdCard'), value: 'JS ID Card Regex' },
      { label: 'JWT Token', value: 'JS JWT Token Regex' },
      { label: t('jsfinder.matcherSecret'), value: 'JS Hard-coded Secret Regex' },
      { label: t('jsfinder.matcherRelPath'), value: 'JS Relative Path Regex' },
      { label: t('jsfinder.matcherAbsUrl'), value: 'JS Absolute URL Regex' },
      { label: 'Script Src', value: 'JS Script Src Extractor' },
      { label: t('jsfinder.matcherUnauth'), value: 'JS API Unauth Check' },
      { label: t('jsfinder.matcherSensitive'), value: 'JS Sensitive Keyword Detection' }
    ]
  })
  return items
})

function getSeverityType(severity) {
  const map = { critical: 'danger', high: 'danger', medium: 'warning', low: 'info', info: 'info', unknown: 'info' }
  return map[severity] || 'info'
}

function getSeverityLabel(severity) {
  const map = {
    critical: t('jsfinder.critical'),
    high: t('jsfinder.high'),
    medium: t('jsfinder.medium'),
    low: t('jsfinder.low'),
    info: t('jsfinder.info'),
    unknown: t('jsfinder.unknown')
  }
  return map[severity] || severity
}

// 标签显示逻辑
const riskTagMap = {
  'high-risk': { labelKey: 'jsfinder.tagHighRisk', type: 'danger' },
  'risk': { labelKey: 'jsfinder.tagRisk', type: 'warning' },
  'sensitive': { labelKey: 'jsfinder.tagSensitive', type: 'warning' },
  'info-leak': { labelKey: 'jsfinder.tagInfoLeak', type: 'info' },
  'unauth': { labelKey: 'jsfinder.tagUnauth', type: 'danger' },
  'js-file': { labelKey: 'jsfinder.tagJsFile', type: 'info' },
  'url': { labelKey: 'jsfinder.tagInfoLeak', type: 'info' },
  'absurl': { labelKey: 'jsfinder.tagInfoLeak', type: 'info' },
  'url-list': { labelKey: 'jsfinder.tagInfoLeak', type: 'info' },
  'absurl-list': { labelKey: 'jsfinder.tagInfoLeak', type: 'info' }
}

function getDisplayTags(tags) {
  if (!tags || !tags.length) return []
  return tags
    .filter(tag => tag !== 'jsfinder')
    .map(tag => {
      const mapped = riskTagMap[tag]
      if (mapped) {
        return { value: tag, label: t(mapped.labelKey), type: mapped.type }
      }
      return { value: tag, label: tag, type: 'info' }
    })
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
  'idcard', 'id_card', 'identity_card',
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
  // 处理 "keyword:xxx" 格式的动态匹配规则
  if (matcherName.startsWith('keyword:')) {
    const keyword = matcherName.substring(8)
    return `${t('vul.matcherUnauth')}\n${t('vul.matcherDetailKeywords')}: ${keyword}`
  }
  return ''
}

// 对文本中的匹配内容进行高亮处理
// 只对 extractedResults[0]（关键词本身）进行高亮，保留上下文片段
function highlightExtracted(text, extractedResults) {
  if (!text) return ''
  // 先转义 HTML 特殊字符，防止 XSS
  let escaped = text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')

  if (!extractedResults || !extractedResults.length) return escaped

  // 只使用第一个元素（关键词）进行高亮匹配
  const keyword = extractedResults[0]
  if (!keyword || !keyword.trim()) return escaped

  // 用占位符替换关键词（大小写不敏感）
  const placeholders = []
  const escapedKeyword = keyword
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
  
  // 使用正则表达式进行大小写不敏感匹配
  const regex = new RegExp(escapeRegexChars(escapedKeyword), 'gi')
  escaped = escaped.replace(regex, (matchStr) => {
    const placeholder = `\x00HIGHLIGHT_${placeholders.length}\x00`
    placeholders.push(matchStr)
    return placeholder
  })

  // 将占位符替换为高亮 HTML
  for (let i = 0; i < placeholders.length; i++) {
    const placeholder = `\x00HIGHLIGHT_${i}\x00`
    escaped = escaped.replace(placeholder, `<mark class="highlight-mark">${placeholders[i]}</mark>`)
  }

  return escaped
}

// 转义正则表达式特殊字符
function escapeRegexChars(str) {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function formatExportFilter(key, value) {
  if (key === 'sensitiveOnly' && value === true) return t('asset.attackSurface.tabs.sensitive')
}

async function handleExport(command) {
  const table = proTableRef.value
  if (!table?.queryReady) return
  let data
  let filename

  if (command === 'selected-url') {
    if (selectedRows.value.length === 0) {
      feedback.warning(t('jsfinder.pleaseSelect'))
      return
    }
    data = selectedRows.value
    filename = 'jsfinder_urls_selected.txt'
  } else if (command === 'csv') {
    try {
      data = await table.fetchAllExportRows()
      if (data === null || table !== proTableRef.value || !table.queryReady) return
      if (!Array.isArray(data) || data.length !== table.pagination.total) throw new Error('Incomplete export')
    } catch (e) { feedback.error(t('asset.getDataFailed')); return }

    if (data.length === 0) { feedback.warning(t('asset.noDataToExport')); return }

    try {
      const headers = ['VulName', 'Severity', 'Target', 'URL', 'MatcherName', 'ExtractedResults', 'Tags', 'CreateTime', 'UpdateTime']
      const rows = csvRecords(data, row => [
        row.vulName, row.severity, row.authority, row.url, row.matcherName,
        csvList(row.extractedResults ?? []), csvList(row.tags ?? []), formatResultTime(row.createTime), formatResultTime(row.updateTime)
      ])
      downloadInventoryCsv(`jsfinder_results_${new Date().toISOString().slice(0, 10)}.csv`, headers, rows)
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
    filename = 'jsfinder_urls_all.txt'
  }

  if (data.length === 0) { feedback.warning(t('asset.noDataToExport')); return }

  const seen = new Set()
  const exportData = []
  for (const row of data) {
    if (row.url && !seen.has(row.url)) { seen.add(row.url); exportData.push(row.url) }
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

defineExpose({ refresh })
</script>

<style scoped lang="scss">
.jsfinder-view {
  height: 100%;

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

  .matcher-text {
    font-family: 'Consolas', 'Monaco', monospace;
    font-size: 12px;
    color: var(--el-color-primary);
  }

  .result-tag {
    margin: 2px 4px 2px 0;
    max-width: 200px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .text-muted {
    color: var(--el-text-color-placeholder);
  }

  .url-link {
    color: #409eff;
    text-decoration: none;
    font-family: monospace;
    &:hover { text-decoration: underline; }
  }

  .extracted-results {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .extracted-results {
    max-height: 300px;
    overflow-y: auto;
  }
  .extracted-item {
    display: block;
    margin-bottom: 6px;
    word-break: break-all;
    line-height: 1.6;
  }
  .extracted-content {
    background: var(--el-fill-color-light);
    padding: 2px 6px;
    border-radius: 4px;
    font-size: 12px;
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

  .risk-tags-container {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .risk-tag {
    font-size: 13px;
  }
}
</style>
