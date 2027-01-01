<script setup>
import { computed, ref, watch } from 'vue'
import {
  Network,
  ClipboardList,
  ChartColumn,
  Layers,
  ChevronRight,
  ChevronDown,
  Settings,
  Clock3,
  Cable,
  ShieldCheck,
  Info,
  Search,
  X,
  ArrowUpRight
} from 'lucide-vue-next'

const props = defineProps({ en: Boolean, query: String })
const emit = defineEmits(['notify', 'navigate'])
const t = (cn, en) => (props.en ? en : cn)
const keyword = ref(props.query || '')
const role = ref(0)
const expanded = ref(null)
const details = ref(null)
const view = ref('logs')
const logFilter = ref('all')
const docs = ref(false)

const groups = [
  {
    id: 'projects',
    icon: Network,
    name: ['项目概览', 'Projects'],
    desc: ['授权组织、项目分组及概况', 'Organizations, project groups and metadata'],
    items: [
      ['组织列表', 'Organizations'],
      ['项目分组', 'Project groups'],
      ['项目概况', 'Project overview']
    ]
  },
  {
    id: 'tasks',
    icon: ClipboardList,
    name: ['任务进度', 'Task progress'],
    desc: ['任务列表、状态、进度与时间', 'Tasks, status, progress and timestamps'],
    items: [
      ['任务列表', 'Task list'],
      ['执行进度', 'Execution progress']
    ]
  },
  {
    id: 'stats',
    icon: ChartColumn,
    name: ['资产统计', 'Statistics'],
    desc: ['组织汇总和各类资产数量', 'Organization summaries and asset counts'],
    items: [
      ['组织汇总', 'Organization summary'],
      ['分类统计', 'Counts by type']
    ]
  },
  {
    id: 'assets',
    icon: Layers,
    name: ['资产明细', 'Asset details'],
    desc: ['已授权的资产记录及服务详情', 'Authorized asset records and service details'],
    items: [
      ['资产清单', 'Asset inventory'],
      ['服务详情', 'Service details']
    ]
  }
]
const profiles = [
  {
    name: ['运营团队', 'Operations'],
    scope: ['全部演示项目', 'All demo projects'],
    allowed: ['projects', 'tasks', 'stats', 'assets']
  },
  {
    name: ['项目成员', 'Project member'],
    scope: ['示例项目 A', 'Demo project A'],
    allowed: ['projects', 'tasks', 'stats']
  },
  { name: ['报表访客', 'Report viewer'], scope: ['仅汇总数据', 'Summary data only'], allowed: ['stats'] }
]
const profile = computed(() => profiles[role.value])
const permitted = (group) => profile.value.allowed.includes(group.id)
const count = computed(() => groups.filter(permitted).reduce((n, g) => n + g.items.length, 0))
const visible = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return groups.filter((group) =>
    [...group.name, ...group.desc, ...group.items.flat()].some((str) => str.toLowerCase().includes(q))
  )
})
watch(
  () => props.query,
  (q) => {
    keyword.value = q || ''
  }
)
const records = [
  ['09:38:16', 0, 0, 2, 36],
  ['09:32:44', 1, 1, 1, 61],
  ['09:26:07', 2, 3, 0, 5],
  ['09:25:50', 2, 2, 0, 32],
  ['09:18:34', 0, 3, 1, 94],
  ['09:10:13', 1, 3, 1, 7],
  ['09:02:22', 1, 0, 1, 21],
  ['08:55:09', 0, 2, 1, 45]
].map(([time, p, g, item, duration]) => ({
  time,
  user: profiles[p].name,
  action: groups[g].items[item],
  duration,
  ok: profiles[p].allowed.includes(groups[g].id)
}))
const logs = computed(() => records.filter((r) => logFilter.value === 'all' || (logFilter.value === 'ok') === r.ok))
function show(id) {
  view.value = id
  details.value.showModal()
}
function changeProfile() {
  emit('notify', t('当前演示视角', 'Demo profile') + ' · ' + t(...profile.value.name))
}
</script>

