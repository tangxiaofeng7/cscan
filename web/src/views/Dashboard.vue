<template>
  <div ref="dashboard" class="dashboard" :class="{ compact: firstVisit }">
    <header class="overview-toolbar" :class="{ scrolled: progress > 0 }">
      <time v-if="firstVisit" class="home-heading" :datetime="timestamp.toISOString()">{{ date }}</time>
      <el-dropdown v-else trigger="click" @command="jumpTo">
        <button type="button" class="chapter">
          <span>{{ t('dashboard.' + chapters[active]) }}</span><el-icon><ArrowDown /></el-icon>
        </button>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item v-for="(chapter, index) in chapters" :key="chapter" :command="index"
              :disabled="!data">{{ t('dashboard.' + chapter) }}</el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
      <div class="controls">
        <span v-if="updated" class="timestamp" :class="{ stale: error }">
          {{ t('dashboard.updated', { time: updated }) }}
        </span>
        <el-button v-if="!firstVisit && user.canAccess(taskCreationPaths.task)" type="primary" :icon="Plus" @click="router.push(taskCreationPaths.task)">
          {{ t('dashboard.newTask') }}
        </el-button>
        <button v-if="empty" type="button" class="detail-toggle" :aria-expanded="detailed" @click="toggleDetail">
          <ChartNoAxesCombined :size="16" /> {{ t(detailed ? 'dashboard.hideAnalysis' : 'dashboard.showAnalysis') }}
        </button>
      </div>
      <div class="reading-progress" :style="{ transform: 'scaleX(' + progress + ')' }"></div>
    </header>
      <el-alert v-if="error || partial" type="warning" :closable="false" show-icon
        :title="error ? t(data ? 'dashboard.updateFailed' : 'dashboard.loadFailed') : t('dashboard.partial')">
      <el-button link type="primary" :loading="loading" @click="refresh()">{{ t('asset.attackSurface.retry') }}</el-button>
    </el-alert>
    <el-skeleton v-if="!data && loading" animated :rows="8" class="panel" />
    <template v-if="data">
      <section class="story" :aria-label="t('dashboard.overviewTitle')">
        <WelcomePanel v-if="firstVisit" :time="timestamp" />
        <SystemResources />
        <h2 v-if="firstVisit" class="section-kicker">{{ t('dashboard.overviewTitle') }}</h2>
        <div class="metrics">
          <MetricCard v-for="item in metrics" :key="item.kind" :item="item" :available="user.canAccess(item.route.path)" />
        </div>
        <template v-if="firstVisit">
          <h2 class="section-kicker">{{ t('dashboard.explore') }}</h2>
          <div class="quick-links">
            <router-link v-for="entry in shortcuts" :key="entry.path" :to="entry.path">
              <component :is="entry.icon" :size="22" />
              <ArrowUpRight class="link-arrow" :size="17" />
              <strong>{{ t(entry.title) }}</strong>
              <span>{{ t('dashboard.' + entry.hint) }}</span>
            </router-link>
          </div>
        </template>
        <div v-else class="paired">
          <article class="panel">
            <header>
              <h2>{{ t('dashboard.trend') }}</h2>
              <div class="chart-tools">
                <span>{{ t('dashboard.pastWeek') }}</span>
                <div class="switch-chart">
                  <button v-for="(icon, i) in [DataLine, Histogram]" :key="i" :aria-pressed="bars === !!i"
                    type="button" :title="t(i ? 'dashboard.bar' : 'dashboard.line')" @click="bars = !!i">
                    <el-icon><component :is="icon" /></el-icon>
                  </button>
                </div>
              </div>
            </header>
              <el-empty v-if="!hasTrendData && (unavailable('trend') || trend.length)"
                :description="t('dashboard.unavailable')" :image-size="74" />
              <template v-else-if="trend.length">
                <DashboardChart type="trend" :rows="trend" :bars="bars" />
                <span v-if="trend.some(row => row.completed != null)" class="stat-note">{{ t('dashboard.taskCombinedHint') }}</span>
                <span v-if="missingDays.length" class="stat-note">{{ t('dashboard.trendMissing', { days: missingDays.join(', ') }) }}</span>
              </template>
            <el-empty v-else :description="t('dashboard.noChartData')" :image-size="74" />
          </article>
          <article class="panel">
            <header>
              <h2>{{ t('dashboard.severity') }}</h2>
              <button v-if="canViewAssets" class="more" type="button" :aria-label="t('dashboard.seeAll')" @click="router.push(vulns)">
                <el-icon><ArrowRight /></el-icon>
              </button>
            </header>
              <el-empty v-if="unavailable('vuln')" :description="t('dashboard.unavailable')" :image-size="74" />
              <SeverityRing v-else :data="data" />
          </article>
        </div>
      </section>

      <section v-if="!firstVisit" class="story" :aria-label="t('dashboard.assetsRisk')">
        <div class="paired">
          <article class="panel">
            <header>
              <h2>{{ t('dashboard.exposureTitle') }}</h2>
              <span class="stat-note">{{ t('dashboard.unresolved') }}
                <CountValue :to="sumCounts(data.vulnOpenCritical, data.vulnOpenHigh, data.vulnOpenMedium)" />
              </span>
            </header>
            <ExposureFlow :data="data" />
          </article>
          <article class="panel">
            <header>
              <h2>{{ t('dashboard.yourAssets') }}</h2>
              <button v-if="canViewAssets" class="more" type="button" :aria-label="t('dashboard.browseAssets')" @click="router.push(assets)">
                <el-icon><ArrowRight /></el-icon>
              </button>
            </header>
            <div class="asset-grid">
              <button v-for="item in assetTypes" :key="item.label" type="button" :disabled="!canViewAssets"
                @click="router.push(item.route)">
                <el-icon><component :is="item.icon" /></el-icon>
                <span>{{ t('dashboard.' + item.label) }}</span>
                <CountValue :to="item.value" />
              </button>
            </div>
            <div class="stat-note inventory-scopes">
              {{ t('dashboard.inventoryCountHint') }}
              {{ t('dashboard.newAssetScope') }}
            </div>
          </article>
        </div>
        <div class="triplet">
          <article class="panel">
            <header>
              <h2>{{ t('dashboard.securityScore') }}</h2>
              <el-tooltip :content="t('dashboard.scoreRules')" :trigger="['hover', 'focus']" placement="top" popper-style="max-width: 320px">
                <button class="more" type="button" :aria-label="t('dashboard.scoreRules')"><Info :size="16" /></button>
              </el-tooltip>
            </header>
            <div class="score-row">
              <el-progress class="score" type="circle" :width="78" :stroke-width="7"
                :percentage="score ?? 0" :color="rating?.color" :aria-hidden="score == null">
                <CountValue v-if="score != null" :to="score" />
                <span v-else class="unrated">—</span>
              </el-progress>
              <div class="score-details">
                <b v-if="rating" :style="{ color: rating.color }">{{ t('dashboard.' + rating.label) }}</b>
                <b v-else-if="data.assetTotal == null || data.vulnTotal == null || unavailable('tasks') || unavailable('coverage')">{{ t('dashboard.unavailable') }}</b>
                <b v-else-if="data.evaluated && data.assetTotal">{{ t('dashboard.insufficientEvidence') }}</b>
                <b v-else>{{ t('dashboard.notEvaluated') }}</b>
                <span>{{ t('dashboard.coverage', { assessed: data.evaluatedAssets ?? '—', remaining: data.evaluatedAssets == null || data.assetTotal == null ? '—' : Math.max(0, data.assetTotal - data.evaluatedAssets) }) }}</span>
                <span v-if="data.vulnOpenCritical">{{ t('dashboard.critical') }} <CountValue :to="data.vulnOpenCritical" /></span>
                <span v-if="data.vulnOpenUnknown">{{ t('dashboard.unknown') }} <CountValue :to="data.vulnOpenUnknown" /></span>
                <span v-if="data.vulnAccepted">{{ t('dashboard.accepted') }} <CountValue :to="data.vulnAccepted" /></span>
                <span v-if="data.vulnDeferred">{{ t('vul.deferred') }} <CountValue :to="data.vulnDeferred" /></span>
                <span v-if="data.vulnIgnored">{{ t('vul.statusIgnored') }} <CountValue :to="data.vulnIgnored" /></span>
                <span>{{ t('dashboard.riskOpen') }} <CountValue :to="data.risk?.open ?? data.vulnOpen" /></span>
              </div>
            </div>
            <span v-if="data.risk" class="stat-note">{{ t('dashboard.riskWindow') }}</span>
            <div v-if="data.risk" class="summary-grid">
              <div v-for="entry in riskRows" :key="entry.key">
                <CountValue :to="entry.value" :signed="entry.signed" />
                <span>{{ t('dashboard.' + entry.key) }}</span>
              </div>
            </div>
            <span v-else-if="unavailable('risk')" class="stat-note">{{ t('dashboard.riskUnavailable') }}</span>
          </article>
          <article class="panel">
            <header><h2>{{ t('dashboard.assetChanges') }}</h2><span class="stat-note">{{ t('dashboard.assetWindow') }}</span></header>
            <template v-if="data.asset">
              <div class="summary-grid">
                <div><CountValue :to="data.asset.total" /><span>{{ t('dashboard.assetTotal') }}</span></div>
                <div><CountValue :to="data.asset.newInWindow" signed /><span>{{ t('dashboard.newInWindow') }}</span></div>
                <div><b><CountValue :to="data.asset.growthRate" :precision="2" />%</b><span>{{ t('dashboard.growthRate') }}</span></div>
              </div>
              <div v-if="categories.length" class="categories" :aria-label="t('dashboard.assetsByCategory')">
                <div v-for="[key, count] in categories" :key="key">
                  <span>{{ key || t('dashboard.uncategorized') }}</span>
                  <progress :value="count" :max="data.asset.newInWindow || 1"></progress>
                  <CountValue :to="count" signed />
                </div>
              </div>
            </template>
            <el-empty v-else :description="t(unavailable('asset') ? 'dashboard.unavailable' : 'dashboard.noData')" :image-size="55" />
          </article>
          <article class="panel">
            <header>
              <h2>{{ t('dashboard.cardTask') }}</h2>
              <button v-if="user.canAccess('/task')" class="more" type="button" :aria-label="t('dashboard.tasks')" @click="router.push('/task')">
                <el-icon><ArrowRight /></el-icon>
              </button>
            </header>
            <div class="summary-grid task-grid">
              <div v-for="state in taskStates" :key="state.key">
                <CountValue :to="state.value" :style="{ color: state.color }" />
                <router-link v-if="state.status && state.value != null && user.canAccess('/task')"
                  :to="{ path: '/task', query: { status: state.status } }">{{ t(state.labelKey || 'dashboard.' + state.key) }}</router-link>
                <span v-else :title="state.key === 'taskCombined' ? t('dashboard.taskCombinedHint') : undefined">
                  {{ t(state.labelKey || 'dashboard.' + state.key) }}
                </span>
              </div>
            </div>
            <button class="worker-status" type="button" :disabled="!user.canAccess('/worker')" @click="router.push('/worker')">
              <span>{{ t('dashboard.workersOnline') }} <CountValue :to="data.workerOnline" /></span>
              <span>{{ t('dashboard.workersOffline') }} <CountValue :to="data.workerOffline" /></span>
            </button>
          </article>
        </div>
      </section>

      <section v-if="!firstVisit" class="story" :aria-label="t('dashboard.services')">
        <div class="triplet">
          <article v-for="chart in breakdowns" :key="chart.type" class="panel">
            <header><h2>{{ t('dashboard.' + chart.title) }}</h2></header>
            <DashboardChart v-if="chart.rows?.length" :type="chart.type" :rows="chart.rows" />
            <el-empty v-else :description="t(unavailable(chart.section) ? 'dashboard.unavailable' : 'dashboard.' + chart.empty)" :image-size="74" />
          </article>
        </div>
      </section>
    </template>
    <VersionStatus />
  </div>
