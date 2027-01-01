<template>
  <el-card shadow="never" class="request-journal">
    <el-radio-group v-model="kind" :aria-label="text('scope')">
      <el-radio-button value="admin">{{ text('adminTraffic') }}</el-radio-button>
      <el-radio-button value="checks">{{ text('checkTraffic') }}</el-radio-button>
      <el-radio-button value="traffic">{{ text('scanTraffic') }}</el-radio-button>
    </el-radio-group>
    <p class="hint">{{ text(traffic ? 'trafficHint' : checks ? 'checkHint' : 'requestHint') }}</p>
    <div class="filters">
      <el-input v-model="keyword" clearable :placeholder="searchLabel" :aria-label="searchLabel">
        <template #prefix><Search :size="16" aria-hidden="true" /></template>
      </el-input>
      <el-select v-model="hours" :aria-label="text('timeRange')">
        <el-option :value="0" :label="text('allTime')" />
        <el-option v-for="n in [1, 6, 24, 72, 168]" :key="n" :value="n" :label="text('hours', { n })" />
      </el-select>
      <el-select v-model="outcome" :aria-label="text('outcome')">
        <el-option value="" :label="t('common.all')" />
        <el-option value="ok" :label="traffic ? 'HTTP 1xx–3xx' : text('reqOK')" />
        <el-option value="error" :label="traffic ? 'HTTP ≥ 400' : text('reqError')" />
        <el-option v-if="traffic" value="unanswered" :label="text('noResponse')" />
      </el-select>
      <el-button :loading="loading" @click="load">{{ t('common.refresh') }}</el-button>
    </div>
    <ReadFailure v-if="failed" @retry="load" />
    <p v-else-if="loading" role="status">{{ t('common.loading') }}</p>
    <template v-else>
      <el-table :key="kind" :data="visible" :empty-text="t('common.noData')">
        <el-table-column :label="text('hTime')" min-width="162">
          <template #default="{ row }"><time :datetime="row.at">{{ formatResultTime(row.at) }}</time></template>
        </el-table-column>
        <template v-if="traffic">
          <el-table-column :label="text('taskId')" min-width="235">
            <template #default="{ row }"><code>{{ row.taskId || '—' }}</code></template>
          </el-table-column>
          <el-table-column :label="text('node')" prop="nodeName" min-width="156" show-overflow-tooltip />
          <el-table-column :label="text('httpMethod')" prop="method" width="110" />
        </template>
        <template v-else-if="checks">
          <el-table-column :label="text('node')" prop="nodeName" min-width="170" show-overflow-tooltip />
          <el-table-column :label="text('outcome')" min-width="168">
            <template #default="{ row }">
              <el-tag :type="row.ok ? 'success' : 'danger'" size="small">{{ text(row.ok ? 'usable' : 'unusable') }}</el-tag>
              <div v-if="!row.ok" class="error-detail">{{ row.error }}</div>
            </template>
          </el-table-column>
          <el-table-column :label="text('egress')" min-width="166" show-overflow-tooltip>
            <template #default="{ row }">
              <div v-for="link in checkLinks(row)" :key="link.key">{{ link.key ? text(link.key) + ' ' : '' }}{{ link.exitIp || '—' }}</div>
            </template>
          </el-table-column>
          <el-table-column :label="text('region')" width="95">
            <template #default="{ row }">
              <div v-for="link in checkLinks(row)" :key="link.key">{{ link.region?.toUpperCase() || '—' }}</div>
            </template>
          </el-table-column>
        </template>
        <template v-else>
          <el-table-column :label="text('operation')" min-width="212">
            <template #default="{ row }">
              <div>{{ actionLabel(row.operation) }}</div>
              <code v-if="Object.hasOwn(actions, row.operation)">POST /proxy/{{ row.operation }}</code>
            </template>
          </el-table-column>
          <el-table-column :label="text('actor')" prop="actor" min-width="106" show-overflow-tooltip />
          <el-table-column :label="text('client')" prop="ip" min-width="136" show-overflow-tooltip />
        </template>
        <el-table-column v-if="!checks" :label="text('httpStatus')" :width="traffic ? 136 : 102">
          <template #default="{ row }">
            <el-tag v-if="row.status === 0" type="warning" size="small">{{ text('noResponse') }}</el-tag>
            <el-tag v-else :type="row.status < 400 ? 'success' : 'danger'" size="small">{{ row.status }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="text('duration')" width="108" align="right">
          <template #default="{ row }">{{ checks && !row.ok ? '—' : text('latency', { ms: checks ? row.latencyMs : row.durationMs }) }}</template>
        </el-table-column>
      </el-table>
      <el-pagination v-if="filtered.length > size" v-model:current-page="page" size="small" :total="filtered.length"
        :page-size="size" :pager-count="5" layout="total, prev, pager, next" />
    </template>
  </el-card>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from 'lucide-vue-next'
import { getProxyRequests } from '@/api/proxy'
import { formatResultTime } from '@/components/asset/targetViewUtils'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState } from '@/composables/useReadState'
import messages from './proxyMessages'
import { checkLinks, validLinks } from './proxyLinks'

