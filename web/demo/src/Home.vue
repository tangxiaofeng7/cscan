<script setup>
import { computed, ref } from 'vue'
import { Plus, ChevronRight, ChevronDown, ChartColumn, ChartLine } from 'lucide-vue-next'
import SystemResources from '../../src/components/dashboard/SystemResources.vue'
import SeverityRing from '../../src/components/dashboard/SeverityRing.vue'
import DashboardChart from '../../src/components/dashboard/DashboardChart.vue'
import MetricCard from '../../src/components/dashboard/MetricCard.vue'
import { tasks } from './examples.js'
import { nodes, lastUpdate } from './model.js'
const props = defineProps({ en: Boolean })
const emit = defineEmits(['navigate'])
const t = (a, b) => (props.en ? b : a)
const bars = ref(false)
const overview = ref(null)
const charts = ref(null)
const metricsRow = ref(null)
const jump = ref(false)
const trend = [62, 91, 75, 58, 95, 120, 106].map((completed, i) => {
  const dt = new Date()
  dt.setDate(dt.getDate() + i - 6)
  return {
    name: [dt.getMonth() + 1, dt.getDate()].map((v) => String(v).padStart(2, '0')).join('-'),
    completed,
    partiallyCompleted: [4, 6, 5, 3, 8, 4, 5][i],
    failed: [8, 12, 5, 14, 4, 10, 7][i]
  }
})
const risk = {
  vulnOpen: 428,
  vulnOpenCritical: 18,
  vulnOpenHigh: 64,
  vulnOpenMedium: 126,
  vulnOpenLow: 148,
  vulnOpenInfo: 72,
  vulnOpenUnknown: 0
}
const metrics = computed(() => [
  {
    kind: 'assets',
    route: 'inventory',
    count: 12864,
    label: t('资产记录', 'Assets'),
    note: t('今日新增', 'Added today'),
    detail: 86,
    signed: true
  },
  {
    kind: 'risk',
    route: 'risks',
    count: risk.vulnOpen,
    label: t('待处理漏洞', 'Open findings'),
    note: t('严重及高危', 'Critical and high'),
    detail: 82
  },
  {
    kind: 'tasks',
    route: 'tasks',
    count: 1262 + tasks.value.filter((task) => task.id.startsWith('local-')).length,
    label: t('扫描任务', 'Tasks'),
    note: t('执行中', 'Running'),
    detail: tasks.value.filter((task) => task.status === 'running').length
  },
  {
    kind: 'nodes',
    route: 'workers',
    count: nodes.value.filter((node) => node.online).length,
    label: t('在线节点', 'Online nodes'),
    note: t('离线', 'Offline'),
    detail: nodes.value.filter((node) => !node.online).length
  }
])
function go(el) {
  jump.value = false
  el?.scrollIntoView({ block: 'start', behavior: 'smooth' })
}
</script>
<template>
  <div class="home">
    <header ref="overview" class="overview">
      <div
        class="chapter"
        @focusout="!$event.currentTarget.contains($event.relatedTarget) && (jump = false)"
        @keydown.esc="jump = false"
      >
        <button class="chapter-button" @click="jump = !jump" :aria-expanded="jump">
          {{ t('安全概览', 'Security overview') }} <ChevronDown :size="16" />
        </button>
        <div v-if="jump" class="panel picker">
          <button @click="go(overview)">{{ t('系统资源', 'System resources') }}</button>
          <button @click="go(metricsRow)">{{ t('关键指标', 'Key metrics') }}</button>
          <button @click="go(charts)">{{ t('趋势与风险', 'Trends and risk') }}</button>
        </div>
      </div>
      <div class="actions">
        <span class="stamp">{{ t('更新于', 'Updated') }} {{ new Date(lastUpdate).toLocaleTimeString('en-GB') }}</span>
        <button class="btn primary" @click="emit('navigate', 'create')">
          <Plus :size="16" />{{ t('新建任务', 'New task') }}
        </button>
      </div>
    </header>
    <SystemResources />
    <div class="metrics" ref="metricsRow">
      <MetricCard v-for="item of metrics" :key="item.kind" :item="item" available />
    </div>
    <div class="charts" ref="charts">
      <article class="panel">
        <header>
          <h2>{{ t('任务执行趋势', 'Task trends') }}</h2>
          <div class="chart-tools">
            <span>{{ t('近 7 天', 'Last 7 days') }}</span>
            <div class="toggle">
              <button :title="t('折线图', 'Line chart')" :aria-pressed="!bars" @click="bars = false">
                <ChartLine :size="15" />
              </button>
              <button :title="t('柱状图', 'Bar chart')" :aria-pressed="bars" @click="bars = true">
                <ChartColumn :size="15" />
              </button>
            </div>
          </div>
        </header>
        <DashboardChart type="trend" :rows="trend" :bars="bars" />
        <div class="foot">
          {{ t('已完成合计含成功与历史已完成。', 'Completed includes successful and historical completions.') }}
        </div>
      </article>
      <article class="panel">
        <header>
          <h2>{{ t('漏洞等级分布', 'Findings by severity') }}</h2>
          <button class="btn icon" :title="t('查看风险视图', 'View findings')" @click="emit('navigate', 'risks')">
            <ChevronRight :size="17" />
          </button>
        </header>
        <SeverityRing :data="risk" />
      </article>
    </div>
    <div class="foot">
      {{
        t(
          '全局统计来自演示快照，列表仅展示可交互的示例记录。',
          'Overview totals come from a sample snapshot. Lists show an interactive subset.'
        )
      }}
    </div>
  </div>
