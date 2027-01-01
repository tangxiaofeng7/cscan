<script setup>
import { datasets, tasks } from './examples.js'
import { computed, nextTick, onBeforeUnmount, onDeactivated, onMounted, ref, watch } from 'vue'
import { ChevronLeft, ChevronRight, ListChecks, Plus, Search, X } from 'lucide-vue-next'

const props = defineProps({ en: Boolean, query: String, create: Boolean })
const emit = defineEmits(['notify', 'navigate', 'created'])
const t = (cn, en) => (props.en ? en : cn)
const states = {
  running: ['执行中', 'Running'],
  done: ['已完成', 'Completed'],
  paused: ['已暂停', 'Paused'],
  waiting: ['排队中', 'Queued']
}
const priorities = { high: ['高', 'High'], normal: ['普通', 'Normal'], low: ['低', 'Low'] }
const label = (record, key) => record[key][props.en ? 1 : 0]
const titleOf = (task) => (props.en && task.enName ? task.enName : task.name)
const domain = (dataset) => dataset + '.example.test'
const save = (rows) => {
  tasks.value = rows
}

const search = ref(props.query || '')
const filter = ref('')
const collection = ref('')
const priority = ref('')
const archived = ref(false)
const limit = ref(7)
const page = ref(1)
const selected = ref([])
const results = computed(() => {
  const q = search.value.trim().toLowerCase()
  return tasks.value.filter(
    (row) =>
      !!row.archived === archived.value &&
      (!filter.value || filter.value === row.status) &&
      (!collection.value || collection.value === row.dataset) &&
      (!priority.value || priority.value === row.priority) &&
      [row.name, row.enName, domain(row.dataset), row.id].some((s) => s?.toLowerCase().includes(q))
  )
})
const pageCount = computed(() => Math.max(1, Math.ceil(results.value.length / limit.value)))
const visible = computed(() => results.value.slice((page.value - 1) * limit.value, page.value * limit.value))
const selectable = computed(() => visible.value.filter((row) => row.status === 'done').map((row) => row.id))
const allSelected = computed(
  () => !!selectable.value.length && selectable.value.every((id) => selected.value.includes(id))
)
watch([search, filter, collection, priority, archived, limit], () => {
  page.value = 1
  selected.value = []
})
watch(pageCount, (count) => {
  if (page.value > count) page.value = count
})
watch(page, () => {
  selected.value = []
})
function showCurrent() {
  reset()
  archived.value = false
}
function reset() {
  search.value = filter.value = collection.value = priority.value = ''
  page.value = 1
  selected.value = []
}
watch(
  () => props.query,
  (q) => {
    reset()
    archived.value = false
    search.value = q || ''
  }
)

const lastUpdate = ref(Date.now())
const autoRefresh = ref(true)
const pad = (n) => String(n).padStart(2, '0')
function stamp(ms, timeOnly = false) {
  const d = new Date(ms)
  const date = [d.getFullYear(), pad(d.getMonth() + 1), pad(d.getDate())].join('-')
  return (timeOnly ? '' : date + ' ') + [d.getHours(), d.getMinutes(), d.getSeconds()].map(pad).join(':')
}
const times = computed(() => [
  ['created', t('创建时间', 'Created')],
  ['started', t('派发时间', 'Started')],
  ['ended', t('结束时间', 'Finished')]
])
const assessment = (task) =>
  task.status !== 'done'
    ? t('暂无最终结论', 'No final assessment')
    : datasets[task.dataset][3]
      ? t('有风险记录', 'Findings recorded')
      : t('评估范围内未发现风险', 'No findings in scope')
function archive(ids) {
  save(
    tasks.value.map((task) =>
      ids.includes(task.id) && task.status === 'done' ? { ...task, archived: !archived.value } : task
    )
  )
  emit(
    'notify',
    archived.value ? t('已恢复到当前任务', 'Restored to current tasks') : t('已移入归档', 'Moved to archive')
  )
  selected.value = []
}
const action = (task) =>
  task.status === 'running' ? t('暂停', 'Pause') : task.status === 'paused' ? t('恢复', 'Resume') : t('开始', 'Start')