const props = defineProps({ access: { type: Object, required: true } })
const { t } = useI18n()
const { t: text } = useI18n({ useScope: 'local', messages })
const { run, loading, failed } = useReadState()
const actions = {
  'config/get': 'readConfig', 'config/save': 'writeConfig', 'config/history': 'history', import: 'batchImport',
  'status/get': 'readStatus', 'status/check': 'check'
}
const actionLabel = key => text(Object.hasOwn(actions, key) ? actions[key] : 'legacyOperation')
const rows = ref([])
const kind = ref('admin')
const checks = computed(() => kind.value === 'checks')
const traffic = computed(() => kind.value === 'traffic')
const searchLabel = computed(() => text(traffic.value ? 'searchTraffic' : checks.value ? 'searchChecks' : 'searchRequests'))
const keyword = ref('')
const hours = ref(0)
const outcome = ref('')
const size = 15
const page = ref(1)
function resultOf(row) {
  if (checks.value) return row.ok ? 'ok' : 'error'
  if (row.status === 0) return 'unanswered'
  return row.status < 400 ? 'ok' : 'error'
}
function searchFields(row) {
  if (traffic.value) return [row.taskId, row.nodeName, row.method, row.status ? String(row.status) : text('noResponse')]
  if (checks.value) return [row.nodeName, row.error, ...checkLinks(row).flatMap(link => [link.exitIp, link.region, link.error])]
  return [row.actor, row.operation, row.ip, String(row.status), actionLabel(row.operation)]
}
const filtered = computed(() => {
  const query = keyword.value.trim().toLowerCase()
  const cutoff = Date.now() - hours.value * 3600000
  return rows.value.filter(row => {
    if (hours.value && Date.parse(row.at) < cutoff) return false
    if (outcome.value && outcome.value !== resultOf(row)) return false
    if (!query) return true
    return searchFields(row).some(value => value?.toLowerCase().includes(query))
  })
})
const visible = computed(() => filtered.value.slice((page.value - 1) * size, page.value * size))
watch([keyword, outcome, hours], () => { page.value = 1 })
watch(kind, () => {
  rows.value = []
  keyword.value = outcome.value = ''
  hours.value = 0
  load()
})

const duration = value => Number.isSafeInteger(value) && value >= 0
const methods = new Set(['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS', 'TRACE', 'CONNECT', 'OTHER'])
const taskId = /^(?:[a-f0-9]{24}|[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12})(?:-[0-9]{1,10})?$/
const trafficFields = new Set(['at', 'nodeId', 'nodeName', 'taskId', 'method', 'status', 'durationMs'])
function validRow(row, type) {
  if (!row || typeof row.at !== 'string' || !Number.isFinite(Date.parse(row.at))) return false
  if (type === 'traffic') {
    return Object.keys(row).every(key => trafficFields.has(key)) && typeof row.nodeId === 'string' &&
      /^[0-9a-f]{24}$/.test(row.nodeId) && typeof row.nodeName === 'string' && !!row.nodeName &&
      typeof row.taskId === 'string' && (!row.taskId || taskId.test(row.taskId)) && methods.has(row.method) &&
      Number.isInteger(row.status) && (row.status === 0 || (row.status >= 100 && row.status <= 999)) && duration(row.durationMs)
  }
  if (type === 'checks') {
    return /^[0-9a-f]{24}$/.test(row.nodeId) && typeof row.nodeName === 'string' && !!row.nodeName &&
      typeof row.ok === 'boolean' && duration(row.latencyMs) && validLinks(row) &&
      [row.exitIp, row.region, row.error].every(value => value === undefined || typeof value === 'string') &&
      (row.ok || !!row.error)
  }
  return Number.isInteger(row.status) && row.status >= 100 && row.status <= 599 && duration(row.durationMs) &&
    typeof row.ip === 'string' && typeof row.actor === 'string' && typeof row.operation === 'string'
}

function load() {
  const type = kind.value
  return props.access.read(run, () => getProxyRequests(type), ({ data }) => {
    if (!Array.isArray(data?.items) || data.items.some(row => !validRow(row, type))) throw new TypeError('Invalid log')
    page.value = 1
    rows.value = data.items
  }, () => { rows.value = [] })
}
onMounted(load)
</script>

<style scoped>
.hint, code, .error-detail { font-size: 13px; color: var(--ui-muted); line-height: 1.6; }
.hint { margin: 10px 0 16px; }
.filters { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 16px; }
.filters .el-input { max-width: 420px; flex: 1 1 230px; }
.filters .el-select { width: 135px; }
.el-pagination { margin-top: 16px; justify-content: flex-end; }
code, .error-detail { font-size: 12px; overflow-wrap: anywhere; }
@media (max-width: 560px) {
  .el-radio-group { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .el-radio-button { height: 100%; }
  .el-radio-button :deep(.el-radio-button__inner) {
    width: 100%; height: 100%; padding: 7px 3px; white-space: normal; line-height: 1.35; font-size: 12px;
  }
}
</style>
