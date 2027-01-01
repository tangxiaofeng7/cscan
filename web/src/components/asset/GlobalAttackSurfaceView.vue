<template>
  <div class="global-attack-surface-view">
    <header class="workbench-header">
      <div class="header-left">
        <el-button v-if="targetId" link class="back-button" :aria-label="$t('asset.attackSurface.targetView')" @click="backToTargets">
          <el-icon><ArrowLeft /></el-icon>
        </el-button>
        <TargetSwitcher v-if="targetId" :key="targetId" :target-id="targetId" :target-name="target?.targetValue" @select="switchTarget" />
        <div v-else-if="!targetId">
          <h1>{{ $t('asset.attackSurface.title') }}</h1>
          <p>{{ $t('asset.attackSurface.subtitle') }}</p>
        </div>

        <template v-if="targetId && target">
          <el-tag v-if="target.archived" type="warning" size="small">{{ label('archived') }}</el-tag>
          <span v-if="target.colorTag" class="color-dot" :style="{ background: target.colorTag }" />
          <TargetStatusBadge :status="target.relatedTaskStatus || ''" />
          <el-tag v-for="label in (target.labels || []).slice(0, 5)" :key="label" size="small">{{ label }}</el-tag>
        </template>
      </div>

      <div class="header-actions">
        <span v-if="target?.lastScanTime" class="last-scan">{{ formatRelativeTime(target.lastScanTime, $i18n.locale) }}</span>
        <el-button v-if="targetId && target" circle :aria-label="$t('asset.targetView.editTarget')" @click="openSettings(false)">
          <el-icon><Setting /></el-icon>
        </el-button>
        <el-button v-if="!targetId" @click="backToTargets">{{ $t('asset.attackSurface.targetView') }}</el-button>
      </div>
    </header>

    <div v-if="targetId && target" class="registration-summary">
      <RegistrationNotice :registration="target.registration" />
      <el-button v-if="canRegister" type="primary" :plain="hasRegistration(target.registration)" @click="openSettings(true)">
        {{ label(hasRegistration(target.registration) ? 'editRegistration' : 'addRegistration') }}
      </el-button>
    </div>
    <div v-if="target?.memo" class="target-memo">{{ target.memo }}</div>

    <section class="metrics-section">
      <div v-if="statsStatus === 'loading' && metrics.length === 0" class="metrics-loading" v-loading="true" />
      <el-alert v-else-if="statsStatus === 'missing'" :title="label('targetMissing')" type="warning" show-icon :closable="false" />
      <el-alert
        v-else-if="statsStatus === 'forbidden'"
        :title="$t('asset.attackSurface.statsForbidden')"
        type="warning"
        show-icon
        :closable="false"
      />
      <el-alert
        v-else-if="statsStatus === 'error'"
        :title="$t('asset.attackSurface.statsLoadFailed')"
        type="error"
        show-icon
        :closable="false"
      >
        <template #default>
          <el-button link type="primary" @click="fetchStats()">{{ $t('asset.attackSurface.retry') }}</el-button>
        </template>
      </el-alert>
      <span v-else-if="!metrics.length">{{ $t('common.noData') }}</span>
      <div v-else class="metric-list">
        <button
          v-for="metric in metrics"
          :key="metric.key"
          type="button"
          class="metric-bubble"
          :aria-pressed="selectedMetricKey === metric.key"
          :title="distinctMetrics.has(metric.key) ? label('distinctCount') : undefined"
          :class="[{ active: selectedMetricKey === metric.key }, `tone-${metric.tone || 'info'}`]"
          @click="drillDown(metric)"
        >
          <span class="metric-label">{{ metricLabel(metric) }}</span>
          <strong>{{ metric.value ?? 0 }}</strong>
        </button>
      </div>
    </section>

    <el-alert
      v-if="inventoryDiagnostic"
      :title="inventoryDiagnostic"
      type="error"
      show-icon
      :closable="false"
      class="diagnostic"
    />

    <el-alert v-if="metricBlocked && !['loading', 'idle', 'missing'].includes(statsStatus)"
      type="warning" :closable="false" :title="label('scopeUnavailable')">
      <el-button link type="primary" @click="syncUrl('service')">{{ label('clearMetric') }}</el-button>
    </el-alert>
    <p v-if="!metricBlocked && distinctMetrics.has(selectedMetricKey)" class="target-memo">{{ label('distinctCount') }}</p>
    <p v-if="!targetId && activeTab === 'service' && !route.query.metric && route.query.summary === 'new24h'"
      class="target-memo">{{ t('dashboard.newAssetScope') }}</p>
    <el-alert v-if="riskTargetMissing" class="risk-target-missing" type="warning" :closable="false"
      :title="t('asset.attackSurface.riskTargetMissing')">
      <el-button link type="primary" @click="clearMissingTarget">{{ t('asset.attackSurface.clearRiskTarget') }}</el-button>
    </el-alert>
    <AttackSurfaceInventory v-if="!metricBlocked && !riskTargetMissing && statsStatus !== 'missing'"
      ref="inventoryRef"
      v-model="activeTab"
      :target-id="targetId"
      :initial-status="vulStatus"
      :risk-filters="vulPanel"
      :metric-filters="metricFilters"
      :reset-key="inventoryResetKey"
      @manual-tab-change="handleManualTabChange"
      @status-change="setVulStatus"
      @filters-applied="setVulStatus(vulStatus, $event)"
      @data-changed="fetchStats(true)"
    />

    <TargetSettingsDrawer
      v-if="targetId"
      v-model="settingsOpen"
      :meta="target"
      :registration-only="registrationOnly"
      @saved="settingsSaved"
      @recheck="id => id === targetId && refreshWorkbench(captureArchiveAccess())"
      @rediscovered="fetchStats(true)"
      @deleted="backToTargets"
    />
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { successfulResponse } from '@/composables/useReadState'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Setting } from '@element-plus/icons-vue'
import { getAssetStat } from '@/api/asset'
import { useUserStore } from '@/stores/user'
import { useArchiveAccess } from './useArchiveAccess'
import { hasRegistration } from './registrationReview'
import { useInventoryText } from '@/i18n/review-inventory'
import { formatRelativeTime } from './targetViewUtils'
import AttackSurfaceInventory from './AttackSurfaceInventory.vue'
import TargetSettingsDrawer from './TargetSettingsDrawer.vue'
import TargetStatusBadge from './TargetStatusBadge.vue'
import RegistrationNotice from './RegistrationNotice.vue'
import TargetSwitcher from './TargetSwitcher.vue'
import { readRiskFilter, riskPanel, riskTargetStore, writeRiskFilter } from './riskFilters'

