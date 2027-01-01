<template>
  <section class="management-card stacked-rows mcp-audit">
    <p>{{ t('auditHint') }}</p>
    <form class="filters" role="search" @submit.prevent="search">
      <el-select v-model="query.action" :placeholder="t('allActions')" :aria-label="t('action')" clearable filterable>
        <el-option v-for="key in actions" :key="key" :value="key" :label="actionName(key)" />
      </el-select>
      <el-select v-model="query.outcome" class="result" :placeholder="t('allOutcomes')" :aria-label="t('outcome')" clearable>
        <el-option v-for="key in Object.keys(outcomes)" :key="key" :value="key" :label="outcomeName(key)" />
      </el-select>
      <el-date-picker v-model="dates" type="datetimerange" :start-placeholder="t('start')" :end-placeholder="t('end')"
        range-separator="–" :default-time="defaultTimes" popper-class="audit-calendar" />
      <div>
        <el-button type="primary" native-type="submit">{{ t('search') }}</el-button>
        <el-button @click="reset">{{ t('reset') }}</el-button>
      </div>
    </form>
    <el-alert v-if="error" class="mcp-read-error" type="error" :closable="false" :title="t(error)" show-icon>
      <el-button class="mcp-retry" type="primary" link @click="load(page)">{{ t('retry') }}</el-button>
    </el-alert>
    <el-skeleton v-else-if="loading || refreshing" :rows="3" animated />
    <el-table v-else :data="rows" row-key="id" :empty-text="t('none')">
      <el-table-column :label="t('time')" min-width="170">
        <template #default="{row}">{{ displayTime(row.at, locale) }}</template>
      </el-table-column>
      <el-table-column :label="t('action')" min-width="184" show-overflow-tooltip>
        <template #default="{row}"><span class="field-label">{{ t('action') }}</span>{{ actionName(row.action) }}</template>
      </el-table-column>
      <el-table-column :label="t('client')" min-width="148">
        <template #default="{row}"><span class="field-label">{{ t('client') }}</span><ListDescription :text="row.clientName || row.tokenId" /></template>
      </el-table-column>
      <el-table-column :label="t('actor')" min-width="116">
        <template #default="{row}"><span class="field-label">{{ t('actor') }}</span><ListDescription :text="row.actor || row.actorId" /></template>
      </el-table-column>
      <el-table-column :label="t('peer')" min-width="130" show-overflow-tooltip>
        <template #default="{row}"><span class="field-label">{{ t('peer') }}</span>{{ row.ip || '—' }}</template>
      </el-table-column>
      <el-table-column :label="t('outcome')" width="95" class-name="row-status">
        <template #default="{row}">
          <el-tag :type="outcomes[row.outcome]" size="small">{{ outcomeName(row.outcome) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="t('operation')" width="93" fixed="right" class-name="row-actions">
        <template #default="{row}">
          <el-button link type="primary" @click="detail = row">{{ t('details') }}</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="!error && total" :total="total" :page-size="pageSize" :current-page="page"
      layout="total, prev, pager, next" :pager-count="5" @current-change="load" />
    <AppDrawer :model-value="!!detail" :title="t('auditDetail')" size="560px" read-only append-to-body @close="detail = null">
      <dl v-if="detail">
        <dt>{{ t('action') }}</dt><dd>{{ actionName(detail.action) }} · {{ outcomeName(detail.outcome) }}</dd>
        <template v-if="Object.hasOwn(reasons, detail.reason)">
          <dt>{{ t('reason') }}</dt><dd>{{ t(reasons[detail.reason]) }}</dd>
        </template>
        <template v-if="detail.action === 'client.disable' && ['password.change', 'password.reset'].includes(detail.reason)">
          <dt>{{ t('disableReason') }}</dt><dd>{{ t(detail.reason === 'password.reset' ? 'passwordReset' : 'passwordChange') }}</dd>
        </template>
        <dt>{{ t('time') }}</dt><dd>{{ displayTime(detail.at, locale) }}</dd>
        <dt>{{ t('actorId') }}</dt><dd>{{ detail.actorId || '—' }}</dd>
        <template v-if="detail.serviceId">
          <dt>{{ t('serviceID') }}</dt><dd>{{ detail.serviceId }}<span v-if="detail.version"> · v{{ detail.version }}</span></dd>
        </template>
        <dt>{{ t('tokenId') }}</dt><dd>{{ detail.tokenId || '—' }}</dd>
        <dt>{{ t('peer') }}</dt><dd>{{ detail.ip || '—' }}</dd>
        <template v-if="platformTools.includes(detail.action)">
          <dt>{{ t('scope') }}</dt><dd>{{ t('platformScope') }}</dd>
        </template>
        <template v-else-if="personalTools.includes(detail.action)">
          <dt>{{ t('scope') }}</dt><dd>{{ t('ownerScope') }}</dd>
        </template>
        <template v-else>
          <dt>{{ t('orgIds') }}</dt><dd>{{ detail.orgIds?.join(', ') || '—' }}</dd>
        </template>
        <template v-if="typeof detail.enabled === 'boolean'">
          <dt>{{ t('state') }}</dt><dd>{{ t(detail.enabled ? 'on' : 'off') }}</dd>
          <dt>{{ t('policy') }}</dt><dd>{{ detail.allowedTools?.join(', ') || '—' }}</dd>
        </template>
      </dl>
      <template #footer><el-button @click="detail = null">{{ t('close') }}</el-button></template>
    </AppDrawer>
  </section>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import request from '@/api/request'
import ListDescription from '../ListDescription.vue'
import messages, { displayTime } from './messages'
import { personalTools, platformTools } from './catalog'
import { managementPage, nonnegative, readFailureKey, validID } from './managementRead'

const props = defineProps({ refreshKey: Number, refreshing: Boolean, tools: Array, resume: Object })
const { t, te, locale } = useI18n({ useScope: 'local', messages })
const reasons = { grant: 'reasonGrant', transport: 'reasonTransport', resource: 'reasonResource' }
const outcomes = { success: 'success', denied: 'warning', error: 'danger' }
const labels = { auth: 'auth', config: 'settings', 'client.create': 'create', 'client.enable': 'enable',
  'client.disable': 'disable', 'client.scope': 'changeScope', unknown: 'unknown',
  'service.save': 'auditSave', 'service.publish': 'auditPublish', 'service.pause': 'auditPause',
  'service.resume': 'auditResume', 'service.rollback': 'auditRollback' }
const actions = computed(() => [...Object.keys(labels).filter(key => !key.startsWith('service.')), ...props.tools])
const actionName = action => Object.hasOwn(labels, action) ? t(labels[action]) :
  props.tools.includes(action) && te(action) ? t(action) + ' · ' + action : action
const outcomeName = outcome => t(outcome === 'error' ? 'failed' : outcome)
const defaultTimes = [new Date(2000, 0, 1), new Date(2000, 0, 1, 23, 59, 59)]
let current = { ...props.resume?.filters }
const { start, end, ...fields } = current
const query = ref(fields)
const dates = ref(start != null && end != null ? [new Date(start * 1000), new Date(end * 1000)] : null)
const loading = ref(false)
const error = ref('')
const rows = ref([])
const detail = ref(null)
const total = ref(0)
const page = ref(props.resume?.page ?? 1)
const pageSize = 10
let generation = 0
let panelRequest

function reset() {
  query.value = {}
  dates.value = null
  search()
}
function search() {
  current = { ...query.value }
  if (dates.value?.length === 2) {
    current.start = Math.floor(dates.value[0].getTime() / 1000)
    current.end = Math.floor(dates.value[1].getTime() / 1000)
  }
  load(1)
}
async function load(nextPage) {
  const id = ++generation
  page.value = nextPage
  detail.value = null
  rows.value = []
  total.value = 0
  error.value = ''
  loading.value = true
  if (props.refreshing) return
  const params = { ...current, page: nextPage, pageSize }
  try {
    const res = await request.post('/mcp/audit/list', params)
    if (id !== generation) return
    const data = managementPage(res, nextPage, pageSize)
    if (!data.list.length && nextPage > 1) return load(Math.max(1, Math.ceil(data.total / pageSize)))
    if (data.list.some(row => !nonnegative(row.at) || !row.at || !validID(row.action) || !Object.hasOwn(outcomes, row.outcome) ||
      (row.orgIds != null && !Array.isArray(row.orgIds)) || (row.allowedTools != null && !Array.isArray(row.allowedTools)))) {
      throw new Error('Invalid record')
    }
    rows.value = data.list
    total.value = data.total
  } catch (reason) {
    if (id === generation) error.value = readFailureKey(reason)
  } finally {
    if (id === generation) loading.value = false
  }
}
watch([() => props.refreshKey, () => props.refreshing], () => {
  panelRequest = load(page.value)
}, { immediate: true })
defineExpose({
  whenLoaded: () => panelRequest,
  appliedQuery: () => ({ filters: { ...current }, page: page.value })
})
onBeforeUnmount(() => { generation++ })
</script>

<style scoped lang="scss">
@use '../lists' as lists;
$stack-width: 946px;
@include lists.management($stack-width, $by-container: true);

p { color: var(--el-text-color-regular); font-size: 13px; line-height: 1.6; margin: 4px 0 16px; }
.filters { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 15px; }
.filters .el-input { width: min(310px,100%); }
.filters .el-select { width: 208px; }
.filters .result { width: 132px; }
.filters :deep(.el-date-editor) { max-width: 100%; flex: 0 1 370px; }
.el-pagination { justify-content: flex-end; margin-top: 18px; }
code { font-size: 12px; }
dl { display: grid; grid-template-columns: auto 1fr; gap: 14px; line-height: 1.6; }
dt { color: var(--el-text-color-secondary); }
dd { margin: 0; overflow-wrap: anywhere; }
@container (max-width: #{$stack-width}) {
  .el-table :deep(.row-actions) { position: static !important; }
  .el-table :deep(.row-actions::before) { display: none; }
  .el-table :deep(.list-description) { display: inline; white-space: normal; overflow-wrap: anywhere; }
  .el-table :deep(.row-actions .el-button) { min-height: 32px; }
}
@container (max-width: 620px) {
  .filters .el-select, .filters .result, .filters .el-input { flex: 1 1 130px; }
  .filters :deep(.el-date-editor) { flex: 1 0 100%; min-width: 0; }
}
@media (max-width: 620px) {
  dl { grid-template-columns: minmax(0, 1fr); gap: 4px; }
  dd { margin-bottom: 8px; }
}
@container (max-width: 480px) {
  .filters :deep(.el-date-editor) {
    display: grid;
    grid-template-columns: 20px minmax(0, 1fr) 20px;
    grid-template-rows: repeat(2, 30px);
    height: auto;
  }
  .filters :deep(.el-range-input) { grid-column: 2; width: 100%; min-width: 0; }
  .filters :deep(.el-range__icon) { grid-area: 1 / 1; }
  .filters :deep(.el-range-separator) { grid-area: 2 / 1; padding: 0; }
  .filters :deep(.el-range__close-icon) { grid-area: 1 / 3 / 3 / 4; }
}
</style>

<!-- The date picker is teleported outside the scoped page. -->
<style>
@media (max-width: 680px) {
  .audit-calendar .el-date-range-picker {
    width: min(360px, calc(100vw - 24px));
  }
  .audit-calendar .el-picker-panel__body {
    min-width: 0;
    max-height: min(420px, calc(48dvh - 56px));
    overflow: auto;
    overscroll-behavior: contain;
  }
  .audit-calendar .el-date-range-picker__time-header {
    display: grid;
    gap: 4px;
  }
  .audit-calendar .el-date-range-picker__time-header > span:not(.el-date-range-picker__editors-wrap) {
    display: none;
  }
  .audit-calendar .el-date-range-picker__editors-wrap {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .audit-calendar .el-date-range-picker__content {
    display: block;
    width: 100%;
    padding: 10px;
  }
}
</style>
