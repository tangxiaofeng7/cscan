<script setup>
import { computed, onUnmounted, ref, watch } from 'vue'
import { workers } from './model.js'
import { ChevronDown, ChevronRight, RefreshCw, Search, X, ArrowUpRight } from 'lucide-vue-next'

const props = defineProps({ en: Boolean, query: String })
const emit = defineEmits(['notify', 'navigate'])
const t = (zh, en) => (props.en ? en : zh)
const keyword = ref(props.query || '')
const filter = ref('all')
const auto = ref(true)
const openId = ref(null)
const sampleTime = ref(Date.now())
const timestamp = (ms) =>
  new Date(ms - new Date(ms).getTimezoneOffset() * 60000).toISOString().slice(0, 19).replace('T', ' ')
const time = (ms) => timestamp(ms).slice(-8)
const metrics = ['cpu', 'ram']
const metricName = (m) => (m === 'cpu' ? 'CPU' : t('内存', 'RAM'))
const workerStatus = (online) => (online ? t('运行中', 'Running') : t('已暂停', 'Paused'))
const onlineCount = computed(() => workers.value.filter((w) => w.online).length)
const rows = computed(() => {
  const term = keyword.value.trim().toLowerCase()
  return workers.value.filter(
    (w) =>
      (filter.value === 'all' || w.online === (filter.value === 'running')) &&
      (w.name.includes(term) || w.ip.includes(term))
  )
})
watch(
  () => props.query,
  (q) => {
    keyword.value = q || ''
    filter.value = 'all'
  }
)
function resetFilter() {
  filter.value = 'all'
  keyword.value = ''
}
function tick(manual = false) {
  sampleTime.value = Date.now()
  for (const w of workers.value) {
    if (!w.online) continue
    w.at = Math.max(w.at, sampleTime.value - (w.id - 1) * 1000)
    metrics.forEach((key, idx) => {
      const center = w.baseline[key]
      const next = center + Math.round(7 * Math.sin(w.at / 8500 + w.id * 3 + idx * 4))
      w[key] = [...w[key].slice(1), next]
    })
    w.events[0] = { at: w.at, zh: '已更新资源用量', en: 'Resource sample recorded' }
  }
  if (manual) emit('notify', t('已刷新示例数据', 'Sample data refreshed'))
}
const timer = setInterval(() => {
  if (auto.value) tick()
}, 10000)
onUnmounted(() => clearInterval(timer))

function toggle(w) {
  sampleTime.value = Date.now()
  w.online = !w.online
  if (w.online) w.at = sampleTime.value
  const event = w.online
    ? { at: sampleTime.value, zh: '模拟恢复运行', en: 'Resumed in demo' }
    : { at: sampleTime.value, zh: '模拟暂停运行', en: 'Paused in demo' }
  // Keep a separate entry for the latest resource reading.
  w.events.splice(1, 0, event)
  w.events.length = Math.min(w.events.length, 6)
  emit('notify', w.name + ' · ' + t(event.zh, event.en))
}
const expand = (w) => {
  openId.value = openId.value === w.id ? null : w.id
}
const points = (values) => values.map((v, i) => i * 30 + ',' + (100 - v)).join(' ')
</script>

