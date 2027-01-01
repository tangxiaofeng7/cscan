<template>
  <div class="flow-container">
    <div class="flow">
      <ul class="endpoints">
        <li v-for="item in items" :key="item.name">
          <button type="button" :disabled="!item.route || !user.canAccess(item.route.path)" @click="$router.push(item.route)">
            <span>{{ $t('dashboard.' + item.name) }}</span>
            <CountValue :to="item.value" />
            <ChevronRight :size="15" aria-hidden="true" />
          </button>
        </li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { ChevronRight } from 'lucide-vue-next'
import { useUserStore } from '@/stores/user'
import CountValue from './CountValue.vue'
import { sumCounts, taskCompletionRows } from './summary'

const props = defineProps({ data: { type: Object, required: true } })
const user = useUserStore()
const risks = (status, extra = {}) => ({ path: '/asset-management/space-search', query: { view: 'global', tab: 'vuln', status, ...extra } })
const tab = (name, extra = {}) => ({ path: '/asset-management/space-search', query: { view: 'global', tab: name, ...extra } })
const completed = computed(() => {
  const [entry] = taskCompletionRows(props.data)
  return { name: entry.key, value: entry.value, route: entry.status ? { path: '/task', query: { status: entry.status } } : null }
})
const items = computed(() => [
  { name: 'exposedPorts', value: props.data.portCount, route: tab('service', { metric: 'exposure.ports' }) },
  { name: 'exposedSites', value: props.data.siteCount, route: tab('service', { metric: 'exposure.sites' }) },
  { name: 'sensitiveDirs', value: props.data.dirScans, route: tab('dir') },
  completed.value,
  { name: 'ringVulns', value: props.data.vulnTotal, route: tab('vuln') },
  { name: 'riskFixed', value: props.data.vulnFixed, route: risks('fixed') },
  { name: 'criticalRisks', value: sumCounts(props.data.vulnOpenCritical, props.data.vulnOpenHigh), route: risks('open', { criticalOrHigh: '1' }) },
  { name: 'ringOpen', value: props.data.vulnOpen, route: risks('open') }
])
</script>

<style scoped>
.flow-container { container-type: inline-size; flex: 1; }
.flow { display: grid; height: 100%; }
.endpoints {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  column-gap: clamp(16px, 5cqw, 36px);
  list-style: none;
  margin: 0;
  padding: 0;
}
.endpoints li:nth-child(n+3) { border-top: 1px solid var(--ui-border); }
.endpoints button {
  display: flex;
  align-items: center;
  width: 100%;
  height: 100%;
  min-height: 40px;
  gap: 6px;
  border: 0;
  background: none;
  text-align: left;
  padding: 6px;
  overflow-wrap: anywhere;
  color: var(--ui-muted);
  font: inherit;
  border-radius: 6px;
}
.endpoints button:enabled:hover { background: var(--ui-soft); color: var(--ui-text); cursor: pointer; }
.endpoints button:disabled .lucide { visibility: hidden; }
.endpoints .lucide { flex-shrink: 0; }
.endpoints .count-value { margin-left: auto; font-weight: 600; color: var(--ui-text); }
@container (max-width: 405px) {
  .endpoints { grid-template-columns: minmax(0,1fr); }
  .endpoints li:nth-child(2) { border-top: 1px solid var(--ui-border); }
}
</style>
