<template>
  <div class="asset-timeline">
    <!-- 加载状态 -->
    <div v-if="loading && !events.length" class="tl-state">
      <el-icon class="is-loading"><Loading /></el-icon>
      <span>{{ t('asset.timeline.loading') }}</span>
    </div>

    <!-- 错误状态 -->
    <div v-if="error" class="tl-state tl-error" role="alert">
      <el-icon><WarningFilled /></el-icon>
      <span v-if="history.failed">{{ label('historyError') }}</span>
      <span v-if="risks.failed">{{ label('riskError') }}</span>
      <el-button type="primary" size="small" :loading="retrying" @click="retryFailed">
        {{ t('asset.timeline.retry') }}
      </el-button>
    </div>

    <!-- 空状态 -->
    <el-empty v-if="!error && !loading && events.length === 0" :description="t('asset.timeline.empty')" />

    <div v-if="history.next && history.total || risks.next && risks.total" class="tl-progress">
      <span v-if="history.next && history.total">{{ label('changes') }} {{ history.rows.length }} / {{ history.total }}</span>
      <span v-if="risks.next && risks.total">{{ label('riskHistory') }} {{ risks.rows.length }} / {{ risks.total }}</span>
    </div>
    <!-- 时间线 -->
    <el-timeline v-if="events.length" class="tl-list">
      <el-timeline-item
        v-for="(ev, i) in events"
        :key="i"
        :timestamp="formatTs(ev.time)"
        placement="top"
        :color="eventMeta[ev.type].color"
        :type="ev.type === 'first_found' ? 'primary' : ''"
      >
        <div class="tl-event">
          <div class="tl-event-head">
            <el-icon class="tl-icon"><component :is="eventMeta[ev.type].icon" /></el-icon>
            <span class="tl-type">{{ typeLabel(ev) }}</span>
            <el-tag v-if="ev.severity" :type="sevType(ev.severity)" size="small">
              {{ sevLabel(ev.severity) }}
            </el-tag>
          </div>

          <!-- 属性变化：展示 old -> new -->
          <div v-if="ev.type === 'property_change' && ev.changes && ev.changes.length" class="tl-changes">
            <div v-for="(c, ci) in ev.changes" :key="ci" class="tl-change-row">
              <span class="tl-field">{{ fieldLabel(c.field) }}</span>
              <span class="tl-old">{{ c.oldValue || '-' }}</span>
              <el-icon class="tl-arrow"><Right /></el-icon>
              <span class="tl-new">{{ c.newValue || '-' }}</span>
            </div>
          </div>

          <!-- 漏洞名称 -->
          <div v-else-if="ev.name" class="tl-name">{{ ev.name }}</div>
        </div>
      </el-timeline-item>
    </el-timeline>
    <el-button v-if="hasMore" :disabled="!canLoadMore" @click="loadMore">{{ label('more') }}</el-button>
  </div>
</template>

<script setup>
import { computed, reactive, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useInventoryText } from '@/i18n/review-inventory'
import {
  Loading,
  WarningFilled,
  Flag,
  Edit,
  Warning,
  CircleCheck,
  Right
} from '@element-plus/icons-vue'
import request from '@/api/request'
import { getAssetChangeHistory } from '@/api/asset'

const { t } = useI18n()
const label = useInventoryText()

const props = defineProps({
  assetId: {
    type: String,
    default: ''
  },
  authority: {
    type: String,
    default: ''
  },
  host: {
    type: String,
    default: ''
  },
  port: {
    type: Number,
    default: 0
  }
})

const source = () => ({ rows: [], next: 1, total: null, failed: false, loading: false })
const history = reactive(source())
const risks = reactive(source())
const sources = [history, risks]
const error = computed(() => sources.some(s => s.failed))
const loading = computed(() => sources.some(s => s.loading))
const retrying = computed(() => sources.some(s => s.failed && s.loading))
const pending = s => s.next && s.total !== null && !s.failed
const hasMore = computed(() => sources.some(pending))
const canLoadMore = computed(() => sources.some(s => pending(s) && !s.loading))
let sequence = 0

const eventMeta = {
  first_found: { color: '#22c55e', icon: Flag },
  property_change: { color: '#3b82f6', icon: Edit },
  vuln_found: { color: '#f97316', icon: Warning },
  vuln_fixed: { color: '#67c23a', icon: CircleCheck },
  disposition: { color: '#d99016', icon: Edit }
}

// 将 "YYYY-MM-DD HH:MM:SS" 解析为时间戳用于排序
function parseTime(s) {
  if (!s) return 0
  const d = new Date(String(s).replace(' ', 'T'))
  const ms = d.getTime()
  return isNaN(ms) ? 0 : ms
}

const events = computed(() => {
  const result = history.rows.map(item => ({
    type: item.changes?.length ? 'property_change' : 'first_found',
    time: item.createTime, changes: item.changes, taskId: item.taskId,
  }))
  for (const risk of risks.rows) {
    const name = risk.vulName
    result.push({ type: 'vuln_found', time: risk.firstSeenTime || risk.createTime, severity: risk.severity, name, authority: risk.authority })
    const recorded = risk.resolutionEvents || []
    for (const decision of recorded) {
      result.push({ type: decision.status === 'fixed' ? 'vuln_fixed' : 'disposition', time: decision.at, status: decision.status, name })
    }
    // Older rows may only contain the latest confirmed repair.
    if (!recorded.length && risk.status === 'fixed' && risk.fixedAt) {
      result.push({ type: 'vuln_fixed', time: risk.fixedAt, name })
    }
  }
  return result.sort((a, b) => parseTime(b.time) - parseTime(a.time))
})

