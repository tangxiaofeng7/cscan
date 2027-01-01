<script setup>
import { computed, ref, watch } from 'vue'
import { CalendarDays, List, Plus, Clock3, Pencil, Search, X, ChevronLeft, ChevronRight } from 'lucide-vue-next'

const props = defineProps({ en: Boolean, query: String })
const emit = defineEmits(['notify'])
const t = (cn, en) => (props.en ? en : cn)
const days = computed(() =>
  props.en
    ? ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
    : ['周一', '周二', '周三', '周四', '周五', '周六', '周日']
)
const examples = [
  ['资产周报', 'Weekly inventory', 0, '09:00'],
  ['项目例会摘要', 'Project brief', 0, '14:30'],
  ['分组统计', 'Group summary', 1, '11:00'],
  ['节点资源回顾', 'Worker review', 2, '10:30'],
  ['任务完成率', 'Completion review', 3, '15:00'],
  ['风险周报', 'Weekly risk report', 4, '16:30'],
  ['归档检查', 'Archive review', 5, '09:30'],
  ['周末概览', 'Weekend digest', 6, '18:00']
]
const items = ref(examples.map(([cn, en, day, time], id) => ({ id, cn, en, day, time, active: id !== 4 && id !== 6 })))
const nameOf = (item) => item.name || t(item.cn, item.en)
const keyword = ref(props.query || '')
watch(
  () => props.query,
  (q) => {
    keyword.value = q || ''
  }
)
const mode = ref('week')
const status = ref('all')
const week = ref(0)
const dialog = ref(null)
const draft = ref({})
const error = ref(false)
const dates = computed(() => {
  const today = new Date()
  const monday = today.getDate() - ((today.getDay() + 6) % 7) + week.value * 7
  return days.value.map((label, day) => {
    const d = new Date(today)
    d.setDate(monday + day)
    return { label, day, date: d.getMonth() + 1 + '/' + d.getDate(), today: today.toDateString() === d.toDateString() }
  })
})
const enabled = computed(() => items.value.filter((item) => item.active).length)
const visible = computed(() =>
  items.value
    .filter((item) => {
      const term = keyword.value.toLowerCase().trim()
      return (
        (status.value === 'all' || item.active === (status.value === 'on')) &&
        [nameOf(item), days.value[item.day], item.time].some((str) => str.toLowerCase().includes(term))
      )
    })
    .sort((a, b) => a.day - b.day || a.time.localeCompare(b.time))
)
function edit(item, day = 0) {
  draft.value = item ? { ...item, name: nameOf(item) } : { id: null, name: '', day, time: '09:00', active: true }
  error.value = false
  dialog.value.showModal()
}
function save() {
  const entry = { ...draft.value, name: draft.value.name.trim() }
  if (!/^[\p{L}\p{N} _-]{1,36}$/u.test(entry.name)) {
    error.value = true
    return
  }
  const creating = entry.id === null
  if (creating) {
    entry.id = items.value.length
    items.value.push(entry)
  } else {
    const original = items.value.find((item) => item.id === entry.id)
    if (!original.name && nameOf(original) === entry.name) delete entry.name
    Object.assign(original, entry)
  }
  reset()
  dialog.value.close()
  emit('notify', creating ? t('已创建演示计划', 'Demo schedule created') : t('计划已保存', 'Schedule saved'))
}
function toggle(item) {
  item.active = !item.active
  emit('notify', nameOf(item) + ' · ' + (item.active ? t('已启用', 'Enabled') : t('已暂停', 'Paused')))
}
function reset() {
  keyword.value = ''
  status.value = 'all'
}
</script>

