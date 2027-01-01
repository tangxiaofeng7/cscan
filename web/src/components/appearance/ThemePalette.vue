<template>
  <section class="setting-card theme-switcher">
    <h3>{{ t('appearance.theme') }}</h3>
    <div class="setting-body">
      <div v-for="(options, key) in groups" :key="key" class="color-field">
        <h4>{{ t('theme.' + key) }}</h4>
        <div class="palette" :class="key" role="group" :aria-label="t('theme.' + key)">
          <button v-for="(preset, value) in options" :key="value" type="button"
            :data-value="value" :title="t('theme.colors.' + value)" :aria-label="t('theme.colors.' + value)"
            :aria-pressed="theme.palette[key] === value" @click="theme.setPalette(key, value)">
            <span :style="{ backgroundColor: swatch(key, preset) }"></span>
          </button>
        </div>
      </div>
      <SettingRow :label="t('theme.mode')">
        <div class="segments" role="group" :aria-label="t('theme.mode')">
          <button v-for="(icon, mode) in modes" :key="mode" type="button" class="mode-option"
            :aria-label="t('theme.' + mode)" :title="t('theme.' + mode)"
            :aria-pressed="theme.theme === mode" @click="theme.theme = mode">
            <component :is="icon" :size="14" aria-hidden="true" />
          </button>
        </div>
      </SettingRow>
      <SettingRow :label="t('theme.sync')" :hint="t('theme.syncHint')"
        :model-value="theme.settings.sync" @update:model-value="theme.setSync" />
      <SettingRow :label="t('theme.radius')">
        <el-slider v-model="theme.settings.radius" :aria-label="t('theme.radius')" :min="0" :max="1" :step="0.25" />
      </SettingRow>
      <SettingRow v-model="theme.settings.colorAmblyopia" :label="t('theme.colorAmblyopia')" />
    </div>
  </section>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { Contrast, Moon, Sun } from 'lucide-vue-next'
import { baseColors, themeColors } from '@/config/palettes'
import { useThemeStore } from '@/stores/theme'
import SettingRow from './SettingRow.vue'

const { t } = useI18n()
const theme = useThemeStore()
const modes = { light: Sun, dark: Moon, system: Contrast }
const groups = { base: baseColors, color: themeColors }

function swatch(key, preset) {
  const color = key === 'base' ? preset.light.ring
    : preset[theme.scheme].primary || baseColors[theme.palette.base][theme.scheme].primary
  return 'hsl(' + color + ')'
}
</script>