function toggle(task) {
  const status = task.status === 'running' ? 'paused' : 'running'
  save(tasks.value.map((row) => (row.id === task.id ? { ...row, status, started: row.started || Date.now() } : row)))
  autoRefresh.value = true
  emit('notify', label(states, status) + ' · ' + titleOf(task))
}
let timer
let seconds = 0
function advance() {
  if (!autoRefresh.value) return
  seconds++
  const now = Date.now()
  let changed = false
  const next = tasks.value.map((row) => {
    if (row.status === 'waiting' && now - row.created >= 5000) {
      changed = true
      return { ...row, status: 'running', started: now }
    }
    if (row.status !== 'running' || (!row.id.startsWith('local-') && seconds % 4)) return row
    changed = true
    const step = row.id.startsWith('local-') ? { high: 10, normal: 8, low: 5 }[row.priority] : 1
    const progress = Math.min(100, row.progress + step)
    if (progress < 100) return { ...row, progress }
    emit('notify', t('演示完成', 'Demo complete') + ' · ' + titleOf(row))
    return { ...row, progress, status: 'done', ended: now }
  })
  if (changed) save(next)
  lastUpdate.value = now
}
onMounted(() => {
  timer = setInterval(advance, 1000)
})
onBeforeUnmount(() => clearInterval(timer))

const modal = ref(null)
const nameField = ref(null)
const selectedId = ref(null)
const detail = computed(() => tasks.value.find((row) => row.id === selectedId.value))
const draft = ref({ name: '', dataset: 'portal', priority: 'normal' })
const close = () => modal.value?.close()
onDeactivated(close)
async function open(task = null) {
  selectedId.value = task?.id || null
  if (!task) draft.value = { name: '', dataset: 'portal', priority: 'normal' }
  await nextTick()
  if (!modal.value?.isConnected) return
  if (!modal.value.open) modal.value.showModal()
  if (!task) nameField.value?.focus()
}
watch(
  () => props.create,
  (value) => {
    if (value) {
      open()
      emit('created')
    }
  },
  { immediate: true }
)
function createTask(waiting) {
  const created = Date.now()
  const { name, dataset, priority } = draft.value
  const task = {
    id: 'local-' + created,
    name: name.trim() || datasets[dataset][0] + '演示任务',
    enName: name.trim() || datasets[dataset][1] + ' demo',
    dataset,
    priority,
    created,
    started: waiting ? null : created,
    ended: null,
    status: waiting ? 'waiting' : 'running',
    progress: 0,
    archived: false
  }
  reset()
  archived.value = false
  autoRefresh.value = true
  save([task, ...tasks.value])
  close()
  emit(
    'notify',
    waiting ? t('已加入演示队列，5 秒后开始', 'Queued to start in 5 seconds') : t('已开始演示', 'Demo started')
  )
}
</script>