</template>

<script setup>
import { computed, ref, watch, shallowRef, onBeforeUnmount, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ChevronDown as ArrowDown, ChevronRight as ArrowRight, Plus,
  ChartSpline as DataLine, ChartColumn as Histogram, Monitor, Network as Connection, Folder, Files, Link,
  Clock, ArrowUpRight, ChartNoAxesCombined, Users, CircleUserRound, Palette, Server, Info
} from 'lucide-vue-next'
import WelcomePanel from '@/components/dashboard/WelcomePanel.vue'
import SystemResources from '@/components/dashboard/SystemResources.vue'
import request from '@/api/request'
import { successfulResponse } from '@/composables/useReadState'
import { useDashboardPolling } from '@/components/dashboard/useDashboardPolling'
import { useUserStore } from '@/stores/user'
import { taskCreationPaths } from '@/config/taskNavigation'
import VersionStatus from '@/components/dashboard/VersionStatus.vue'
import CountValue from '@/components/dashboard/CountValue.vue'
import MetricCard from '@/components/dashboard/MetricCard.vue'
import DashboardChart from '@/components/dashboard/DashboardChart.vue'
import SeverityRing from '@/components/dashboard/SeverityRing.vue'
import ExposureFlow from '@/components/dashboard/ExposureFlow.vue'
import { normalizeSummary, sumCounts, securityScore, taskStatusRows, taskTrendRows } from '@/components/dashboard/summary'
import { useDashboardStory } from '@/components/dashboard/useDashboardStory'

