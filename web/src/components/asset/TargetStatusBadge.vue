<template>
  <div class="job-status-badge" :class="statusClass">
    <el-icon class="status-icon" :class="{ spinning: status === 'in_progress' }">
      <component :is="config.icon" />
    </el-icon>
    <span class="status-text">{{ label }}</span>
  </div>
</template>

<script setup>
import { computed, markRaw } from 'vue'
import { useInventoryText } from '@/i18n/review-inventory'
import { useI18n } from 'vue-i18n'
import { Clock, Loading, CircleCheckFilled, CircleCloseFilled, RemoveFilled, Minus } from '@element-plus/icons-vue'

const props = defineProps({
  status: { type: String, default: '' },
})

const { t } = useI18n()

// 状态图标与文本同时呈现，颜色只作辅助区分。
const statusConfigs = {
  partial: { icon: markRaw(RemoveFilled), labelKey: 'task.partial' },
  unknown: { icon: markRaw(Minus) },
  unscanned:  { icon: markRaw(Minus),             color: '#9ca3af', labelKey: 'asset.targetView.statusUnscanned' },
  pending:    { icon: markRaw(Clock),             color: '#eab308', labelKey: 'asset.targetView.statusPending' },
  in_progress:{ icon: markRaw(Loading),           color: '#a855f7', labelKey: 'asset.targetView.statusInProgress' },
  completed:  { icon: markRaw(CircleCheckFilled), color: '#22c55e', labelKey: 'asset.targetView.statusCompleted' },
  failed:     { icon: markRaw(CircleCloseFilled), color: '#ef4444', labelKey: 'asset.targetView.statusFailed' },
  cancelled:  { icon: markRaw(RemoveFilled),      color: '#6b7280', labelKey: 'asset.targetView.statusCancelled' },
  skipped:    { icon: markRaw(RemoveFilled),      color: '#9ca3af', labelKey: 'asset.targetView.statusCancelled' },
}

const inventory = useInventoryText()
const config = computed(() => statusConfigs[props.status] || statusConfigs.unknown)
const statusClass = computed(() => `status-${props.status || 'unknown'}`)
const label = computed(() => config.value.labelKey
  ? inventory('task') + ' ' + t(config.value.labelKey) + ' · ' + inventory('uncertain')
  : inventory('unknownState'))
</script>

<style scoped lang="scss">
.job-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--ui-text);
  font-size: 14px;
  line-height: 1.5;
  white-space: normal;
  user-select: none;

  .status-icon {
    font-size: 16px;
    color: var(--status-color, var(--ui-muted));
  }

  .spinning {
    animation: spin 1s linear infinite;
  }
}

.status-partial, .status-pending     { --status-color: var(--el-color-warning); }
.status-in_progress { --status-color: var(--ui-primary); }
.status-completed   { --status-color: #16a36a; }
.status-failed      { --status-color: var(--el-color-danger); }

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}
</style>
