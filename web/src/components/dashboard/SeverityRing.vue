<template>
  <div class="ring-container">
    <div class="severity">
      <div class="donut">
        <DashboardChart type="severity" :rows="parts" />
        <CountValue class="total" :class="{ long: total >= 100000, wide: total >= 10000000 }" :to="total" />
        <span>{{ $t('dashboard.riskOpen') }}</span>
      </div>
      <div class="legend">
        <div v-for="item in parts" :key="item.name" class="legend-row">
          <i :style="{ background: item.color }"></i>
          <span>{{ item.name }}</span>
          <CountValue :to="item.count" />
          <span class="share">{{ item.share.toFixed(1) }}%</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import CountValue from './CountValue.vue'
import DashboardChart from './DashboardChart.vue'

const props = defineProps({ data: { type: Object, required: true } })
const { t } = useI18n()
const categories = [
  ['Critical', '#e7435d'], ['High', '#ff854c'], ['Medium', '#ffc44b'],
  ['Low', '#4789ff'], ['Info', '#42cbb5'], ['Unknown', '#8593aa']
]
const total = computed(() => props.data.vulnOpen)
const parts = computed(() => categories.map(([key, color]) => {
  const count = props.data['vulnOpen' + key] || 0
  const share = total.value ? count / total.value * 100 : 0
  return { name: t('dashboard.' + key.toLowerCase()), color, count, share }
}))
</script>
<style scoped>
.ring-container { container-type: inline-size; display: grid; grid-template-columns: minmax(0, 1fr); flex: 1; }
.severity { display: flex; justify-content: space-around; gap: 5%; align-items: center; }
.donut {
  width: 46%;
  max-width: var(--plot-height);
  aspect-ratio: 1;
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  color: var(--ui-muted);
  gap: 2px;
}
.donut > span { pointer-events: none; }
.total { font: 650 clamp(20px, 7cqw, 32px)/1.25 var(--style-font-sans); color: var(--ui-text); }
.total.long { font-size: clamp(15px, 5cqw, 29px); }
.total.wide { font-size: clamp(13px, 3.8cqw, 23px); }
.legend { flex: 1; display: grid; gap: clamp(8px, 3cqw, 14px); }
.legend-row {
  display: grid;
  align-items: center;
  grid-template-columns: 9px auto 1fr 4.2em;
  gap: 7px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.legend-row i { height: 9px; border-radius: 3px; }
.legend-row .count-value { font-weight: 600; text-align: right; }
.share { font-size: 12px; text-align: right; color: var(--ui-muted); }
@container (max-width: 368px) {
  .severity { gap: 3%; }
  .donut { width: 43%; font-size: 11px; }
  .legend-row { gap: 5px; }
}
@container (max-width: 330px) {
  .severity { flex-direction: column; gap: 14px; }
  .donut { width: 148px; }
  .legend { width: 100%; }
}
</style>
