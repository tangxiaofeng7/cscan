<template>
  <AppDrawer v-model="visible" :title="label(restore ? 'restore' : 'archive')" append-to-body
    size="660px" :locked="busy" :read-only="finished"
    @closed="closed">
    <p>{{ label(restore ? 'restoreHint' : 'archiveHint') }}</p>
    <el-checkbox v-if="!restore && !finished && !denied" class="cascade-choice" v-model="cascade" :disabled="busy" @change="resetPreview">
      {{ label('cascade') }}
    </el-checkbox>
    <p v-if="cascade">{{ label(finished ? 'actual' : 'scopeNote') }}</p>
    <el-alert v-if="denied" :title="$t(denied)" type="warning" :closable="false" />
    <el-alert v-else-if="hasFailures" :title="label('failedHint')" type="warning" :closable="false" />
    <div class="impact" aria-live="polite">
      <section v-for="row in rows" :key="row.id">
        <strong>{{ row.name }}</strong>
        <el-tag v-if="row.state" :type="row.state === 'success' ? 'success' : 'warning'">{{ label(row.state) }}</el-tag>
        <div v-if="row.conflict">{{ label(row.historyPending ? 'archiveHistoryPending' : 'archiveConflict') }}</div>
        <div v-if="row.details" class="counts">
          <span v-for="(result, key) in row.details" :key="key">
            {{ label(key) }} {{ result.count }} {{ finished ? label(result.state) : '' }}
          </span>
          <span v-if="cascade">{{ label('shared') }} {{ row.shared }}</span>
          <span v-if="cascade && row.events != null">{{ label('retainedEvents') }} {{ row.events }}</span>
        </div>
      </section>
    </div>
    <template #footer>
      <el-button :disabled="busy" @click="visible = false">{{ $t('common.close') }}</el-button>
      <el-button v-if="!denied && hasFailures" :loading="busy" @click="retry">{{ label(cascade ? 'retry' : 'reviewArchive') }}</el-button>
      <el-button v-else-if="!denied && !finished && cascade && !reviewed" type="primary" :loading="busy" @click="run(true)">
        {{ label('preview') }}
      </el-button>
      <el-button v-else-if="!denied && !finished" :type="cascade ? 'danger' : 'primary'" :loading="busy" @click="run(false)">
        {{ label(cascade ? 'confirmCleanup' : restore ? 'restore' : 'archive') }} ({{ rows.length }})
      </el-button>
    </template>
  </AppDrawer>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, ref } from 'vue'
import { deleteAssetTarget } from '@/api/asset'
import { useInventoryText } from '@/i18n/review-inventory'
import { isValidIPv4 } from '@/utils/target'
import { useArchiveAccess } from './useArchiveAccess'
import { readInventoryTarget } from './readInventoryTarget'
import { successfulResponse } from '@/composables/useReadState'

const label = useInventoryText()
const emit = defineEmits(['done', 'recheck'])
const visible = ref(false)
const rows = ref([])
const restore = ref(false)
const cascade = ref(false)
const reviewed = ref(false)
const finished = ref(false)
const busy = ref(false)
const denied = ref('')
const successes = new Set()
const hasFailures = computed(() => rows.value.some(row => ['failed', 'unconfirmed'].includes(row.state)))
const { captureArchiveAccess } = useArchiveAccess(discard)
let owner

function discard() {
  owner = null
  visible.value = false
  busy.value = false
  reviewed.value = false
  finished.value = false
  rows.value = []
  successes.clear()
}

function cancelReview() {
  // 已提交批次的回读不能抹掉部分成功或待核对的回执。
  if (!finished.value) discard()
}

function matchesArchiveTarget(row) {
  const { id, targetValue: value, targetType } = row ?? {}
  if (typeof id !== 'string' || typeof value !== 'string' || !value || /\s/.test(value)) return false
  const kind = targetType === undefined ? id.split(':', 1)[0] : targetType
  if (kind === 'domain') return !value.includes(':') && !isValidIPv4(value) && id === `domain:${value}`
  // 与 model.EncodeTargetID 一致。用原地址生成编号，不能把含下划线的后缀当作 IPv6 地址。
  if (kind !== 'ip' || id !== `ip:${value.replaceAll(':', '_')}`) return false
  if (isValidIPv4(value)) return true
  if (!/^[0-9a-f:.]+$/i.test(value)) return false
  try {
    return new URL(`http://[${value}]/`).hostname.startsWith('[')
  } catch {
    return false
  }
}

