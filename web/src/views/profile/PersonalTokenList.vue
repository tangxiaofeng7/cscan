<template>
  <section class="token-table" :aria-label="t('apiTokens.title')">
    <div v-if="tokens.length" class="token-filters">
      <el-input v-model="keyword" clearable :prefix-icon="Search" :placeholder="t('apiTokens.search')"
        :aria-label="t('apiTokens.search')" />
      <el-select v-model="state" :aria-label="t('apiTokens.status')">
        <el-option v-for="(label, value) in statuses" :key="value" :value="value" :label="t(label)" />
      </el-select>
      <el-select v-if="showResources" v-model="resource" :aria-label="t('grants.range')">
        <el-option value="any" :label="t('grants.anyRange')" />
        <el-option value="organizations" :label="t('grants.bound')" />
        <el-option value="account" :label="t('grants.account')" />
      </el-select>
    </div>
    <div v-if="!tokens.length" class="token-empty">
      <KeyRound :size="26" aria-hidden="true" />
      <strong>{{ t('apiTokens.empty') }}</strong>
      <span>{{ t('apiTokens.emptyHint') }}</span>
    </div>
    <div v-else-if="!visible.length" class="token-empty" role="status">
      {{ t('apiTokens.noResults') }}
      <el-button link type="primary" @click="reset">{{ t('apiTokens.clearFilters') }}</el-button>
    </div>
    <table v-else>
      <thead>
        <tr>
          <th scope="col">{{ t('user.tokenName') }}</th>
          <th v-if="showResources" scope="col">{{ t('grants.range') }}</th>
          <th scope="col">{{ t('apiTokens.access') }}</th>
          <th scope="col">{{ t('user.tokenExpires') }}</th>
          <th scope="col">{{ t('user.tokenLastUsed') }}</th>
          <th scope="col">{{ t('common.status') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="{ row, status, position } in visible" :key="row.id">
          <th scope="row">
            <bdi>{{ row.name }}</bdi>
            <code v-if="row.prefix">{{ credentialPreview(row.prefix) }}</code>
            <small v-if="row.createTime">{{ t('apiTokens.created', { time: formatTime(row.createTime) }) }}</small>
          </th>
          <td v-if="showResources" :data-label="t('grants.range')">
            <details v-if="row.resourceMode === 'organizations'">
              <summary>{{ t('grants.count', { count: row.orgIds?.length ?? 0 }) }}</summary>
              <ul tabindex="0" :aria-label="t('grants.organizations')">
                <li v-for="id in row.orgIds" :key="id"><bdi>{{ orgNames[id] || id }}</bdi><code v-if="orgNames[id]">{{ id }}</code></li>
              </ul>
            </details>
            <span v-else>{{ t('grants.account') }}</span>
          </td>
          <td :data-label="t('apiTokens.access')">
            <el-tag v-if="!row.scopes?.length || row.scopes.includes('*')" type="warning" effect="plain" size="small">
              {{ t('user.tokenScopeAll') }}
            </el-tag>
            <span v-else-if="row.scopes.length === 1">{{ scopeLabel(row.scopes[0]) }}</span>
            <details v-else>
              <summary>{{ t('apiTokens.scopeCount', { count: row.scopes.length }) }}</summary>
              <ul tabindex="0" :aria-label="t('apiTokens.access')">
                <li v-for="scope in row.scopes" :key="scope">{{ scopeLabel(scope) }}</li>
              </ul>
            </details>
            <details v-if="row.routes?.length" class="issued-routes">
              <summary>{{ t('apiTokens.routes', { count: row.routes.length }) }}</summary>
              <ul tabindex="0" :aria-label="t('grants.endpoints')">
                <li v-for="route in row.routes" :key="route"><code>{{ route }}</code></li>
              </ul>
            </details>
          </td>
          <td :data-label="t('user.tokenExpires')">
            <span>{{ row.expiresAt ? formatTime(row.expiresAt) : t('user.tokenPermanent') }}</span>
          </td>
          <td :data-label="t('user.tokenLastUsed')">
            <div>
              {{ row.lastUsedAt ? formatTime(row.lastUsedAt) : t('apiTokens.never') }}
              <code v-if="row.lastUsedAt && row.lastUsedIp">{{ row.lastUsedIp }}</code>
            </div>
          </td>
          <td :data-label="t('common.status')">
            <div v-if="status === 'enable' || status === 'disable'" class="token-switch">
              <el-switch :model-value="status === 'enable'" :loading="!!row._statusLoading"
                :aria-label="`${t('common.status')} · ${row.name} · ${position}`"
                :disabled="!editable || !!row._statusLoading || (quotaFull && status === 'disable')" @change="emit('toggle', row, $event)" />
              <span>{{ t(statuses[status]) }}</span>
              <ActionMark :show="completed(row.id)" />
            </div>
            <el-tag v-else type="info" size="small">{{ t(statuses[status] || 'accountFeedback.statusUnavailable') }}</el-tag>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { KeyRound } from 'lucide-vue-next'
import { Search } from '@element-plus/icons-vue'
import ActionMark from '@/components/common/ActionMark.vue'
import { credentialPreview } from '@/utils/credentialDisplay'
import { tokenState } from './tokenAccess'

const props = defineProps({
  tokens: { type: Array, required: true },
  showResources: Boolean,
  orgNames: { type: Object, default: () => ({}) },
  clock: Number,
  editable: Boolean,
  quotaFull: Boolean,
  scopeLabel: Function,
  formatTime: Function,
  completed: Function
})
const emit = defineEmits(['toggle'])
const { t } = useI18n()
const statuses = {
  all: 'apiTokens.allStatuses', enable: 'common.enabled', disable: 'common.disabled',
  expired: 'user.tokenExpired', revoked: 'user.tokenRevoked'
}
const state = ref('all')
const resource = ref('any')
const keyword = ref('')
const visible = computed(() => {
  const search = keyword.value.trim().toLowerCase()
  return props.tokens.map((row, index) => ({ row, status: tokenState(row, props.clock), position: index + 1 }))
    .filter(({ row, status }) => (state.value === 'all' || status === state.value) &&
      (resource.value === 'any' || (row.resourceMode || 'account') === resource.value) &&
      (!search || [row.name, row.prefix, ...(row.orgIds || []).map(id => props.orgNames[id] || id)]
        .some(text => text?.toLowerCase().includes(search))))
})
function reset() {
  state.value = 'all'
  resource.value = 'any'
  keyword.value = ''
}
</script>

<style scoped>
.token-table { container-type: inline-size; font-size: 13px; line-height: 1.55; }
.token-filters, .token-switch { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.token-filters { margin-bottom: 14px; }
.token-filters .el-input { width: min(100%, 320px); }
.token-filters .el-select { width: 150px; }
.issued-routes { margin-top: 4px; }
.token-empty {
  display: grid;
  justify-items: center;
  gap: 8px;
  padding: 52px 16px;
  text-align: center;
  color: var(--ui-muted);
  background: var(--el-fill-color-lighter);
  border: 1px dashed var(--ui-border);
  border-radius: var(--ui-radius);
}
.token-empty strong { color: var(--ui-text); font-size: 15px; }
.token-empty svg { color: var(--el-color-primary); margin-bottom: 4px; }
table { width: 100%; table-layout: fixed; border-spacing: 0; text-align: start; font-variant-numeric: tabular-nums; }
th, td { padding: 15px 12px; vertical-align: top; text-align: start; border-bottom: 1px solid var(--ui-border); overflow-wrap: anywhere; }
thead th { padding-block: 10px; background: var(--el-fill-color-light); color: var(--el-text-color-regular); font-weight: 500; }
thead th:first-child { width: 26%; border-start-start-radius: var(--ui-radius); }
thead th:last-child { width: 155px; border-start-end-radius: var(--ui-radius); }
tbody th { font-weight: 600; font-size: 14px; }
tbody tr:hover { background: var(--el-fill-color-lighter); }
code, small { display: block; color: var(--ui-muted); font-weight: 400; font-size: 12px; margin-top: 3px; }
summary { cursor: pointer; color: var(--el-text-color-regular); text-decoration: underline dotted; text-underline-offset: 4px; }
ul { list-style: none; max-height: 200px; overflow: auto; margin: 6px 0 0; padding: 0; }
li { padding: 3px 0; }
.token-switch { margin-block: -6px; }
@container (max-width: 900px) {
  table, tbody, tr, th { display: block; }
  thead { display: none; }
  tr { padding: 12px; border: 1px solid var(--ui-border); border-radius: var(--ui-radius); }
  tr + tr { margin-top: 12px; }
  th, td { border: 0; padding: 6px 0; }
  td { display: grid; grid-template-columns: minmax(72px, 30%) minmax(0, 1fr); gap: 10px; align-items: baseline; }
  td::before { content: attr(data-label); color: var(--ui-muted); }
  td > * { justify-self: start; }
  th { padding: 0 0 10px; margin-bottom: 5px; border-bottom: 1px solid var(--ui-border); }
}
@container (max-width: 490px) {
  .token-filters .el-input, .token-filters .el-select { width: 100%; }
}
</style>