const OUTER_TABS = new Set(['service', 'dir', 'js', 'sensitive', 'vuln'])
const LEGACY_SERVICE_TABS = new Set(['subdomain', 'host', 'port', 'ip', 'app', 'status', 'tls'])

const props = defineProps({
  autoOpenSettings: { type: Boolean, default: false },
})
const emit = defineEmits(['settings-opened'])
const route = useRoute()
const router = useRouter()
const { t, te } = useI18n()
const label = useInventoryText()
const distinctMetrics = new Set(['exposure.subdomains', 'exposure.ips', 'exposure.ports'])

const targetId = computed(() => String(route.query.targetId || '').trim())
const vulStatus = computed(() => readRiskFilter(route.query))
const riskTargets = riskTargetStore()
const vulPanel = computed(() => riskPanel(vulStatus.value, {
  authority: riskTargets.read(route.query.riskRef), severity: route.query.riskSeverity,
  status: route.query.riskStatus, reverifyStatus: route.query.riskReverifyStatus
}))
const activeTab = ref(validTab(route.query.tab))
// A missing session reference must never turn a filtered list or export into an unrestricted one.
const riskTargetMissing = computed(() => activeTab.value === 'vuln' &&
  Object.hasOwn(route.query, 'riskRef') && !vulPanel.value.authority)
