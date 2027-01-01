<template>
  <div class="log-viewer" :class="{ compact }">
    <div v-if="!compact" class="log-toolbar-row">
      <div class="log-status" role="status">
        <slot name="status">{{ $t('container.visibleLines', { count: lines.length }) }}</slot>
      </div>
      <div class="log-tools">
        <button type="button" :aria-pressed="wrap" :disabled="!lines.length" @click="wrap = !wrap">
          <TextWrap :size="15" aria-hidden="true" />{{ $t('logViewer.wrap') }}
        </button>
        <button type="button" :aria-pressed="full" :disabled="!lines.length" @click="full = !full">
          <CodeXml :size="15" aria-hidden="true" />{{ $t(raw ? 'logViewer.raw' : 'logViewer.full') }}
        </button>
      </div>
    </div>
    <slot v-if="$slots.error" name="error" />
    <div v-else-if="loading && !lines.length" class="log-loading" role="status">
      {{ $t('logViewer.loading') }}
    </div>
    <div v-else-if="!lines.length" class="empty">
      <span>{{ emptyText || $t('container.noLogs') }}</span>
      <slot name="empty" />
    </div>
    <div v-else ref="box" class="log-box" :class="{ live, 'no-wrap': !wrap, 'full-time': full && !raw }" :style="columnWidths"
      role="region" tabindex="0" :aria-label="label" :aria-busy="loading" @scroll="onScroll">
      <div class="log-rows">
        <div v-for="row in rows" :key="row.id || row.number" class="log-line"
          :class="['log-' + row.tone, { 'is-raw': row.raw }]">
          <span class="log-ln" aria-hidden="true">{{ row.number }}</span>
          <template v-if="!row.raw">
            <span class="log-time" :class="{ match: row.timeMatch }" :title="row.title">{{ row.time || '—' }}</span>
            <span class="log-level" :class="['level-' + row.tone, { match: row.levelMatch }]">{{ row.level }}</span>
          </template>
          <span class="log-content">
            <strong v-if="row.incident" class="log-incident">
              {{ $t(row.incident === 'crash' ? 'worker.logCrash' : 'worker.logGap') }}
            </strong>
            <span v-if="row.context" class="log-context" :title="row.contextTitle"
              :class="{ match: row.contextMatch }">{{ row.context }}</span>
            <span v-if="row.parts" class="log-body wlog-body">
              <template v-for="(part, i) in row.parts" :key="i">
                <mark v-if="i % 2">{{ part }}</mark><template v-else>{{ part }}</template>
              </template>
            </span>
            <span v-else class="log-body wlog-body">{{ row.text }}</span>
          </span>
        </div>
      </div>
    </div>
    <button v-if="box && !atEnd" type="button" class="scroll-bottom-btn" @click="jumpToBottom">
      <ArrowDownToLine :size="14" aria-hidden="true" />{{ $t('container.scrollToBottom') }}
    </button>
  </div>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDownToLine, CodeXml, TextWrap } from 'lucide-vue-next'
import { levelTone, shortLogTime, stripAnsi } from '@/utils/logEntry'

const props = defineProps({
  lines: { type: Array, required: true },
  label: { type: String, required: true },
  keyword: { type: String, default: '' },
  level: { type: String, default: '' },
  emptyText: { type: String, default: '' },
  loading: Boolean,
  compact: Boolean,
  raw: Boolean,
  live: Boolean,
  startAtEnd: { type: Boolean, default: true }
})
const { t } = useI18n()
const emit = defineEmits(['follow-change'])
const wrap = ref(true)
const full = defineModel('full', { type: Boolean, default: false })
const box = ref(null)
const atEnd = ref(true)

const columnWidths = computed(() => {
  const digits = String(props.lines.at(-1)?.number ?? props.lines.length).length
  const longest = props.lines.reduce((max, line) => Math.max(max, line.level?.length || 0), 0)
  return {
    '--number-width': Math.max(4, digits + 1) + 'ch',
    '--level-width': Math.min(104, Math.max(56, longest * 7 + 8)) + 'px'
  }
})

const rows = computed(() => {
  const term = props.keyword.trim().toLowerCase()
  const matches = text => term && text?.toLowerCase().includes(term)
  return props.lines.map((line, index) => {
    const level = String(line.level || 'LOG').toUpperCase()
    const body = line.body ?? stripAnsi(String(line.message ?? ''))
    const timestamp = String(line.timestamp || line.time || '')
    const short = shortLogTime(line.time || timestamp)
    const title = short === shortLogTime(timestamp) ? timestamp : ''
    const time = !props.raw && (full.value || (matches(timestamp) && !matches(short))) ? timestamp : short
    const task = String(line.taskId || '')
    const worker = String(line.workerName || '')
    const taskLabel = task && t('logViewer.task', { id: task })
    const contextTitle = [worker, taskLabel].filter(Boolean).join(' · ') || (line.stream === 'stderr' ? 'stderr' : '')
    const contextMatch = matches(contextTitle)
    let context = contextTitle
    if (!full.value && !contextMatch) {
      if (worker) context = worker
      else if (task.length > 10) context = t('logViewer.task', { id: '…' + task.slice(-8) })
    }
    // A match can be in metadata or beyond the end of a shortened preview.
    const timeMatch = matches(time)
    const levelMatch = matches(level)
    const raw = props.raw && (full.value || (matches(line.source) && !matches(body) && !levelMatch && !timeMatch))
    const text = raw ? line.source : line.preview && (!term || matches(line.preview)) ? line.preview : body
    return {
      id: line.id, incident: line.incident,
      number: line.number ?? index + 1, level, tone: levelTone(level), title, time, timeMatch, levelMatch, raw,
      contextTitle, contextMatch, context: raw ? '' : context,
      text, parts: term ? highlightParts(text, term) : null
    }
  })
})