function open(items, restoring = false) {
  const current = captureArchiveAccess()
  if (!current() || busy.value) return
  if (!Array.isArray(items) || !items.length || !items.every(matchesArchiveTarget) ||
      new Set(items.map(row => row.id)).size !== items.length) return cancelReview()
  owner = current
  denied.value = ''
  successes.clear()
  rows.value = items.map(row => ({ id: row.id, name: row.targetValue }))
  restore.value = restoring
  cascade.value = false
  resetPreview()
  visible.value = true
}

function resetPreview() {
  reviewed.value = false
  finished.value = false
  rows.value = rows.value.map(({ id, name }) => ({ id, name }))
}

function accessError(result) {
  const status = result?.response?.status ?? result?.status ?? (result?.code === 0 ? result.data?.code : result?.code)
  if (status === 401 || result?.sessionExpiredHandled) return 'error.sessionExpired'
  return status === 403 ? 'error.forbidden' : ''
}

const cleanupKeys = ['asset', 'vul', 'dirscan_result', 'jsfinder']
const validCount = value => Number.isSafeInteger(value) && value >= 0
const resultKeys = [...cleanupKeys, 'target']

function validResults(results) {
  return results && typeof results === 'object' && !Array.isArray(results) &&
    Object.entries(results).every(([key, result]) => resultKeys.includes(key) &&
      validCount(result?.count) && ['pending', 'success', 'failed', 'unconfirmed'].includes(result.state))
}

function validConfirmation(res, expected) {
  const { target, ...details } = res.results
  if (target?.state !== 'success' || target.count !== 1) return false
  if (!expected) return !Object.keys(details).length && !res.deletedCount && !res.sharedCount && !res.retainedEvents
  return res.sharedCount === expected.shared && res.deletedCount === expected.asset &&
    cleanupKeys.every(key => details[key]?.state === 'success' && details[key].count === expected[key])
}

async function run(preview) {
  const batch = owner
  const current = () => owner === batch && batch?.() && visible.value
  if (!current() || denied.value || busy.value || finished.value || typeof preview !== 'boolean' ||
      (preview && !cascade.value) || (restore.value && cascade.value) || (cascade.value && !preview && !reviewed.value)) return
  busy.value = true
  try {
    for (const row of rows.value) {
      if (!current()) return
      const params = { targetId: row.id, restore: restore.value, deleteAssets: cascade.value, preview, confirm: !preview }
      if (cascade.value && !preview) {
        params.expected = row.expected
        params.previewId = row.previewId
      }
      try {
        const res = await deleteAssetTarget(params)
        if (!current()) return
        denied.value = accessError(res)
        if (denied.value) break
        row.details = null
        // 错误摘要可保留有效的部分结果。破损明细不能展示为实际数量或用于确认。
        if ((res?.results !== undefined && !validResults(res.results)) ||
            (res?.deletedCount !== undefined && !validCount(res.deletedCount)) ||
            (res?.sharedCount !== undefined && !validCount(res.sharedCount)) ||
            (res?.retainedEvents !== undefined && !validCount(res.retainedEvents)) ||
            (res?.code === 0 && (!successfulResponse(res) || !res.results || res.reason || (preview && res.deletedCount)))) {
          row.state = 'unconfirmed'
          continue
        }
        row.details = res?.results
        row.shared = res?.sharedCount ?? 0
        row.events = res?.retainedEvents
        if (res?.code !== 0) {
          row.state = !Number.isInteger(res?.code) || Object.values(row.details || {}).some(r => r.state === 'unconfirmed') ? 'unconfirmed' : 'failed'
          row.conflict = res?.code === 409
          row.rejected = res?.code === 400
          row.historyPending = row.conflict && res.reason === 'history_pending'
        } else if (preview) {
          if (row.details.target || !cleanupKeys.every(key => row.details[key]?.state === 'pending') ||
              !validCount(res.sharedCount) || typeof res.previewId !== 'string' || !/^[0-9a-f]{64}$/.test(res.previewId)) {
            row.state = 'unconfirmed'
            row.details = null
            continue
          }
          row.previewId = res.previewId
          row.expected = { shared: row.shared, ...Object.fromEntries(cleanupKeys.map(key => [key, row.details[key].count])) }
          row.state = 'pending'
        } else if (validConfirmation(res, row.expected)) {
          row.state = 'success'
          successes.add(row.id)
        } else {
          row.details = null
          row.state = 'unconfirmed'
        }
      } catch (error) {
        if (!current()) return
        denied.value = accessError(error)
        if (denied.value) break
        row.details = null
        row.state = 'unconfirmed'
      }
    }
    if (denied.value) {
      // 未提交项的预览数量不是实际清理结果。
      for (const row of rows.value) {
        if (row.state === 'pending') {
          row.details = null
          row.state = null
        }
      }
    }
    reviewed.value = !denied.value && preview && rows.value.every(row => row.state === 'pending')
    finished.value = !preview
    // 409 也可能已经移除部分记录。仅重读底层数据，成功项仍在关闭回执时通知。
    if (!preview && !denied.value && current() && rows.value.some(row => row.state !== 'success')) {
      const changed = rows.value.filter(row => row.state === 'unconfirmed' || row.state === 'success' ||
        Object.values(row.details || {}).some(result => result?.count > 0))
      if (changed.length) emit('recheck', changed.map(row => row.id))
    }
  } finally {
    if (owner === batch) busy.value = false
  }
}

