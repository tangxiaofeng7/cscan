<template>
  <div class="asset-space-search">
    <GlobalAttackSurfaceView
      v-if="isGlobalView"
      :auto-open-settings="autoOpenSettings"
      @settings-opened="autoOpenSettings = false"
    />

    <template v-else>
      <PageHeading :title="$t('navigation.assetManagement')" :description="$t('asset.spaceSearchDescription')">
        <el-segmented
          class="view-switch"
          model-value="target"
          :options="[
            { label: $t('asset.globalView.tabTargetView'), value: 'target' },
            { label: $t('asset.globalView.tabGlobalView'), value: 'global' },
          ]"
          @change="handleListModeChange"
        />
      </PageHeading>
      <AssetInventoryCardView
        ref="cardViewRef"
        :can-create-task="canCreateTask"
        @create-target="openAddDialog"
        @start-scan="handleStartScan"
        @view-target="handleViewTarget"
        @edit-target="handleEditTarget"
      />
    </template>

    <AppDrawer
      v-if="canImport"
      v-model="addDialogVisible"
      :title="$t('asset.manualAddAssetTitle')"
      size="640px"
      :locked="addSubmitting"
    >
      <el-form v-if="isBuiltinAdmin" class="asset-import-form" label-width="auto" :disabled="addSubmitting" @submit.prevent>
        <el-form-item :label="$t('asset.importOrganization')">
          <el-select v-model="addForm.orgId" data-testid="import-org" clearable filterable
            :placeholder="$t('common.optional')" :loading="loadingOrganizations" @change="changeImportOrganization">
            <el-option v-for="org in importOrganizations" :key="org.id" :value="org.id"
              :label="org.name + ' [' + org.id + ']'" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('asset.importTask')">
          <el-select v-model="addForm.taskId" data-testid="import-task" clearable filterable
            :placeholder="importOrganization ? $t('common.optional') : $t('asset.importSelectOrgFirst')"
            :disabled="!importOrganization" :loading="loadingTasks && !importTasks.length">
            <el-option v-for="task in importTasks" :key="task.id" :value="task.id"
              :label="task.name + ' [' + task.id + ']'" />
            <template v-if="nextTaskPage" #footer>
              <el-button link type="primary" :loading="loadingTasks" @click="loadMoreTasks">
                {{ $t('asset.importMoreTasks') }}
              </el-button>
            </template>
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('organization.businessApps')">
          <el-select v-model="addForm.businessApp" data-testid="import-app" clearable filterable
            :placeholder="businessAppPlaceholder" :disabled="!importOrganization?.businessApps?.length">
            <el-option v-for="app in importOrganization?.businessApps" :key="app" :label="app" :value="app" />
          </el-select>
        </el-form-item>
      </el-form>
      <div class="add-batch-hint">
        {{ $t('asset.addBatchHint') }}
        <div v-if="canBindAddress">{{ $t('asset.importBindingHint') }}</div>
        <div v-if="addForm.taskId">{{ label('importTaskHint') }}</div>
      </div>
      <el-input
        v-model="addForm.targets"
        :disabled="addSubmitting"
        type="textarea"
        :aria-label="$t('asset.manualAddAssetTitle')"
        :rows="10"
        :placeholder="$t('asset.addBatchPlaceholder')"
      />
      <p v-if="importSummary" role="status">{{ importSummary }}</p>
      <div v-if="importCheck" class="import-check">
        <el-alert :title="label(importCheck === 'checked' ? 'importCheckRows' : 'importUnconfirmed')" type="warning" :closable="false" />
        <el-button :loading="importCheck === 'checking'" @click="verifyImport">{{ label('refresh') }}</el-button>
        <el-checkbox v-if="importCheck === 'checked'" v-model="importReviewed">
          {{ label('importReviewed') }}
        </el-checkbox>
      </div>
      <el-alert v-if="archiveNotice" :title="archiveNotice" type="warning" :closable="false" />
      <div v-if="addErrors.length" class="add-errors" role="alert">
        <div v-for="(e, i) in addErrors" :key="i" class="add-error-line">
          {{ $t('asset.addBatchLine', { line: e.line, target: e.target, msg: importFeedback(e, $i18n.locale, t, label) }) }}
        </div>
      </div>
      <details v-if="importRows.length" class="import-results" :open="!!archiveNotice">
        <summary>{{ label('importDetails') }}</summary>
        <div v-for="row in importRows" :key="row.line" class="add-error-line">
          {{ $t('asset.addBatchLine', { line: row.line, target: row.target, msg: label(row.status === 'pending' ? 'importedPending' : row.status) }) }}
          <strong v-if="row.targetArchive"> · {{ label(row.targetArchive === 'archived' ? 'archived' : 'archiveUnknown') }}</strong>
        </div>
      </details>
      <template #footer>
        <el-button :disabled="addSubmitting" @click="addDialogVisible = false">
          {{ $t('asset.addAssetCancel') }}
        </el-button>
        <el-button type="primary" :loading="addSubmitting" :disabled="importBlocked" @click="handleAddSubmit">
          {{ $t('asset.addAssetConfirm') }}
        </el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import PageHeading from '@/components/common/PageHeading.vue'