async function readSource(seq, state, pageSize, fetchPage) {
  if (!state.next || state.loading) return
  state.loading = true
  const page = state.next
  try {
    const response = await fetchPage({ page, pageSize })
    if (seq !== sequence) return
    if (response?.code !== 0 || !Array.isArray(response.list)) throw response
    const { list, total = list.length } = response
    const expected = Math.min(pageSize, total - state.rows.length)
    const ids = new Set(state.rows.map(row => row.id))
    if (!Number.isSafeInteger(total) || total < 0 || list.length !== expected ||
        (response.total == null && list.length === pageSize) ||
        (response.page != null && response.page !== page) ||
        (state.total != null && state.total !== total)) throw new RangeError('Timeline changed')
    for (const row of list) {
      if (!row?.id || ids.has(row.id) || (row.resolutionEvents != null && (!Array.isArray(row.resolutionEvents) ||
        row.resolutionEvents.some(event => !event?.at || !event.status)))) throw new RangeError('Invalid event')
      ids.add(row.id)
    }
    state.rows.push(...list)
    state.total = total
    state.next = state.rows.length < total ? page + 1 : 0
    state.failed = false
  } catch (err) {
    if (seq !== sequence) return
    // Retry a transient error on the failed page. Changed data or lost
    // permissions invalidate the affected source, including its old pages.
    const status = Number(err?.response?.status || err?.status || err?.code)
    if (err instanceof RangeError || status === 401 || status === 403 || err?.message === 'Unauthorized') Object.assign(state, source())
    state.failed = true
  } finally {
    if (seq === sequence) state.loading = false
  }
}

function fetchSources(retry) {
  const seq = sequence
  const endpoint = props.host ? { host: props.host, port: props.port } : { authority: props.authority }
  return Promise.all([
    history.failed === retry && readSource(seq, history, 20, params => getAssetChangeHistory({ ...params, assetId: props.assetId, fieldsOnly: true })),
    risks.failed === retry && readSource(seq, risks, 100, params => request.post('/vul/list', { ...params, ...endpoint, timeline: true })),
  ])
}

const loadMore = () => fetchSources(false)
const retryFailed = () => fetchSources(true)

function loadTimeline() {
  ++sequence
  Object.assign(history, source())
  Object.assign(risks, source())
  if (!props.assetId) history.next = 0
  if (!props.host && !props.authority) risks.next = 0
  return loadMore()
}

function typeLabel(ev) {
  switch (ev.type) {
    case 'first_found':
      return t('asset.timeline.firstFound')
    case 'property_change':
      return t('asset.timeline.propertyChange')
    case 'vuln_found':
      return t('asset.timeline.vulnFound')
    case 'vuln_fixed':
      return t('asset.timeline.vulnFixed')
    case 'disposition': {
      const keys = { open: 'statusOpen', ignored: 'statusIgnored', deferred: 'deferred', accepted: 'accepted', false_positive: 'false_positive' }
      return keys[ev.status] ? t('vul.' + keys[ev.status]) : label('unknown')
    }
    default:
      return ev.type
  }
}

function fieldLabel(field) {
  if (!field) return '-'
  // 优先用 i18n 字段别名，缺失时回退原始字段名
  const key = `asset.timeline.field.${field}`
  const translated = t(key)
  return translated === key ? field : translated
}

function formatTs(s) {
  return s || ''
}

function sevType(sev) {
  const map = { critical: 'danger', high: 'danger', medium: 'warning', low: 'info', info: 'info', unknown: 'info' }
  return map[sev] || 'info'
}

function sevLabel(sev) {
  const map = {
    critical: t('vul.critical'),
    high: t('vul.high'),
    medium: t('vul.medium'),
    low: t('vul.low'),
    info: t('vul.info'),
    unknown: t('vul.unknown')
  }
  return map[sev] || sev
}

watch(() => [props.assetId, props.authority, props.host, props.port], loadTimeline, { immediate: true })
onBeforeUnmount(() => { sequence++ })

defineExpose({ loadTimeline })
</script>

<style scoped lang="scss">
.asset-timeline {
  padding: 4px 0;

  .tl-progress {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 12px;
    font-size: 13px;
    color: var(--ui-muted);
  }

  .tl-state {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 48px 20px;
    color: hsl(var(--muted-foreground));
    font-size: 14px;

    &.tl-error {
      flex-direction: column;
      .el-icon {
        font-size: 40px;
      }
    }
  }

  .tl-list {
    padding-left: 4px;
    :deep(.el-timeline-item__timestamp) {
      font-size: 12px;
      color: hsl(var(--muted-foreground));
    }
  }

  .tl-event {
    background: hsl(var(--muted) / 0.25);
    border: 1px solid hsl(var(--border));
    border-radius: 8px;
    padding: 12px 14px;

    .tl-event-head {
      display: flex;
      align-items: center;
      gap: 8px;

      .tl-icon {
        font-size: 16px;
        color: hsl(var(--primary));
      }
      .tl-type {
        font-weight: 600;
        font-size: 14px;
        color: hsl(var(--foreground));
      }
    }

    .tl-changes {
      margin-top: 10px;
      display: flex;
      flex-direction: column;
      gap: 6px;
    }

    .tl-change-row {
      display: flex;
      align-items: center;
      gap: 8px;
      font-size: 13px;
      flex-wrap: wrap;

      .tl-field {
        color: hsl(var(--muted-foreground));
        min-width: 80px;
      }
      .tl-old {
        color: hsl(var(--muted-foreground));
        text-decoration: line-through;
        max-width: 280px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .tl-arrow {
        color: hsl(var(--primary));
        font-size: 14px;
      }
      .tl-new {
        color: hsl(var(--foreground));
        font-weight: 500;
        max-width: 280px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
    }

    .tl-name {
      margin-top: 8px;
      font-size: 13px;
      color: hsl(var(--foreground));
    }
  }
}
</style>