async function retry() {
  const batch = owner
  const current = () => owner === batch && batch?.() && visible.value
  if (!current() || denied.value || busy.value || !hasFailures.value) return
  rows.value = rows.value.filter(row => !successes.has(row.id))
  if (cascade.value) {
    resetPreview()
    return run(true)
  }
  busy.value = true
  try {
    // 只读核对不能证明上次请求成功。已达到目标状态的记录不再参与确认。
    const matched = []
    for (const row of rows.value) {
      if (!current()) return
      if (row.state === 'matched') continue
      if (row.rejected) {
        row.state = 'pending'
        continue
      }
      try {
        const meta = await readInventoryTarget(row.id)
        if (!current()) return
        if (!matchesArchiveTarget(meta) || typeof meta.archived !== 'boolean') throw new Error('Archive state unconfirmed')
        row.state = meta.archived === !restore.value ? 'matched' : 'pending'
        row.conflict = false
        row.details = null
        if (row.state === 'matched') matched.push(row.id)
      } catch (error) {
        if (!current()) return
        row.state = 'unconfirmed'
        denied.value = accessError(error)
        if (denied.value) return
      }
    }
    if (matched.length) emit('recheck', matched)
    if (!current() || hasFailures.value) return
    const pending = rows.value.filter(row => row.state === 'pending')
    if (pending.length) {
      rows.value = pending
      resetPreview()
    }
  } finally {
    if (owner === batch) busy.value = false
  }
}

function closed() {
  if (owner?.() && (successes.size || finished.value)) emit('done', [...successes])
  discard()
}

defineExpose({ open, cancelReview })
</script>

<style scoped>
.cascade-choice { height: auto; max-width: 100%; align-items: flex-start; white-space: normal; }
.cascade-choice :deep(.el-checkbox__input) { margin-top: 4px; }
.cascade-choice :deep(.el-checkbox__label) { min-width: 0; line-height: 1.55; white-space: normal; overflow-wrap: anywhere; }
.impact { max-height: 44vh; overflow: auto; overflow-wrap: anywhere; }
.impact section { padding: 12px 0; border-bottom: 1px solid var(--el-border-color); }
.impact strong { margin-right: 8px; }
.counts { display: flex; gap: 4px 12px; flex-wrap: wrap; margin-top: 6px; }
</style>