<template>
  <div class="tasks">
    <div class="tools">
      <span>{{
        t(
          '按名称、状态或数据集查找任务，分别核对进度与评估结论。',
          'Filter tasks by name, status or dataset. Review progress and assessments separately.'
        )
      }}</span>
      <button class="btn primary" @click="open()"><Plus :size="16" />{{ t('新建任务', 'New task') }}</button>
    </div>
    <div class="panel records">
      <div class="tools">
        <div class="tabs">
          <button :aria-pressed="!archived" @click="archived = false">{{ t('当前', 'Current') }}</button>
          <button :aria-pressed="archived" @click="archived = true">{{ t('已归档', 'Archived') }}</button>
        </div>
        <button v-if="selected.length" class="btn" @click="archive(selected)">
          {{ archived ? t('批量恢复', 'Restore') : t('批量归档', 'Archive') }} ({{ selected.length }})
        </button>
        <div class="update">
          <small>{{ t('上次更新', 'Last updated') }} {{ stamp(lastUpdate, true) }}</small>
          <button role="switch" :aria-checked="autoRefresh" @click="autoRefresh = !autoRefresh">
            <i></i>{{ t('自动刷新', 'Auto refresh') }}
          </button>
        </div>
      </div>
      <div class="filters">
        <label class="lookup"
          ><input
            v-model="search"
            type="search"
            :placeholder="t('搜索任务名称', 'Search tasks')"
            :aria-label="t('搜索任务名称', 'Search tasks')" /><Search :size="16"
        /></label>
        <select v-model="filter" :aria-label="t('任务状态', 'Status')">
          <option value="">{{ t('全部状态', 'All statuses') }}</option>
          <option v-for="(_, key) in states" :key="key" :value="key">{{ label(states, key) }}</option>
        </select>
        <select v-model="collection" :aria-label="t('数据集', 'Dataset')">
          <option value="">{{ t('全部数据集', 'All datasets') }}</option>
          <option v-for="(_, key) in datasets" :key="key" :value="key">{{ label(datasets, key) }}</option>
        </select>
        <select v-model="priority" :aria-label="t('优先级', 'Priority')">
          <option value="">{{ t('全部优先级', 'All priorities') }}</option>
          <option v-for="(_, key) in priorities" :key="key" :value="key">{{ label(priorities, key) }}</option>
        </select>
        <button class="btn" @click="reset">{{ t('重置', 'Reset') }}</button>
      </div>
      <table>
        <thead>
          <tr>
            <th class="check">
              <input
                type="checkbox"
                :aria-label="t('选择本页已完成任务', 'Select completed tasks')"
                :checked="allSelected"
                :indeterminate="selected.length > 0 && !allSelected"
                :disabled="!selectable.length"
                @change="selected = allSelected ? [] : selectable"
              />
            </th>
            <th>{{ t('任务名称', 'Task name') }}</th>
            <th>{{ t('状态', 'Status') }}</th>
            <th>{{ t('评估结论', 'Assessment') }}</th>
            <th>{{ t('任务时间', 'Task times') }}</th>
            <th>{{ t('操作', 'Actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="task in visible" :key="task.id">
            <td class="check">
              <input
                v-model="selected"
                type="checkbox"
                :value="task.id"
                :disabled="task.status !== 'done'"
                :aria-label="titleOf(task)"
              />
            </td>
            <td class="name">
              <button @click="open(task)">{{ titleOf(task) }}</button><small>{{ domain(task.dataset) }}</small>
            </td>
            <td class="state">
              <span class="badge" :class="task.status">{{ label(states, task.status) }}</span>
              <div class="progress">
                <div><i :style="{ width: task.progress + '%' }"></i></div>
                {{ task.progress }}%
              </div>
            </td>
            <td class="result">{{ assessment(task) }}</td>
            <td class="dates">
              <template v-for="[field, caption] in times" :key="field">
                <div v-if="task[field]">
                  <span>{{ caption }}</span> {{ stamp(task[field]) }}
                </div>
              </template>
            </td>
            <td class="actions">
              <div>
                <button class="link" @click="open(task)">{{ t('详情', 'Details') }}</button>
                <button v-if="task.status === 'done'" @click="archive([task.id])">
                  {{ archived ? t('恢复', 'Restore') : t('归档', 'Archive') }}
                </button>
                <button v-else @click="toggle(task)">{{ action(task) }}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!visible.length" class="empty">
        <ListChecks :size="26" />{{ t('没有符合条件的任务', 'No matching tasks') }}
        <button class="link" @click="showCurrent">
          {{ t('查看当前任务', 'Show current tasks') }}
        </button>
      </div>
      <div class="pager">
        <span>{{ en ? results.length + ' records' : '共 ' + results.length + ' 条' }}</span>
        <select v-model.number="limit" :aria-label="t('每页条数', 'Page size')">
          <option v-for="n in [5, 7, 10, 20]" :key="n" :value="n">{{ n + t('条/页', '/page') }}</option>
        </select>
        <button :aria-label="t('上一页', 'Previous page')" :disabled="page === 1" @click="page--">
          <ChevronLeft :size="16" />
        </button>
        <span class="page">{{ page }} / {{ pageCount }}</span>
        <button :aria-label="t('下一页', 'Next page')" :disabled="page >= pageCount" @click="page++">
          <ChevronRight :size="16" />
        </button>
      </div>
    </div>

    <dialog ref="modal" aria-labelledby="task-modal-title" @click.self="close">
      <section>
        <header>
          <h2 id="task-modal-title">
            {{ detail ? t('任务详情', 'Task details') : t('新建演示任务', 'New demo task') }}
          </h2>
          <button class="btn icon" :aria-label="t('关闭', 'Close')" @click="close"><X :size="17" /></button>
        </header>
        <template v-if="detail">
          <strong>{{ titleOf(detail) }}</strong>
          <div class="detail-state">
            <span class="badge" :class="detail.status">{{ label(states, detail.status) }}</span>
            <div class="progress">
              <div><i :style="{ width: detail.progress + '%' }"></i></div>
              {{ detail.progress }}%
            </div>
          </div>
          <dl>
            <dt>{{ t('示例数据集', 'Sample dataset') }}</dt>
            <dd>{{ label(datasets, detail.dataset) }} · {{ domain(detail.dataset) }}</dd>
            <dt>{{ t('优先级', 'Priority') }}</dt>
            <dd>{{ label(priorities, detail.priority) }}</dd>
            <template v-for="[field, caption] in times" :key="field">
              <template v-if="detail[field]"
                ><dt>{{ caption }}</dt>
                <dd>{{ stamp(detail[field]) }}</dd></template
              >
            </template>
          </dl>
          <div class="notice">
            <b>{{ assessment(detail) }}</b>
            <p v-if="detail.status === 'done'">
              {{ t('示例资产', 'Sample assets') }} {{ datasets[detail.dataset][2] }} ·
              {{ t('待复核记录', 'Items for review') }} {{ datasets[detail.dataset][3] }}
            </p>
            <p v-else>
              {{
                t(
                  '进度由浏览器模拟，完成后显示示例结果。',
                  'The browser simulates progress and displays sample results on completion.'
                )
              }}
            </p>
          </div>
          <footer>
            <button class="btn" @click="close">{{ t('关闭', 'Close') }}</button>
            <button v-if="detail.status !== 'done'" class="btn primary" @click="toggle(detail)">
              {{ action(detail) }}
            </button>
            <button v-else class="btn primary" @click="emit('navigate', 'inventory')">
              {{ t('查看资产台账', 'Open inventory') }}
            </button>
          </footer>
        </template>
        <form v-else @submit.prevent="createTask(false)">
          <p class="notice">
            {{
              t(
                '演示仅在当前浏览器中播放预设数据，不会访问任何目标。',
                'This demo plays sample data in your browser. It makes no connections to targets.'
              )
            }}
          </p>
          <label
            >{{ t('任务名称', 'Task name') }}
            <input
              ref="nameField"
              v-model="draft.name"
              maxlength="48"
              autocomplete="off"
              :placeholder="t('可选，默认使用数据集名称', 'Optional, defaults to dataset name')"
            />
          </label>
          <label
            >{{ t('示例数据集', 'Sample dataset') }}
            <select v-model="draft.dataset">
              <option v-for="(_, key) in datasets" :key="key" :value="key">
                {{ label(datasets, key) }} · {{ datasets[key][2] }} {{ t('条记录', 'records') }}
              </option>
            </select>
          </label>
          <label
            >{{ t('演示优先级', 'Demo priority') }}
            <select v-model="draft.priority">
              <option v-for="(_, key) in priorities" :key="key" :value="key">{{ label(priorities, key) }}</option>
            </select>
          </label>
          <footer>
            <button type="button" class="btn" @click="close">{{ t('取消', 'Cancel') }}</button>
            <button type="button" class="btn" @click="createTask(true)">{{ t('加入队列', 'Queue task') }}</button>
            <button type="submit" class="btn primary">{{ t('立即演示', 'Run demo') }}</button>
          </footer>
        </form>
      </section>
    </dialog>
  </div>
</template>

<style scoped>
.tasks {
  --tint: color-mix(in srgb, var(--blue) 11%, transparent);
  font-size: 14px;
  color: var(--text);
  container-type: inline-size;
  min-width: 0;
}
.tasks button:not(.btn) {
  border: 0;
  background: none;
  color: inherit;
  cursor: pointer;
  padding: 0;
  font: inherit;
}
.tasks button:disabled {
  opacity: 0.35;
  cursor: default;
}
.tasks .link,
.tasks button:not(.btn):not(:disabled):hover {
  color: var(--blue);
}
.tasks :is(input:not([type='checkbox']), select),
.lookup {
  height: 34px;
  min-width: 0;
  max-width: 100%;
  padding: 0 10px;
  background: var(--panel);
  color: var(--text);
  font: inherit;
  border: 1px solid var(--line);
  border-radius: 6px;
}
.tasks :is(select, input):focus,
.lookup:focus-within {
  outline: 1px solid var(--blue);
}
.tasks input[type='checkbox'] {
  vertical-align: middle;
  accent-color: var(--blue);
  margin: 0;
  width: 14px;
  height: 14px;
}
.records {
  padding: 16px;
  margin-top: 16px;
}
.tools,
.tabs,
.update,
.update button,
.lookup,
.progress,
.actions > div,
.pager,
header,
footer,
.detail-state {
  display: flex;
  gap: 12px;
  align-items: center;
}
.tools,
header {
  justify-content: space-between;
}
.tools,
.update,
.pager,
footer {
  flex-wrap: wrap;
}
.tools > span,
.update,
small,
.dates span,
dt,
.lookup,
.notice {
  color: var(--muted);
}
.tools > span {
  flex: 1 1 180px;
  font-size: 13px;
}
.tabs {
  gap: 0;
  border-radius: 7px;
  border: 1px solid var(--line);
  overflow: hidden;
}
.tabs button:not(.btn) {
  padding: 7px 15px;
  font-weight: 500;
}
.tabs button[aria-pressed='true']:not(.btn),
.tabs button[aria-pressed='true']:not(.btn):not(:disabled):hover {
  background: var(--blue);
  color: white;
}
.update {
  font-size: 13px;
  margin-left: auto;
}
.update button {
  gap: 8px;
}
.update i {
  display: block;
  width: 37px;
  height: 20px;
  border-radius: 12px;
  background: var(--muted);
  padding: 3px;
}
.update i::after {
  content: '';
  display: block;
  height: 14px;
  width: 14px;
  background: white;
  border-radius: 50%;
}
.update [aria-checked='true'] i {
  background: var(--blue);
}
.update [aria-checked='true'] i::after {
  transform: translateX(17px);
}
small {
  font-size: 12px;
}
.filters {
  display: grid;
  grid-template-columns: 1.65fr 1fr 1fr 1fr auto;
  gap: 10px;
  margin: 14px 0 16px;
}
.tasks .lookup {
  padding-left: 0;
  gap: 8px;
}
.lookup svg {
  flex-shrink: 0;
}
.tasks .lookup input[type='search'] {
  flex: 1;
  border: 0;
  outline: none;
  height: 100%;
}
table {
  width: 100%;
  border-spacing: 0;
  border-collapse: collapse;
  text-align: left;
}
th,
td {
  border-bottom: 1px solid var(--line);
  padding: 11px 10px;
  line-height: 1.5;
  vertical-align: middle;
}
th {
  font-weight: 500;
  background: var(--surface);
  color: var(--muted);
  font-size: 13px;
  white-space: nowrap;
}
tbody tr:hover {
  background: var(--hover);
}
.check {
  width: 34px;
  text-align: center;
}
.name {
  width: 29%;
  overflow-wrap: anywhere;
}
.name button:not(.btn) {
  font-weight: 600;
  text-align: left;
}
.name small {
  display: block;
  margin-top: 3px;
}
.state {
  width: 14%;
  min-width: 120px;
}
.badge {
  font-size: 12px;
  font-weight: 500;
  display: inline-block;
  border-radius: 5px;
  padding: 3px 8px;
  color: var(--muted);
  background: var(--surface);
}
.badge.running {
  color: var(--blue);
  background: var(--tint);
}
.badge.done {
  color: var(--accent);
  background: color-mix(in srgb, var(--accent) 10%, transparent);
}
.badge.paused {
  color: var(--orange);
  background: color-mix(in srgb, var(--orange) 10%, transparent);
}
.progress {
  margin-top: 5px;
  gap: 7px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.progress > div {
  flex: 1;
  background: var(--line);
  height: 5px;
  border-radius: 3px;
  overflow: hidden;
}
.progress i {
  display: block;
  background: var(--blue);
  height: 100%;
  transition: width 0.2s;
}
.result,
.actions {
  font-size: 13px;
}
.dates {
  font-size: 12px;
  line-height: 1.8;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.dates span {
  display: inline-block;
  min-width: 56px;
  margin-right: 6px;
}
.actions {
  white-space: nowrap;
}
.tasks .actions .link,
.tasks .empty .link {
  color: var(--blue);
}
.tasks .actions button:hover,
.empty button:hover {
  text-decoration: underline;
}
.pager {
  margin-top: 15px;
  justify-content: flex-end;
  font-size: 13px;
  gap: 9px;
}
.pager button:not(.btn) {
  padding: 6px;
  display: flex;
}
.page {
  color: var(--blue);
}
.empty {
  display: grid;
  place-items: center;
  padding: 45px 8px;
  gap: 12px;
  color: var(--muted);
}
dialog {
  box-sizing: border-box;
  width: min(460px, 94vw);
  max-height: 90dvh;
  border: 1px solid var(--line);
  border-radius: 15px;
  background: var(--panel);
  color: var(--text);
  padding: 0;
  margin: auto;
  box-shadow: 0 24px 80px #0004;
}
dialog::backdrop {
  background: rgb(5 7 13 / 0.53);
}
dialog section {
  padding: 22px;
  overflow-wrap: anywhere;
}
header {
  margin-bottom: 18px;
}
header h2 {
  font-size: 18px;
  margin: 0;
}
dialog .notice {
  padding: 12px;
  border-radius: 8px;
  background: var(--surface);
  font-size: 13px;
  line-height: 1.65;
}
dialog .notice b {
  color: var(--text);
}
dialog p {
  margin: 0;
}
dialog form label {
  display: grid;
  gap: 7px;
  margin-top: 16px;
  font-size: 13px;
  font-weight: 500;
}
.tasks dialog :is(input:not([type='checkbox']), select) {
  height: 38px;
  font-size: 14px;
  font-weight: 400;
  width: 100%;
}
.detail-state {
  margin-top: 12px;
}
.detail-state .progress {
  flex: 1;
  margin-top: 0;
}
dl {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 10px 16px;
  font-size: 13px;
  margin: 20px 0;
}
dd {
  margin: 0;
  font-variant-numeric: tabular-nums;
}
footer {
  margin-top: 24px;
  justify-content: flex-end;
  gap: 8px;
}
@container (max-width: 980px) {
  .name {
    width: auto;
  }
  .filters {
    grid-template-columns: 1fr 1fr 1fr auto;
  }
  .lookup {
    grid-column: 1 / -1;
  }
  td,
  th {
    padding: 10px 6px;
  }
}
@container (max-width: 830px) {
  .records {
    padding: 12px;
  }
  table,
  tbody {
    display: block;
  }
  thead {
    display: none;
  }
  tbody tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 128px;
    grid-template-areas: 'name state' 'result result' 'times actions';
    align-items: center;
    gap: 8px 12px;
    border-top: 1px solid var(--line);
    padding: 14px 0;
  }
  td {
    padding: 0;
    border: 0;
  }
  .check {
    display: none;
  }
  .state {
    grid-area: state;
    width: 100%;
    min-width: 0;
  }
  .dates {
    grid-area: times;
  }
  .dates > div:not(:first-child) {
    display: none;
  }
  .result {
    grid-area: result;
    color: var(--muted);
  }
  .actions {
    grid-area: actions;
  }
  .actions > div {
    justify-content: flex-end;
  }
  .name {
    grid-area: name;
  }
  .pager {
    border-top: 1px solid var(--line);
    margin: 0;
    padding-top: 12px;
  }
}
@container (max-width: 590px) {
  .filters {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
    font-size: 13px;
  }
  .update small {
    display: none;
  }
  .tools {
    gap: 9px;
  }
  .tabs button:not(.btn) {
    padding: 7px 9px;
    font-size: 13px;
  }
  .update {
    font-size: 12px;
  }
  tbody tr {
    grid-template-columns: minmax(0, 1fr) 98px;
  }
  .actions > div {
    gap: 8px;
    flex-wrap: wrap;
  }
  .dates {
    white-space: normal;
    font-size: 11px;
  }
  .dates span {
    display: none;
  }
  .pager {
    justify-content: center;
    gap: 5px;
    font-size: 12px;
  }
  .pager button:not(.btn) {
    padding-inline: 2px;
  }
  dialog section {
    padding: 16px;
  }
}
</style>
