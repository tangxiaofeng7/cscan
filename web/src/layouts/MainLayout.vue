<template>
  <el-container class="layout-container" :class="{
    'mobile-open': drawerOpen, 'drawer-nav': drawer, 'top-nav': horizontal, 'edge-nav': !mobile && options.navMode === 'side-inset',
    'no-progress': !options.progress, collapsed, resizing: resizeDrag
  }" :data-center="centerScope" :style="{
    '--center-width': options.centerWidth + 'px',
    '--sidebar-space': canResize ? expandedWidth + 'px' : undefined
  }">
    <el-aside id="navigation" class="aside" :inert="drawer && !drawerOpen"
      :class="{ 'nav-dark': options.navDark }" :data-indicator="options.navStyle"
      :aria-label="t('navigation.menuTitle')" @keydown.esc="closeDrawer">
      <nav class="menu-pane" :aria-label="t('navigation.menuTitle')">
        <div class="brand-row">
          <router-link class="brand" to="/" :title="branding.displayTitle" :aria-label="branding.displayTitle" @click="closeDrawer">
            <img :src="branding.logoSrc" alt="">
            <strong v-if="!collapsed"><BrandWordmark :title="branding.displayTitle" :logo="branding.logoSrc" /></strong>
          </router-link>
          <button v-if="drawer" ref="dismiss" type="button" class="icon-btn" :title="t('navigation.closeMenu')" @click="closeDrawer">
            <Close :size="18" />
          </button>
        </div>

        <div ref="menuList" class="menu-wrapper">
          <el-menu ref="menu" :key="horizontal" :default-active="menuActive" :collapse="collapsed" :collapse-transition="false"
            :mode="horizontal ? 'horizontal' : 'vertical'" :ellipsis="false" :unique-opened="options.uniqueOpen"
            router @select="closeDrawer">
            <template v-for="group in visibleSections" :key="group.id">
              <li v-if="!horizontal && group.id !== 'reports'" role="presentation" class="group-heading">
                <span v-if="!collapsed">{{ t('navigation.' + group.title) }}</span>
              </li>
              <template v-for="item in group.items" :key="item.index">
                <el-sub-menu v-if="item.items || (popupMenu && item.action)"
                  :index="item.action ? 'actions-' + item.index : item.index" :aria-label="item.label">
                  <template #title>
                    <el-icon><component :is="item.icon" /></el-icon>
                    <span :title="item.label">{{ item.label }}</span>
                  </template>
                  <el-menu-item v-for="child in item.items || [item, item.action]" :key="child.index"
                    :index="child.index" :route="menuDestination(child)">
                    <el-icon><component :is="child.icon" /></el-icon>
                    <span :title="child.label">{{ child.label }}</span>
                  </el-menu-item>
                </el-sub-menu>
                <li v-else-if="item.action" role="presentation" class="menu-pair" :class="{ selected: activePath === item.index }">
                  <button type="button" role="menuitem" class="el-menu-item" :class="{ 'is-active': activePath === item.index }"
                    :aria-current="route.path === item.index ? 'page' : undefined" @click="choosePage(item)">
                    <el-icon><component :is="item.icon" /></el-icon>
                    <span :title="item.label">{{ item.label }}</span>
                  </button>
                  <button type="button" role="menuitem" class="menu-create" :aria-label="item.action.label"
                    :title="item.action.label" :aria-current="route.path === item.action.index ? 'page' : undefined"
                    @click="choosePage(item.action)">
                    <Plus :size="14" aria-hidden="true" /><span>{{ t('navigation.createAction') }}</span>
                  </button>
                </li>
                <el-menu-item v-else :index="item.index" :aria-label="item.label">
                  <el-icon><component :is="item.icon" /></el-icon>
                  <template #title><span :title="item.label">{{ item.label }}</span></template>
                </el-menu-item>
              </template>
            </template>
          </el-menu>
        </div>
        <div v-show="!showHeader" id="desktop-settings"></div>
        <div v-show="!mobile" id="desktop-account"></div>
      </nav>
    </el-aside>
    <div v-if="canResize" class="sidebar-resizer" role="separator" tabindex="0"
      aria-orientation="vertical" aria-controls="navigation"
      :aria-label="t('common.menuWidth')" :title="t('common.menuResizeHint')"
      :aria-valuemin="MIN_MENU_WIDTH" :aria-valuemax="maxMenuWidth" :aria-valuenow="expandedWidth"
      @pointerdown="startResize" @pointermove="moveResize" @pointerup="endResize"
      @pointercancel="endResize" @lostpointercapture="endResize" @keydown.esc="endResize"
      @keydown.left.prevent="saveWidth(expandedWidth - 10)" @keydown.right.prevent="saveWidth(expandedWidth + 10)"
      @keydown.home.prevent="saveWidth(MIN_MENU_WIDTH)" @keydown.end.prevent="saveWidth(maxMenuWidth)"
      @dblclick="saveWidth(null)"></div>

    <div v-if="drawerOpen" class="sidebar-backdrop" @click="closeDrawer"></div>

    <el-container ref="workspace" direction="vertical" class="workspace" :inert="drawerOpen"
      :data-header="options.headerMode" @scroll="onWorkspaceScroll">
      <el-header v-show="showHeader" class="workspace-header"
        :class="{ stacked, 'header-away': headerAway, 'modern-crumb': options.crumbStyle === 'modern' }">
        <button v-if="showToggle" ref="menuToggle" type="button" class="icon-btn menu-toggle" aria-controls="navigation"
          :aria-expanded="drawer ? drawerOpen : !collapsed" :title="t(drawer || collapsed ? 'navigation.openMenu' : 'navigation.closeMenu')"
          @click="toggleNav">
          <component :is="drawer || collapsed ? Expand : Fold" :size="17" />
        </button>
        <div v-if="mobile || (crumbs && (!options.tabs || stacked))" class="breadcrumb" role="list">
          <template v-if="!mobile && options.showParent">
            <template v-for="parent in crumbParents" :key="parent">
              <span class="parent-crumb" role="listitem">{{ parent }}</span>
              <ChevronRight class="parent-crumb" aria-hidden="true" :size="13" />
            </template>
          </template>
          <el-tooltip :content="fullPageTitle" :trigger="['focus', 'hover']" :trigger-keys="[]" placement="bottom-start" popper-class="full-text-tip">
            <span class="page-crumb" role="listitem" aria-current="page" tabindex="0" :aria-label="fullPageTitle">{{ pageTitle }}</span>
          </el-tooltip>
        </div>
        <nav v-if="!mobile && options.tabs" class="tabs-bar" :aria-label="t('navigation.tabs')"
          :data-style="options.tabStyle" :style="{ '--tab-width': options.tabWidth ? options.tabWidth + 'px' : 'auto' }">
          <div ref="tabList" class="tabs-list">
            <div v-for="tab in tabs" :key="tab.path" class="visit-tab" :class="{ active: route.path === tab.path }">
              <router-link :to="tab.fullPath" :title="tab.label" @click.capture="activateTab(tab, $event)"
                @dblclick="doubleClickTab(tab, $event)">
                <component v-if="options.tabIcons && tab.icon" :is="tab.icon" :size="15" />
                <template v-if="route.path === tab.path && crumbs && !stacked && options.showParent">
                  <template v-for="parent in crumbParents" :key="parent">
                    <span class="parent-crumb">{{ parent }}</span><ChevronRight class="parent-crumb" :size="13" />
                  </template>
                </template>
                <span :class="{ 'page-crumb': crumbs && !stacked && route.path === tab.path }">{{ tab.label }}</span>
              </router-link>
              <button v-if="!tab.pinned && tabs.length > 1" type="button"
                :aria-label="t('navigation.closeTab', { title: tab.label })" @click="closeTab(tab.path)">
                <Close :size="13" />
              </button>
            </div>
          </div>
          <el-dropdown v-if="tabs.length > 1" trigger="click" placement="bottom-end">
            <button type="button" class="icon-btn" :aria-label="t('navigation.tabOptions')"><EllipsisVertical :size="16" /></button>
            <template #dropdown>
              <el-dropdown-menu class="tab-options">
                <el-dropdown-item :icon="FolderDelete" :disabled="!tabs.some(tab => tab.path !== route.path && !tab.pinned)"
                  @click="closeOthers">{{ t('navigation.closeOthers') }}</el-dropdown-item>
                <el-dropdown-item v-for="(tab, i) in tabs" :key="tab.path" :divided="!i" :icon="tab.icon"
                  :disabled="tab.path === route.path" @click="router.push(tab.fullPath)">{{ tab.label }}</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </nav>
        <div class="tools">
          <button v-if="!mobile && options.toolbar && options.favorite && current" type="button" class="icon-btn favorite" :aria-pressed="starred"
            :title="t(starred ? 'navigation.unstar' : 'navigation.star')" @click="toggleFavorite">
            <Star :size="16" :fill="starred ? 'currentColor' : 'none'" />
          </button>
          <button v-if="options.toolbar && options.search" type="button" class="search-launch"
            :title="t('common.menuSearch')" :aria-label="t('common.menuSearch')" @click="openSearch">
            <Search :size="15" /><span>{{ t('common.menuSearch') }}</span><kbd v-if="options.searchShortcut">{{ shortcut }} K</kbd>
          </button>
          <el-tooltip v-if="options.toolbar && options.guide" :content="guideHint" :trigger-keys="[]" placement="bottom">
            <button type="button" class="icon-btn scan-guide-btn" :aria-label="t('onboarding.scanGuideBtn')"
              :aria-description="guideHint" :disabled="guideState === 'checking'" @click="openGuide">
              <Compass :size="17" />
            </button>
          </el-tooltip>
          <LanguageSwitcher v-if="options.toolbar && options.language" />
          <button v-if="options.toolbar && options.fullscreen && !mobile && canFullscreen" type="button" class="icon-btn"
            :title="t(fullscreen ? 'navigation.exitFull' : 'navigation.enterFull')" @click="toggleFullscreen">
            <component :is="fullscreen ? ScaleToOriginal : FullScreen" :size="16" />
          </button>
          <button v-if="options.toolbar && options.refresh" type="button" class="icon-btn refresh-page"
            :title="t('navigation.refreshPage')" :aria-label="t('navigation.refreshPage')"
            :aria-busy="refreshing" :disabled="refreshing" @click="refreshPage">
            <RefreshCw :size="16" />
          </button>
          <Teleport defer to="#desktop-settings" :disabled="showHeader">
            <ThemeSwitcher :show-switch="options.toolbar && options.themeSwitch" />
          </Teleport>
          <div v-show="mobile" id="mobile-account"></div>
        </div>
      </el-header>

      <FeedbackBanner />
      <el-main ref="main" class="main" tabindex="-1" :aria-label="fullPageTitle">
        <el-alert v-if="route.path === '/profile' && user.recoveryPath" type="warning"
          :closable="false" :title="t('auth.checkUnavailable')">
          <el-button :loading="refreshing" @click="refreshPage">{{ t('readState.retry') }}</el-button>
        </el-alert>
        <aside v-if="localPreview" class="local-preview" role="note">
          <span v-if="locale === 'en-US'">Local preview · Read only. External services and task execution are off.</span>
          <span v-else>本地验收 · 此页面仅供浏览，未启用外部服务和任务执行。</span>
        </aside>
        <router-view v-slot="{ Component }">
          <transition :name="'page-' + options.transition" :css="options.transition !== 'none'"
            :mode="options.transition === 'none' ? 'default' : 'out-in'">
            <component :is="Component" :key="route.path + viewKey" />
          </transition>
        </router-view>
        <footer v-if="options.copyright" class="copyright">
          Copyright © {{ options.copyrightDate }}
          <a v-if="website" :href="website" target="_blank" rel="noopener noreferrer">{{ options.company || branding.displayTitle }}</a>
          <span v-else>{{ options.company || branding.displayTitle }}</span>
        </footer>
      </el-main>
      <button type="button" class="back-to-content" @click="backToContent">
        {{ t('common.backToContent') }}
      </button>
      <el-watermark v-if="options.watermark" class="page-watermark" aria-hidden="true"
        :content="user.username" :font="{ color: 'rgba(128,128,128,.18)' }" />
    </el-container>
    <Teleport defer :to="mobile ? '#mobile-account' : '#desktop-account'">
      <el-dropdown :placement="mobile || horizontal ? 'bottom-end' : 'top-start'" trigger="click" @command="handleCommand">
        <button type="button" class="user-info" :aria-label="user.username || t('auth.personalCenter')">
          <el-avatar :size="30" :src="localAvatarSrc(user.avatar)">{{ user.username.slice(0, 1).toUpperCase() }}</el-avatar>
          <template v-if="!mobile && !collapsed && !horizontal">
            <span class="account-label"><strong>{{ user.username }}</strong><small>{{ version }}</small></span>
            <ChevronsUpDown :size="15" />
          </template>
        </button>
        <template #dropdown>
          <el-dropdown-menu>
            <div class="account-name">{{ user.username }}</div>
            <el-dropdown-item command="profile" :icon="User">{{ t('auth.personalCenter') }}</el-dropdown-item>
            <el-dropdown-item command="api-token" :icon="KeyRound">{{ t('profile.tabToken') }}</el-dropdown-item>
            <el-dropdown-item v-if="mobile && options.toolbar && options.favorite && current" command="favorite" :icon="Star">
              {{ t(starred ? 'navigation.unstar' : 'navigation.star') }}
            </el-dropdown-item>
            <el-dropdown-item divided command="logout" :icon="SwitchButton">{{ t('auth.logout') }}</el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </Teleport>
    <MenuSearch v-model="searchOpen" :entries="entries" />
    <OnboardingGuide v-if="showOnboarding" :brand="branding.displayTitle"
      @finished="showOnboarding = false" @unavailable="guideUnavailable" />
  </el-container>
