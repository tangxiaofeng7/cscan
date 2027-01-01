<template>
  <section class="archive-history" :aria-label="t('title')" :data-state="view.state">
    <h2>{{ t('title') }}</h2>
    <p class="archive-note" role="status">
      <strong v-if="stale">{{ t('cached') }} </strong>
      {{ t(view.state, { count: view.count, limit }) }}
    </p>
    <ol v-if="view.events.length" class="archive-events" tabindex="0" :aria-label="t('title')">
      <li v-for="(event, index) in view.events" :key="index">
        <span>{{ event.toArchived ? t('archive') : t('restore') }}</span>
        <time :datetime="event.at">{{ event.at.slice(0, -1).replace('T', ' ') }} UTC</time>
      </li>
    </ol>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  history: { default: null },
  archived: { default: null },
  stale: Boolean
})
const { t } = useI18n({
  useScope: 'local',
  messages: {
    'zh-CN': {
      title: '归档与恢复记录',
      archive: '归档',
      restore: '恢复',
      cached: '当前显示上次读取的记录。',
      unknown: '暂无可核实的归档记录，无法确认此前是否有变更。',
      invalid: '归档记录缺失或不一致，无法核实变更明细。',
      recent: '已记录 {count} 次变更，按写入顺序倒序显示。更早的历史无法核实。',
      truncated: '已记录 {count} 次变更，仅显示最近 {limit} 次。更早的记录未包含在此列表中。'
    },
    'en-US': {
      title: 'Archive and restore history',
      archive: 'Archived',
      restore: 'Restored',
      cached: 'Showing the last retrieved records.',
      unknown: 'No verifiable archive records are available. Earlier changes are unknown.',
      invalid: 'Archive records are missing or inconsistent. Changes cannot be verified.',
      recent: 'One change has been recorded. Earlier history is unknown. | Showing {count} recorded changes in reverse write order. Earlier history is unknown.',
      truncated: 'Only the latest {limit} of {count} recorded changes are shown. Earlier records are omitted.'
    }
  }
})

const limit = 50
const unknown = { state: 'unknown', events: [] }
const invalid = { state: 'invalid', events: [] }

// 接口使用 UTC RFC3339Nano。校验日历日期，保留原小数秒精度。
function validTime(at) {
  if (typeof at !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(at) ||
      at.startsWith('0000-') || /^0001-01-01T00:00:00(?:\.0+)?Z$/.test(at)) return false
  const seconds = at.slice(0, 19)
  const date = new Date(seconds + 'Z')
  return Number.isFinite(date.getTime()) && date.toISOString().slice(0, 19) === seconds
}

const view = computed(() => {
  if (props.history == null) return unknown
  const { recordedCount: count, truncated, events } = props.history
  if (!Number.isSafeInteger(count) || count < 0 || truncated !== (count > limit) ||
      !Array.isArray(events) || events.length !== Math.min(count, limit)) return invalid
  if (!count) return unknown

  // 服务端以写入顺序倒序返回。核对最新记录与当前可见性及相邻变更，不重排或补造历史。
  let expected = props.archived
  for (const event of events) {
    if (!validTime(event?.at) || typeof event.fromArchived !== 'boolean' || typeof event.toArchived !== 'boolean' ||
        event.fromArchived === event.toArchived || event.toArchived !== expected) return invalid
    expected = event.fromArchived
  }
  return { state: truncated ? 'truncated' : 'recent', events, count }
})
</script>

<style scoped>
.archive-history {
  min-width: 0;
  padding: var(--ui-gap);
  color: var(--el-text-color-primary);
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
  overflow-wrap: anywhere;
}
h2 { margin: 0; font-size: 15px; line-height: 1.45; font-weight: 600; }
.archive-note { margin: 6px 0 0; font-size: 13px; color: var(--el-text-color-regular); line-height: 1.55; }
[data-state="invalid"] .archive-note, strong { color: color-mix(in srgb, var(--el-color-warning), var(--el-text-color-primary) 60%); }
.archive-events {
  list-style: none;
  margin: 12px 0 0;
  padding: 0;
  max-height: min(260px, 40vh);
  overflow: auto;
  font-size: 13px;
  line-height: 1.6;
}
.archive-events:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
.archive-events li {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 16px;
  border-top: 1px solid var(--ui-border);
  padding: 7px 0;
}
.archive-events span { min-width: 72px; font-weight: 600; }
.archive-events time { font-variant-numeric: tabular-nums; color: var(--el-text-color-regular); }
</style>
