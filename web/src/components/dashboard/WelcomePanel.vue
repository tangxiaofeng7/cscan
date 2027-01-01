<template>
  <article class="welcome">
    <div class="message">
      <h1 class="greeting">{{ greeting }}</h1>
      <p class="description">{{ t('dashboard.emptySummary') }}</p>
    </div>
    <div v-if="canCreate || canBrowse" class="actions">
      <el-button v-if="canCreate" type="primary" :icon="Plus" @click="$router.push(taskCreationPaths.task)">
        {{ t('dashboard.newTask') }}
      </el-button>
      <el-button v-if="canBrowse" @click="$router.push('/asset-management/space-search')">
        {{ t('dashboard.browseAssets') }} <ArrowUpRight :size="16" />
      </el-button>
    </div>
  </article>
</template>

<script setup>
import { computed } from 'vue'
import { ArrowUpRight, Plus } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { useUserStore } from '@/stores/user'
import { taskCreationPaths } from '@/config/taskNavigation'

const props = defineProps({ time: { type: Date, required: true } })
const { t, locale } = useI18n()
const user = useUserStore()
const canCreate = computed(() => user.canAccess(taskCreationPaths.task))
const canBrowse = computed(() => user.canAccess('/asset-management/space-search'))
const greeting = computed(() => {
  const hour = props.time.getHours()
  const hello = t(hour < 12 ? 'dashboard.goodMorning' : hour < 18 ? 'dashboard.goodAfternoon' : 'dashboard.goodEvening')
  return user.username ? hello + (locale.value.startsWith('zh') ? '，' : ', ') + user.username : hello
})
</script>

<style scoped>
.welcome {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 20px;
  padding: var(--panel-padding);
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
}
@property --edge-angle {
  syntax: '<angle>';
  inherits: false;
  initial-value: 0deg;
}
.welcome::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  padding: 1.5px;
  background: conic-gradient(from var(--edge-angle), transparent 87%, var(--ui-primary) 99.8%, transparent);
  mask: linear-gradient(white 0 0) content-box, linear-gradient(white 0 0);
  mask-composite: exclude;
  pointer-events: none;
  animation: travel 13s linear infinite;
}
@keyframes travel { to { --edge-angle: 360deg; } }
.message { flex: 1 1 380px; min-width: 0; overflow-wrap: anywhere; }
.greeting { font-size: 18px; line-height: 1.4; margin: 0; font-weight: 600; }
.description { margin: 4px 0 0; font-size: 13px; line-height: 1.55; color: var(--ui-muted); text-wrap: pretty; }
.actions { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.actions .el-button { margin: 0; }
.actions :deep(svg) { width: 16px; height: 16px; }
@container (max-width: 380px) {
  .actions { gap: 8px; }
  .actions .el-button { padding-inline: 10px; font-size: 13px; }
}
@media (prefers-reduced-motion: reduce) { .welcome::after { display: none; } }
</style>
