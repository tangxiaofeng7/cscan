<script setup>
import { computed, onMounted, onUnmounted, nextTick, ref, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  LayoutDashboard,
  Boxes,
  ClipboardList,
  AlarmClock,
  ScrollText,
  Network,
  Server,
  Settings,
  PanelLeftClose,
  PanelLeftOpen,
  Search,
  Languages,
  RefreshCw,
  Maximize,
  Minimize,
  Sun,
  Moon,
  ChevronRight,
  ChevronsUpDown,
  X,
  RotateCcw,
  Check,
  Menu,
  Plus,
  ArrowUpRight,
  ShieldCheck
} from 'lucide-vue-next'
import Home from './Home.vue'
import Inventory from './Inventory.vue'
import Tasks from './Tasks.vue'
import Workers from './Workers.vue'
import Mcp from './Mcp.vue'
import Reports from './Reports.vue'
import Schedules from './Schedules.vue'
import BrandWordmark from '../../src/components/common/BrandWordmark.vue'
import { theme, refresh, DEFAULT_TITLE, DEFAULT_LOGO } from './model.js'
const version = __APP_VERSION__
const { locale } = useI18n()
function prefer(k, fallback) {
  try {
    return localStorage.getItem('cscan-demo-' + k) ?? fallback
  } catch {
    return fallback
  }
}
const en = ref(prefer('lang', 'zh') === 'en')
const dense = ref(prefer('spacing', '') === 'small')
const collapsed = ref(false)
const navOpen = ref(false)
const full = ref(false)
theme.isDark = prefer('theme', 'dark') === 'dark'
const t = (zh, us) => (en.value ? us : zh)
const menus = [
  [
    ['工作空间', 'Workspace'],
    [
      ['dashboard', '工作台', 'Dashboard', LayoutDashboard, Home],
      ['inventory', '攻击面管理', 'Attack surface', Boxes, Inventory]
    ]
  ],
  [
    ['扫描中心', 'Scan center'],
    [
      ['tasks', '任务记录', 'Task records', ClipboardList, Tasks],
      ['schedules', '定时计划', 'Schedules', AlarmClock, Schedules],
      ['reports', '报告管理', 'Reports', ScrollText, Reports]
    ]
  ],
  [
    ['运维与管理', 'Operations'],
    [
      ['mcp', 'MCP 中心', 'MCP Center', Network, Mcp],
      ['workers', '扫描节点', 'Scan nodes', Server, Workers],
      ['preferences', '系统设置', 'Preferences', Settings]
    ]
  ]
]
const entries = menus.flatMap((group) => group[1])
const page = ref('dashboard')
const current = computed(() => entries.find((x) => x[0] === page.value))
const title = computed(() => t(current.value[1], current.value[2]))
const content = ref(null)
const query = ref('')
const category = ref('')
const create = ref(false)
const searchText = ref('')
const searchInput = ref(null)
const modal = ref(null)
const mode = ref('')
const message = ref('')
let messageTimer, pulse
const updating = ref(false)
const small = window.matchMedia('(max-width: 820px)')
const mobile = ref(small.matches)
const resize = () => {
  mobile.value = small.matches
  navOpen.value = false
}
const toggleNav = () => (mobile.value ? (navOpen.value = !navOpen.value) : (collapsed.value = !collapsed.value))
const syncFull = () => {
  full.value = !!document.fullscreenElement
}
function notify(text) {
  clearTimeout(messageTimer)
  message.value = text
  messageTimer = setTimeout(() => (message.value = ''), 3100)
}
const results = computed(() => {
  const text = searchText.value.toLowerCase().trim()
  const options = [
    ...entries,
    ['create', '新建演示任务', 'New demo task', Plus],
    ['risks', '风险视图', 'Findings', ShieldCheck]
  ]
  return options.filter((item) => item.slice(0, 3).join(' ').toLowerCase().includes(text))
})
function show(name) {
  navOpen.value = false
  mode.value = name
  searchText.value = ''
  if (!modal.value.open) modal.value.showModal()
  if (name === 'search') nextTick(() => searchInput.value?.focus())
}
function navigate(to = 'dashboard', q = '', history = true) {
  navOpen.value = false
  if (modal.value?.open) modal.value.close()
  if (to === 'preferences' || to === 'info') return show(to)
  if (!entries.some((e) => e[0] === to) && !['risks', 'create'].includes(to)) to = 'dashboard'
  category.value = to === 'risks' ? 'risks' : ''
  create.value = to === 'create'
  page.value = create.value ? 'tasks' : category.value ? 'inventory' : to
  query.value = typeof q === 'string' ? q : ''
  const hash = '#/' + (category.value || page.value)
  if (history && location.hash !== hash) window.history.pushState({}, '', hash)
  nextTick(() => content.value?.scrollTo({ top: 0 }))
}
function restoreRoute() {
  const route = location.hash.replace(/^#\/?/, '')
  navigate(route, '', false)
}
function keypress(e) {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    if (document.querySelector('dialog[open]') && !modal.value.open) return
    e.preventDefault()
    show('search')
  }
  if (e.key === 'Escape') navOpen.value = false
}
function update() {
  refresh()
  updating.value = true
  setTimeout(() => {
    updating.value = false
  }, 540)
  notify(t('已刷新工作台示例数据', 'Dashboard sample refreshed'))
}
async function fullscreen() {
  try {
    if (full.value) await document.exitFullscreen()
    else await document.documentElement.requestFullscreen()
  } catch {
    notify(t('当前浏览器不支持全屏', 'Fullscreen is unavailable'))
  }
}
function runSearch() {
  if (results.value.length) navigate(results.value[0][0])
  else navigate('inventory', searchText.value)
}
function resetDemo() {
  window.history.replaceState({}, '', location.pathname)
  location.reload()
}
watchEffect(() => {
  const lang = en.value ? 'en-US' : 'zh-CN'
  locale.value = lang
  document.documentElement.lang = lang
  document.documentElement.classList.toggle('dark', theme.isDark)
  document.documentElement.classList.toggle('compact', dense.value)
  document.title = title.value + ' · CSCAN ' + version + ' ' + t('演示', 'Demo')
  try {
    localStorage.setItem('cscan-demo-lang', en.value ? 'en' : 'zh')
    localStorage.setItem('cscan-demo-theme', theme.isDark ? 'dark' : 'light')
    localStorage.setItem('cscan-demo-spacing', dense.value ? 'small' : 'normal')
  } catch {}
})
onMounted(() => {
  restoreRoute()
  window.addEventListener('hashchange', restoreRoute)
  document.addEventListener('keydown', keypress)
  document.addEventListener('fullscreenchange', syncFull)
  small.addEventListener('change', resize)
  pulse = setInterval(() => {
    if (!document.hidden) refresh()
  }, 15000)
})
onUnmounted(() => {
  clearInterval(pulse)
  clearTimeout(messageTimer)
  window.removeEventListener('hashchange', restoreRoute)
  document.removeEventListener('keydown', keypress)
  document.removeEventListener('fullscreenchange', syncFull)
  small.removeEventListener('change', resize)
})
</script>
<template>
  <div class="layout" :class="{ folded: collapsed && !mobile, opened: navOpen }">
    <button
      v-if="navOpen"
      class="nav-backdrop"
      :aria-label="t('关闭菜单', 'Close menu')"
      @click="navOpen = false"
    ></button>
    <aside class="sidebar">
      <button class="logo-button" @click="navigate('dashboard')" :title="'CSCAN ' + version">
        <img :src="DEFAULT_LOGO" width="33" height="33" alt="" /><BrandWordmark
          :title="DEFAULT_TITLE"
          :logo="DEFAULT_LOGO"
        />
      </button>
      <nav>
        <section v-for="group in menus" :key="group[0][1]">
          <p>{{ t(...group[0]) }}</p>
          <button
            v-for="[id, cn, us, icon] in group[1]"
            :key="id"
            :title="t(cn, us)"
            :aria-current="page === id ? 'page' : undefined"
            @click="navigate(id)"
          >
            <component :is="icon" :size="17" /><span>{{ t(cn, us) }}</span>
          </button>
        </section>
      </nav>
      <button class="profile" @click="show('info')" :aria-label="t('演示说明', 'About this demo')">
        <b>A</b
        ><span
          >Alex<small>{{ version }}</small></span
        ><ChevronsUpDown :size="16" />
      </button>
    </aside>
    <div class="main">
      <header class="appbar">
        <button class="btn icon" :title="t('切换侧栏', 'Toggle sidebar')" @click="toggleNav">
          <component :is="mobile ? Menu : collapsed ? PanelLeftOpen : PanelLeftClose" :size="18" />
        </button>
        <h1>{{ title }}</h1>
        <button class="demo" @click="show('info')"><span></span>{{ t('演示环境', 'Demo') }}</button>
        <div class="right">
          <button class="find" @click="show('search')" :title="t('菜单搜索', 'Search menu')">
            <Search :size="16" /><span>{{ t('菜单搜索', 'Search menu') }}</span
            ><kbd>Ctrl K</kbd>
          </button>
          <button class="btn icon desk" :title="t('刷新工作台数据', 'Refresh dashboard')" @click="update">
            <RefreshCw :class="{ spin: updating }" :size="17" />
          </button>
          <button class="btn icon" :title="t('切换到英文', 'Switch to Chinese')" @click="en = !en">
            <Languages :size="18" />
          </button>
          <button v-if="!mobile" class="btn icon" :title="t('切换全屏', 'Toggle fullscreen')" @click="fullscreen">
            <component :is="full ? Minimize : Maximize" :size="17" />
          </button>
          <button class="btn icon" :title="t('切换主题', 'Toggle theme')" @click="theme.isDark = !theme.isDark">
            <component :is="theme.isDark ? Moon : Sun" :size="18" />
          </button>
          <button class="btn icon desk" :title="t('系统设置', 'Preferences')" @click="show('preferences')">
            <Settings :size="17" />
          </button>
        </div>
      </header>
      <main ref="content">
        <KeepAlive>
          <component
            :is="current[4]"
            :en="en"
            :query="query"
            v-bind="page === 'tasks' ? { create } : page === 'inventory' ? { category } : {}"
            @notify="notify"
            @navigate="navigate"
            @created="create = false"
          />
        </KeepAlive>
      </main>
    </div>
    <dialog class="preferences" ref="modal" @click.self="modal.close()">
      <div class="dialog-body">
        <header>
          <h2>
            {{
              mode === 'search'
                ? t('菜单搜索', 'Search menu')
                : mode === 'preferences'
                  ? t('系统设置', 'Preferences')
                  : mode === 'reset'
                    ? t('重置演示', 'Reset demo')
                    : t('演示环境', 'Demo workspace')
            }}
          </h2>
          <button class="btn icon" :aria-label="t('关闭', 'Close')" @click="modal.close()"><X :size="18" /></button>
        </header>
        <template v-if="mode === 'search'">
          <input
            ref="searchInput"
            class="command"
            v-model="searchText"
            type="search"
            :placeholder="t('搜索菜单、示例资产或任务', 'Search menus, sample assets or tasks')"
            @keydown.enter.prevent="runSearch"
          />
          <div class="commands">
            <button v-for="[id, zh, us, icon] in results" :key="id" @click="navigate(id)">
              <component :is="icon" :size="16" />{{ t(zh, us) }}<ChevronRight :size="14" />
            </button>
            <template v-if="searchText.trim()">
              <button
                v-for="link of entries.filter((e) => ['inventory', 'tasks', 'workers', 'reports'].includes(e[0]))"
                :key="'q' + link[0]"
                @click="navigate(link[0], searchText)"
              >
                <Search :size="15" />{{ t(link[1], link[2]) }} · {{ searchText }}<ChevronRight :size="14" />
              </button>
            </template>
          </div>
        </template>
        <template v-else-if="mode === 'preferences'">
          <div
            class="setting"
            v-for="(row, k) in [
              [t('主题', 'Appearance'), t('深色', 'Dark'), t('浅色', 'Light'), theme.isDark],
              [t('语言', 'Language'), '中文', 'English', !en],
              [t('间距', 'Density'), t('标准', 'Default'), t('紧凑', 'Compact'), !dense]
            ]"
            :key="k"
          >
            {{ row[0] }}
            <div>
              <button
                class="btn"
                v-for="i of [1, 2]"
                :key="i"
                :aria-pressed="row[3] === (i === 1)"
                @click="k === 0 ? (theme.isDark = i === 1) : k === 1 ? (en = i === 2) : (dense = i === 2)"
              >
                {{ row[i] }}
              </button>
            </div>
          </div>
          <footer>
            <button class="btn" @click="show('reset')">
              <RotateCcw :size="15" />{{ t('重置示例数据', 'Reset sample data') }}</button
            ><button class="btn primary" @click="modal.close()">{{ t('完成', 'Done') }}</button>
          </footer>
        </template>
        <template v-else-if="mode === 'reset'">
          <p>
            {{
              t(
                '清空本页新增的示例任务和操作记录，恢复初始状态。语言和主题偏好会保留。',
                'Restore the sample data and clear your demo tasks and actions. Language and appearance preferences are kept.'
              )
            }}
          </p>
          <footer>
            <button class="btn" @click="modal.close()">{{ t('取消', 'Cancel') }}</button
            ><button class="btn primary" @click="resetDemo">{{ t('重置演示', 'Reset demo') }}</button>
          </footer>
        </template>
        <template v-else>
          <div class="about">
            <img width="38" height="38" :src="DEFAULT_LOGO" alt="" /><strong>CSCAN {{ version }}</strong>
          </div>
          <p>
            {{
              t(
                '用示例数据体验资产管理、任务进度和报告。所有操作都在当前页面模拟，不连接后端，也不会发起扫描。刷新后恢复初始数据。',
                'Explore assets, tasks and reports with sample data. Actions are simulated in this tab. No backend or live scans. Reload to restore the samples.'
              )
            }}
          </p>
          <footer>
            <button class="btn" @click="show('reset')">
              <RotateCcw :size="15" />{{ t('重置演示', 'Reset demo') }}
            </button>
            <button class="btn primary" @click="navigate('create')">
              {{ t('新建演示任务', 'Create demo task') }}<ArrowUpRight :size="15" />
            </button>
          </footer>
        </template>
      </div>
    </dialog>
    <Transition
      ><div class="toast" v-if="message" role="status"><Check :size="16" />{{ message }}</div></Transition
    >
  </div>
</template>
