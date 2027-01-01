<template>
  <div class="gauges">
    <div v-for="item in gauges" :key="item.key" class="resource-gauge" :class="item.tone" :title="item.hint">
      <span class="gauge-heading">
        <component :is="icons[item.key]" :size="14" aria-hidden="true" />
        {{ t('dashboard.resources.' + item.key) }}
      </span>
      <div class="dial">
        <svg viewBox="0 0 84 84" aria-hidden="true">
          <circle cx="42" cy="42" r="38" stroke="var(--ui-soft)" />
          <circle v-if="item.value > 0" cx="42" cy="42" r="38" pathLength="100"
            :stroke-dasharray="item.value + ' 100'" stroke="currentColor" stroke-linecap="round"
            transform="rotate(-90 42 42)" />
        </svg>
        <strong>{{ item.label }}</strong>
      </div>
      <span class="capacity">
        <span>{{ item.detail }}</span><span v-if="item.total"> / {{ item.total }}</span>
      </span>
      <svg v-if="item.points" class="sparkline" viewBox="0 0 124 24" aria-hidden="true">
        <polygon :points="'2,24 ' + item.points + ' 122,24'" fill="currentColor" opacity=".1" />
        <polyline :points="item.points" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" />
        <circle cx="122" :cy="height(item.value)" r="2" fill="currentColor" />
      </svg>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Cpu, HardDrive, MemoryStick } from 'lucide-vue-next'

const props = defineProps({ node: { type: Object, required: true } })
const { t } = useI18n()
const icons = { cpu: Cpu, memory: MemoryStick, disk: HardDrive }
const height = value => 22 - value / 5

function size(bytes) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let unit = 0
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024
    unit++
  }
  return Math.round(bytes * 10) / 10 + ' ' + units[unit]
}

function capacity(part, total, free = false) {
  if (!Number.isFinite(total) || total <= 0 || !Number.isFinite(part) || part < 0 || part > total) return { detail: '—' }
  const detail = free ? t('dashboard.resources.free', { size: size(part) }) : size(part)
  return { detail, total: size(total) }
}

const gauges = computed(() => {
  const r = props.node.resources
  const detail = {
    cpu: { detail: r.cpuCores > 0 ? t('dashboard.resources.cores', r.cpuCores) : '—' },
    memory: capacity(r.memoryUsed, r.memoryTotal),
    disk: capacity(r.diskFree, r.diskTotal, true)
  }
  return props.node.readings.map(item => {
    const values = item.history
    const points = values.length < 2 ? '' : values.map((v, i) => [2 + i * 120 / (values.length - 1), height(v)]).join(' ')
    return { ...item, points, ...detail[item.key], hint: item.key === 'cpu' ? '' : t('dashboard.resources.' + item.key + 'Hint') }
  })
})
</script>

<style scoped>
.gauges { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); margin: 5px 0; }
.resource-gauge {
  display: grid;
  grid-template-rows: auto auto auto 24px;
  grid-template-columns: minmax(0, 1fr);
  justify-items: center;
  align-content: start;
  gap: 6px;
  color: var(--tone);
  text-align: center;
  padding-inline: 4px;
}
.resource-gauge + .resource-gauge { border-inline-start: 1px solid var(--ui-border); }
.gauge-heading { display: flex; align-items: center; gap: 6px; color: var(--ui-text); font-weight: 500; }
.gauge-heading svg, .capacity { color: var(--ui-muted); }
.dial { position: relative; display: grid; place-items: center; width: min(100%, 84px); aspect-ratio: 1; }
.dial svg { position: absolute; inset: 0; width: 100%; fill: none; stroke-width: 8px; }
.dial strong { font-size: 17px; font-weight: 600; }
.capacity { font-size: 12px; line-height: 1.5; overflow-wrap: anywhere; }
.capacity span { display: inline-block; max-width: 100%; white-space: pre-wrap; }
.sparkline { width: min(100%, 124px); height: 24px; }
@media (prefers-reduced-motion: no-preference) {
  .dial circle { transition: stroke-dasharray .35s ease, stroke .35s; }
}
@container (max-width: 540px) {
  .dial { width: min(100%, 66px); }
  .dial strong { font-size: 14px; }
  .gauge-heading { gap: 4px; font-size: 12px; }
  .capacity { font-size: 11px; }
  .resource-gauge { grid-template-rows: auto auto minmax(33px, auto) 24px; }
}
</style>