<template>
  <div class="mcp">
    <div class="top split">
      <p>
        {{
          t(
            '查看 ARTEX 等外部系统在不同授权范围内可读取的数据。',
            'Preview what ARTEX and other systems can read under each access profile.'
          )
        }}
      </p>
      <div class="tools">
        <span class="badge">{{ t('已启用', 'Enabled') }}</span>
        <button class="btn" @click="show('logs')"><Clock3 :size="15" />{{ t('调用记录', 'Activity log') }}</button>
        <button class="btn" @click="show('settings')">
          <Settings :size="15" />{{ t('服务设置', 'Service settings') }}
        </button>
      </div>
    </div>
    <section class="panel">
      <div class="split">
        <h3>{{ t('对外接入', 'External access') }}</h3>
        <button class="link" :aria-expanded="docs" @click="docs = !docs">
          <ShieldCheck :size="16" />{{ t('权限说明', 'Access guide') }}
        </button>
      </div>
      <div class="access split">
        <div class="tools">
          <Cable :size="19" /><strong>ARTEX</strong><span class="badge neutral">{{ t('演示连接', 'Simulated') }}</span>
        </div>
        <label
          >{{ t('模拟身份', 'Demo profile') }}
          <select v-model="role" @change="changeProfile">
            <option v-for="(p, i) in profiles" :key="i" :value="i">{{ t(...p.name) }}</option>
          </select>
        </label>
      </div>
      <div class="summary">
        <span
          >{{ t('授权范围', 'Scope') }}<b>{{ t(...profile.scope) }}</b></span
        >
        <span
          >{{ t('访问权限', 'Access') }}<b>{{ t('只读', 'Read-only') }}</b></span
        >
        <span
          >{{ t('数据来源', 'Data source') }}<b>{{ t('本地示例数据', 'Local samples') }}</b></span
        >
      </div>
      <p v-if="docs" class="note">
        {{
          t(
            '切换模拟身份，比较各角色可查看的基础工具组。演示只在本页切换显示范围，不会变更实际授权或连接外部系统。',
            'Switch profiles to compare available groups. This changes only the local preview. It does not grant access or contact an external service.'
          )
        }}
      </p>
    </section>
    <section class="panel">
      <div class="split">
        <div>
          <h3>{{ t('服务能力', 'Capabilities') }}</h3>
          <p aria-live="polite">
            {{
              t(
                '基础目录可用 ' + count + ' / 9 项工具。展开工具组查看数据范围。',
                count + ' of 9 basic tools available. Expand a group to view its scope.'
              )
            }}
          </p>
        </div>
        <label class="search">
          <Search :size="15" />
          <input
            v-model="keyword"
            :aria-label="t('搜索目录', 'Search catalog')"
            :placeholder="t('搜索目录', 'Search catalog')"
          />
          <button v-if="keyword" class="link" :aria-label="t('清除', 'Clear')" @click="keyword = ''">
            <X :size="15" />
          </button>
        </label>
      </div>
      <div class="grid head">
        <span>{{ t('业务能力', 'Capability') }}</span
        ><span>{{ t('提供的数据', 'Data provided') }}</span> <span>{{ t('工具数', 'Tools') }}</span
        ><span>{{ t('可用条件', 'Availability') }}</span>
      </div>
      <div v-for="g in visible" :key="g.id" class="entry">
        <button class="grid row" :aria-expanded="expanded === g.id" @click="expanded = expanded === g.id ? null : g.id">
          <strong
            ><span class="symbol"><component :is="g.icon" :size="18" /></span>{{ t(...g.name) }}</strong
          >
          <span class="desc">{{ t(...g.desc) }}</span>
          <span class="n">{{ g.items.length }} {{ t('项', 'tools') }}</span>
          <span class="badge" :class="{ neutral: !permitted(g) }">{{
            permitted(g) ? t('按授权提供', 'With permission') : t('未授权', 'Restricted')
          }}</span>
          <component :is="expanded === g.id ? ChevronDown : ChevronRight" class="arrow" :size="15" />
        </button>
        <div v-if="expanded === g.id" class="more">
          <ul>
            <li v-for="item in g.items" :key="item[1]">{{ t(...item) }}</li>
          </ul>
          <span v-if="!permitted(g)">{{
            t('当前身份仅可查看目录说明。', 'This profile can only view the catalog description.')
          }}</span>
          <button
            v-else-if="g.id !== 'projects'"
            class="link"
            @click="emit('navigate', g.id === 'tasks' ? 'tasks' : 'inventory')"
          >
            {{ g.id === 'tasks' ? t('查看任务记录', 'View task records') : t('查看资产台账', 'View inventory')
            }}<ArrowUpRight :size="15" />
          </button>
          <span v-else>{{ t(...profile.scope) }} · {{ t('只读', 'Read-only') }}</span>
        </div>
      </div>
      <div v-if="!visible.length" class="empty">
        {{ t('没有匹配的工具组', 'No matching groups') }}
        <button class="btn" @click="keyword = ''">{{ t('清除筛选', 'Clear filter') }}</button>
      </div>
      <p class="foot">
        <Info :size="14" />{{
          t(
            '本页只展示基础目录，权限由所选模拟身份决定。',
            'Only the basic catalog is shown. Availability follows the selected profile.'
          )
        }}
      </p>
    </section>

    <dialog ref="details" aria-labelledby="mcp-dialog-title" @click.self="details.close()">
      <div class="dialog-body">
        <div class="split">
          <h3 id="mcp-dialog-title">
            {{ view === 'logs' ? t('调用记录', 'Activity log') : t('服务设置', 'Service settings') }}
          </h3>
          <button class="btn icon" :aria-label="t('关闭', 'Close')" @click="details.close()"><X :size="16" /></button>
        </div>
        <template v-if="view === 'logs'">
          <div class="split filters">
            <p>{{ t('今日示例记录 · 全部身份', 'Sample activity today · All profiles') }}</p>
            <select v-model="logFilter" :aria-label="t('按结果筛选', 'Filter by outcome')">
              <option value="all">{{ t('全部结果', 'All outcomes') }}</option>
              <option value="ok">{{ t('成功', 'Success') }}</option>
              <option value="denied">{{ t('拒绝', 'Denied') }}</option>
            </select>
          </div>
          <div v-for="r in logs" :key="r.time" class="log">
            <time>{{ r.time }}</time
            ><span>{{ t(...r.user) }}</span
            ><strong>{{ t(...r.action) }}</strong>
            <span class="badge" :class="{ denied: !r.ok }">{{ r.ok ? t('成功', 'Success') : t('拒绝', 'Denied') }}</span
            ><small>{{ r.duration }} ms</small>
          </div>
        </template>
        <template v-else>
          <p class="note">
            {{
              t(
                '当前演示为只读模式。切换模拟身份可预览不同的权限范围。',
                'This demo is read-only. Switch profiles to preview different access scopes.'
              )
            }}
          </p>
          <div v-for="p in profiles" :key="p.name[1]" class="profile">
            <strong>{{ t(...p.name) }}</strong>
            <span>{{
              groups
                .filter((g) => p.allowed.includes(g.id))
                .map((g) => t(...g.name))
                .join(' · ')
            }}</span>
          </div>
        </template>
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.mcp {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  font-size: 14px;
  color: var(--text);
  container-type: inline-size;
}
.mcp .panel {
  padding: 17px;
}
.mcp h3 {
  margin: 0;
  font-size: 16px;
  line-height: 1.5;
}
.mcp p {
  color: var(--muted);
  margin: 4px 0 0;
  line-height: 1.6;
  font-size: 13px;
}
.split,
.tools,
.access label,
.link,
.row strong,
.symbol,
.search,
.foot,
.empty,
.more,
.more ul,
.profile {
  display: flex;
  align-items: center;
  gap: 10px;
}
.split,
.more,
.profile {
  justify-content: space-between;
}
.split,
.tools,
.more,
.more ul,
.profile {
  flex-wrap: wrap;
}
.top p {
  margin: 0;
}
.badge {
  display: inline-flex;
  align-items: center;
  color: var(--accent);
  background: color-mix(in srgb, currentColor 9%, transparent);
  border: 1px solid color-mix(in srgb, currentColor 25%, transparent);
  border-radius: 5px;
  font-size: 12px;
  padding: 2px 8px;
  width: fit-content;
  line-height: 1.5;
}
.badge.neutral {
  color: var(--muted);
}
.badge.denied {
  color: var(--orange);
}
.link,
.row {
  background: transparent;
  border: 0;
  color: var(--blue);
  padding: 0;
  cursor: pointer;
  font: inherit;
}
.link {
  gap: 5px;
  font-size: 13px;
}
.link:hover {
  text-decoration: underline;
}
.access {
  margin: 14px 0 20px;
  padding: 12px 16px;
  border-radius: 10px;
  background: var(--surface);
  border: 1px solid var(--line);
}
.access label {
  font-size: 13px;
  color: var(--muted);
}
.search,
select {
  height: 33px;
  padding: 0 10px;
  border: 1px solid var(--line);
  background: var(--bg);
  font: inherit;
  font-size: 13px;
  color: var(--text);
  border-radius: 7px;
}
select {
  cursor: pointer;
}
.search {
  color: var(--muted);
  width: 208px;
}
.search:focus-within {
  border-color: var(--blue);
}
.search input {
  min-width: 0;
  width: 100%;
  flex: 1;
  color: var(--text);
  background: transparent;
  font: inherit;
  border: 0;
  outline: 0;
}
.summary {
  display: grid;
  grid-template-columns: 1.15fr 1fr 1fr;
  font-size: 13px;
}
.summary span {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  color: var(--muted);
}
.summary span + span {
  padding-left: 18px;
  border-left: 1px solid var(--line);
}
.summary b {
  color: var(--text);
  font-weight: 500;
}
.mcp .note {
  margin-top: 16px;
  padding: 12px 14px;
  background: var(--surface);
  border-radius: 8px;
}
.grid {
  display: grid;
  width: 100%;
  grid-template-columns: 24fr 40fr 11fr 20fr 16px;
  text-align: left;
  align-items: center;
  gap: 12px;
  padding: 13px 12px;
}
.head {
  margin-top: 16px;
  color: var(--muted);
  background: var(--hover);
  font-size: 13px;
  padding-block: 10px;
  border-radius: 7px;
}
.entry,
.log,
.profile {
  border-bottom: 1px solid var(--line);
}
.row {
  color: var(--text);
}
.row:hover,
.row[aria-expanded='true'] {
  background: var(--surface);
}
.row strong {
  font-size: 15px;
}
.symbol {
  justify-content: center;
  width: 34px;
  height: 34px;
  color: var(--blue);
  border-radius: 9px;
  flex-shrink: 0;
  background: color-mix(in srgb, var(--blue) 10%, transparent);
}
.desc,
.n,
.more,
.log,
.profile {
  font-size: 13px;
}
.more {
  padding: 12px 18px;
  color: var(--muted);
  background: var(--bg);
}
.more ul {
  margin: 0;
  padding: 0;
  list-style: none;
  gap: 18px;
}
.more li::before {
  content: '•';
  margin-right: 6px;
  color: var(--blue);
}
.mcp .foot {
  margin-top: 16px;
  font-size: 12px;
}
.foot svg {
  flex-shrink: 0;
  color: var(--orange);
}
.empty {
  justify-content: center;
  padding: 30px 0;
  color: var(--muted);
}
dialog {
  margin: auto;
  width: min(660px, 94vw);
  max-width: 94vw;
  max-height: 85dvh;
  border-radius: 13px;
  color: var(--text);
  border: 1px solid var(--line);
  background: var(--panel);
  padding: 0;
  box-shadow: 0 20px 65px #0003;
}
dialog::backdrop {
  background: #0007;
}
.dialog-body {
  padding: 18px;
}
.filters {
  margin: 12px 0;
}
.log {
  display: grid;
  grid-template-columns: 80px 1fr 1.2fr 74px 48px;
  align-items: center;
  gap: 6px;
  padding: 12px 0;
  font-variant-numeric: tabular-nums;
}
.log time,
.log small,
.profile span {
  color: var(--muted);
}
.profile {
  padding: 16px 0;
}
@container (max-width: 850px) {
  .grid {
    grid-template-columns: minmax(0, 1fr) auto auto 16px;
    gap: 7px;
    padding: 12px 6px;
  }
  .head {
    display: none;
  }
  .entry {
    margin-top: 6px;
  }
  .desc {
    grid-column: 1 / -1;
    grid-row: 2;
    color: var(--muted);
  }
  .summary {
    grid-template-columns: 1fr;
    gap: 8px;
  }
  .summary span + span {
    padding-left: 0;
    border: 0;
  }
  .summary span {
    justify-content: space-between;
  }
  .row strong {
    font-size: 14px;
  }
}
@container (max-width: 510px) {
  .mcp .panel {
    padding: 12px;
  }
  .top .tools {
    gap: 6px;
  }
  .top .btn {
    padding-inline: 9px;
    font-size: 12px;
  }
  .search {
    width: 100%;
  }
  .grid {
    grid-template-columns: 1fr auto 16px;
  }
  .n {
    grid-row: 2;
    grid-column: 2;
    font-size: 12px;
    color: var(--muted);
  }
  .desc {
    grid-column: 1;
  }
  .symbol {
    height: 26px;
    width: 26px;
  }
  .row strong {
    gap: 6px;
  }
  .access {
    padding: 10px;
  }
  .badge {
    padding-inline: 5px;
  }
  .access label {
    flex-wrap: wrap;
  }
}
@media (max-width: 620px) {
  .log {
    grid-template-columns: 1fr 1fr auto;
    font-size: 12px;
  }
  .log time {
    grid-row: 2;
  }
  .log small {
    grid-row: 2;
    grid-column: 3;
  }
}
</style>
