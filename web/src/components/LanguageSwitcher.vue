<template>
  <el-dropdown @command="handleCommand" trigger="click" class="language-dropdown">
    <button type="button" class="language-switcher" :title="getLanguageName(localeStore.currentLocale)">
      <Languages :size="20" aria-hidden="true" />
    </button>
    <template #dropdown>
      <el-dropdown-menu>
        <el-dropdown-item 
          v-for="locale in localeStore.supportLocales" 
          :key="locale"
          :command="locale"
          :class="{ active: localeStore.currentLocale === locale }"
        >
          {{ getLanguageName(locale) }}
        </el-dropdown-item>
      </el-dropdown-menu>
    </template>
  </el-dropdown>
</template>

<script setup>
import { Languages } from 'lucide-vue-next'
import { useLocaleStore } from '@/stores/locale'

const localeStore = useLocaleStore()

function getLanguageName(locale) {
  const names = {
    'zh-CN': '简体中文',
    'en-US': 'English'
  }
  return names[locale] || locale
}

function handleCommand(locale) {
  localeStore.changeLocale(locale)
}
</script>

<style scoped>
.language-dropdown {
  vertical-align: middle;
}

.language-switcher {
  display: flex;
  justify-content: center;
  border: none;
  background: none;
  align-items: center;
  gap: 4px;
  padding: 8px 12px;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.2s;
  color: hsl(var(--muted-foreground));
  
  &:hover {
    background: hsl(var(--accent));
    color: hsl(var(--accent-foreground));
  }
  
}

:deep(.el-dropdown-menu__item.active) {
  color: hsl(var(--primary));
  background: hsl(var(--primary) / 0.1);
  font-weight: 500;
}
</style>

