<script setup>
import { datasets, tasks } from './examples.js'
import { computed, nextTick, onDeactivated, ref, watch } from 'vue'
import { CircleCheck, Download, FileSearch, FileText, RotateCcw, Search, X } from 'lucide-vue-next'

const props = defineProps({ en: Boolean, query: String })
const emit = defineEmits(['notify'])
const t = (zh, en) => (props.en ? en : zh)
const title = (row) => (props.en && row.enName) || row.name
const pad = (value) => String(value).padStart(2, '0')
const stamp = (ms) => {
  const d = new Date(ms)
  return (
    [d.getFullYear(), pad(d.getMonth() + 1), pad(d.getDate())].join('-') +
    ' ' +
    pad(d.getHours()) +
    ':' +
    pad(d.getMinutes())
  )
}
const search = ref(props.query || '')
const period = ref(0)
const state = ref('')
const dialog = ref(null)
const reportId = ref(null)
function reset() {
  search.value = state.value = ''
  period.value = 0
}
watch(
  () => props.query,
  (q) => {
    reset()
    search.value = q || ''
  }
)

const samples = [
  ['portal', '客户门户季度资产盘点', 'Quarterly portal inventory', 5],
  ['docs', '文档中心变更汇总', 'Documentation change summary', 12],
  ['partners', '供应商平台月度复核', 'Monthly vendor review', 26]
].map(([dataset, name, enName, days], index) => {
  const when = new Date()
  when.setDate(when.getDate() - days)
  when.setHours(9 + index, 30, 0, 0)
  return { id: 'report-00' + (3 - index), name, enName, dataset, ended: when.getTime() }
})
const reports = computed(() => {
  const done = tasks.value.filter((task) => task.status === 'done' && !task.archived && Number.isFinite(task.ended))
  return done
    .concat(samples)
    .map((row) => {
      const [, , total, review] = datasets[row.dataset]
      return { ...row, total, review, domain: row.dataset + '.example.test' }
    })
    .sort((a, b) => b.ended - a.ended)
})
const results = computed(() => {
  const q = search.value.trim().toLowerCase()
  const start = new Date()
  start.setHours(0, 0, 0, 0)
  start.setDate(start.getDate() - period.value + 1)
  return reports.value.filter(
    (r) =>
      (!period.value || r.ended >= start.getTime()) &&
      (!state.value || (state.value === 'review' ? r.review > 0 : r.review === 0)) &&
      [r.name, r.enName, r.id, r.domain, stamp(r.ended)].some((s) => s?.toLowerCase().includes(q))
  )
})
const active = computed(() => reports.value.find((r) => r.id === reportId.value))
const summary = (r) => (r.review ? t('有待复核记录', 'Review required') : t('无待复核记录', 'No items for review'))
const disclaimer = computed(() =>
  t('仅含示例统计数据，未连接真实环境。', 'Sample statistics only. No live systems were contacted.')
)
async function preview(r) {
  reportId.value = r.id
  await nextTick()
  dialog.value?.showModal()
}
watch(active, (value) => {
  if (!value && dialog.value?.open) dialog.value.close()
})
onDeactivated(() => dialog.value?.close())
function download(r) {
  const lines = [
    'CSCAN ' + __APP_VERSION__ + ' · ' + t('演示报告', 'Demo report'),
    disclaimer.value,
    '',
    title(r),
    r.id,
    r.domain,
    stamp(r.ended),
    '',
    t('资产总数', 'Total assets') + '  ' + r.total,
    t('待复核记录', 'Items for review') + '  ' + r.review,
    t('其余记录', 'Other records') + '  ' + (r.total - r.review),
    '',
    summary(r)
  ]
  const url = URL.createObjectURL(new Blob(['\uFEFF', lines.join('\r\n')], { type: 'text/plain;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = 'cscan-demo-' + String(r.id).replace(/[^a-zA-Z0-9_-]/g, '-') + '.txt'
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
  emit('notify', t('已导出 TXT 演示报告', 'Demo report exported as TXT'))
}
</script>

<template>
  <section class="reports panel">
    <div class="report-filters">
      <div class="report-total">
        <strong>{{ t('任务报告', 'Task reports') }}</strong
        ><span aria-live="polite">{{ results.length }}</span>
      </div>
      <label class="find"
        ><Search :size="15" /><input
          v-model="search"
          type="search"
          :aria-label="t('查找报告', 'Find reports')"
          :placeholder="t('搜索报告名称、资产或日期', 'Title, asset or date')"
      /></label>
      <select v-model.number="period" :aria-label="t('完成时间', 'Completion date')">
        <option :value="0">{{ t('全部日期', 'All dates') }}</option>
        <option :value="1">{{ t('今天', 'Today') }}</option>
        <option v-for="n in [7, 14, 30]" :key="n" :value="n">{{ t('近 ' + n + ' 天', 'Last ' + n + ' days') }}</option>
      </select>
      <select v-model="state" :aria-label="t('复核状态', 'Review status')">
        <option value="">{{ t('全部记录', 'All records') }}</option>
        <option value="review">{{ t('有待复核记录', 'Review required') }}</option>
        <option value="clear">{{ t('无待复核记录', 'No items for review') }}</option>
      </select>
      <button type="button" class="btn" @click="reset"><RotateCcw :size="14" />{{ t('重置', 'Reset') }}</button>
    </div>
    <div class="report-line report-head">
      <span>{{ t('任务名称', 'Task name') }}</span
      ><span>{{ t('任务状态', 'Status') }}</span> <span>{{ t('资产总数', 'Assets') }}</span
      ><span>{{ t('待复核', 'For review') }}</span> <span>{{ t('完成时间', 'Completed at') }}</span
      ><span>{{ t('操作', 'Actions') }}</span>
    </div>
    <div v-for="r in results" :key="r.id" class="report-line report-row">
      <button class="open" type="button" @click="preview(r)">
        <FileText :size="17" /><span
          >{{ title(r) }}<small>{{ r.domain }}</small></span
        >
      </button>
      <span class="complete"><CircleCheck :size="14" />{{ t('已完成', 'Completed') }}</span>
      <span class="number"
        ><small>{{ t('资产总数', 'Assets') }}</small
        >{{ r.total }}</span
      >
      <span class="number" :class="{ attention: r.review }"
        ><small>{{ t('待复核', 'For review') }}</small
        >{{ r.review }}</span
      >
      <time>{{ stamp(r.ended) }}</time>
      <div class="report-actions">
        <button class="action" type="button" @click="preview(r)">{{ t('预览', 'Preview') }}</button>
        <button class="action" type="button" @click="download(r)">
          <Download :size="14" />{{ t('导出', 'Export') }}
        </button>
      </div>
    </div>
    <div v-if="!results.length" class="report-empty">
      <FileSearch :size="28" />{{ t('未找到符合条件的报告', 'No matching reports') }}
      <button class="btn" type="button" @click="reset">{{ t('清空筛选', 'Clear filters') }}</button>
    </div>
    <p class="report-note">{{ disclaimer }}</p>
    <dialog
      ref="dialog"
      class="report-dialog"
      :aria-label="t('报告预览', 'Report preview')"
      @click.self="dialog.close()"
      @close="reportId = null"
    >
      <article v-if="active" class="report-paper">
        <div class="report-bar">
          <span><FileText :size="17" />{{ t('报告预览', 'Report preview') }}</span>
          <button class="btn icon" type="button" :aria-label="t('关闭', 'Close')" @click="dialog.close()">
            <X :size="16" />
          </button>
        </div>
        <h3>{{ title(active) }}</h3>
        <p>{{ active.domain }} · {{ stamp(active.ended) }}</p>
        <div class="report-counts">
          <div>
            {{ t('资产总数', 'Assets') }}<b>{{ active.total }}</b>
          </div>
          <div>
            {{ t('待复核', 'For review') }}<b :class="{ attention: active.review }">{{ active.review }}</b>
          </div>
          <div>
            {{ t('其余记录', 'Other records') }}<b>{{ active.total - active.review }}</b>
          </div>
        </div>
        <div class="report-graph" aria-hidden="true">
          <div :style="{ width: (active.total ? (active.review / active.total) * 100 : 0) + '%' }"></div>
        </div>
        <div class="report-conclusion"><i :class="{ followup: active.review }"></i>{{ summary(active) }}</div>
        <div class="report-bar bottom">
          <small>{{ disclaimer }}</small>
          <button class="btn primary" type="button" @click="download(active)">
            <Download :size="15" />{{ t('导出 TXT', 'Export TXT') }}
          </button>
        </div>
      </article>
    </dialog>
  </section>
</template>

<style scoped>
.reports {
  container: reports / inline-size;
  min-width: 0;
  padding: 16px;
  color: var(--text);
  font-size: 14px;
  --soft: color-mix(in srgb, var(--muted) 10%, var(--panel));
}
.report-filters,
.report-total,
.find,
.report-actions,
.open,
.complete,
.action,
.report-bar,
.report-bar span,
.report-conclusion {
  display: flex;
  gap: 8px;
  align-items: center;
}
.report-filters {
  flex-wrap: wrap;
  margin-bottom: 16px;
}
.report-total {
  margin-right: auto;
  font-size: 16px;
}
.report-total span {
  background: var(--soft);
  padding: 2px 8px;
  font-size: 12px;
  color: var(--muted);
  border-radius: 6px;
}
.find,
.reports select {
  color: var(--muted);
  min-height: 34px;
  font: inherit;
  font-size: 13px;
  padding: 0 10px;
  min-width: 0;
  background: var(--panel);
  border: 1px solid var(--line);
  border-radius: 7px;
}
.find {
  flex: 0 1 270px;
}
.find input {
  background: none;
  border: 0;
  color: var(--text);
  width: 100%;
  min-width: 0;
  font: inherit;
  outline: none;
  padding: 0;
}
.find:focus-within,
.reports select:focus {
  outline: 1px solid var(--blue);
}
.reports select {
  cursor: pointer;
}
.report-line {
  display: grid;
  grid-template-columns: minmax(180px, 1fr) 120px 80px 90px 158px 145px;
  gap: 8px;
  align-items: center;
  border-bottom: 1px solid var(--line);
  padding: 15px 12px;
  line-height: 1.5;
  font-size: 13px;
}
.report-head {
  color: var(--muted);
  background: var(--soft);
  padding-block: 9px;
}
.report-row:hover {
  background: var(--hover);
}
.complete {
  color: var(--accent);
  gap: 5px;
  font-size: 12px;
}
.action,
.open {
  cursor: pointer;
  color: var(--blue);
  border: none;
  background: none;
  padding: 0;
  font: inherit;
}
.report-actions {
  gap: 14px;
}
.action {
  gap: 5px;
}
.open {
  text-align: left;
  color: var(--text);
  font-size: 14px;
  font-weight: 550;
  overflow-wrap: anywhere;
  gap: 10px;
}
.open svg {
  flex-shrink: 0;
  color: var(--muted);
}
.open:hover {
  color: var(--blue);
}
.open small {
  display: block;
  font-size: 12px;
  font-weight: 400;
}
.open small,
.report-row time,
.report-note,
.report-paper p,
.report-paper small {
  color: var(--muted);
}
.report-note {
  margin: 15px 0 0;
  font-size: 12px;
}
.number small {
  display: none;
}
.reports .attention {
  color: var(--orange);
}
.report-empty {
  display: grid;
  justify-items: center;
  gap: 14px;
  color: var(--muted);
  padding: 42px 12px;
}
.report-dialog {
  border: 1px solid var(--line);
  border-radius: 14px;
  color: var(--text);
  background: var(--panel);
  margin: auto;
  padding: 0;
  width: min(540px, 94vw);
  max-height: 92dvh;
}
.report-dialog::backdrop {
  background: #0008;
}
.report-paper {
  padding: 20px;
  min-width: 0;
}
.report-bar {
  justify-content: space-between;
  flex-wrap: wrap;
}
.report-bar span {
  font-weight: 600;
}
.report-paper h3 {
  margin: 22px 0 4px;
  font-size: 21px;
  overflow-wrap: anywhere;
}
.report-paper p {
  margin: 0;
  font-size: 13px;
}
.report-counts {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  margin: 26px 0 14px;
  color: var(--muted);
  font-size: 13px;
}
.report-counts b {
  display: block;
  font-size: 24px;
  color: var(--text);
  margin-top: 6px;
}
.report-graph,
.report-conclusion i {
  background: var(--accent);
  border-radius: 5px;
  height: 8px;
  overflow: hidden;
}
.report-conclusion i {
  width: 8px;
}
.report-graph div,
.report-conclusion .followup {
  background: var(--orange);
  height: 100%;
}
.report-conclusion .followup {
  height: 8px;
}
.report-conclusion {
  margin: 14px 0 26px;
  font-size: 13px;
}
.bottom {
  border-top: 1px solid var(--line);
  padding-top: 16px;
}
@container reports (max-width: 890px) {
  .report-total {
    width: 100%;
  }
  .find {
    flex: 1 0 175px;
  }
  .report-head {
    display: none;
  }
  .report-row {
    display: flex;
    flex-wrap: wrap;
    gap: 12px 18px;
    border-top: 1px solid var(--line);
    border-bottom: 0;
    padding-inline: 0;
  }
  .open {
    flex: 1 1 calc(100% - 130px);
  }
  .number small {
    display: inline;
    font-size: 12px;
    color: var(--muted);
    margin-right: 5px;
  }
  .report-actions {
    margin-left: auto;
  }
}
@container reports (max-width: 540px) {
  .find {
    flex-basis: 100%;
  }
  .reports select {
    padding-inline: 3px;
    flex: 1 1 34%;
  }
  .report-filters {
    gap: 6px;
  }
  .report-row {
    gap: 10px 12px;
  }
  .report-row time {
    margin-left: auto;
    font-size: 12px;
  }
  .report-actions {
    width: 100%;
    justify-content: flex-end;
  }
  .report-actions button {
    padding-block: 5px;
  }
}
</style>