import { computed, ref, reactive, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { useInventoryText } from '@/i18n/review-inventory'
import { importFeedback, manualTargetIssue } from '@/components/asset/importFeedback'
import AssetInventoryCardView from '@/components/asset/AssetInventoryCardView.vue'
import { useArchiveAccess } from '@/components/asset/useArchiveAccess'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import { importAssets } from '@/api/asset'
import { getTaskList } from '@/api/task'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import { taskCreationPaths } from '@/config/taskNavigation'
import { validateSingleTarget } from '@/utils/target'
import { isSaveUnconfirmed } from '@/utils/taskRead'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const label = useInventoryText()

const cardViewRef = ref(null)
const autoOpenSettings = ref(false)
const isGlobalView = computed(() => route.query.view === 'global')

function workbenchQuery(targetId = '') {
  const query = { view: 'global', tab: 'service' }
  if (targetId) query.targetId = targetId
  return query
}

function handleListModeChange(mode) {
  if (mode === 'global') {
    autoOpenSettings.value = false
    router.replace({ path: '/asset-management/space-search', query: workbenchQuery() })
  }
}

function openTarget(targetId, openSettings = false) {
  autoOpenSettings.value = openSettings
  router.push({
    path: '/asset-management/space-search',
    query: workbenchQuery(targetId),
  })
}

function handleViewTarget(targetId) {
  openTarget(targetId, false)
}

function handleEditTarget(targetId) {
  openTarget(targetId, true)
}

function handleStartScan(targetIds) {
  if (!canCreateTask.value) return
  if (targetIds && targetIds.length > 0) {
    router.push({ path: taskCreationPaths.task, query: { targetId: targetIds.join(',') } })
  } else {
    router.push(taskCreationPaths.task)
  }
}

const addDialogVisible = ref(false)
const addSubmitting = ref(false)
const addForm = reactive({ targets: '', orgId: '', taskId: '', businessApp: '' })
const importCheck = ref('')
const importReviewed = ref(false)
const importBlocked = computed(() => !!importCheck.value && (importCheck.value !== 'checked' || !importReviewed.value))
watch(addForm, () => { importReviewed.value = false }, { flush: 'sync' })
const addErrors = ref([])
const importRows = ref([])
const archiveNotice = computed(() => {
  const states = new Set(importRows.value.map(row => row.targetArchive))
  const messages = []
  if (states.has('archived')) messages.push(label('importArchived'))
  if (states.has('unknown')) messages.push(label('importArchiveUnknown'))
  return messages.join(' ')
})
const importCounts = ref(null)
const importTotals = computed(() => Object.entries(importCounts.value || {})
  .filter(([status, n]) => n || !['pending', 'repaired'].includes(status))
  .map(([status, n]) => label(status === 'pending' ? 'importedPending' : status) + ' ' + n).join(' · '))
const importSummary = computed(() => {
  const counts = importCounts.value
  if (!counts?.failed && !counts?.pending) return importTotals.value
  return importTotals.value + ' · ' + label(counts.pending ? 'importRepair' : 'importRetry')
})
const userStore = useUserStore()
const canCreateTask = computed(() => userStore.canAccess?.(taskCreationPaths.task) === true)
const isBuiltinAdmin = computed(() => ['admin', 'superadmin'].includes(userStore.role))
const importOrganizations = ref([])
const importOrganization = computed(() => importOrganizations.value.find(org => org.id === addForm.orgId))
const canBindAddress = computed(() => isBuiltinAdmin.value && !!importOrganization.value)
const businessAppPlaceholder = computed(() => {
  if (!importOrganization.value) return t('asset.importSelectOrgFirst')
  return importOrganization.value.businessApps?.length ? t('common.optional') : t('asset.importNoApps')
})
const importTasks = ref([])
const loadingOrganizations = ref(false)
const loadingTasks = ref(false)
const nextTaskPage = ref(0)
let optionsVersion = 0
// 手动导入与归档共用台账管理权限。账号、角色变更时不带入旧表单及其回执。
const { canArchive: canImport, captureArchiveAccess: captureImportAccess } = useArchiveAccess(resetImport)

function resetImport() {
  addDialogVisible.value = false
  addSubmitting.value = false
  importCheck.value = ''
  importReviewed.value = false
  loadingOrganizations.value = false
  importRows.value = []
  importCounts.value = null
  addForm.targets = ''
  addForm.orgId = ''
  importOrganizations.value = []
  changeImportOrganization()
}

function openAddDialog() {
  if (!canImport.value || addSubmitting.value) return
  if (importCheck.value) {
    // 允许收起抽屉查看台账，但不丢失未确认批次的输入和归属。
    importReviewed.value = false
    addDialogVisible.value = true
    return
  }
  resetImport()
  addDialogVisible.value = true
  if (isBuiltinAdmin.value) loadImportOrganizations()
}

async function loadImportOrganizations() {
  const version = optionsVersion
  loadingOrganizations.value = true
  try {
    const organizations = new Map()
    for (let page = 1; ; page++) {
      const res = await request.post('/organization/list', { page, pageSize: 100 })
      if (version !== optionsVersion || !addDialogVisible.value) return
      if (res.code !== 0) throw new Error(res.msg)
      for (const org of res.list || []) {
        if (org.status === 'enable') organizations.set(org.id, org)
      }
      if (!res.list?.length || page * 100 >= (res.total ?? 0)) break
    }
    importOrganizations.value = [...organizations.values()]
  } catch {
    if (version === optionsVersion && addDialogVisible.value) feedback.error(t('common.loadFailed'))
  } finally {
    if (version === optionsVersion) loadingOrganizations.value = false
  }
}

function changeImportOrganization() {
  // 重新打开或切换组织时，丢弃此前尚未返回的列表请求。
  optionsVersion++
  addErrors.value = []
  addForm.taskId = ''
  addForm.businessApp = ''
  importTasks.value = []
  loadingTasks.value = false
  nextTaskPage.value = importOrganization.value ? 1 : 0
  if (nextTaskPage.value) loadMoreTasks()
}

async function loadMoreTasks() {
  const version = optionsVersion
  const orgId = importOrganization.value?.id
  const page = nextTaskPage.value
  if (!orgId || !page || loadingTasks.value) return
  loadingTasks.value = true
  try {
    const res = await getTaskList({ orgId, page, pageSize: 50 })
    if (version !== optionsVersion || !addDialogVisible.value) return
    if (res.code !== 0) throw new Error(res.msg)
    const rows = res.list || []
    importTasks.value.push(...rows.filter(task => task.orgId === orgId))
    nextTaskPage.value = rows.length && page * 50 < res.total ? page + 1 : 0
  } catch {
    if (version === optionsVersion && addDialogVisible.value) feedback.error(t('common.loadFailed'))
  } finally {
    if (version === optionsVersion) loadingTasks.value = false
  }
}

function isDottedIPv4(value) {
  const parts = value.split('.')
  return parts.length === 4 && parts.every(part => /^(0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255)
}

function bindingHostname(target) {
  if (validateSingleTarget(target)) return ''
  const isUrl = /^https?:\/\//.test(target)
  if (!isUrl && !/^[a-z0-9.-]+(?::\d+)?$/i.test(target)) return ''
  try {
    const url = new URL(isUrl ? target : 'http://' + target)
    if (url.username || url.password || url.port === '0' || url.hostname.length > 253) return ''
    // 只接受具体域名。URL 解析会统一大小写，路径、协议和端口不参与归属判断。
    const domain = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/
    return domain.test(url.hostname) ? url.hostname : ''
  } catch {
    return ''
  }
}

function parseImportRows(input) {
  const targets = []
  const sourceRows = []
  const errors = []
  const byHost = new Map()
  const byTarget = new Map()
  for (const [index, raw] of input.split('\n').entries()) {
    const row = raw.trim()
    if (!row || row.startsWith('#')) continue
    const [inputTarget, ip, ...extra] = row.split(/\s+/)
    const target = inputTarget.replace(/^https?:\/\//i, scheme => scheme.toLowerCase())
    const line = index + 1
    sourceRows.push({ line, target: row, raw })
    const issue = manualTargetIssue(ip === '-' && isDottedIPv4(target) ? row : target)
    if (issue) {
      errors.push({ line, target: row, issue, message: t('asset.' + issue) })
      continue
    }
    if (!ip) {
      targets.push(target)
      continue
    }
    const hostname = bindingHostname(target)
    if (!canBindAddress.value) {
      errors.push({ line, target: row, binding: 'importBindingRequiresOrg', message: t('asset.importBindingRequiresOrg') })
    } else if (extra.length || !hostname || !isDottedIPv4(ip)) {
      errors.push({ line, target: row, binding: 'importBindingInvalid', message: t('asset.importBindingInvalid') })
    } else if (byHost.has(hostname) && byHost.get(hostname) !== ip) {
      errors.push({ line, target: row, binding: 'importBindingConflict', hostname, message: t('asset.importBindingConflict', { hostname }) })
    } else {
      targets.push(target)
      byHost.set(hostname, ip)
      byTarget.set(target, ip)
    }
  }
  const addressBindings = Array.from(byTarget, ([target, ip]) => ({ target, ip }))
  return { targets, addressBindings, errors, sourceRows }
}

// Preserve failed rows with their optional address binding. Repeated names
// are distinguished by their position in the submitted targets array.
function showImportResult(res, sourceRows, current) {
  if (![0, 207, 422].includes(res?.code)) {
    if (isSaveUnconfirmed(res) || res.code < 400 || res.code === 409) return checkUnconfirmedImport()
    feedback.error(t(res?.code === 403 ? 'error.forbidden' : 'asset.addAssetFailed'))
    return
  }
  const { total, newCount, skipCount, errorCount, pendingCount = 0, repairedCount = 0, rows } = res
  const counts = { created: newCount, skipped: skipCount, failed: errorCount, pending: pendingCount, repaired: repairedCount }
  const valid = (res.data?.code === undefined || res.data.code === 0) &&
    total === sourceRows.length && newCount + skipCount + errorCount + pendingCount + repairedCount === total &&
    (res.code === 0 || (res.code === 207 ? pendingCount > 0 || (errorCount > 0 && errorCount < total) : errorCount === total)) &&
    Object.values(counts).every(n => Number.isSafeInteger(n) && n >= 0) &&
    Array.isArray(rows) && rows.length === total &&
    rows.every((row, index) => row?.index === index && typeof row.status === 'string' && Object.hasOwn(counts, row.status) &&
      (row.message === undefined || typeof row.message === 'string') &&
      (row.targetArchive === undefined || (row.status !== 'failed' && ['archived', 'unknown'].includes(row.targetArchive)))) &&
    Object.entries(counts).every(([status, count]) => rows.filter(row => row.status === status).length === count)
  if (!valid) return checkUnconfirmedImport()
  importRows.value = rows.map(({ index, status, message, targetArchive }) => ({ ...sourceRows[index], status, message, targetArchive }))
  importCounts.value = counts
  const totals = importTotals.value
  if (newCount || pendingCount || repairedCount) cardViewRef.value?.refresh?.(current)
  if (errorCount || pendingCount) {
    const failed = importRows.value.filter(row => ['failed', 'pending'].includes(row.status))
    // 未返回原因时由 importFeedback 按当前界面语言补齐，切换语言无需重发导入请求。
    addErrors.value = failed.map(row => row.status === 'pending' ? { ...row, message: label('importedPending') } : row)
    addForm.targets = failed.map(row => row.raw).join('\n')
    if (pendingCount) feedback.warning(importSummary.value)
    else if (errorCount === total) feedback.error(label('importFailed') + ' · ' + totals)
    else feedback.warning(label('importMixed') + ' · ' + totals)
    return
  }
  if (archiveNotice.value) {
    feedback.warning(totals + ' · ' + archiveNotice.value)
    if (newCount || repairedCount) addForm.targets = ''
    return
  }
  if (!newCount && !repairedCount) {
    feedback.info(label('importDuplicate'))
    return
  }
  feedback.success(totals)
  addForm.targets = ''
  addDialogVisible.value = false
}

function checkUnconfirmedImport() {
  importCheck.value = 'needed'
  return verifyImport()
}

async function verifyImport() {
  const current = captureImportAccess()
  if (!current() || !importCheck.value || importCheck.value === 'checking') return
  importReviewed.value = false
  importCheck.value = 'checking'
  addSubmitting.value = true
  let refreshed = false
  try {
    // 分页刷新只能提供最新列表，不能作为原批次的逐行写入回执。
    refreshed = await cardViewRef.value?.refresh?.(current) === true
  } catch {
    // 保留输入和核对入口，刷新失败不开放重发。
  } finally {
    if (current()) {
      importCheck.value = refreshed ? 'checked' : 'needed'
      addSubmitting.value = false
    }
  }
}

async function handleAddSubmit() {
  const current = captureImportAccess()
  if (!current() || addSubmitting.value || importBlocked.value) return
  importRows.value = []
  importCounts.value = null
  const { targets, addressBindings, errors, sourceRows } = parseImportRows(addForm.targets)
  addErrors.value = errors
  if (errors.length) return

  if (!targets.length) {
    feedback.warning(t('asset.addBatchEmptyTip'))
    return
  }

  addSubmitting.value = true
  importCheck.value = ''
  importReviewed.value = false
  try {
    const payload = { targets }
    if (canBindAddress.value) {
      payload.orgId = importOrganization.value.id
      if (addForm.taskId) payload.taskId = addForm.taskId
      if (addForm.businessApp) payload.businessApp = addForm.businessApp
      if (addressBindings.length) payload.addressBindings = addressBindings
    }
    const res = await importAssets(payload)
    if (current()) await showImportResult(res, sourceRows, current)
  } catch (error) {
    if (current() && !error?.sessionExpiredHandled &&
        (isSaveUnconfirmed(error) || error?.response?.status === 409)) await checkUnconfirmedImport()
  } finally {
    if (current()) addSubmitting.value = false
  }
}
</script>

<style lang="scss" scoped>
.asset-space-search {
  min-width: 0;
}

.view-switch {
  --el-segmented-color: var(--ui-muted);
  --el-segmented-bg-color: var(--ui-border);
  --el-segmented-padding: 3px;
  --el-segmented-item-selected-bg-color: var(--ui-surface);
  --el-segmented-item-selected-color: var(--ui-text);
  --el-border-radius-base: 8px;
  min-height: 36px;

  :deep(.el-segmented__item-selected) {
    box-shadow: 0 1px 3px rgb(0 0 0 / 10%);
  }
}

@media (max-width: 520px) {
  .asset-import-form .el-form-item {
    flex-direction: column;
    align-items: stretch;
  }

  .asset-import-form :deep(.el-form-item__label-wrap) {
    margin-left: 0 !important;
    text-align: left;
  }
}

.add-batch-hint {
  margin-bottom: 12px;
  font-size: 13px;
  color: hsl(var(--muted-foreground));
  line-height: 1.6;
}

.add-errors {
  margin-top: 12px;
  max-height: 160px;
  overflow-y: auto;
  padding: 8px 12px;
  border-radius: 6px;
  background: hsl(var(--destructive) / 0.08);
  border: 1px solid hsl(var(--destructive) / 0.3);
  font-size: 12px;
  color: hsl(var(--destructive));
}

.import-check {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
  .el-checkbox {
    height: auto;
    white-space: normal;
    :deep(.el-checkbox__label) { line-height: 1.6; }
  }
}

.add-error-line {
  line-height: 1.5;
  word-break: break-all;
}

.import-results {
  margin-top: 10px;
  max-height: 160px;
  overflow: auto;
  font-size: 12px;
  summary { cursor: pointer; }
}
</style>
