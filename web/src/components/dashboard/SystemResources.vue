<template>
  <article class="panel system-resources" :aria-label="t('dashboard.resources.title')">
    <header>
      <h2>{{ t('dashboard.resources.title') }}</h2>
      <div v-if="data" class="node-info" :title="sampleTime(data.host)">
        <Server :size="14" aria-hidden="true" />
        <span>{{ t('dashboard.resources.host') }}</span>
        <span v-if="data.host.name" class="node-name">{{ data.host.name }}</span>
        <span v-if="uptime(data.host)" class="uptime">{{ uptime(data.host) }}</span>
      </div>
    </header>
    <template v-if="data">
      <ResourceGauges :node="data.host" />
      <div v-if="data.workers.length" class="workers">
        <div class="worker-grid labels">
          <span>Worker ({{ data.workers.length }})</span>
          <span v-for="reading in data.host.readings" :key="reading.key">
            {{ t('dashboard.resources.' + reading.key) }}
          </span>
        </div>
        <div v-for="worker in visibleWorkers" :key="worker.name" class="resource-worker">
          <button class="worker-grid worker-row" type="button" :aria-expanded="expanded === worker.name"
            :disabled="!worker.online" :title="sampleTime(worker)"
            @click="expanded = expanded === worker.name ? null : worker.name">
            <span class="worker-name">
              <ChevronRight :size="15" aria-hidden="true" />
              <span class="status-dot" :class="{ offline: !worker.online }" role="img"
                :aria-label="t(worker.online ? 'dashboard.online' : 'dashboard.offline')" />
              <span class="node-name" :title="worker.name">{{ worker.name }}</span>
              <span v-if="!worker.online">{{ t('dashboard.offline') }}</span>
            </span>
            <span v-for="reading in worker.readings" :key="reading.key" class="reading" :class="reading.tone">
              <span class="metric-title">{{ t('dashboard.resources.' + reading.key) }}</span>
              <span class="track"><span :style="{ width: (reading.value ?? 0) + '%' }" /></span>
              <b>{{ reading.label }}</b>
            </span>
          </button>
          <div v-if="expanded === worker.name && worker.online" class="worker-detail">
            <div class="node-info">
              <span>{{ sampleTime(worker) }}</span>
              <span v-if="uptime(worker)" class="uptime">{{ uptime(worker) }}</span>
            </div>
            <ResourceGauges :node="worker" />
          </div>
        </div>
        <button v-if="data.workers.length > previewCount" type="button" class="toggle-workers"
          :aria-expanded="showAll" @click="showAll = !showAll">
          {{ showAll ? t('dashboard.resources.less') : t('dashboard.resources.more', data.workers.length - previewCount) }}
          <ChevronDown :size="14" aria-hidden="true" />
        </button>
      </div>
      <p v-if="data.workersUnavailable" class="notice" role="status">{{ t('dashboard.resources.workersFailed') }}</p>
      <p v-else-if="!data.workers.length" class="no-workers">{{ t('dashboard.resources.noWorkers') }}</p>
    </template>
    <div v-else-if="failed" class="notice" role="status">
      {{ t('dashboard.resources.failed') }}
      <button type="button" @click="refresh">{{ t('asset.attackSurface.retry') }}</button>
    </div>
    <el-skeleton v-else animated :rows="3" />
  </article>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown, ChevronRight, Server } from 'lucide-vue-next'
import ResourceGauges from './ResourceGauges.vue'
import { useSystemResources } from './useSystemResources'

const { t, locale } = useI18n()
const { data, failed, refresh } = useSystemResources()
const expanded = ref(null)
const showAll = ref(false)
const previewCount = 3
const visibleWorkers = computed(() => showAll.value ? data.value?.workers : data.value?.workers.slice(0, previewCount))
watch(visibleWorkers, workers => {
  if (!workers?.some(node => node.online && node.name === expanded.value)) expanded.value = null
})

function sampleTime(node) {
  const date = new Date(node.sampledAt)
  if (!Number.isFinite(date.getTime())) return ''
  const time = date.toLocaleTimeString(locale.value, { hour12: false })
  return t(node === data.value.host ? 'dashboard.updated' : 'dashboard.resources.heartbeat', { time })
}