const selectedMetricKey = ref('')
const metricFilters = ref({})
const metrics = ref([])
const target = ref(null)
const statsStatus = ref('idle')
const settingsOpen = ref(false)
const registrationOnly = ref(false)
const user = useUserStore()
const { captureArchiveAccess } = useArchiveAccess()
const canRegister = computed(() => user.isAdmin && user.canAccess?.('/asset-management/space-search', true) &&
  target.value && !target.value.archived && statsStatus.value === 'success')
const inventoryRef = ref()
const inventoryResetKey = ref(0)
const inventoryDiagnostic = ref('')
let statsRequestSeq = 0
const metricBlocked = computed(() => {
  if (!Object.hasOwn(route.query, 'metric')) return false
  const key = route.query.metric
  return !key || typeof key !== 'string' || statsStatus.value !== 'success' ||
    selectedMetricKey.value !== key || !validMetric(metrics.value.find(item => item.key === key))
})

function validMetric(metric) {
  const filters = metric?.drilldown?.filters
  if (!OUTER_TABS.has(metric?.drilldown?.tab) || !filters || typeof filters !== 'object' || Array.isArray(filters)) return false
  const count = Object.keys(filters).length
  if (metric.key === 'exposure.sites') return count === 1 && metric.drilldown.tab === 'service' && filters.webOnly === true
  if (metric.key === 'exposure.screenshots') return count === 1 && metric.drilldown.tab === 'service' && filters.hasScreenshot === true
  if (metric.key === 'risk.sensitiveInfo') return count === 1 && metric.drilldown.tab === 'sensitive' && filters.sensitiveOnly === true
  if (count) return false
  if (distinctMetrics.has(metric.key)) return metric.drilldown.tab === 'service'
  return ({ 'exposure.dirs': 'dir', 'exposure.js': 'js', 'risk.vulnTotal': 'vuln' })[metric.key] === metric.drilldown.tab
}

function validTab(tab) {
  const value = String(tab || '').trim()
  if (LEGACY_SERVICE_TABS.has(value)) return 'service'
  return OUTER_TABS.has(value) ? value : 'service'
}

function routeMatches(tab, metric = '') {
  return String(route.query.tab || '') === tab
    && String(route.query.metric || '') === metric
    && !route.query.serviceTab
}

function isForbidden(error) {
  return error?.response?.status === 403 || Number(error?.status || error?.code) === 403
}

function metricLabel(metric) {
  if (metric.labelKey && te(metric.labelKey)) return t(metric.labelKey)
  return metric.label || metric.labelKey || metric.key
}

function workbenchQuery(tab = activeTab.value, metric = selectedMetricKey.value) {
  const query = { view: 'global', tab: validTab(tab) }
  if (targetId.value) query.targetId = targetId.value
  if (metric) query.metric = metric
  if (tab === 'vuln' && !metric) writeRiskFilter(query, vulStatus.value, vulPanel.value, riskTargets)
  return query
}

function setVulStatus(status, panel = vulPanel.value) {
  if (activeTab.value !== 'vuln') return
  const query = { ...route.query }
  writeRiskFilter(query, status, panel, riskTargets)
  router.replace({ path: route.path, query }).catch(() => {})
}

function clearMissingTarget() {
  const query = { ...route.query }
  delete query.riskRef
  router.replace({ path: route.path, query }).catch(() => {})
}

function syncUrl(tab = activeTab.value, metric = '') {
  router.replace({
    path: '/asset-management/space-search',
    query: workbenchQuery(tab, metric),
  }).catch(() => {})
}