const router = useRouter()
const { t, locale } = useI18n()
const user = useUserStore()
const data = shallowRef(null)
const detailed = ref(false)
const partial = computed(() => !!data.value?.unavailable?.length)
const unavailable = section => data.value?.unavailable?.includes(section)
const trend = computed(() => taskTrendRows(data.value))
const empty = computed(() => {
  const d = data.value
  if (!d || partial.value) return false
  const totals = [d.assetTotal, d.asset?.total, d.assetNew, d.vulnTotal, d.vulnOpen, d.risk?.open, d.taskTotal,
    d.taskSuccess, d.taskLegacyCompleted, d.taskUnverified, d.taskCompleted,
    d.workerOnline, d.workerOffline, d.siteCount, d.domainCount, d.ipCount, d.portCount, d.dirScans]
  return !totals.some(Boolean) && !trend.value.some(row => Object.values(row).some(n => Number.isFinite(n) && n > 0))
    && !d.topApp?.length && !d.topService?.length && !d.topPorts?.length
})
const firstVisit = computed(() => empty.value && !detailed.value)
const shortcuts = computed(() => [
  { path: '/profile', icon: CircleUserRound, title: 'auth.personalCenter', hint: 'profileHint' },
  { path: '/user', icon: Users, title: 'navigation.userManagement', hint: 'userHint', admin: true },
  { path: '/settings-branding', icon: Palette, title: 'navigation.brandingConfig', hint: 'brandHint', admin: true },
  { path: '/worker', icon: Server, title: 'navigation.workerNodes', hint: 'nodeHint' }
].filter(item => (!item.admin || user.isAdmin) && user.canAccess(item.path)))
const error = ref(false)
const loading = ref(false)
const timestamp = ref()
const date = computed(() => timestamp.value?.toLocaleDateString(locale.value, {
  month: 'long', day: 'numeric', weekday: 'short'
}))
const updated = computed(() => timestamp.value?.toLocaleTimeString(locale.value, { hour12: false }))
const bars = ref(false)
const dashboard = ref()
const { chapters, active, progress, jumpTo, scrollToStart, observeSections } = useDashboardStory(dashboard)