<template>
  <section class="panel schedules">
    <div class="bar">
      <div class="filters">
        <label class="search"
          ><Search :size="15" /><input
            v-model="keyword"
            :aria-label="t('搜索计划', 'Search schedules')"
            :placeholder="t('搜索计划', 'Search schedules')"
        /></label>
        <select v-model="status" :aria-label="t('计划状态', 'Status')">
          <option value="all">{{ t('全部状态', 'All statuses') }}</option>
          <option value="on">{{ t('已启用', 'Enabled') }}</option>
          <option value="off">{{ t('已暂停', 'Paused') }}</option>
        </select>
      </div>
      <div class="actions">
        <div class="switcher">
          <button :aria-pressed="mode === 'week'" @click="mode = 'week'">
            <CalendarDays :size="15" />{{ t('周视图', 'Week') }}
          </button>
          <button :aria-pressed="mode === 'list'" @click="mode = 'list'">
            <List :size="15" />{{ t('列表', 'List') }}
          </button>
        </div>
        <button class="btn primary" @click="edit(null)"><Plus :size="15" />{{ t('新建计划', 'New schedule') }}</button>
      </div>
    </div>
    <div class="bar sub">
      <div v-if="mode === 'week'" class="pager">
        <button class="btn icon" :aria-label="t('上一周', 'Previous week')" @click="week--">
          <ChevronLeft :size="16" />
        </button>
        <strong>{{ dates[0].date }} – {{ dates[6].date }}</strong>
        <button class="btn icon" :aria-label="t('下一周', 'Next week')" @click="week++">
          <ChevronRight :size="16" />
        </button>
        <button v-if="week" class="btn" @click="week = 0">{{ t('本周', 'This week') }}</button>
      </div>
      <span
        >{{ t('已启用', 'Enabled') }} {{ enabled }} / {{ items.length }} ·
        {{ t('仅预览，不实际执行', 'Preview only. Nothing runs.') }}</span
      >
    </div>
    <div v-if="!visible.length" class="empty">
      {{ t('没有匹配的计划', 'No matching schedules') }}
      <button class="btn" @click="reset">{{ t('重置筛选', 'Clear filters') }}</button>
    </div>
    <div v-else-if="mode === 'week'" class="calendar">
      <div v-for="d in dates" :key="d.day" class="day" :class="{ today: d.today }">
        <div class="day-label">
          {{ d.label }}<b>{{ d.date }}</b>
        </div>
        <article
          v-for="item in visible.filter((i) => i.day === d.day)"
          :key="item.id"
          :class="{ paused: !item.active }"
        >
          <button class="event" :aria-label="t('编辑', 'Edit') + ' ' + nameOf(item)" @click="edit(item)">
            <span><Clock3 :size="13" />{{ item.time }}</span
            ><strong>{{ nameOf(item) }}</strong>
          </button>
          <div class="bottom">
            <button
              class="slider"
              role="switch"
              :aria-checked="item.active"
              :aria-label="nameOf(item)"
              @click="toggle(item)"
            ></button>
            <button
              class="pen"
              :title="t('编辑', 'Edit')"
              :aria-label="t('编辑', 'Edit') + ' ' + nameOf(item)"
              @click="edit(item)"
            >
              <Pencil :size="13" />
            </button>
          </div>
        </article>
        <button
          class="add"
          :title="t('新建计划', 'Add schedule')"
          :aria-label="t('新建计划', 'New schedule') + ' ' + d.label"
          @click="edit(null, d.day)"
        >
          <Plus :size="15" />
        </button>
      </div>
    </div>
    <div v-else class="listing">
      <div class="row head">
        <span>{{ t('计划名称', 'Schedule') }}</span
        ><span>{{ t('每周重复', 'Repeat weekly') }}</span> <span>{{ t('时间', 'Time') }}</span
        ><span>{{ t('状态', 'Status') }}</span
        ><span>{{ t('操作', 'Actions') }}</span>
      </div>
      <div v-for="item in visible" :key="item.id" class="row">
        <button class="title" @click="edit(item)">{{ nameOf(item) }}</button>
        <span>{{ days[item.day] }}</span
        ><span>{{ item.time }}</span>
        <div class="state">
          <button
            class="slider"
            role="switch"
            :aria-checked="item.active"
            :aria-label="nameOf(item)"
            @click="toggle(item)"
          ></button>
          {{ item.active ? t('已启用', 'Enabled') : t('已暂停', 'Paused') }}
        </div>
        <button class="edit" @click="edit(item)"><Pencil :size="13" />{{ t('编辑', 'Edit') }}</button>
      </div>
    </div>

    <dialog ref="dialog" aria-labelledby="schedule-heading" @click.self="dialog.close()">
      <form @submit.prevent="save">
        <div class="bar">
          <h3 id="schedule-heading">
            {{ draft.id === null ? t('新建计划', 'New schedule') : t('编辑计划', 'Edit schedule') }}
          </h3>
          <button type="button" class="btn icon" :aria-label="t('关闭', 'Close')" @click="dialog.close()">
            <X :size="16" />
          </button>
        </div>
        <label
          >{{ t('计划名称', 'Schedule name') }}
          <input
            v-model="draft.name"
            required
            maxlength="36"
            autofocus
            :placeholder="t('例如 资产周报', 'e.g. Weekly inventory')"
            @input="error = false"
          />
        </label>
        <small v-if="error" role="alert">{{
          t('请使用文字、数字、空格、短横线或下划线。', 'Use letters, numbers, spaces, hyphens or underscores.')
        }}</small>
        <div class="pair">
          <label
            >{{ t('每周重复', 'Repeat weekly') }}
            <select v-model="draft.day">
              <option v-for="(day, i) in days" :key="i" :value="i">{{ day }}</option>
            </select>
          </label>
          <label>{{ t('本地时间', 'Local time') }}<input v-model="draft.time" type="time" required /></label>
        </div>
        <label class="check"
          ><input type="checkbox" v-model="draft.active" />{{ t('启用演示计划', 'Enable in demo') }}</label
        >
        <p>
          {{
            t(
              '仅使用当前会话的示例数据，不会执行后台任务。',
              'This preview uses sample data for this session. No background tasks run.'
            )
          }}
        </p>
        <div class="footer">
          <button type="button" class="btn" @click="dialog.close()">{{ t('取消', 'Cancel') }}</button>
          <button type="submit" class="btn primary">{{ t('保存', 'Save') }}</button>
        </div>
      </form>
    </dialog>
  </section>