function restoreFromRoute(refreshLists = false) {
  inventoryDiagnostic.value = ''
  const routeTab = validTab(route.query.tab)
  const metricKey = String(route.query.metric || '')
  if (!metricKey) {
    // 仅数据变更后重置列表，首次加载和全局刷新由现有清单自行请求。
    if (refreshLists || selectedMetricKey.value || Object.keys(metricFilters.value).length) metricFilters.value = {}
    selectedMetricKey.value = ''
    activeTab.value = routeTab
    if (!riskTargetMissing.value && !Object.hasOwn(route.query, 'metric') && !routeMatches(routeTab)) syncUrl(routeTab)
    return
  }

  const metric = metrics.value.find(item => item.key === metricKey)
  const drilldownTab = String(metric?.drilldown?.tab || '')
  if (!validMetric(metric)) {
    selectedMetricKey.value = ''
    metricFilters.value = {}
    activeTab.value = 'service'
    return
  }

  selectedMetricKey.value = metric.key
  metricFilters.value = { ...(metric.drilldown?.filters || {}) }
  activeTab.value = drilldownTab
  if (!riskTargetMissing.value && !routeMatches(drilldownTab, metric.key)) syncUrl(drilldownTab, metric.key)
}

function openSettings(onlyRegistration) {
  registrationOnly.value = onlyRegistration
  settingsOpen.value = true
}

function settingsSaved() {
  if (registrationOnly.value) settingsOpen.value = false
  return fetchStats(true)
}

function maybeOpenSettings() {
  if (props.autoOpenSettings && target.value) {
    openSettings(false)
    emit('settings-opened')
  }
}

async function fetchStats(refreshLists = false, current) {
  const seq = ++statsRequestSeq
  statsStatus.value = 'loading'
  try {
    const response = await getAssetStat(targetId.value ? { targetId: targetId.value } : {})
    if (seq !== statsRequestSeq) return
    if (current && !current()) throw new Error('Inventory access changed')
    if (!successfulResponse(response)) throw response?.code === 0 ? response.data : response
    if (!Array.isArray(response.data?.metrics)) throw response
    const payload = response.data
    if (payload.target && payload.target.id !== targetId.value) throw new Error('Unexpected target')
    if (targetId.value && (payload.target?.missing || payload.target === null)) {
      metrics.value = []
      target.value = null
      statsStatus.value = 'missing'
      return
    }
    metrics.value = (payload.metrics || []).filter(metric => metric?.applicable === true)
    target.value = payload.target || null
    statsStatus.value = 'success'
    restoreFromRoute(refreshLists)
    maybeOpenSettings()
  } catch (error) {
    if (seq !== statsRequestSeq) return
    metrics.value = []
    target.value = null
    statsStatus.value = isForbidden(error) ? 'forbidden' : 'error'
    if (statsStatus.value === 'forbidden') settingsOpen.value = false
  }
}

function drillDown(metric) {
  const tab = String(metric?.drilldown?.tab || '')
  if (!validMetric(metric)) {
    inventoryDiagnostic.value = label('scopeUnavailable')
    return
  }

  inventoryDiagnostic.value = ''
  selectedMetricKey.value = metric.key
  metricFilters.value = { ...(metric.drilldown?.filters || {}) }
  activeTab.value = tab
  inventoryResetKey.value += 1
  syncUrl(tab, metric.key)
}

function handleManualTabChange(tab) {
  const nextTab = validTab(tab)
  inventoryDiagnostic.value = ''
  selectedMetricKey.value = ''
  metricFilters.value = {}
  activeTab.value = nextTab
  inventoryResetKey.value += 1
  syncUrl(nextTab)
}

function switchTarget(newTargetId) {
  // Keep the drawer mounted until its route guard approves the new record.
  router.replace({
    path: '/asset-management/space-search',
    query: { view: 'global', targetId: newTargetId, tab: 'service' },
  })
}

function backToTargets() {
  router.replace({ path: '/asset-management/space-search', query: {} })
}

watch(targetId, () => {
  settingsOpen.value = false
  target.value = null
  metrics.value = []
  selectedMetricKey.value = ''
  metricFilters.value = {}
  activeTab.value = validTab(route.query.tab)
  inventoryResetKey.value += 1
  fetchStats()
})