<template>
  <section class="panel workers">
    <div class="toolbar">
      <button class="auto" role="switch" :aria-checked="auto" @click="auto = !auto">
        <span class="switch"></span>{{ t('自动刷新 (10s)', 'Auto refresh (10s)') }}
      </button>
      <span class="total">{{ onlineCount }} / {{ workers.length }} {{ t('在线', 'online') }}</span>
      <div class="tools">
        <label class="search">
          <Search :size="15" />
          <input
            v-model="keyword"
            :aria-label="t('搜索节点', 'Search nodes')"
            :placeholder="t('节点名称或 IP', 'Worker name or IP')"
          />
          <button v-if="keyword" :aria-label="t('清除', 'Clear')" @click="keyword = ''"><X :size="14" /></button>
        </label>
        <select v-model="filter" :aria-label="t('节点状态', 'Worker status')">
          <option value="all">{{ t('全部状态', 'All statuses') }}</option>
          <option value="running">{{ workerStatus(true) }}</option>
          <option value="paused">{{ workerStatus(false) }}</option>
        </select>
        <button class="btn icon" :title="t('刷新', 'Refresh')" :aria-label="t('刷新', 'Refresh')" @click="tick(true)">
          <RefreshCw :size="15" />
        </button>
      </div>
    </div>
    <table>
      <thead>
        <tr>
          <th>{{ t('Worker 名称', 'Worker name') }}</th>
          <th>{{ t('状态', 'Status') }}</th>
          <th>{{ t('最后响应', 'Last response') }}</th>
          <th>{{ t('IP 地址', 'IP address') }}</th>
          <th>{{ t('CPU 负载', 'CPU load') }}</th>
          <th>{{ t('内存使用', 'Memory') }}</th>
          <th>{{ t('已执行任务', 'Executed') }}</th>
          <th>{{ t('正在执行', 'Running') }}</th>
          <th>{{ t('并发数', 'Concurrency') }}</th>
          <th>{{ t('操作', 'Actions') }}</th>
        </tr>
      </thead>
      <tbody v-for="w in rows" :key="w.id">
        <tr class="record" :class="{ selected: openId === w.id }" @click="expand(w)">
          <td class="name">
            <button :aria-expanded="openId === w.id" @click.stop="expand(w)">
              <component :is="openId === w.id ? ChevronDown : ChevronRight" :size="15" />{{ w.name }}
            </button>
          </td>
          <td class="status">
            <span class="tag" :class="{ off: !w.online }">{{ workerStatus(w.online) }}</span>
          </td>
          <td class="time" :data-label="t('最后响应', 'Last response')">
            <span>{{ timestamp(w.at).slice(0, 10) }} </span>{{ time(w.at) }}
          </td>
          <td class="ip" data-label="IP">{{ w.ip }}</td>
          <td v-for="key in metrics" :key="key" class="usage" :data-label="metricName(key)">
            <span class="meter"
              ><i
                :style="{
                  width: (w.online ? w[key].at(-1) : 0) + '%',
                  background: w[key].at(-1) >= 50 ? 'var(--orange)' : 'var(--accent)'
                }"
              ></i
            ></span>
            {{ w.online ? w[key].at(-1) + '%' : '—' }}
          </td>
          <td :data-label="t('已执行', 'Executed')">{{ w.done }}</td>
          <td :data-label="t('执行中', 'Running')">
            <button class="tag count" :title="t('查看任务', 'View tasks')" @click.stop="emit('navigate', 'tasks')">
              {{ w.online ? w.active : 0 }}
            </button>
          </td>
          <td :data-label="t('并发数', 'Concurrency')">{{ w.limit }}</td>
          <td class="actions">
            <button @click.stop="expand(w)">
              {{ openId === w.id ? t('收起', 'Hide') : t('查看日志', 'View logs') }}
            </button>
            <button :class="{ resume: !w.online }" @click.stop="toggle(w)">
              {{ w.online ? t('暂停', 'Pause') : t('恢复', 'Resume') }}
            </button>
          </td>
        </tr>
        <tr v-if="openId === w.id" class="expanded">
          <td colspan="10">
            <div class="detail">
              <div class="trend">
                <div class="legend">
                  <strong>{{ t('资源趋势', 'Resource trend') }}</strong>
                  <span v-for="key in metrics" :key="key"
                    >{{ metricName(key) }} {{ w.online ? w[key].at(-1) + '%' : '—' }}</span
                  >
                </div>
                <svg
                  viewBox="0 0 360 100"
                  preserveAspectRatio="none"
                  role="img"
                  :aria-label="t('最近两分钟资源用量', 'Last two minutes of resource samples')"
                >
                  <path d="M0 10H360 M0 50H360 M0 90H360" stroke="var(--line)" stroke-dasharray="4 3" />
                  <polyline
                    v-for="key in metrics"
                    :key="key"
                    :points="points(w[key])"
                    :stroke="key === 'cpu' ? 'var(--blue)' : 'var(--accent)'"
                    fill="none"
                    stroke-width="2.2"
                    vector-effect="non-scaling-stroke"
                  />
                </svg>
                <div class="axis">
                  <span>{{ time(w.at - 120000) }}</span
                  ><span>{{ time(w.at - 60000) }}</span
                  ><span>{{ time(w.at) }}</span>
                </div>
              </div>
              <div class="log">
                <div class="legend">
                  <strong>{{ t('节点日志', 'Worker logs') }}</strong>
                  <button @click="emit('navigate', 'tasks')">
                    {{ t('任务记录', 'Task records') }} <ArrowUpRight :size="14" />
                  </button>
                </div>
                <p v-for="(ev, i) in [...w.events].sort((a, b) => b.at - a.at).slice(0, 4)" :key="i">
                  <time>{{ time(ev.at) }}</time
                  >{{ t(ev.zh, ev.en) }}
                </p>
              </div>
            </div>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-if="!rows.length" class="empty">
      {{ t('未找到匹配的节点', 'No matching workers') }}
      <button class="btn" @click="resetFilter">{{ t('重置筛选', 'Reset filters') }}</button>
    </div>
  </section>
