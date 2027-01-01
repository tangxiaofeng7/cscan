<template>
  <nav v-if="entries.length > 1" class="creation-nav" :aria-label="t('navigation.creationMode')">
    <template v-for="item in entries" :key="item.index">
      <span v-if="item.index === current" aria-current="page">
        <component :is="item.icon" :size="16" aria-hidden="true" />{{ item.mode }}
      </span>
      <router-link v-else :to="item.index" :title="item.label">
        <component :is="item.icon" :size="16" aria-hidden="true" />{{ item.mode }}
      </router-link>
    </template>
  </nav>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { buildCreationMenu } from '@/config/menu'
import { useUserStore } from '@/stores/user'

defineProps({ current: { type: String, required: true } })
const user = useUserStore()
const { t } = useI18n()
const entries = computed(() => buildCreationMenu(t).filter(item => user.canAccess(item.index)))
</script>

<style scoped>
.creation-nav {
  display: flex;
  flex-wrap: wrap;
  margin-inline-start: auto;
  gap: 4px;
  padding: 3px;
  border: 1px solid var(--ui-border);
  border-radius: 9px;
  background: var(--el-fill-color-light);
}
.creation-nav > * {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 32px;
  padding-inline: 12px;
  border-radius: 6px;
  font-size: 13px;
  color: var(--ui-muted);
  text-decoration: none;
}
.creation-nav > a:hover { color: var(--ui-text); }
.creation-nav > a:focus-visible { outline: 2px solid var(--el-color-primary); }
.creation-nav > [aria-current] {
  color: var(--ui-text);
  background: var(--el-bg-color);
  box-shadow: var(--el-box-shadow-lighter);
  font-weight: 600;
}
@container task-editor (max-width: 520px) {
  .creation-nav { flex-basis: 100%; }
  .creation-nav > * { flex: 1 1 auto; min-height: 38px; padding-inline: 6px; }
}
</style>