function toggleDetail() {
  scrollToStart()
  detailed.value = !detailed.value
}
watch(firstVisit, () => {
  if (data.value) observeSections()
}, { flush: 'post' })

const assets = { path: '/asset-management/space-search' }
const tab = (name, scope = {}) => ({ ...assets, query: { view: 'global', tab: name, ...scope } })
const vulns = { ...assets, query: { view: 'global', tab: 'vuln', status: 'open' } }
const canViewAssets = computed(() => user.canAccess(assets.path))
const metrics = computed(() => {
  const d = data.value
  return [
    { kind: 'assets', label: t('dashboard.totalAssets'), count: d.assetTotal, note: t('dashboard.thisWeekAdded'), detail: d.asset?.newInWindow, signed: true, route: tab('service') },
    { kind: 'risk', label: t('dashboard.riskOpen'), count: d.vulnOpen, note: t('dashboard.criticalRisks'), detail: sumCounts(d.vulnOpenCritical, d.vulnOpenHigh), route: vulns },
    { kind: 'tasks', label: t('dashboard.tasks'), count: d.taskTotal, note: t('dashboard.running'), detail: d.taskRunning, route: { path: '/task' } },
    { kind: 'nodes', label: t('dashboard.workersOnline'), count: d.workerOnline, note: t('dashboard.workersOffline'), detail: d.workerOffline, route: { path: '/worker' } }
  ]
})
const hasTrendData = computed(() => trend.value.some(row => Object.values(row).some(Number.isFinite)))
const missingDays = computed(() => trend.value.filter(row => Object.values(row).includes(null)).map(row => row.name))
const assetTypes = computed(() => [
  { icon: Link, label: 'domainLabel', value: data.value.domainCount, route: tab('service', { metric: 'exposure.subdomains' }) },
  { icon: Monitor, label: 'ipLabel', value: data.value.ipCount, route: tab('service', { metric: 'exposure.ips' }) },
  { icon: Connection, label: 'portLabel', value: data.value.portCount, route: tab('service', { metric: 'exposure.ports' }) },
  { icon: Files, label: 'siteLabel', value: data.value.siteCount, route: tab('service', { metric: 'exposure.sites' }) },
  { icon: Folder, label: 'cardDir', value: data.value.dirScans, route: tab('dir') },
  // 清单的 timeRange 按更新时间过滤，不能代替首次发现时间。
  { icon: Clock, label: 'lastDayAdded', value: data.value.assetNew, route: tab('service', { summary: 'new24h' }) }
])
const categories = computed(() => Object.entries(data.value.asset?.byCategory || {}).sort((a, b) => b[1] - a[1]))
const riskRows = computed(() => [
  { key: 'newInWindow', value: data.value.risk.newInWindow },
  { key: 'fixEvents', value: data.value.risk.fixedInWindow },
  { key: 'riskNetChange', value: data.value.risk.netChange, signed: true }
])
const taskStates = computed(() => taskStatusRows(data.value))
const breakdowns = computed(() => [
  { type: 'ports', title: 'portTop10', empty: 'noPortData', section: 'topPorts', rows: data.value.topPorts },
  { type: 'services', title: 'coreService', empty: 'noServiceData', section: 'topService', rows: data.value.topService },
  { type: 'apps', title: 'fingerprintCategory', empty: 'noFingerprintData', section: 'topApp', rows: data.value.topApp }
])