</template>

<style scoped>
.workers {
  padding: 16px;
  container-type: inline-size;
  font-size: 14px;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
.workers button:not(.btn) {
  font: inherit;
  color: inherit;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  background: transparent;
  border: 0;
  padding: 0;
}
.toolbar,
.tools,
.search,
.legend,
.axis,
.empty {
  display: flex;
  align-items: center;
  gap: 10px;
}
.toolbar {
  flex-wrap: wrap;
  margin-bottom: 16px;
}
.auto {
  font-weight: 500 !important;
}
.switch {
  display: inline-block;
  position: relative;
  background: var(--muted);
  width: 39px;
  height: 20px;
  border-radius: 14px;
  margin-right: 5px;
}
.switch::after {
  content: '';
  position: absolute;
  top: 2px;
  left: 2px;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--panel);
  transition: transform 150ms;
}
[aria-checked='true'] .switch {
  background: var(--text);
}
[aria-checked='true'] .switch::after {
  transform: translateX(19px);
}
.total {
  margin-left: 5px;
  font-size: 12px;
  color: var(--muted);
}
.tools {
  margin-left: auto;
  gap: 8px;
}
.search,
select {
  height: 34px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--line);
  font: inherit;
  font-size: 13px;
  color: var(--text);
  background: var(--bg);
}
.search {
  width: 210px;
  color: var(--muted);
}
.search:focus-within {
  border-color: var(--blue);
}
.search input {
  font: inherit;
  flex: 1;
  min-width: 0;
  width: 100%;
  color: var(--text);
  outline: 0;
  border: 0;
  background: transparent;
}
select {
  cursor: pointer;
}
table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  font-size: 13px;
}
th,
td {
  padding: 12px 10px;
  font-weight: 500;
  line-height: 1.55;
}
th {
  color: var(--muted);
  background: var(--hover);
  padding-block: 10px;
}
th:first-child {
  border-radius: 6px 0 0 6px;
}
th:last-child {
  border-radius: 0 6px 6px 0;
}
td {
  border-bottom: 1px solid var(--line);
}
.record {
  cursor: pointer;
}
.record:hover,
.record.selected {
  background: var(--surface);
}
.name,
.ip,
.usage,
.time {
  white-space: nowrap;
}
.name button {
  font-weight: 600 !important;
}
.name svg {
  color: var(--muted);
}
.time {
  line-height: 1.6;
}
.time span {
  display: block;
}
.tag,
.workers button.count {
  display: inline-flex;
  align-items: center;
  border: 1px solid color-mix(in srgb, currentColor 26%, transparent);
  background: color-mix(in srgb, currentColor 10%, transparent);
  border-radius: 5px;
  padding: 2px 8px;
  font-size: 12px;
  color: var(--accent);
  white-space: nowrap;
}
.tag.off {
  color: var(--muted);
}
.workers button.count {
  color: var(--orange);
  min-width: 28px;
  justify-content: center;
}
.meter {
  display: inline-block;
  width: clamp(26px, 3cqw, 60px);
  height: 8px;
  margin-right: 4px;
  border-radius: 8px;
  background: var(--line);
  vertical-align: 1px;
}
.meter i {
  display: block;
  height: 100%;
  border-radius: inherit;
  transition: width 250ms;
}
.actions button {
  line-height: 2 !important;
  margin-right: 10px;
  white-space: nowrap;
}
.workers .actions button:last-child {
  color: var(--orange);
  margin: 0;
}
.workers .actions button.resume {
  color: var(--accent);
}
.actions button:hover,
.name button:hover,
.legend button:hover {
  text-decoration: underline;
  text-underline-offset: 3px;
}
.expanded td {
  background: var(--bg);
  padding: 20px;
}
.detail {
  display: grid;
  grid-template-columns: 1.2fr 1fr;
  gap: 6%;
}
.legend {
  margin-bottom: 10px;
  gap: 14px;
  flex-wrap: wrap;
}
.legend strong {
  margin-right: auto;
}
.legend span,
.axis {
  font-size: 12px;
  color: var(--muted);
}
.legend span::before {
  content: '';
  display: inline-block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--blue);
  margin-right: 5px;
}
.legend span:last-child::before {
  background: var(--accent);
}
.trend svg {
  width: 100%;
  height: 100px;
}
.axis {
  justify-content: space-between;
}
.workers .legend button {
  font-size: 12px;
  color: var(--blue);
}
.log p {
  margin: 6px 0;
  font-weight: 400;
  font-size: 13px;
}
.log time {
  margin-right: 12px;
  color: var(--muted);
  font-family: monospace;
}
.empty {
  justify-content: center;
  padding-block: 50px;
  color: var(--muted);
  flex-wrap: wrap;
}
@container (max-width: 1110px) {
  td,
  th {
    padding-inline: 6px;
  }
  th {
    font-size: 12px;
  }
  .meter {
    display: none;
  }
}
@container (max-width: 940px) {
  table,
  tbody,
  .expanded,
  .expanded td {
    display: block;
  }
  thead {
    display: none;
  }
  .record {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    border-top: 1px solid var(--line);
    padding: 12px 0;
    gap: 8px;
  }
  td {
    padding: 2px 0;
    border-bottom: 0;
    line-height: 1.5;
  }
  .name,
  .status {
    grid-column: span 2;
  }
  .status {
    text-align: right;
  }
  .time span {
    display: none;
  }
  .record td[data-label]::before {
    content: attr(data-label);
    color: var(--muted);
    display: block;
    font-size: 12px;
    margin-bottom: 4px;
  }
  .meter {
    display: inline-block;
  }
  .actions {
    align-self: end;
  }
  .expanded td {
    padding: 14px;
  }
  .detail {
    grid-template-columns: 1fr;
    gap: 16px;
  }
}
@container (max-width: 675px) {
  .tools {
    width: 100%;
  }
  .search {
    flex: 1;
    width: auto;
    min-width: 0;
  }
  .record {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .status {
    grid-column: span 1;
  }
  .actions {
    grid-column: span 2;
    text-align: right;
  }
  .total {
    margin-left: auto;
  }
  .meter {
    display: none;
  }
}
@container (max-width: 355px) {
  .record {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .name,
  .actions {
    grid-column: span 1;
  }
  .actions {
    text-align: left;
  }
  .tools {
    flex-wrap: wrap;
  }
  .search {
    flex-basis: 100%;
  }
  .total {
    font-size: 11px;
  }
  .auto {
    font-size: 13px !important;
  }
}
</style>
