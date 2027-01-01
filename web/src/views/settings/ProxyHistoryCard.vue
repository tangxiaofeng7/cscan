<template>
  <AppDrawer :model-value="true" :title="text('history')" size="760px" read-only @close="$emit('close')">
    <div class="proxy-history">
      <div class="filter">
        <el-select v-model="outcome" :aria-label="text('outcome')" @change="read(1)">
          <el-option value="" :label="t('common.all')" />
          <el-option v-for="key in outcomeKeys" :key="key" :value="key" :label="outcomes[key].label" />
        </el-select>
      </div>
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <ReadFailure v-else-if="failed" @retry="read(pagination.page)" />
      <el-table v-else :data="rows" :empty-text="text('historyEmpty')">
        <el-table-column :label="text('hTime')" min-width="150">
          <template #default="{ row }"><time :datetime="row.at">{{ formatResultTime(row.at) }}</time></template>
        </el-table-column>
        <el-table-column :label="text('actor')" min-width="110" show-overflow-tooltip>
          <template #default="{ row }">{{ row.actorName || row.actorId || '—' }}</template>
        </el-table-column>
        <el-table-column :label="text('hIp')" min-width="120" show-overflow-tooltip>
          <template #default="{ row }">{{ row.ip || '—' }}</template>
        </el-table-column>
        <el-table-column :label="text('outcome')" width="92">
          <template #default="{ row }">
            <el-tag :type="outcomes[row.outcome].type" size="small">{{ outcomes[row.outcome].label }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="text('hRevision')" width="72" prop="revision" />
        <el-table-column :label="text('changes')" min-width="270">
          <template #default="{ row }">
            <p v-if="!row.changes?.length" class="none">
              {{ text(row.outcome === 'success' ? 'noFieldChange' : 'noChanges') }}
            </p>
            <ul v-else>
              <li v-for="(change, index) in row.changes" :key="index">
                <span class="target">{{ targetLabel(change) }}</span>
                <el-tag :type="actions[change.action].type" size="small">{{ actions[change.action].label }}</el-tag>
                <code v-for="line in fieldLines(change)" :key="line">{{ line }}</code>
              </li>
            </ul>
          </template>
        </el-table-column>
      </el-table>
      <el-pagination v-if="pagination.total > pageSize" size="small" :total="pagination.total" :page-size="pageSize"
        :current-page="pagination.page" :pager-count="5" :disabled="loading" layout="total, prev, pager, next"
        @current-change="read" />
    </div>
  </AppDrawer>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useTableRead } from '@/composables/useReadState'
import { getProxyHistory } from '@/api/proxy'
import { formatResultTime } from '@/components/asset/targetViewUtils'
import messages from './proxyMessages'
import { SCAN_PHASES } from './scanPhases'

defineEmits(['close'])
const { t } = useI18n()
const { t: text } = useI18n({ useScope: 'local', messages })
const pageSize = 15
const outcome = ref('')
const outcomeKeys = ['success', 'invalid', 'conflict']
const rows = ref([])
const pagination = reactive({ page: 1, total: 0 })
const { loading, failed, load } = useTableRead(rows, pagination)
const outcomes = computed(() => ({
  success: { type: 'success', label: text('oSuccess') },
  invalid: { type: 'warning', label: text('oInvalid') },
  conflict: { type: 'danger', label: text('oConflict') }
}))
const actions = computed(() => ({
  add: { type: 'success', label: text('aAdd') },
  remove: { type: 'danger', label: text('aRemove') },
  update: { type: 'primary', label: text('aUpdate') }
}))
const fieldKeys = { name: 'common.name', protocol: 'fProtocol', host: 'fHost', port: 'fPort', username: 'fUsername',
  remark: 'fRemark', password: 'fPassword', enabled: 'fEnabled', node: 'fNode', nodes: 'fNodes', phases: 'fPhases',
  sourceType: 'sourceType' }

function fieldLabel(field) {
  const key = fieldKeys[field]
  return key.includes('.') ? t(key) : text(key)
}

// 阶段以名称显示，新版本写入的未知阶段保留 key。
function phaseName(key) {
  return SCAN_PHASES.includes(key) ? text('phase_' + key) : key
}

function fieldValue(field, value) {
  if (field === 'password') return value === 'set' ? text('pwdSet') : text('pwdUnset')
  if (field === 'sourceType') return value === 'remote' || value === 'local' ? text(value) : '—'
  if (field === 'node') return value || text('system')
  if (field === 'phases') return Array.isArray(value) && value.length ? value.map(phaseName).join(', ') : '—'
  if (Array.isArray(value)) return value.length ? value.join(', ') : '—'
  if (typeof value === 'boolean') return t(value ? 'common.enabled' : 'common.disabled')
  return value == null || value === '' ? '—' : value
}

function fieldLines(change) {
  // 旧版本的扩展字段可能包含敏感信息，仅展示已知字段。
  const fields = Object.entries(change.fields || {}).filter(([field]) => Object.hasOwn(fieldKeys, field))
  return fields.map(([field, pair]) => {
    if (!Array.isArray(pair)) return `${fieldLabel(field)}: —`
    const [before, after] = pair
    const label = field === 'password' && change.target.startsWith('subscription:') ? text('source') : fieldLabel(field)
    if (field === 'password' && before === 'set' && after === 'set') return `${label}: ${text('pwdReplaced')}`
    return `${label}: ${fieldValue(field, before)} → ${fieldValue(field, after)}`
  })
}

function targetLabel(change) {
  if (change.target === 'notify') return text('notifyTarget')
  if (change.target === 'scan') return text('scanRoute')
  if (change.target.startsWith('subscription:')) return text('subscription') + ' · ' + change.name
  return change.name || change.target
}

function read(page) {
  pagination.page = page
  load(() => getProxyHistory({ page, pageSize, outcome: outcome.value }), ({ list }) => {
    for (const row of list) {
      if (!Object.hasOwn(outcomes.value, row.outcome) || !Number.isSafeInteger(row.revision) || row.revision < 0 ||
          (row.changes != null && (!Array.isArray(row.changes) ||
            row.changes.some(change => !change || typeof change.target !== 'string' ||
              !Object.hasOwn(actions.value, change.action))))) {
        throw new TypeError('Invalid record')
      }
    }
  })
}

onMounted(() => read(1))
</script>

<style scoped>
.proxy-history { font-size: 13px; color: var(--ui-text); }
.filter { display: flex; justify-content: flex-end; margin-bottom: 12px; }
.filter .el-select { width: 132px; }
time { font-size: 12px; color: var(--ui-muted); }
.none { margin: 0; color: var(--ui-muted); }
ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 10px; }
li { display: grid; gap: 3px; align-items: start; justify-items: start; }
.target { font-weight: 600; overflow-wrap: anywhere; }
li .el-tag { justify-self: start; }
code { font-size: 12px; color: var(--ui-muted); overflow-wrap: anywhere; }
.el-pagination { justify-content: flex-end; margin-top: 16px; }
</style>
