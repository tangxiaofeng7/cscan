<script setup>
import { computed, nextTick, onDeactivated, ref, watch } from 'vue'
import {
  Archive,
  ArchiveRestore,
  ArrowDownUp,
  ArrowRight,
  Check,
  ChevronLeft,
  ChevronRight,
  CircleCheck,
  Clock3,
  Download,
  FileSearch,
  ListChecks,
  LoaderCircle,
  PencilLine,
  RotateCcw,
  Search,
  ShieldCheck,
  X
} from 'lucide-vue-next'

const props = defineProps({ en: Boolean, query: String, category: String })
const emit = defineEmits(['notify', 'navigate'])
const t = (zh, en) => (props.en ? en : zh)
const orgs = [
  ['产品研发部', 'Product', '#4285ff'],
  ['基础平台部', 'Platform', '#14b8a6'],
  ['客户服务部', 'Support', '#a78bfa']
]
const states = [
  ['已完成', 'Completed'],
  ['进行中', 'In progress'],
  ['等待中', 'Pending']
]
const levels = [
  ['正常', 'Clear'],
  ['低风险', 'Low'],
  ['中风险', 'Medium'],
  ['高风险', 'High']
]
const findings = [
  ['暂无待处理事项', 'No outstanding findings'],
  ['资产责任人待确认', 'Confirm the asset owner'],
  ['证书即将到期', 'Certificate expires soon'],
  ['组件安全更新待处理', 'Component security update pending']
]
const views = [
  ['targets', '目标视图', 'Target view'],
  ['risks', '风险视图', 'Risks'],
  ['global', '全局视图', 'Global view']
]
const inventory = [
  ['portal', 0, 'Web', 18, 3, 0, 3, '企业服务门户', 'Customer portal', 'Vue · Nginx'],
  ['api', 1, 'API', 12, 9, 1, 2, '开放平台统一网关', 'Public API gateway', 'Go · REST'],
  ['192.0.2.24', 1, 'CDN', 4, 26, 0, 0, '静态内容分发节点', 'Static content delivery', 'Nginx'],
  ['help', 2, 'Web', 6, 48, 0, 1, '帮助中心与常见问题', 'Help center and FAQs', 'Vue'],
  ['shop', 0, 'Web', 9, 120, 2, 0, '商城预发布环境', 'Storefront preview', 'React'],
  ['status', 1, 'Web', 3, 240, 0, 0, '服务状态公告', 'Service status page', 'Vue'],
  ['docs', 0, 'Web', 8, 300, 0, 2, '开发者文档', 'Developer docs', 'VitePress'],
  ['198.51.100.14', 1, 'CDN', 5, 360, 1, 1, '图片分发节点', 'Image distribution', 'Nginx'],
  ['support', 2, 'API', 6, 420, 0, 3, '客户工单中心', 'Support tickets', 'Go · REST'],
  ['billing', 0, 'API', 14, 480, 0, 0, '账务测试环境', 'Billing sandbox', 'Go · REST'],
  ['assets', 1, 'CDN', 7, 540, 2, 0, '媒体资源中心', 'Media library', 'Nginx'],
  ['feedback', 2, 'Web', 4, 720, 0, 2, '用户反馈', 'Customer feedback', 'Vue'],
  ['legacy', 0, 'Web', 2, 2880, 0, 0, '旧版门户', 'Legacy portal', 'Vue']
]
const assets = ref(
  inventory.map(([host, org, type, services, age, state, level, zh, en, stack]) => ({
    host: host.includes('.') ? host : host + '.example.test',
    org,
    type,
    services,
    age,
    state,
    level,
    note: [zh, en],
    stack,
    test: ['shop', 'billing'].includes(host),
    reviewed: false,
    archived: host === 'legacy'
  }))
)
const view = ref('targets')
const search = ref('')
const org = ref('')
const type = ref('')
const status = ref('')
const archived = ref(false)
const sort = ref('')
const page = ref(1)
const size = ref(6)
const selected = ref([])
const drawer = ref(null)
onDeactivated(() => drawer.value?.close())
const current = ref(null)
const assigning = ref(false)
const label = (pair) => t(pair[0], pair[1])
const ago = (minutes) => {
  if (minutes < 60) return t(minutes + ' 分钟前', minutes + ' min ago')
  if (minutes < 1440) return t(Math.floor(minutes / 60) + ' 小时前', Math.floor(minutes / 60) + ' h ago')
  return t(Math.floor(minutes / 1440) + ' 天前', Math.floor(minutes / 1440) + ' d ago')
}
const environment = (a) => (a.test ? t('测试', 'Test') : t('生产', 'Production'))
const pending = (a) => a.level > 0 && !a.reviewed
const sum = (list) => list.reduce((n, a) => n + a.services, 0)
const matching = computed(() => {
  const term = search.value.trim().toLowerCase()
  return assets.value.filter(
    (a) =>
      a.archived === archived.value &&
      (org.value === '' || a.org === org.value) &&
      (!type.value || type.value === a.type) &&
      (status.value === '' ||
        (status.value === 'todo' ? pending(a) : status.value === 'reviewed' ? a.reviewed : status.value === a.state)) &&
      (!term ||
        [a.host, ...a.note, a.type, ...orgs[a.org].slice(0, 2), a.stack, environment(a)]
          .join(' ')
          .toLowerCase()
          .includes(term))
  )
})
const rows = computed(() => {
  const list = view.value === 'risks' ? matching.value.filter((a) => a.level) : [...matching.value]
  if (sort.value === 'services') list.sort((a, b) => b.services - a.services)
  if (sort.value === 'level') list.sort((a, b) => b.level - a.level)
  return list
})
const summary = computed(() =>
  orgs
    .map((name, i) => ({
      name,
      i,
      list: rows.value.filter((a) => a.org === i)
    }))
    .filter((g) => g.list.length)
)
const count = computed(() => Math.max(1, Math.ceil(rows.value.length / size.value)))
const visible = computed(() => rows.value.slice((page.value - 1) * size.value, page.value * size.value))
const marked = computed(() => visible.value.filter((a) => selected.value.includes(a.host)).length)
const chosen = computed(() => rows.value.filter((a) => selected.value.includes(a.host)))
function clearFilters() {
  search.value = org.value = type.value = status.value = sort.value = ''
  archived.value = false
  page.value = 1
  selected.value = []
}
watch(
  () => [props.query, props.category],
  ([q, cat]) => {
    clearFilters()
    view.value = cat === 'risks' ? 'risks' : 'targets'
    search.value = q || ''
  },
  { immediate: true }
)
watch([search, org, type, status, archived, view, size, sort], () => {
  page.value = 1
  selected.value = []
})
watch(rows, (list) => {
  page.value = Math.min(page.value, count.value)
  selected.value = selected.value.filter((host) => list.some((a) => a.host === host))
})
function togglePage() {
  const set = new Set(selected.value)
  const remove = marked.value === visible.value.length
  visible.value.forEach((a) => (remove ? set.delete(a.host) : set.add(a.host)))
  selected.value = [...set]
}
function changeArchive() {
  const list = chosen.value
  list.forEach((a) => {
    a.archived = !archived.value
  })
  selected.value = []
  emit(
    'notify',
    archived.value
      ? t('已恢复 ' + list.length + ' 项资产', list.length + ' assets restored')
      : t('已归档 ' + list.length + ' 项资产', list.length + ' assets archived')
  )
}
function openGroup(i, riskOnly) {
  org.value = i
  view.value = riskOnly ? 'risks' : 'targets'
  if (riskOnly) status.value = 'todo'
}
async function openDetail(asset, edit = false) {
  current.value = asset
  assigning.value = edit
  await nextTick()
  drawer.value.showModal()
}
function review() {
  current.value.reviewed = !current.value.reviewed
  emit('notify', current.value.reviewed ? t('已标记为已复核', 'Marked as reviewed') : t('已撤销复核', 'Review undone'))
  drawer.value.close()
}
function exportCsv() {
  const list = chosen.value.length ? chosen.value : rows.value
  const records = [
    [
      t('资产', 'Asset'),
      t('类型', 'Type'),
      t('组织', 'Organization'),
      t('服务', 'Services'),
      t('风险', 'Risk'),
      t('复核状态', 'Review')
    ],
    ...list.map((a) => [
      a.host,
      a.type,
      label(orgs[a.org]),
      a.services,
      label(levels[a.level]),
      a.reviewed ? t('已复核', 'Reviewed') : t('未复核', 'Not reviewed')
    ])
  ]
  const csv = records
    .map((record) => record.map((s) => '"' + String(s).replaceAll('"', '""') + '"').join(','))
    .join('\r\n')
  const href = URL.createObjectURL(new Blob(['\uFEFF', csv], { type: 'text/csv;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = href
  link.download = 'cscan-demo-assets.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(href), 1000)
  emit('notify', t('已导出 ' + list.length + ' 条示例记录', list.length + ' sample records exported'))
}
</script>

<template>
  <div class="inventory">
    <div class="summary-row">
      <div class="totals" aria-live="polite">
        <span
          >{{ t('资产', 'Assets') }} <strong>{{ rows.length }}</strong></span
        >
        <span
          >{{ t('服务', 'Services') }} <strong>{{ sum(rows) }}</strong></span
        >
        <span
          >{{ t('风险待复核', 'Open risks') }} <strong class="pending">{{ rows.filter(pending).length }}</strong></span
        >
      </div>
      <div class="views">
        <button
          v-for="[id, zh, enName] in views"
          :key="id"
          type="button"
          :aria-pressed="view === id"
          @click="view = id"
        >
          {{ t(zh, enName) }}
        </button>
      </div>
    </div>
    <div class="panel ledger">
      <div class="toolbar">
        <label class="search">
          <Search :size="16" />
          <input
            v-model="search"
            type="search"
            :placeholder="t('搜索资产、技术栈、备注…', 'Search assets, stack, notes…')"
            :aria-label="t('搜索资产', 'Search assets')"
          />
        </label>
        <select v-model="org" :aria-label="t('组织', 'Organization')">
          <option value="">{{ t('全部组织', 'All organizations') }}</option>
          <option v-for="(name, i) in orgs" :key="i" :value="i">{{ label(name) }}</option>
        </select>
        <select v-model="type" :aria-label="t('类型', 'Type')">
          <option value="">{{ t('全部类型', 'All types') }}</option>
          <option v-for="kind in ['Web', 'API', 'CDN']" :key="kind">{{ kind }}</option>
        </select>
        <select v-model="status" :aria-label="t('状态', 'Status')">
          <option value="">{{ t('全部状态', 'All statuses') }}</option>
          <option v-for="(state, i) in states" :key="i" :value="i">{{ label(state) }}</option>
          <option value="todo">{{ t('风险待复核', 'Open risks') }}</option>
          <option value="reviewed">{{ t('已复核', 'Reviewed') }}</option>
        </select>
        <label class="archive-toggle"><input v-model="archived" type="checkbox" />{{ t('已归档', 'Archived') }}</label>
        <button
          class="btn icon"
          type="button"
          :title="t('重置筛选', 'Reset filters')"
          :aria-label="t('重置筛选', 'Reset filters')"
          @click="clearFilters"
        >
          <RotateCcw :size="15" />
        </button>
        <div class="tools">
          <button class="btn" type="button" :disabled="!rows.length" @click="exportCsv">
            <Download :size="15" />{{ t('导出', 'Export') }}{{ chosen.length ? ' (' + chosen.length + ')' : '' }}
          </button>
          <button class="btn primary" type="button" @click="emit('navigate', 'tasks')">
            <ListChecks :size="16" />{{ t('任务记录', 'Task records') }}
          </button>
          <button v-if="view !== 'global'" class="btn" type="button" :disabled="!chosen.length" @click="changeArchive">
            <ArchiveRestore v-if="archived" :size="15" /><Archive v-else :size="15" />
            {{ archived ? t('恢复', 'Restore') : t('归档', 'Archive') }}
          </button>
        </div>
      </div>

      <div v-if="view === 'global'" class="groups">
        <div v-for="group in summary" :key="group.i" class="org-row">
          <div class="org-title"><i :style="{ background: group.name[2] }"></i>{{ label(group.name) }}</div>
          <span
            >{{ t('资产', 'Assets') }} <b>{{ group.list.length }}</b></span
          >
          <span
            >{{ t('服务', 'Services') }} <b>{{ sum(group.list) }}</b></span
          >
          <button class="text-btn" :disabled="!group.list.some(pending)" @click="openGroup(group.i, true)">
            {{ t('风险待复核', 'Open risks') }} {{ group.list.filter(pending).length }}
          </button>
          <button class="btn" @click="openGroup(group.i, false)">
            {{ t('查看资产', 'View assets') }}<ArrowRight :size="15" />
          </button>
        </div>
      </div>

      <template v-else>
        <div class="line table-head">
          <input
            type="checkbox"
            :checked="!!marked && marked === visible.length"
            :indeterminate="!!marked && marked < visible.length"
            :disabled="!visible.length"
            :aria-label="t('全选本页', 'Select page')"
            @change="togglePage"
          />
          <span>{{ t('目标', 'Target') }}</span>
          <button
            class="sort"
            :aria-pressed="sort === 'services'"
            @click="sort = sort === 'services' ? '' : 'services'"
          >
            {{ t('服务', 'Services') }} <ArrowDownUp :size="12" />
          </button>
          <button class="sort" :aria-pressed="sort === 'level'" @click="sort = sort === 'level' ? '' : 'level'">
            {{ t('风险', 'Risk') }} <ArrowDownUp :size="12" />
          </button>
          <span>{{ t('最近发现', 'Last seen') }}</span
          ><span>{{ t('关联任务', 'Linked task') }}</span>
        </div>
        <div
          v-for="a in visible"
          :key="a.host"
          class="line asset"
          :class="{ marked: selected.includes(a.host) }"
          @click="openDetail(a)"
        >
          <input v-model="selected" type="checkbox" :value="a.host" :aria-label="a.host" @click.stop />
          <div class="identity">
            <div class="host">
              <i :style="{ background: orgs[a.org][2] }"></i>
              <button class="text-btn hostname" @click.stop="openDetail(a)">{{ a.host }}</button>
              <span class="chip">{{ environment(a) }}</span
              ><span class="chip">{{ a.type }}</span>
              <button
                class="edit"
                type="button"
                :aria-label="t('修改资产归属', 'Edit ownership')"
                @click.stop="openDetail(a, true)"
              >
                <PencilLine :size="13" />
              </button>
            </div>
            <div class="owner">
              <strong>{{ t('资产登记', 'Registration') }}</strong
              ><span>{{ t('已登记', 'Registered') }}</span
              >{{ t('资产所属', 'Owner') }} {{ label(orgs[a.org]) }}
            </div>
            <div class="note"><PencilLine :size="12" />{{ label(a.note) }}</div>
          </div>
          <span class="services">{{ a.services }} {{ t('个服务', 'services') }}</span>
          <span class="level" :class="'level-' + a.level">{{ label(levels[a.level]) }}</span>
          <span class="age">{{ ago(a.age) }}</span>
          <div class="linked">
            <LoaderCircle v-if="a.state === 1" :size="15" class="running" />
            <Clock3 v-else-if="a.state === 2" :size="15" class="pending" />
            <CircleCheck v-else :size="15" class="done" />
            <div>
              {{ label(states[a.state])
              }}<small>{{ a.reviewed ? t('已复核', 'Reviewed') : t('结果待确认', 'Awaiting review') }}</small>
            </div>
          </div>
        </div>
      </template>
      <div v-if="!rows.length" class="empty">
        <FileSearch :size="30" />{{ t('没有符合条件的资产', 'No matching assets') }}
        <button class="btn" @click="clearFilters">{{ t('重置筛选', 'Reset filters') }}</button>
      </div>
      <div v-if="view !== 'global' && rows.length" class="pagination">
        <span v-if="chosen.length" class="selection">{{ t('已选', 'Selected') }} {{ chosen.length }}</span>
        <span>{{ t('共 ' + rows.length + ' 条', rows.length + ' total') }}</span>
        <select v-model.number="size" :aria-label="t('每页数量', 'Page size')">
          <option v-for="n in [6, 10, 20]" :key="n" :value="n">{{ n }}{{ t(' 条/页', ' / page') }}</option>
        </select>
        <button class="pager" :disabled="page === 1" :aria-label="t('上一页', 'Previous page')" @click="page--">
          <ChevronLeft :size="16" />
        </button>
        <button
          v-for="n in count"
          :key="n"
          class="pager"
          :aria-current="page === n ? 'page' : undefined"
          @click="page = n"
        >
          {{ n }}
        </button>
        <button class="pager" :disabled="page === count" :aria-label="t('下一页', 'Next page')" @click="page++">
          <ChevronRight :size="16" />
        </button>
      </div>
    </div>

    <dialog ref="drawer" class="drawer" :aria-label="t('资产详情', 'Asset details')" @click.self="drawer.close()">
      <div v-if="current" class="drawer-body">
        <div class="drawer-head">
          <strong>{{ t('资产详情', 'Asset details') }}</strong
          ><button class="btn icon" :aria-label="t('关闭', 'Close')" @click="drawer.close()"><X :size="17" /></button>
        </div>
        <h3>{{ current.host }}</h3>
        <p>{{ label(current.note) }}</p>
        <dl>
          <dt>{{ t('资产所属', 'Owner') }}</dt>
          <dd>
            <select
              v-if="assigning"
              v-model="current.org"
              :aria-label="t('资产所属', 'Owner')"
              @change="assigning = false"
            >
              <option v-for="(name, i) in orgs" :key="i" :value="i">{{ label(name) }}</option>
            </select>
            <button v-else class="text-btn" @click="assigning = true">
              {{ label(orgs[current.org]) }} <PencilLine :size="14" />
            </button>
          </dd>
          <dt>{{ t('类型', 'Type') }}</dt>
          <dd>{{ current.type }} · {{ environment(current) }}</dd>
          <dt>{{ t('技术栈', 'Stack') }}</dt>
          <dd>{{ current.stack }}</dd>
          <dt>{{ t('服务数量', 'Services') }}</dt>
          <dd>{{ current.services }}</dd>
          <dt>{{ t('最近发现', 'Last seen') }}</dt>
          <dd>{{ ago(current.age) }}</dd>
          <dt>{{ t('关联任务', 'Linked task') }}</dt>
          <dd>
            <button class="text-btn" @click="emit('navigate', 'tasks')">
              {{ label(states[current.state]) }}<ArrowRight :size="14" />
            </button>
          </dd>
        </dl>
        <div class="finding">
          <div>
            <ShieldCheck :size="18" /><strong>{{ t('风险复核', 'Risk review') }}</strong
            ><span class="level" :class="'level-' + current.level">{{ label(levels[current.level]) }}</span>
          </div>
          <p>{{ label(findings[current.level]) }}</p>
          <small>{{ current.reviewed ? t('已复核', 'Reviewed') : t('结果待确认', 'Awaiting review') }}</small>
        </div>
        <div class="drawer-end">
          <small>{{ t('演示数据仅在当前页面生效。', 'Changes apply only to this demo.') }}</small>
          <button class="btn primary" @click="review">
            <RotateCcw v-if="current.reviewed" :size="15" /><Check v-else :size="15" />{{
              current.reviewed ? t('撤销复核', 'Undo review') : t('标记为已复核', 'Mark as reviewed')
            }}
          </button>
        </div>
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.inventory {
  container: ledger / inline-size;
  color: var(--text);
  font-size: 14px;
  min-width: 0;
  --soft: color-mix(in srgb, var(--muted) 10%, var(--panel));
}
.summary-row,
.totals,
.views,
.toolbar,
.tools,
.search,
.archive-toggle,
.host,
.owner,
.note,
.linked,
.pagination,
.drawer-head,
.drawer-end,
.finding > div,
.org-title {
  display: flex;
  align-items: center;
  gap: 9px;
}
.summary-row {
  justify-content: space-between;
  flex-wrap: wrap;
  margin-bottom: 16px;
  gap: 14px;
}
.totals {
  color: var(--muted);
  font-size: 13px;
  flex-wrap: wrap;
  gap: 12px;
}
.totals span + span {
  border-left: 1px solid var(--line);
  padding-left: 12px;
}
.totals strong {
  margin-left: 4px;
  color: var(--text);
  font-size: 16px;
  font-variant-numeric: tabular-nums;
}
.inventory .pending {
  color: var(--orange);
}
.views {
  padding: 3px;
  border-radius: 9px;
  gap: 2px;
  background: color-mix(in srgb, var(--muted) 19%, var(--panel));
}
.views button,
.sort,
.pager,
.edit,
.text-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  cursor: pointer;
  font: inherit;
  background: transparent;
  border: 0;
  color: var(--muted);
  padding: 0;
  border-radius: 6px;
}
.views button {
  padding: 6px 12px;
  font-size: 13px;
}
.views button[aria-pressed='true'] {
  box-shadow: 0 1px 4px #0002;
  background: var(--panel);
  color: var(--text);
}
.ledger {
  padding: 16px;
}
.toolbar {
  flex-wrap: wrap;
  margin-bottom: 16px;
  gap: 8px;
}
.tools {
  margin-left: auto;
  gap: 8px;
}
.tools .btn {
  white-space: nowrap;
}
.search,
.inventory select {
  background: var(--panel);
  border: 1px solid var(--line);
  border-radius: 7px;
  padding: 0 10px;
  font: inherit;
  color: var(--muted);
  min-height: 34px;
  font-size: 13px;
  box-sizing: border-box;
  min-width: 0;
}
.search {
  flex: 1 0 190px;
}
.search input {
  width: 100%;
  min-width: 0;
  border: none;
  outline: none;
  background: none;
  color: var(--text);
  padding: 0;
  font: inherit;
}
.search input::placeholder {
  color: var(--muted);
}
.inventory select {
  cursor: pointer;
}
.inventory option {
  color: var(--text);
  background: var(--panel);
}
.inventory input[type='checkbox'] {
  width: 14px;
  height: 14px;
  margin: 0;
  cursor: pointer;
  accent-color: var(--blue);
}
.search:focus-within,
.inventory select:focus {
  border-color: var(--blue);
  outline: 1px solid var(--blue);
}
.archive-toggle {
  font-size: 13px;
  cursor: pointer;
  white-space: nowrap;
  gap: 6px;
}
.line {
  display: grid;
  align-items: center;
  grid-template-columns: 20px minmax(0, 1fr) 96px 86px 112px 142px;
  padding: 11px 12px;
  gap: 10px;
  border-bottom: 1px solid var(--line);
  color: var(--muted);
  font-size: 13px;
  line-height: 1.5;
}
.table-head {
  background: var(--soft);
  padding-block: 9px;
}
.sort {
  color: inherit;
  font-size: 13px;
  justify-self: start;
}
.sort[aria-pressed='true'],
.pager[aria-current],
.text-btn,
.edit:hover,
.sort:hover,
.pager:not(:disabled):hover {
  color: var(--blue);
}
.asset {
  cursor: pointer;
}
.asset:hover {
  background: var(--hover);
}
.asset.marked {
  background: color-mix(in srgb, var(--blue) 6%, var(--panel));
}
.identity {
  min-width: 0;
  display: grid;
  gap: 4px;
  color: var(--text);
}
.host,
.owner {
  gap: 8px;
  flex-wrap: wrap;
}
.host i,
.org-title i {
  width: 8px;
  height: 8px;
  display: inline-block;
  border-radius: 50%;
}
.hostname {
  color: var(--text);
  font-size: 14px;
  font-weight: 550;
  overflow-wrap: anywhere;
  text-align: left;
}
.hostname:hover {
  color: var(--blue);
}
.chip {
  font-size: 12px;
  padding: 1px 8px;
  background: var(--soft);
  color: var(--muted);
  border-radius: 5px;
}
.edit {
  padding: 3px;
}
.owner {
  font-size: 12px;
}
.owner span {
  color: var(--blue);
  margin-right: 6px;
}
.note {
  font-size: 12px;
  gap: 5px;
  color: var(--muted);
}
.level {
  font-size: 12px;
  font-weight: 550;
  color: var(--tone);
  background: color-mix(in srgb, var(--tone) 10%, transparent);
  padding: 3px 8px;
  border-radius: 5px;
  width: fit-content;
  white-space: nowrap;
}
.level-0 {
  --tone: var(--accent);
}
.level-1 {
  --tone: var(--blue);
}
.level-2 {
  --tone: var(--orange);
}
.level-3 {
  --tone: var(--red);
}
.linked {
  color: var(--text);
  gap: 7px;
}
.linked small {
  color: var(--muted);
  font-size: 12px;
  display: block;
}
.done {
  color: var(--accent);
}
.running {
  color: var(--blue);
}
.pagination {
  justify-content: flex-end;
  flex-wrap: wrap;
  padding-top: 16px;
  font-size: 13px;
  color: var(--muted);
}
.pagination .selection {
  margin-right: auto;
  color: var(--blue);
}
.pager {
  width: 28px;
  height: 30px;
}
.pager[aria-current] {
  font-weight: 700;
  background: var(--soft);
}
.inventory button:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.empty {
  display: grid;
  justify-items: center;
  padding: 48px 10px;
  gap: 14px;
  color: var(--muted);
}
.org-row {
  display: grid;
  grid-template-columns: 1.2fr 0.9fr 0.9fr 1fr auto;
  align-items: center;
  border-top: 1px solid var(--line);
  gap: 12px;
  padding: 20px 8px;
}
.org-title {
  font-weight: 600;
}
.org-row span {
  color: var(--muted);
}
.org-row b {
  color: var(--text);
  padding-left: 3px;
}
.drawer {
  padding: 0;
  margin: 0 0 0 auto;
  position: fixed;
  inset: 0;
  width: min(435px, 100vw);
  max-width: 100vw;
  height: 100dvh;
  max-height: 100dvh;
  border: 0;
  border-left: 1px solid var(--line);
  border-radius: 0;
  background: var(--panel);
  color: var(--text);
  box-shadow: -20px 0 54px #0002;
}
.drawer::backdrop {
  background: #0007;
}
.drawer-body {
  padding: 20px 22px;
  min-height: 100%;
  box-sizing: border-box;
}
.drawer-head {
  font-size: 17px;
  justify-content: space-between;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--line);
}
.drawer h3 {
  overflow-wrap: anywhere;
  font-size: 21px;
  margin: 24px 0 8px;
}
.drawer p {
  color: var(--muted);
  margin: 8px 0;
}
.drawer dl {
  display: grid;
  grid-template-columns: minmax(88px, 35%) auto;
  align-items: center;
  gap: 17px 10px;
  margin: 28px 0;
}
.drawer dt,
.drawer small {
  color: var(--muted);
}
.drawer dd {
  margin: 0;
}
.finding {
  background: var(--soft);
  padding: 16px;
  border-radius: 10px;
}
.finding .level {
  margin-left: auto;
}
.finding p {
  margin-top: 15px;
  color: var(--text);
}
.drawer-end {
  flex-wrap: wrap;
  padding-top: 22px;
  justify-content: space-between;
}
@container ledger (max-width: 990px) {
  .line {
    grid-template-columns: 18px minmax(0, 1fr) 84px 70px 85px 117px;
    gap: 6px;
    padding-inline: 8px;
  }
  .tools {
    margin-left: 0;
  }
}
@container ledger (max-width: 800px) {
  .ledger {
    padding: 12px;
  }
  .line.asset {
    grid-template-columns: 20px auto auto 1fr;
    column-gap: 9px;
    row-gap: 8px;
    padding-block: 15px;
  }
  .line.asset > input {
    grid-row: 1;
    grid-column: 1;
    align-self: start;
    margin-top: 4px;
  }
  .identity {
    grid-column: 2/-1;
  }
  .services {
    grid-column: 2;
  }
  .age {
    text-align: right;
  }
  .linked {
    grid-column: 2/-1;
  }
  .linked small {
    display: inline;
    margin-left: 8px;
  }
  .table-head {
    grid-template-columns: 20px 1fr auto auto;
    column-gap: 9px;
  }
  .table-head span:nth-last-child(-n + 2) {
    display: none;
  }
  .org-row {
    grid-template-columns: 1fr 1fr;
  }
  .org-title {
    grid-column: 1/-1;
  }
  .org-row > button {
    justify-self: start;
  }
}
@container ledger (max-width: 540px) {
  .summary-row {
    gap: 12px;
  }
  .views {
    width: 100%;
  }
  .views button {
    flex: 1;
    padding: 7px 3px;
  }
  .totals {
    gap: 7px;
    font-size: 12px;
  }
  .totals span + span {
    padding-left: 7px;
  }
  .toolbar {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  }
  .search,
  .tools {
    grid-column: 1/-1;
  }
  .toolbar > select:nth-of-type(2) {
    grid-column: 2/-1;
  }
  .inventory .toolbar select {
    width: 100%;
    padding-inline: 6px;
  }
  .toolbar > .btn.icon {
    grid-column: 3;
    grid-row: 3;
    justify-self: end;
  }
  .archive-toggle {
    grid-column: 2;
    grid-row: 3;
    justify-self: start;
    font-size: 12px;
  }
  .tools {
    gap: 6px;
    flex-wrap: wrap;
  }
  .tools .btn {
    font-size: 12px;
    padding-inline: 8px;
  }
  .line {
    padding-inline: 2px;
  }
  .line.asset {
    grid-template-columns: 16px auto auto 1fr;
    gap: 7px 6px;
    font-size: 12px;
  }
  .owner,
  .host {
    gap: 4px 6px;
  }
  .pagination {
    gap: 4px;
    justify-content: center;
    font-size: 12px;
  }
  .pagination .selection {
    flex-basis: 100%;
    text-align: center;
  }
  .pagination select {
    padding-inline: 4px;
  }
  .pager {
    width: 23px;
  }
  .drawer-body {
    padding: 16px;
  }
}
</style>
