<template>
  <div class="log-refresh">
    <span v-if="state.stale" class="stale" role="status">
      {{ $t(state.paused ? 'logViewer.stale' : 'logViewer.retrying', { seconds: state.retryIn }) }}
    </span>
    <span v-if="state.checked" class="checked">{{ $t('logViewer.checked', { time: state.checked }) }}</span>
    <button type="button" :aria-label="$t(state.paused ? 'logViewer.resume' : 'logViewer.pause')"
      :class="{ running: !state.paused && !state.stale }" @click="$emit('toggle')">
      <component :is="state.paused ? Play : Pause" :size="14" aria-hidden="true" />
      {{ state.paused ? $t('logViewer.resume') : state.stale ? $t('logViewer.pause')
        : $t('logViewer.refreshEvery', { seconds: state.interval }) }}
    </button>
  </div>
</template>

<script setup>
import { Pause, Play } from 'lucide-vue-next'

defineProps({ state: { type: Object, required: true } })
defineEmits(['toggle'])
</script>

<style scoped lang="scss">
.log-refresh, button { display: flex; align-items: center; gap: 6px; }
.log-refresh {
  font-size: 12px;
  color: var(--ui-muted);
  flex-wrap: wrap;
  line-height: 1.5;
}
.checked { font-variant-numeric: tabular-nums; }
.stale { font-weight: 600; color: var(--ui-text); }
button {
  min-height: 32px;
  padding: 4px 9px;
  font: inherit;
  color: var(--ui-text);
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--el-border-radius-base);
  cursor: pointer;
  &.running { color: var(--ui-ink); background: var(--el-color-primary-light-9); }
  &:hover { border-color: var(--ui-ink); }
}
</style>