</template>

<style scoped>
.schedules {
  container-type: inline-size;
  padding: 16px;
  font-size: 14px;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
.bar,
.actions,
.pager,
.filters,
.switcher,
.switcher button,
.search,
.day-label,
.event span,
.bottom,
.state,
.edit,
.footer,
.empty,
.check {
  display: flex;
  align-items: center;
  gap: 8px;
}
.bar,
.day-label,
.bottom {
  justify-content: space-between;
}
.bar,
.actions,
.filters,
.pager,
.empty {
  flex-wrap: wrap;
}
.search,
select,
form input:not([type='checkbox']) {
  padding: 0 10px;
  background: var(--bg);
  border: 1px solid var(--line);
  border-radius: 7px;
  height: 34px;
  color: var(--text);
  font: inherit;
  font-size: 13px;
  min-width: 0;
}
.search {
  color: var(--muted);
  max-width: 205px;
}
.search:focus-within {
  border-color: var(--blue);
}
.search input {
  outline: 0;
  background: transparent;
  color: var(--text);
  width: 100%;
  min-width: 0;
  font: inherit;
  border: 0;
}
.switcher {
  background: var(--bg);
  border: 1px solid var(--line);
  border-radius: 8px;
  padding: 3px;
  gap: 3px;
}
.switcher button {
  padding: 6px 9px;
  color: var(--muted);
  font-size: 13px;
  border-radius: 5px;
}
.switcher button[aria-pressed='true'] {
  color: var(--text);
  background: var(--hover);
}
.sub {
  margin: 20px 0 14px;
  font-size: 13px;
  color: var(--muted);
}
.pager {
  color: var(--text);
}
.calendar {
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  border: 1px solid var(--line);
  border-radius: 9px;
  overflow: hidden;
}
.day {
  padding: 10px;
  min-height: 340px;
}
.day + .day {
  border-left: 1px solid var(--line);
}
.day-label {
  color: var(--muted);
  font-size: 13px;
  margin-bottom: 14px;
}
.day-label b {
  font-weight: 500;
}
.today {
  background: color-mix(in srgb, var(--blue) 4%, transparent);
}
.today .day-label {
  color: var(--blue);
}
article {
  margin-bottom: 10px;
  border-radius: 6px;
  padding: 10px;
  background: color-mix(in srgb, var(--blue) 8%, var(--panel));
  border-left: 3px solid var(--blue);
}
article.paused {
  background: var(--surface);
  border-color: var(--muted);
  color: var(--muted);
}
.event {
  width: 100%;
  text-align: left;
  overflow-wrap: anywhere;
  font-size: 13px;
}
.event strong {
  font-weight: 500;
  line-height: 1.55;
}
.event span {
  color: var(--blue);
  font-size: 12px;
  margin-bottom: 5px;
  gap: 5px;
}
.paused .event span,
.pen {
  color: var(--muted);
}
.bottom {
  margin-top: 10px;
}
.pen {
  padding: 3px;
  display: flex;
}
.event:hover strong,
.title:hover,
.pen:hover,
.edit:hover {
  color: var(--blue);
}
.add {
  display: grid;
  width: 100%;
  place-items: center;
  border: 1px dashed var(--line);
  border-radius: 6px;
  height: 30px;
  color: var(--muted);
}
.add:hover {
  color: var(--text);
  background: var(--hover);
}
.slider {
  position: relative;
  width: 32px;
  height: 18px;
  border-radius: 13px;
  background: var(--muted);
  flex-shrink: 0;
}
.slider::before {
  content: '';
  position: absolute;
  left: 3px;
  top: 3px;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  background: var(--panel);
  transition: transform 140ms;
}
.slider[aria-checked='true'] {
  background: var(--text);
}
.slider[aria-checked='true']::before {
  transform: translateX(14px);
}
.row {
  display: grid;
  align-items: center;
  grid-template-columns: 2fr 1fr 0.8fr 1.2fr 0.65fr;
  padding: 16px 12px;
  gap: 10px;
  border-bottom: 1px solid var(--line);
}
.row:hover {
  background: var(--surface);
}
.head {
  padding-block: 11px;
  border-radius: 6px;
  color: var(--muted);
  background: var(--hover);
  font-size: 13px;
}
.title {
  text-align: left;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.edit,
.state {
  font-size: 13px;
}
.empty {
  padding: 40px 0;
  justify-content: center;
  color: var(--muted);
}
dialog {
  margin: auto;
  width: min(440px, 94vw);
  max-width: 94vw;
  max-height: 85dvh;
  padding: 0;
  border-radius: 14px;
  color: var(--text);
  background: var(--panel);
  border: 1px solid var(--line);
  box-shadow: 0 20px 60px #0004;
}
dialog::backdrop {
  background: #0007;
}
form {
  padding: 20px;
  display: grid;
  gap: 16px;
  grid-template-columns: minmax(0, 1fr);
}
form h3,
form p {
  margin: 0;
}
form p {
  color: var(--muted);
  font-size: 13px;
  line-height: 1.6;
}
form label:not(.check) {
  display: grid;
  gap: 7px;
  min-width: 0;
}
form small {
  color: var(--red);
}
.pair {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
.footer {
  justify-content: flex-end;
}
@container (max-width:920px) {
  .calendar {
    grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
    gap: 1px;
    background: var(--line);
  }
  .day {
    min-height: 155px;
    background: var(--panel);
  }
  .day + .day {
    border: 0;
  }
}
@container (max-width:640px) {
  .row {
    grid-template-columns: 1fr 1fr 1fr;
    gap: 12px;
    padding-inline: 0;
  }
  .head {
    display: none;
  }
  .title {
    grid-column: 1 / -1;
  }
  .state {
    grid-column: span 2;
  }
  .filters,
  .actions {
    width: 100%;
    justify-content: space-between;
  }
  .search {
    flex: 1;
  }
  .switcher button {
    padding: 6px;
  }
  .actions .btn {
    padding-inline: 8px;
    font-size: 13px;
  }
}
@container (max-width:335px) {
  .calendar {
    grid-template-columns: 1fr;
  }
  .day {
    min-height: 0;
  }
}
</style>