function highlightParts(text, term) {
  const lower = text.toLowerCase()
  const parts = []
  let offset = 0
  // Bound the number of marks on very long lines without dropping any text.
  for (let i = lower.indexOf(term); i !== -1 && parts.length < 12; i = lower.indexOf(term, offset)) {
    parts.push(text.slice(offset, i), text.slice(i, i + term.length))
    offset = i + term.length
  }
  if (!parts.length) return null
  parts.push(text.slice(offset))
  return parts
}

function measure() {
  const el = box.value
  atEnd.value = !el || el.scrollHeight - el.scrollTop - el.clientHeight < 4
}

// Font loading or a container query can reflow the rows before the browser
// dispatches our own scroll event. Only a changed position means the user moved.
let followingTop
function onScroll(event) {
  if (atEnd.value && event.target.scrollTop === followingTop) return
  const wasFollowing = atEnd.value
  measure()
  if (wasFollowing !== atEnd.value) emit('follow-change', atEnd.value)
}

function scrollToBottom() {
  const el = box.value
  if (!el) return
  el.scrollTop = el.scrollHeight
  followingTop = el.scrollTop
  atEnd.value = true
}

function jumpToBottom() {
  box.value?.focus({ preventScroll: true })
  scrollToBottom()
  emit('follow-change', true)
}
defineExpose({ jumpToBottom })

// Rows can span several lines. Locate the first visible one without measuring the whole archive.
function firstVisibleIndex(el) {
  const children = el.firstElementChild.children
  let low = 0
  let high = children.length
  while (low < high) {
    const mid = Math.floor((low + high) / 2)
    const row = children[mid]
    if (row.offsetTop + row.offsetHeight <= el.scrollTop) low = mid + 1
    else high = mid
  }
  return low
}

function sameEntry(a, b) {
  if (a === b) return true
  if (!a || !b) return false
  if (a.id && b.id) return a.id === b.id
  // Container archives keep absolute line numbers. Workers renumber each tail from one.
  if (props.raw && (a.number !== b.number || a.source !== b.source)) return false
  return (a.timestamp || a.time) === (b.timestamp || b.time) && a.level === b.level &&
    a.taskId === b.taskId && a.workerName === b.workerName && (a.body ?? a.message) === (b.body ?? b.message)
}

let readingPosition
watch(() => props.lines, (lines, previous) => {
  const el = box.value
  if (!props.live || !el || atEnd.value || !lines.length) return
  const index = firstVisibleIndex(el)
  const row = el.firstElementChild.children[index]
  if (!row) return
  // Prefer the overlapping window for repeated messages, then fall back to the entry itself.
  const shift = previous.findIndex(line => sameEntry(line, lines[0]))
  const nextIndex = shift >= 0 && sameEntry(previous[index], lines[index - shift])
    ? index - shift : lines.findIndex(line => sameEntry(line, previous[index]))
  readingPosition = { index: nextIndex, offset: el.scrollTop - row.offsetTop }
})

watch([box, () => props.lines, () => props.lines.at(-1), () => props.keyword, () => props.level], ([el], [previous, , , keyword, level]) => {
  const anchor = readingPosition
  readingPosition = null
  if (!el) return
  const reset = el !== previous || keyword !== props.keyword || level !== props.level || (!props.live && props.raw)
  if (anchor && !reset) {
    const row = el.firstElementChild.children[anchor.index]
    // When the anchor has rolled out of the tail, keep reading at the oldest available entry.
    el.scrollTop = row ? row.offsetTop + Math.min(anchor.offset, row.offsetHeight - 1) : 0
    measure()
  } else if (props.startAtEnd && (reset || atEnd.value)) scrollToBottom()
  else measure()
}, { flush: 'post' })

watch(box, (el, _, onCleanup) => {
  if (!el) return
  const observer = new ResizeObserver(() => atEnd.value ? scrollToBottom() : measure())
  observer.observe(el)
  observer.observe(el.firstElementChild)
  onCleanup(() => observer.disconnect())
})

// Keep the same entry in view when toggling wrapping or full timestamps.
watch([wrap, full], async () => {
  const el = box.value
  if (!el) return
  const anchor = !atEnd.value && el.firstElementChild.children[firstVisibleIndex(el)]
  await nextTick()
  if (box.value !== el) return
  if (anchor) {
    el.scrollTop = anchor.offsetTop
    measure()
  } else scrollToBottom()
})
</script>

