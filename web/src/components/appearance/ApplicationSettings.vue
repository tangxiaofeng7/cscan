<template>
  <div class="settings-columns">
    <div class="settings-column">
      <ThemePalette />

      <section class="setting-card">
        <h3>{{ label('navigation') }}</h3>
        <div class="setting-body">
          <div class="nav-options" role="group" :aria-label="label('navigation')">
            <div v-for="(row, index) in navRows" :key="index">
              <button v-for="mode in row" :key="mode" type="button" :title="label(mode)"
                :aria-label="label(mode)" :aria-pressed="options.navMode === mode" @click="options.navMode = mode">
                <span class="mini-layout" :data-mode="mode" aria-hidden="true"><i></i></span>
              </button>
            </div>
          </div>
          <SettingRow v-model="options.navDark" :label="label('navDark')" :hint="label('navDarkHint')" />
          <SettingRow v-model="options.uniqueOpen" :label="label('uniqueOpen')" :disabled="!sidebar && !drawer" />
          <SettingRow v-model="options.navCollapsed" :label="label('navCollapsed')" :disabled="!sidebar" />
          <SettingRow v-model="options.autoCollapse" :label="label('autoCollapse')" :disabled="!sidebar" />
          <SettingRow v-model="options.showCollapse" :label="label('showCollapse')" :disabled="!sidebar" />
          <SettingRow v-model="options.navStyle" class="style-options" :label="label('style')" :choices="Object.keys(indicators)">
            <template #choice="{ choice }">
              <component :is="indicators[choice]" :size="12" :fill="['arrow', 'dot'].includes(choice) ? 'currentColor' : 'none'" />
            </template>
          </SettingRow>
          <SettingRow v-model="options.navShortcut" :label="label('shortcut')" :hint="modifier + ' + B'" :disabled="!sidebar && !drawer" />
        </div>
      </section>

      <section class="setting-card">
        <h3>{{ label('header') }}</h3>
        <div class="setting-body">
          <SettingRow v-model="options.tabs" :label="label('tabs')" />
          <SettingRow v-model="options.toolbar" :label="label('toolbar')" />
          <SettingRow v-model="options.swapBars" :label="label('swapBars')" :hint="label('swapHint')"
            :disabled="!options.tabs || !options.toolbar" />
          <SettingRow v-model="options.headerMode" :label="label('mode')" :choices="['static', 'fixed', 'sticky']" />
        </div>
      </section>

      <section v-if="options.tabs" class="setting-card">
        <h3>{{ label('tabs') }}</h3>
        <div class="setting-body">
          <SettingRow v-model="options.tabStyle" :label="label('style')" :choices="['default', 'fashion', 'card', 'block']" />
          <SettingRow :label="label('tabWidth')">
            <select :aria-label="label('tabWidth')" :value="options.tabWidth ? 'fixed' : 'auto'"
              @change="options.tabWidth = $event.target.value === 'auto' ? 0 : 150">
              <option value="auto">{{ label('auto') }}</option>
              <option value="fixed">{{ label('fixed') }}</option>
            </select>
          </SettingRow>
          <div v-if="options.tabWidth" class="setting-row width-slider">
            <el-slider v-model="options.tabWidth" :aria-label="label('tabWidth')" :min="100" :max="260" :step="10" :format-tooltip="pixels" />
          </div>
          <SettingRow v-model="options.tabIcons" :label="label('tabIcons')" />
          <SettingRow :label="label('tabDouble')">
            <select v-model="options.tabDouble" :aria-label="label('tabDouble')">
              <option v-for="action in ['none', 'close', 'refresh']" :key="action" :value="action">{{ label(action) }}</option>
            </select>
          </SettingRow>
          <SettingRow v-model="options.rememberTabs" :label="label('rememberTabs')" :hint="label('rememberHint')" />
          <SettingRow v-model="options.tabShortcut" :label="label('shortcut')" :hint="label('tabShortcutHint')" />
        </div>
      </section>
    </div>

    <div class="settings-column">
      <section v-if="options.toolbar" class="setting-card">
        <h3>{{ label('toolbar') }}</h3>
        <div class="setting-body">
          <template v-for="(icon, key) in tools" :key="key">
            <SettingRow v-model="options[key]" :icon="icon" :label="label(key)"
              :hint="['favorite', 'refresh'].includes(key) ? label(key + 'Hint') : ''" />
            <template v-if="key === 'breadcrumb' && options.breadcrumb">
              <SettingRow v-model="options.crumbStyle" nested :label="label('style')" :choices="['default', 'modern']" />
              <SettingRow v-model="options.showParent" nested :label="label('showParent')" />
            </template>
            <SettingRow v-if="key === 'search' && options.search" v-model="options.searchShortcut"
              :label="label('shortcut')" :hint="modifier + ' + K'" nested />
            <SettingRow v-if="key === 'language' && options.language" :label="label('defaultLocale')" nested>
              <select v-model="language" :aria-label="label('defaultLocale')">
                <option value="system">{{ t('theme.system') }}</option>
                <option value="zh-CN">简体中文</option>
                <option value="en-US">English</option>
              </select>
            </SettingRow>
          </template>
          <div class="toolbar-preview" aria-hidden="true">
            <template v-for="(icon, key) in tools" :key="key">
              <span v-if="key === 'search'">{{ label('layout') }}</span>
              <component v-if="options[key]" :is="icon" :size="15" />
            </template>
          </div>
        </div>
      </section>

      <section class="setting-card">
        <h3>{{ label('page') }}</h3>
        <div class="setting-body">
          <div class="transition-options" role="group" :aria-label="label('transition')">
            <button v-for="item in transitions" :key="item" type="button" :title="label(item)" :aria-label="label(item)"
              :aria-pressed="options.transition === item" :data-transition="item" @click="options.transition = item">
              <span></span>
            </button>
          </div>
          <SettingRow v-model="options.progress" :label="label('progress')" />
          <SettingRow v-model="options.pageShortcut" :label="label('shortcut')" hint="Alt + R" />
        </div>
      </section>

      <section class="setting-card">
        <h3>{{ label('app') }}</h3>
        <div class="setting-body">
          <SettingRow v-model="options.dynamicTitle" :label="label('dynamicTitle')" :hint="label('dynamicHint')" />
          <SettingRow v-model="options.watermark" :label="label('watermark')" :hint="label('watermarkHint')" />
          <div class="settings-group">
            <h4>{{ label('layout') }}</h4>
            <SettingRow v-model="options.centered" :label="label('centered')" />
            <SettingRow v-if="options.centered" v-model="options.centerScope" :label="label('centerScope')" :choices="['inner', 'outer']" />
            <SettingRow v-if="options.centered || options.navMode.endsWith('-centered')" :label="label('centerWidth')">
              <el-slider v-model="options.centerWidth" :aria-label="label('centerWidth')" :min="960" :max="1920" :step="20" :format-tooltip="pixels" />
            </SettingRow>
          </div>
          <div class="settings-group">
            <h4>{{ label('home') }}</h4>
            <SettingRow v-model="options.homePinned" :label="label('homePinned')" />
            <SettingRow :label="label('homeTitle')">
              <input v-model="options.homeTitle" :aria-label="label('homeTitle')" :placeholder="t('menu.Dashboard')" maxlength="40" />
            </SettingRow>
          </div>
          <div class="settings-group">
            <h4>{{ label('copyright') }}</h4>
            <SettingRow v-model="options.copyright" :label="label('enable')" />
            <template v-if="options.copyright">
              <SettingRow v-for="key in ['copyrightDate', 'company', 'website']" :key="key" :label="label(key)">
                <input v-model.trim="options[key]" :aria-label="label(key)" :maxlength="key === 'website' ? 512 : 80"
                  :placeholder="key === 'company' ? branding.displayTitle : key === 'website' ? 'https://' : ''" />
              </SettingRow>
            </template>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Ban, ChevronLeft, ChevronsRight, Compass, Dot, Languages, Maximize, Moon,
  RefreshCw, Search, Star, Sun, Minus
} from 'lucide-vue-next'
import { navModes, transitions, useAppearanceStore } from '@/stores/appearance'
import { useBrandingStore } from '@/stores/branding'
import { useThemeStore } from '@/stores/theme'
import SettingRow from './SettingRow.vue'
import ThemePalette from './ThemePalette.vue'

const language = defineModel('language')
const { t } = useI18n()
const label = key => t('appearance.' + key)
const pixels = value => value + 'px'
const modifier = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl'
const branding = useBrandingStore()
const theme = useThemeStore()
const { options } = useAppearanceStore()
const navRows = [navModes.slice(0, 3), navModes.slice(3)]
const sidebar = computed(() => options.navMode.startsWith('side'))
const drawer = computed(() => options.navMode === 'drawer')
const indicators = { plain: Ban, arrow: ChevronLeft, line: Minus, dot: Dot }
const tools = computed(() => ({
  favorite: Star, breadcrumb: ChevronsRight, search: Search, guide: Compass,
  language: Languages, fullscreen: Maximize, refresh: RefreshCw, themeSwitch: theme.isDark ? Moon : Sun
}))
</script>