function uptime(node) {
  const seconds = node.resources.uptimeSeconds
  if (!Number.isSafeInteger(seconds) || seconds <= 0) return ''
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor(seconds / 3600) % 24
  const minutes = Math.floor(seconds / 60) % 60
  if (days) return t('dashboard.resources.uptimeDays', { days, hours })
  if (hours) return t('dashboard.resources.uptimeHours', { hours, minutes })
  return minutes ? t('dashboard.resources.uptimeMinutes', { minutes }) : t('dashboard.resources.uptimeShort')
}
</script>

<style scoped>
.system-resources {
  --normal: #087b57;
  --warning: #ad6207;
  --danger: #cf384f;
  font-variant-numeric: tabular-nums;
}
html.dark .system-resources {
  --normal: #40dba6;
  --warning: #ffbe63;
  --danger: #ff7b8e;
}
.system-resources :deep(.normal) { --tone: var(--normal); }
.system-resources :deep(.warning) { --tone: var(--warning); }
.system-resources :deep(.danger) { --tone: var(--danger); }
.system-resources :deep(.unknown) { --tone: var(--ui-muted); }
header, .node-info, .worker-name, .reading, .notice, .toggle-workers {
  display: flex;
  align-items: center;
  gap: 8px;
}
header { flex-wrap: wrap; justify-content: space-between; min-height: 28px; }
h2 { font-weight: 600; font-size: 15px; }
.node-info, .no-workers, .notice, .labels { color: var(--ui-muted); font-size: 12px; }
.node-info { min-width: 0; gap: 6px; }
.node-info > :not(.node-name), .worker-name > :not(.node-name) { flex: none; }
.node-name { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.uptime::before { content: '·'; margin-inline-end: 6px; }
.workers, .no-workers { border-top: 1px solid var(--ui-border); }
.no-workers { padding-top: 12px; }
button {
  color: inherit;
  font: inherit;
  border: 0;
  border-radius: 6px;
  background: transparent;
}
button:enabled { cursor: pointer; }
button:enabled:hover, button[aria-expanded=true].worker-row { background: var(--ui-bg); }
.worker-grid {
  display: grid;
  align-items: center;
  grid-template-columns: minmax(0, 1.25fr) repeat(3, minmax(0, 1fr));
  text-align: left;
  width: 100%;
  gap: 8px;
  padding: 0 10px;
}
.labels { min-height: 34px; padding-top: 6px; }
.labels > span:not(:first-child) { text-align: center; }
.worker-row { min-height: 37px; }
.worker-name { gap: 7px; min-width: 0; }
.worker-name svg, .worker-row:disabled { color: var(--ui-muted); }
.worker-row[aria-expanded=true] svg { transform: rotate(90deg); }
.worker-row:disabled svg { visibility: hidden; }
.status-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--normal); }
.status-dot.offline { background: var(--ui-muted); }
.reading { justify-content: center; gap: 10px; }
.reading b { min-width: 37px; text-align: right; font-weight: 550; font-size: 12px; color: var(--tone); }
.track { width: min(52%, 116px); height: 5px; background: var(--ui-soft); border-radius: 4px; overflow: hidden; }
.track span { display: block; height: 100%; background: var(--tone); border-radius: inherit; }
.metric-title { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.worker-detail { padding-block: 12px; border-bottom: 1px solid var(--ui-border); }
.worker-detail .node-info { justify-content: center; flex-wrap: wrap; margin-bottom: 14px; }
.toggle-workers, .notice button { color: var(--ui-primary); font-size: 12px; padding: 6px 10px; }
.toggle-workers { margin: 4px auto 0; }
.toggle-workers[aria-expanded=true] svg { transform: rotate(180deg); }
.notice { color: var(--warning); }
@container (max-width: 660px) {
  .worker-grid { padding-inline: 4px; grid-template-columns: minmax(0, 1.6fr) repeat(3, minmax(0, 1fr)); }
  .track { display: none; }
  .reading b { text-align: center; }
  .node-info { font-size: 11px; }
}
@container (max-width: 450px) {
  .labels { display: flex; }
  .labels span:not(:first-child) { display: none; }
  .worker-grid.worker-row { grid-template-columns: repeat(3, minmax(0, 1fr)); padding-block: 8px; }
  .worker-name { grid-column: 1 / -1; }
  .reading { gap: 4px; }
  .metric-title { position: static; width: auto; height: auto; clip-path: none; font-size: 11px; color: var(--ui-muted); }
  .reading b { min-width: 0; }
}
</style>