const score = computed(() => securityScore(data.value))
const rating = computed(() => {
  if (score.value == null) return null
  if (score.value >= 90) return { label: 'scoreExcellent', color: '#0cab8b' }
  if (score.value >= 70) return { label: 'scoreGood', color: '#3979ff' }
  if (score.value >= 50) return { label: 'scoreWarning', color: '#d99016' }
  return { label: 'scoreDanger', color: '#ef536b' }
})

let disposed = false, requestId = 0
useDashboardPolling(refresh)
async function refresh(force = false) {
  if (loading.value && !force) return
  const id = ++requestId
  loading.value = true
  try {
    const result = await request.post('/dashboard/summary', {})
    if (disposed || id !== requestId) return
    if (!successfulResponse(result)) throw result?.code === 0 ? result.data : result
    const payload = result.data ?? result
    // A missing overview must not be shown as a new, empty workspace.
    for (const key of ['assetTotal', 'taskTotal', 'vulnOpen', 'workerOnline']) {
      if (!Number.isSafeInteger(payload[key]) || payload[key] < 0) throw new Error('Invalid dashboard summary')
    }
    const first = !data.value
    data.value = normalizeSummary(payload)
    const generated = Date.parse(payload.generatedAt)
    timestamp.value = Number.isFinite(generated) ? new Date(generated) : new Date()
    error.value = false
    if (first && !firstVisit.value) {
      await nextTick()
      if (!disposed) observeSections()
    }
  } catch (reason) {
    if (disposed || id !== requestId) return
    if ([401, 403].includes(reason?.response?.status ?? reason?.code)) {
      data.value = null
      timestamp.value = undefined
      detailed.value = false
    }
    error.value = true
  } finally {
    if (id === requestId) loading.value = false
  }
}
onBeforeUnmount(() => {
  disposed = true
})
</script>

<style scoped lang="scss" src="./dashboard.scss"></style>
<style scoped>
.panel .inventory-scopes { text-align: left; line-height: 1.5; }
.summary-grid.task-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(88px, 100%), 1fr));
  align-items: start;
  overflow-wrap: anywhere;
}
.task-grid a { color: var(--ui-primary); text-underline-offset: 3px; }
.task-grid a:hover, .task-grid a:focus-visible { text-decoration: underline; }
</style>