</template>

<script setup>
import FeedbackBanner from '@/components/common/FeedbackBanner.vue'
import { ref, computed, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { useUserStore } from '@/stores/user'
import { localAvatarSrc } from '@/utils/avatar'
import { canEnterRoute } from '@/router/routeAccess'
import { useBrandingStore } from '@/stores/branding'
import { useAppearanceStore } from '@/stores/appearance'
import BrandWordmark from '@/components/common/BrandWordmark.vue'
import LanguageSwitcher from '@/components/LanguageSwitcher.vue'
import ThemeSwitcher from '@/components/ThemeSwitcher.vue'
import OnboardingGuide from '@/components/OnboardingGuide.vue'
import MenuSearch from './MenuSearch.vue'
import { useConsoleNavigation } from './useConsoleNavigation'
import { taskCreationPaths } from '@/config/taskNavigation'
import { taskListQuery } from '@/utils/taskListQuery'
import { provideFormRefreshGuard } from '@/composables/useUnsavedForm'
import { providePageRefresh } from '@/composables/usePageRefresh'
import { providePageScroll } from '@/composables/usePageScroll'
import { getOnboardingStatus } from '@/api/auth'
import { shouldShowOnboarding } from '@/utils/onboarding'
import {
  Search, PanelLeftOpen as Expand, PanelLeftClose as Fold, Compass, Star, X as Close, ChevronRight, ChevronsUpDown,
  FolderX as FolderDelete, Maximize as FullScreen, Minimize as ScaleToOriginal,
  User, KeyRound, LogOut as SwitchButton, EllipsisVertical, Plus, RefreshCw
} from 'lucide-vue-next'

const router = useRouter()
const route = useRoute()
const { t, locale } = useI18n()
const user = useUserStore()
const { options } = useAppearanceStore()
const localPreview = computed(() => import.meta.env.VITE_LOCAL_CONSOLE === '1' &&
  !['/dashboard', '/settings-branding', '/registration-config', ...(user.isAdmin ? ['/profile'] : [])].includes(route.path))
const viewKey = ref(0)
const canRefresh = provideFormRefreshGuard()
const reloadPageData = providePageRefresh()
const refreshing = ref(false)
let refreshSequence = 0
function resetRefresh() {
  ++refreshSequence
  refreshing.value = false
}
watch(() => route.fullPath, resetRefresh, { flush: 'sync' })
onUnmounted(resetRefresh)

async function refreshPage() {
  if (refreshing.value) return
  const seq = ++refreshSequence
  refreshing.value = true
  try {
    if (!await canRefresh() || seq !== refreshSequence) return
    if (route.path === '/profile' && user.recoveryPath) {
      const path = user.recoveryPath
      const verified = await user.syncMenus()
      if (seq !== refreshSequence || path !== user.recoveryPath || !user.isCurrentLogin()) return
      if (user.menuUnavailable) return
      user.recoveryPath = ''
      const target = router.resolve(path)
      if (verified && target.matched.at(-1)?.path === path && canEnterRoute(user, target)) {
        return await router.replace({ path })
      }
      feedback.warning(t('auth.accessChanged'))
    }
    // Lists keep their current query. Other pages reload through their mount hooks.
    if (!await reloadPageData() && seq === refreshSequence) viewKey.value++
  } catch {
    if (seq === refreshSequence) feedback.error(t('readState.failed'))
  } finally {
    if (seq === refreshSequence) refreshing.value = false
  }
}

const shortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl'
const branding = useBrandingStore()
const version = __APP_VERSION__
const {
  visibleSections, entries, activePath, current, starred, toggleFavorite, tabs, closeOthers, closeTab: removeTab
} = useConsoleNavigation()
const pageTitle = computed(() => tabs.value.find(tab => tab.path === route.path)?.label ||
  (route.meta.title ? t(route.meta.title) : ''))
const crumbParents = computed(() => [current.value?.section, current.value?.parent].filter(Boolean))
const fullPageTitle = computed(() => [...crumbParents.value, pageTitle.value].join(' / '))
// 品牌管理器在品牌改变时也会写入标题，等其写入后再合并页面名称。
watch([() => branding.displayTitle, pageTitle, () => options.dynamicTitle], ([brand, title, dynamic]) => {
  document.title = dynamic && title ? title + ' - ' + brand : brand
}, { immediate: true, flush: 'post' })
const searchOpen = ref(false)
const main = ref()
const workspace = ref()
providePageScroll(main, workspace, options)
const menuToggle = ref()
const dismiss = ref()
const menuList = ref()
const menu = ref()
const tabList = ref()

const small = window.matchMedia('(max-width: 767px)')
const medium = window.matchMedia('(max-width: 1199px)')
const mobile = ref(small.matches)
const compact = ref(medium.matches || options.navCollapsed)
const drawerOpen = ref(false)
const side = computed(() => options.navMode === 'side' || options.navMode === 'side-inset')
const drawer = computed(() => mobile.value || options.navMode === 'drawer')
const horizontal = computed(() => !mobile.value && options.navMode.startsWith('top'))
const collapsed = computed(() => !mobile.value && (options.navMode.startsWith('rail') || (side.value && compact.value)))
const popupMenu = computed(() => collapsed.value || horizontal.value)
const menuActive = computed(() => popupMenu.value && current.value?.actionFor ? current.value.index : activePath.value)
const showToggle = computed(() => drawer.value || (side.value && options.showCollapse))
const showHeader = computed(() => showToggle.value || options.tabs || options.toolbar)
const centerScope = computed(() => {
  if (options.centered) return options.centerScope
  return options.navMode.endsWith('-centered') ? 'inner' : null
})
const MIN_MENU_WIDTH = 180
const MAX_MENU_WIDTH = 480
const viewportWidth = ref(window.innerWidth)
const canResize = computed(() => side.value && !drawer.value && !collapsed.value)
const widthKey = computed(() => user.userId && 'cscan:sidebar-width:' + user.userId)
const defaultMenuWidth = computed(() => viewportWidth.value < 1280 ? 224 : 272)
const preferredWidth = ref(readWidth())
const resizeDrag = ref(null)
// 限制当前显示宽度，不用窄屏的临时上限覆盖用户保存的偏好。
const maxMenuWidth = computed(() => {
  const available = centerScope.value === 'outer' ? Math.min(viewportWidth.value, options.centerWidth) : viewportWidth.value
  return Math.min(MAX_MENU_WIDTH, Math.floor(available * 0.4))
})
const expandedWidth = computed(() =>
  Math.min(resizeDrag.value?.width ?? preferredWidth.value ?? defaultMenuWidth.value, maxMenuWidth.value))

function updateViewport() {
  viewportWidth.value = window.innerWidth
}

function readWidth() {
  if (!widthKey.value) return null
  try {
    const width = Number(localStorage.getItem(widthKey.value))
    if (Number.isInteger(width) && width >= MIN_MENU_WIDTH && width <= MAX_MENU_WIDTH) return width
  } catch {
    // 本地存储不可用时使用默认宽度。
  }
  return null
}

function clampWidth(width) {
  return Math.max(MIN_MENU_WIDTH, Math.min(Math.round(width), maxMenuWidth.value))
}

function saveWidth(width) {
  const next = width == null ? null : clampWidth(width)
  if (resizeDrag.value || next === expandedWidth.value) return
  preferredWidth.value = next
  if (!widthKey.value) return
  try {
    if (next == null) localStorage.removeItem(widthKey.value)
    else localStorage.setItem(widthKey.value, String(next))
  } catch {
    // 存储被禁用或已满时，仍保留当前页面的调整。
  }
}

function startResize(event) {
  if (event.button !== 0 || !event.isPrimary || resizeDrag.value) return
  event.currentTarget.focus({ preventScroll: true })
  event.currentTarget.setPointerCapture(event.pointerId)
  resizeDrag.value = {
    target: event.currentTarget,
    pointerId: event.pointerId,
    offset: event.clientX - expandedWidth.value,
    width: expandedWidth.value
  }
}

function moveResize(event) {
  const drag = resizeDrag.value
  if (!drag || drag.pointerId !== event.pointerId) return
  drag.width = clampWidth(event.clientX - drag.offset)
}

// 只有正常松手才保存，失焦、取消和丢失指针捕获均还原上次宽度。
function endResize(event = {}) {
  const drag = resizeDrag.value
  if (!drag || (event.pointerId != null && drag.pointerId !== event.pointerId)) return
  resizeDrag.value = null
  if (drag.target.hasPointerCapture?.(drag.pointerId)) drag.target.releasePointerCapture(drag.pointerId)
  if (event.type === 'pointerup') saveWidth(drag.width)
}

watch(canResize, () => endResize())
watch(widthKey, () => {
  endResize()
  preferredWidth.value = readWidth()
}, { flush: 'sync' })

const crumbs = computed(() => options.toolbar && options.breadcrumb)
const stacked = computed(() => !mobile.value && options.tabs && options.toolbar && options.swapBars)
const website = computed(() => {
  if (!options.website) return ''
  try {
    const url = new URL(options.website)
    if (['http:', 'https:'].includes(url.protocol)) return url.href
  } catch { /* 编辑网址时仍显示公司名称 */ }
  return ''
})
const headerAway = ref(false)
let lastScroll = 0
function onWorkspaceScroll({ target }) {
  if (options.headerMode !== 'sticky') return
  headerAway.value = target.scrollTop > (stacked.value ? 96 : 48) && target.scrollTop > lastScroll
  lastScroll = target.scrollTop
}
watch(() => options.headerMode, () => { headerAway.value = false })
watch(() => options.navCollapsed, value => { compact.value = value })
watch(() => options.navMode, syncViewport)
const canFullscreen = document.fullscreenEnabled
const fullscreen = ref(!!document.fullscreenElement)
function syncViewport() {
  mobile.value = small.matches
  compact.value = medium.matches || options.navCollapsed
  drawerOpen.value = false
}
function revealCurrentPage() {
  const nearest = { block: 'nearest', inline: 'nearest' }
  tabList.value?.querySelector('.active')?.scrollIntoView(nearest)
  if (drawer.value && !drawerOpen.value) return
  const selector = collapsed.value || horizontal.value ? '.el-menu-item.is-active, .el-sub-menu.is-active' : '.el-menu-item.is-active'
  const active = menuList.value?.querySelector(selector)
  active?.scrollIntoView(nearest)
}
// Search and tab navigation may land inside a closed submenu. Observe only
// the active branch so opening another group won't pull the menu back up.
const navigationSize = new ResizeObserver(revealCurrentPage)
watch([menuList, tabList, () => route.path, collapsed, horizontal, drawerOpen, visibleSections], async () => {
  // Element Plus remounts its menu items when switching icon mode.
  await nextTick()
  if (!menuList.value) return
  navigationSize.disconnect()
  navigationSize.observe(menuList.value)
  navigationSize.observe(main.value.$el)
  if (tabList.value) navigationSize.observe(tabList.value)
  if (horizontal.value || collapsed.value || (drawer.value && !drawerOpen.value)) return
  const parent = visibleSections.value.flatMap(group => group.items)
    .find(item => item.items?.some(child => child.index === activePath.value))
  if (parent) {
    menu.value.open(parent.index)
    const branch = menuList.value.querySelector('.el-sub-menu.is-active')
    if (branch) navigationSize.observe(branch)
  }
}, { flush: 'post' })
function syncFullscreen() {
  fullscreen.value = !!document.fullscreenElement
}
async function toggleFullscreen() {
  try {
    if (document.fullscreenElement) await document.exitFullscreen()
    else await document.documentElement.requestFullscreen()
  } catch {
    feedback.warning(t('navigation.fullscreenError'))
  }
}
function closeDrawer() {
  if (!drawerOpen.value) return
  drawerOpen.value = false
  nextTick(() => menuToggle.value?.focus())
}
function menuDestination(item) {
  if (item.index === taskCreationPaths.task && route.path === item.actionFor) {
    return { path: item.index, query: taskListQuery(route.query) }
  }
  return item.index
}
function choosePage(item) {
  closeDrawer()
  if (route.path !== item.index) router.push(menuDestination(item))
}
function toggleNav() {
  if (drawer.value) {
    if (drawerOpen.value) return closeDrawer()
    drawerOpen.value = true
    nextTick(() => dismiss.value?.focus())
  } else if (side.value) {
    compact.value = !compact.value
    if (!medium.matches) options.navCollapsed = compact.value
  }
}
let tabTimer
function cancelTabNavigation() {
  clearTimeout(tabTimer)
  tabTimer = undefined
}
watch(() => route.fullPath, cancelTabNavigation, { flush: 'sync' })
onUnmounted(cancelTabNavigation)
function modifiedClick(event) {
  return event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey
}
function activateTab(tab, event) {
  cancelTabNavigation()
  // 仅在指针双击可关闭的标签上等待第二次点击。保留键盘激活和修饰键打开新窗口。
  if (options.tabDouble !== 'close' || tab.pinned || modifiedClick(event) || !event.detail) return
  event.preventDefault()
  if (event.detail > 1 || tab.path === route.path) return
  tabTimer = setTimeout(() => {
    tabTimer = undefined
    if (tabs.value.some(item => item.fullPath === tab.fullPath)) router.push(tab.fullPath)
  }, 500)
}
async function closeTab(path) {
  const focused = document.activeElement
  const hadTabFocus = tabList.value?.contains(focused)
  await removeTab(path)
  if (!hadTabFocus) return
  await nextTick()
  // 关闭项被移除后，焦点应留在标签栏。离开确认期间已移动的焦点不受影响。
  if (!focused.isConnected && document.activeElement === document.body) {
    tabList.value?.querySelector('.visit-tab.active a')?.focus()
  }
}
function doubleClickTab(tab, event) {
  cancelTabNavigation()
  if (modifiedClick(event)) return
  if (options.tabDouble === 'close' && !tab.pinned) closeTab(tab.path)
  if (options.tabDouble === 'refresh' && tab.path === route.path) refreshPage()
}
function openSearch() {
  closeDrawer()
  searchOpen.value = true
}
function onShortcut(event) {
  if (event.defaultPrevented || event.isComposing || event.repeat || event.shiftKey ||
      !(event.ctrlKey || event.metaKey || event.altKey)) return
  if (showOnboarding.value || document.querySelector('.el-overlay:not([style*="display: none"])')) return
  const key = event.key.toLowerCase()
  if (!event.altKey && key === 'k' && options.toolbar && options.search && options.searchShortcut) {
    event.preventDefault()
    openSearch()
    return
  }
  if (event.target.closest?.('input, textarea, select, [contenteditable]')) return
  if (!event.altKey && key === 'b' && options.navShortcut && (drawer.value || side.value)) {
    event.preventDefault()
    toggleNav()
    return
  }
  if (event.ctrlKey || event.metaKey || drawerOpen.value) return
  if (key === 'r' && options.pageShortcut) {
    event.preventDefault()
    return refreshPage()
  }
  if (!options.tabs || !options.tabShortcut || mobile.value || tabs.value.length < 2) return
  const index = tabs.value.findIndex(tab => tab.path === route.path)
  if (index < 0) return
  if (key === 'w' && !tabs.value[index].pinned) {
    event.preventDefault()
    closeTab(route.path)
  } else if (key === '[' || key === ']') {
    event.preventDefault()
    const next = (index + (key === '[' ? -1 : 1) + tabs.value.length) % tabs.value.length
    router.push(tabs.value[next].fullPath)
  }
}
const showOnboarding = ref(false)
const guideState = ref('checking')
const guideHint = computed(() => {
  if (guideState.value === 'denied') return t('error.forbidden')
  if (guideState.value === 'unavailable') return t('onboarding.unavailable')
  if (guideState.value === 'failed') return t('onboarding.checkFailed')
  return t('onboarding.scanGuideBtn')
})
function openGuide(event) {
  event?.currentTarget?.focus({ preventScroll: true })
  if (guideState.value === 'ready') showOnboarding.value = true
  else if (guideState.value === 'failed') checkOnboarding(true)
  else if (['unavailable', 'denied'].includes(guideState.value)) feedback.info(guideHint.value)
}
function guideUnavailable() {
  showOnboarding.value = false
  guideState.value = 'unavailable'
  feedback.warning(t('onboarding.notCreated'))
}
let guideRead = 0
async function checkOnboarding(manual = false) {
  const seq = ++guideRead
  guideState.value = 'checking'
  try {
    const res = await getOnboardingStatus()
    if (seq !== guideRead) return
    if (res?.code !== 0 || (res.data?.code !== undefined && res.data.code !== 0)) throw res
    if (typeof res.done !== 'boolean' ||
        (res.guideAvailable !== undefined && typeof res.guideAvailable !== 'boolean')) {
      throw new Error('Invalid onboarding status')
    }
    guideState.value = res.guideAvailable === false ? 'unavailable' : 'ready'
    if (manual) openGuide()
    else if (guideState.value === 'ready' && shouldShowOnboarding(res)) showOnboarding.value = true
  } catch (error) {
    if (seq !== guideRead) return
    const code = error?.response?.status ?? (error?.code === 0 ? error.data?.code : error?.code)
    if (code === 401) return // 会话失效由全局处理。
    guideState.value = code === 403 ? 'denied' : 'failed'
    if (manual) feedback.warning(guideHint.value)
  }
}
onMounted(() => {
  window.addEventListener('resize', updateViewport)
  window.addEventListener('blur', endResize)
  small.addEventListener('change', syncViewport)
  medium.addEventListener('change', syncViewport)
  document.addEventListener('fullscreenchange', syncFullscreen)
  document.addEventListener('keydown', onShortcut)
  user.refreshProfile({ syncPermissions: true })
  checkOnboarding()
})
onUnmounted(() => {
  ++guideRead
  document.title = branding.displayTitle
  navigationSize.disconnect()
  window.removeEventListener('resize', updateViewport)
  window.removeEventListener('blur', endResize)
  small.removeEventListener('change', syncViewport)
  medium.removeEventListener('change', syncViewport)
  document.removeEventListener('fullscreenchange', syncFullscreen)
  document.removeEventListener('keydown', onShortcut)
})
function scrollToStart() {
  main.value?.$el.scrollTo(0, 0)
  workspace.value?.$el.scrollTo(0, 0)
}
function backToContent() {
  scrollToStart()
  main.value?.$el.focus({ preventScroll: true })
}
watch(() => route.path, async () => {
  closeDrawer()
  await nextTick()
  scrollToStart()
  if (side.value && !mobile.value && (medium.matches || options.autoCollapse)) compact.value = true
})
function handleCommand(command) {
  if (command === 'logout') {
    user.logout()
    router.push('/login')
  } else if (command === 'favorite') {
    toggleFavorite()
  } else if (command === 'profile') {
    router.push('/profile')
  } else if (command === 'api-token') {
    router.push({ path: '/profile', query: { tab: 'token' } })
  }
}
</script>

<style scoped lang="scss" src="./workspace.scss"></style>
<style scoped>
.local-preview {
  margin: 0 0 var(--ui-gap);
  padding: 8px 12px;
  border-inline-start: 3px solid var(--el-color-primary);
  background: var(--el-color-primary-light-9);
  color: var(--el-text-color-regular);
  font-size: 13px;
  line-height: 1.5;
}
</style>