watch(
  () => [route.query.tab, route.query.serviceTab, route.query.metric],
  () => {
    // Local tab changes already applied the filters before syncing the URL.
    if (routeMatches(activeTab.value, selectedMetricKey.value)) return
    if (statsStatus.value === 'success' || !Object.hasOwn(route.query, 'metric')) restoreFromRoute()
  }
)

watch(() => props.autoOpenSettings, maybeOpenSettings)

onMounted(fetchStats)
onBeforeUnmount(() => { ++statsRequestSeq })

function refreshWorkbench(current) {
  // 指标下钻须先重新核对范围，核对成功后清单会自动挂载并加载。
  const scoped = Object.hasOwn(route.query, 'metric')
  return Promise.all([fetchStats(false, current), !scoped && inventoryRef.value?.refresh()])
}

usePageRefresh(refreshWorkbench)
</script>

<style scoped lang="scss">
.global-attack-surface-view {
  min-width: 0;
}

.workbench-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: var(--ui-gap);

  .header-left,
  .header-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }

  .header-actions .el-button {
    margin-left: 0;
  }

  h1 {
    margin: 0;
    font-size: 18px;
    color: var(--ui-text);
    font-weight: 600;
    line-height: 1.5;
  }

  p {
    margin: 4px 0 0;
    color: var(--ui-muted);
    font-size: 14px;
    line-height: 1.6;
  }
}

.registration-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px 16px;
  margin-bottom: var(--ui-gap);
  padding: 12px 16px;
  background: var(--el-fill-color-light);
  border-radius: var(--el-border-radius-base);

  .registration-notice { flex: 1 1 240px; }
}
.target-memo {
  overflow-wrap: anywhere;
}

.back-button {
  font-size: 20px;
}

.color-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  flex-shrink: 0;
}

.last-scan,
.target-memo {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.target-memo {
  margin-bottom: 12px;
  padding: 8px 12px;
  border-radius: 6px;
  background: var(--el-fill-color-light);
}

.metrics-section {
  container-type: inline-size;
  margin-bottom: var(--ui-gap);
}

.metrics-loading {
  height: 58px;
}

.metric-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(106px, 100%), 1fr));
  padding: 8px;
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
  background: var(--ui-surface);
  gap: 4px;
}

.metric-bubble {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  justify-content: space-between;
  gap: 6px;
  border: none;
  border-radius: 6px;
  padding: 10px 12px;
  background: transparent;
  color: var(--ui-text);
  font: inherit;
  text-align: left;
  overflow-wrap: anywhere;
  cursor: pointer;
  transition: background-color 0.15s;

  strong {
    font-size: 21px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }

  &:hover,
  &:focus-visible {
    background: var(--el-fill-color-light);
  }

  &.active {
    background: var(--ui-soft);
    box-shadow: inset 0 -2px var(--ui-primary);

    .metric-label {
      color: var(--ui-text);
      font-weight: 500;
    }
  }

  &.tone-danger strong { color: color-mix(in srgb, var(--el-color-danger), var(--ui-text) 18%); }
  &.tone-warning strong { color: color-mix(in srgb, var(--el-color-warning), var(--ui-text) 25%); }
  &.tone-success strong { color: color-mix(in srgb, var(--el-color-success), var(--ui-text) 25%); }
}

.metric-label {
  color: var(--ui-muted);
  font-size: 13px;
  line-height: 1.45;
}

.diagnostic {
  margin-bottom: 12px;
}

@media (max-width: 640px) {
  .workbench-header {
    align-items: flex-start;
    flex-direction: column;
  }
}

@container (max-width: 1010px) {
  .metric-list {
    grid-template-columns: repeat(auto-fit, minmax(19%, 1fr));
    gap: 2px;
  }

  .metric-bubble {
    padding: 8px;
    gap: 4px;

    strong { font-size: 18px; }
  }
}

@container (max-width: 540px) {
  .metric-list { grid-template-columns: repeat(auto-fit, minmax(32%, 1fr)); }
}
</style>