</template>
<style scoped>
.home {
  display: grid;
  gap: 12px;
  grid-template-columns: minmax(0, 1fr);
  container-type: inline-size;
  --panel-padding: var(--gap);
  --plot-height: clamp(194px, 25vh, 260px);
}
.home :deep(.panel:not(.picker)) {
  padding: var(--panel-padding);
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}
.overview,
.charts header,
.actions,
.chapter-button,
.chart-tools,
.toggle {
  display: flex;
  align-items: center;
  gap: 10px;
}
.overview,
.charts header {
  justify-content: space-between;
}
.overview {
  margin-bottom: 4px;
}
.chapter {
  position: relative;
}
.chapter-button {
  font-weight: 600;
  font-size: 18px;
  letter-spacing: -0.02em;
}
.picker {
  display: grid;
  gap: 4px;
  padding: 5px;
  position: absolute;
  top: calc(100% + 8px);
  left: 0;
  z-index: 5;
  min-width: 168px;
  box-shadow: 0 8px 24px #0003;
}
.picker button {
  text-align: left;
  padding: 9px 12px;
  border-radius: 6px;
}
.picker button:hover {
  background: var(--hover);
}
.stamp,
.chart-tools,
.foot {
  font-size: 12px;
  color: var(--muted);
}
.foot {
  line-height: 1.6;
}
.stamp:before {
  content: '';
  display: inline-block;
  width: 6px;
  height: 6px;
  background: #12ba92;
  border-radius: 50%;
  margin-right: 7px;
  vertical-align: 2px;
}
.metrics,
.charts {
  display: grid;
  gap: 12px;
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
.charts {
  grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr);
}
.toggle {
  padding: 3px;
  border-radius: 7px;
  background: var(--bg);
  gap: 2px;
}
.toggle button {
  display: grid;
  place-items: center;
  width: 27px;
  height: 22px;
  border-radius: 5px;
}
.toggle [aria-pressed='true'] {
  background: var(--hover);
  color: var(--text);
}
@container (max-width:820px) {
  .charts {
    grid-template-columns: 1fr;
  }
}
@container (max-width:620px) {
  .metrics {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .home .stamp {
    display: none;
  }
  .chart-tools > span {
    display: none;
  }
  .chapter-button {
    font-size: 16px;
  }
  .home :deep(.system-resources) {
    padding: 12px;
  }
  .overview,
  .chapter-button {
    gap: 4px;
  }
  .charts h2 {
    font-size: 14px;
  }
}
</style>