<style scoped lang="scss">
.log-viewer {
  --log-muted: #536276;
  --log-error: #aa2336;
  --log-warn: #834800;
  --log-info: #205eb0;
  --log-mark: #ffe08a;
  --log-mark-ink: #422900;
  position: relative;
  container-type: inline-size;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
}
:global(html.dark .log-viewer) {
  --log-muted: #adbacc;
  --log-error: #ff93a0;
  --log-warn: #ffc66b;
  --log-info: #8ec4ff;
  --log-mark: #f5c85e;
}
.log-toolbar-row, .log-tools, .log-viewer button {
  display: flex;
  align-items: center;
}
.log-toolbar-row {
  flex: none;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px 12px;
  background: var(--el-fill-color-lighter);
  border-bottom: 1px solid var(--el-border-color-lighter);
  padding: 6px 10px 6px 14px;
  font-size: 12px;
}
.log-status {
  color: var(--log-muted);
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
  line-height: 1.6;
}
.log-tools { margin-left: auto; gap: 4px; }
.log-viewer button {
  gap: 5px;
  padding: 5px 8px;
  border-radius: var(--el-border-radius-small);
  border: 1px solid transparent;
  background: transparent;
  font: inherit;
  color: var(--log-muted);
  cursor: pointer;

  &:disabled { opacity: .55; cursor: default; }
  &:hover, &[aria-pressed="true"] {
    color: var(--el-text-color-primary);
    background: var(--el-bg-color);
    border-color: var(--el-border-color);
  }
  &[aria-pressed="true"] svg { color: var(--log-info); }
}
.empty, .log-loading {
  flex: 1;
  min-height: 84px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  gap: 8px;
  font-size: 14px;
  color: var(--log-muted);
}
.log-box {
  position: relative;
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior: contain;
  padding-block: 4px;
  font: 13px/1.65 var(--style-font-mono, monospace);
  font-variant-ligatures: none;
  tab-size: 4;
  &.live { overflow-anchor: none; }
  &:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: -2px; }
}
.log-line {
  display: grid;
  grid-template-columns: var(--number-width) var(--time-width, 104px) var(--level-width) minmax(0, 1fr);
  align-items: baseline;
  gap: 3px 12px;
  padding: 5px 12px 5px 8px;
  border-inline-start: 3px solid transparent;
  --tone: var(--log-muted);

  &:nth-child(even) { background: color-mix(in srgb, var(--log-muted) 4%, transparent); }
  &.log-info { --tone: var(--log-info); }
  &.log-warn { --tone: var(--log-warn); }
  &.log-error { --tone: var(--log-error); }
  &.log-error, &.log-warn {
    border-inline-start-color: var(--tone);
    background: color-mix(in srgb, var(--tone) 6%, transparent);
  }
  &:hover { background: color-mix(in srgb, var(--tone) 11%, transparent); }
}
.log-ln, .log-time {
  color: var(--log-muted);
  font-size: 12px;
}
.log-ln {
  user-select: none;
  text-align: right;
  border-right: 1px solid var(--el-border-color);
  padding-right: 8px;
}
.log-time { overflow-wrap: anywhere; }
.full-time { --time-width: 216px; }
.log-level {
  justify-self: start;
  font: 650 11px/19px var(--style-font-mono, monospace);
  color: var(--tone);
  background: color-mix(in srgb, var(--tone) 10%, var(--el-bg-color));
  border-radius: 4px;
  text-align: center;
  letter-spacing: .02em;
  min-width: 52px;
  max-width: 100%;
  padding-inline: 4px;
  overflow-wrap: anywhere;
}
.log-content { min-width: 0; overflow-wrap: anywhere; }
.log-incident {
  margin-inline-end: 8px;
  color: var(--tone);
  font: 650 12px/1.5 var(--el-font-family);
}
.is-raw .log-content { grid-column: 2 / -1; }
.log-body { white-space: pre-wrap; }
.log-context {
  margin-right: 8px;
  font-weight: 500;
  font-size: 12px;
  color: var(--log-info);
}
mark, .match {
  color: var(--log-mark-ink);
  background: var(--log-mark);
  border-radius: 2px;
}
.no-wrap {
  .log-content, .log-body { white-space: pre; }
  .log-line { width: max-content; min-width: 100%; grid-template-columns: var(--number-width) var(--time-width, 104px) var(--level-width) auto; }
}
.log-viewer .scroll-bottom-btn {
  position: absolute;
  bottom: 14px;
  right: 18px;
  border-radius: 16px;
  border-color: var(--el-border-color);
  color: var(--el-text-color-primary);
  background: var(--el-bg-color-overlay);
  box-shadow: var(--el-box-shadow-light);
  padding: 6px 12px;
  font-size: 12px;
}
.compact { border: 0; border-radius: 0; }
.compact .log-line { padding-block: 3px; }
@container (max-width: 560px) {
  .log-box:not(.no-wrap) {
    .log-line { grid-template-columns: var(--number-width) minmax(0, 1fr) var(--level-width); gap: 2px 8px; padding-block: 7px; }
    .log-content { grid-column: 2 / -1; }
  }
}
</style>
