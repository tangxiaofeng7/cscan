<template>
  <div class="organization-management-page">
    <AdminPrompt :pending="access.prompt.value" />
    <PageHeading :title="$t('navigation.organizationManagement')"
      :description="locale === 'zh-CN' ? '管理组织信息与启用状态。' : 'Manage organization details and availability.'">
      <el-button v-if="!orgDenied && !orgExpired" type="primary" :disabled="orgLoading || orgFailed || orgSubmitting" @click="showOrgDialog()">
        <Plus :size="16" />{{ $t('organization.newOrganization') }}
      </el-button>
    </PageHeading>
    <el-card class="management-card stacked-rows" shadow="never">
      <el-input v-if="!orgDenied && !orgExpired" v-model="keyword" :placeholder="label('orgSearch')" :aria-label="label('orgSearch')" clearable
        style="max-width: 360px; margin-bottom: 12px" @keyup.enter="searchOrgs" @clear="searchOrgs">
        <template #append><el-button @click="searchOrgs">{{ t('common.search') }}</el-button></template>
      </el-input>
      <InlineFeedback :message="dependencyWarning" type="warning" dismissible @dismiss="blockedChange = null" />
      <el-alert v-if="orgDenied" class="organization-denied" type="warning" :closable="false"
        :title="t('error.forbidden')" show-icon />
      <ReadFailure v-else-if="orgFailed && !orgExpired && !orgDialogVisible" @retry="loadOrgList" />
      <p v-if="!isBuiltinAdmin && !orgDenied && !orgFailed" class="org-delete-note">
        {{ english ? 'Only built-in administrators can check references and delete organizations on this page.' : '本页面仅内置管理员可核对组织引用并删除组织。' }}
      </p>
      <p v-if="orgList.some(row => row.status === 'disable')" class="org-delete-note">
        {{ t('organization.reactivationHint') }}
      </p>
      <el-table v-if="!orgDenied && !orgFailed" :data="orgList" v-loading="orgLoading" v-fit-table max-height="var(--list-height, 55dvh)">
        <el-table-column prop="name" :label="$t('organization.organizationName')" min-width="202">
          <template #default="{ row }">
            <strong class="org-title">{{ row.name }}</strong>
            <code class="org-id">{{ row.id }}</code>
          </template>
        </el-table-column>
        <el-table-column v-if="isBuiltinAdmin" :label="$t('organization.businessApps')" :width="locale === 'zh-CN' ? 102 : 122">
          <template #default="{ row }">
            <span class="field-label">{{ $t('organization.businessApps') }}</span>{{ row.businessApps?.length ?? '—' }}
          </template>
        </el-table-column>
        <el-table-column prop="description" :label="$t('common.description')" min-width="104">
          <template #default="{ row }"><ListDescription :text="row.description" /></template>
        </el-table-column>
        <el-table-column prop="status" :label="$t('common.status')" width="96" class-name="row-status">
          <template #default="{ row }">
            <el-switch :model-value="row.status" :aria-label="row.name + ' ' + $t('common.status')"
              :disabled="rowBusy(row)" :loading="pendingRows.has(row.id)"
              active-value="enable" inactive-value="disable" @change="value => handleOrgStatusChange(row, value)" />
            <ActionMark :show="actions.has(row.id)" />
          </template>
        </el-table-column>
        <el-table-column prop="createTime" :label="$t('common.createTime')" width="120">
          <template #default="{ row }">
            <span class="field-label">{{ $t('common.createTime') }}</span>{{ row.createTime }}
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation')" :width="isBuiltinAdmin ? (locale === 'zh-CN' ? 200 : 236) : 140" fixed="right" class-name="row-actions">
          <template #default="{ row }">
            <el-button v-if="isBuiltinAdmin" type="primary" link size="small" :disabled="rowBusy(row)" @click="checkOwnership(row)">
              {{ $t('organization.checkOwnership') }}
            </el-button>
            <el-button type="primary" link size="small" :disabled="rowBusy(row)" @click="showOrgDialog(row)">{{ $t('common.edit') }}</el-button>
            <el-button type="danger" link size="small" :disabled="!isBuiltinAdmin || rowBusy(row)" @click="handleDeleteOrg(row)">{{ $t('common.delete') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-pagination v-if="orgTotal" :total="orgTotal" :page-size="100" :current-page="orgPage"
        layout="total, prev, pager, next" @current-change="page => { orgPage = page; loadOrgList() }" />
    </el-card>

    <AppDrawer v-if="isBuiltinAdmin" :model-value="!!ownership" :title="$t('organization.checkOwnership')"
      size="500px" read-only @close="ownership = null">
      <template v-if="ownership">
        <div class="ownership-heading">
          <strong data-testid="ownership-name">{{ ownership.summary?.name || ownership.name }}</strong>
          <code class="org-id" data-testid="ownership-id">{{ ownership.id }}</code>
        </div>
        <el-alert v-if="ownership.failed" data-testid="ownership-error" type="error"
          :title="t(ownership.denied ? 'error.forbidden' : 'common.loadFailed')" :closable="false" show-icon />
        <template v-else-if="ownership.summary">
          <el-descriptions :column="1" border>
            <el-descriptions-item v-for="metric in ownershipMetrics" :key="metric"
              :label="$t('organization.ownership.' + metric)">
              <strong :data-testid="'ownership-' + metric">{{ ownership.summary[metric] }}</strong>
            </el-descriptions-item>
          </el-descriptions>
          <p class="ownership-note">
            <span v-if="ownership.summary.status === 'disable'">{{ $t('organization.ownership.disabled') }} </span>
            {{ $t('organization.ownership.hint') }}
          </p>
        </template>
        <div v-else role="status">{{ $t('common.loading') }}</div>
      </template>
      <template #footer>
        <el-button @click="ownership = null">{{ $t('common.close') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="orgDialogVisible" :before-close="closeOrgDialog"
      :has-discard-guard="dirty" :locked="orgSubmitting || leavePending"
      :title="orgForm.id ? $t('organization.editOrganization') : $t('organization.newOrganization')" size="500px">
      <el-alert v-if="orgConflict" type="warning" :closable="false" show-icon :title="conflictText" />
      <el-alert v-else-if="saveOutcome === 'unconfirmed'" type="warning" :closable="false" show-icon
        :title="english ? 'Save unconfirmed. Copy your edits and check the latest list before making another change.' : '保存结果未确认，已保留输入。请复制需要的修改，关闭后核对最新列表。'" />
      <ReadFailure v-if="orgDialogVisible && orgFailed && !orgExpired" @retry="loadOrgList"
        :message="saveOutcome === 'saved' ? (english ? 'Saved. The organization list could not be refreshed.' : '已保存，组织列表刷新失败。') : undefined" />
      <el-form ref="orgFormRef" :model="orgForm" :rules="orgRules" :validate-on-rule-change="false"
        :disabled="orgSubmitting" label-position="top" @submit.prevent="handleOrgSubmit">
        <el-form-item :label="$t('common.name')" prop="name" :error="orgNameError">
          <el-input v-model="orgForm.name" :readonly="!!saveOutcome" :placeholder="$t('organization.pleaseEnterOrgName')" @input="orgNameFeedback = ''" />
        </el-form-item>
        <el-form-item :label="$t('common.description')">
          <el-input v-model="orgForm.description" :readonly="!!saveOutcome" type="textarea" :rows="3" :placeholder="$t('organization.pleaseEnterDescription')" />
        </el-form-item>
        <el-form-item v-if="isBuiltinAdmin && originalApps !== null" :label="$t('organization.businessApps')" data-testid="business-apps">
          <el-input v-model="appsText" :readonly="!!saveOutcome" type="textarea" :autosize="{ minRows: 3, maxRows: 8 }"
            :placeholder="$t('organization.businessAppsPlaceholder')" />
          <div class="apps-hint">{{ $t('organization.businessAppsHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="orgSubmitting" @click="closeOrgDialog()">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="orgSubmitting" :disabled="saveBlocked" @click="handleOrgSubmit">{{ $t('common.confirm') }}</el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { useActionFeedback } from '@/composables/useActionFeedback'
import ActionMark from '@/components/common/ActionMark.vue'
import { vFitTable } from '@/directives/fitTable'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useUnsavedForm } from '@/composables/useUnsavedForm'
import { isSaveUnconfirmed, readIssue } from '@/utils/taskRead'
import { useInventoryText } from '@/i18n/review-inventory'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { ref, reactive, computed, onMounted, onBeforeUnmount } from 'vue'
import { clearFeedback, feedback } from '@/utils/feedback'
import { Plus } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { revalidateErrors } from '@/utils/validators'
import { focusFirstInvalidField } from '@/utils/formFocus'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import { showSaveError, AdminPrompt, useAdminAccess } from './saveFeedback'
import ListDescription from './ListDescription.vue'

const actions = useActionFeedback()
const { t, locale } = useI18n()

const label = useInventoryText()
const orgPage = ref(1)
const orgTotal = ref(0)
const keyword = ref('')
const appliedKeyword = ref('')
const orgFailed = ref(false)
const orgExpired = ref(false)
const english = computed(() => locale.value.startsWith('en'))
const orgNameFeedback = ref('')
const editConflict = ref('')
const orgConflict = computed(() => !!editConflict.value)
const conflictText = computed(() => {
  if (!orgConflict.value) return ''
  if (editConflict.value === 'missing') return english.value
    ? 'This organization no longer exists. Your edits are still here. Copy any changes you need before closing.'
    : '组织已不存在，当前输入已保留。关闭前请复制需要的修改。'
  return t('organization.conflicts.' + editConflict.value) + ' ' + t('organization.conflicts.draft')
})
let listRequest = 0
const orgLoading = ref(false)
const blockedChange = ref(null)
const dependencyWarning = computed(() => {
  if (!blockedChange.value) return ''
  const { id, name, references, conflict } = blockedChange.value
  if (conflict) return [name, id, t('organization.conflicts.' + conflict)].join(' · ')
  const parts = [name, referenceSummary(id, references, true)]
  if (references.pending > 0) parts.push(english.value
    ? 'Wait for verification. If the delay continues, ask an administrator to reconcile the pending writes.'
    : '请等待写入结果确认。如长时间未完成，请联系管理员核对。')
  if (Object.keys(referenceLabels(references)).some(key => key !== 'pending' && references[key] > 0)) {
    parts.push(english.value ? 'Please remove or transfer existing references before deletion.' : '删除前请先解除或转移现有引用。')
  }
  return parts.join(' · ')
})
const pendingRows = reactive(new Set())
const rowBusy = row => pendingRows.has(row.id) || orgLoading.value || orgFailed.value || orgSubmitting.value
let disposed = false
onBeforeUnmount(() => { disposed = true; listRequest++ })

function searchOrgs() {
  if (!access.active()) return
  blockedChange.value = null
  appliedKeyword.value = keyword.value.trim()
  orgPage.value = 1
  loadOrgList()
}
const orgList = ref([])
const orgDialogVisible = ref(false)
const orgSubmitting = ref(false)
const orgFormRef = ref()
revalidateErrors(locale, orgFormRef)
const orgForm = reactive({ id: '', name: '', description: '', revision: '' })
const originalOrgName = ref(null)
const saveOutcome = ref('')
const saveBlocked = computed(() => orgConflict.value || !!saveOutcome.value || orgSubmitting.value ||
  orgFailed.value || orgLoading.value || pendingRows.has(orgForm.id))
const userStore = useUserStore()
// 组织列表还供其他页面选用，能读取列表不代表有权打开组织管理。
const access = useAdminAccess(userStore, '/organization', clearOrgAccess)
const orgDenied = computed(() => access.denied.value && !orgExpired.value)
const isBuiltinAdmin = computed(() => ['admin', 'superadmin'].includes(userStore.role))
const ownership = ref(null)
const ownershipMetrics = ['businessApps', 'addresses', 'assigned', 'conflicting', 'incomplete']
const appsText = ref('')
const originalApps = ref(null)
const { dirty, markClean, captureForm, confirmLeave, leavePending } = useUnsavedForm({
  snapshot: () => ({ ...orgForm, apps: appsText.value }),
  enabled: () => orgDialogVisible.value,
  blocked: () => orgSubmitting.value,
  askDiscard: content => access.confirm(content)
})
function orgNameIssue(raw) {
  // 只改说明或业务应用时，保留存量组织原名，包括历史空格和标点。
  if (orgForm.id && typeof raw === 'string' && raw === originalOrgName.value) return ''
  const name = (raw || '').normalize('NFKC').trim()
  const invalid = name.match(/[^\p{L}\p{Nd} _./@()-]/u)
  if (!name) return t('organization.pleaseEnterOrgName')
  if (Array.from(name).length > 64) return english.value ? 'Use at most 64 characters.' : '组织名称不能超过 64 个字符。'
  if (invalid) return english.value ? `Remove the unsupported character “${invalid[0]}”.` : `请移除不支持的字符“${invalid[0]}”。`
  return ''
}
// Store the cause so language changes never discard a server-side conflict.
const orgNameError = computed(() => {
  if (orgNameFeedback.value === 'duplicate') return t('organization.conflicts.duplicate')
  return orgNameFeedback.value === 'invalid' ? orgNameIssue(orgForm.name) : ''
})
const orgRules = computed(() => ({
  name: [{ required: true, validator: (_rule, name, done) => {
    const issue = orgNameError.value || orgNameIssue(name)
    done(issue ? new Error(issue) : undefined)
  }, trigger: 'blur' }]
}))

onMounted(loadOrgList)
usePageRefresh(loadOrgList)

// 外层拒绝优先。旧接口直接返回结果，包装接口须明确给出内层业务码。
function orgResult(res) {
  if (res?.code !== 0) return res ?? {}
  return res.data === undefined ? res : (res.data ?? {})
}

async function orgWriteResult(pending) {
  try {
    const result = orgResult(await pending)
    if (!Number.isInteger(result.code)) throw new Error('Missing organization response code')
    return result
  } catch (error) {
    if ((error?.response?.status ?? error?.code) !== 409) throw error
    const data = orgResult(error.response?.data ?? error)
    return { code: 409, reason: data.reason, msg: data.msg }
  }
}

// 只使用约定的原因码。旧版保存接口用固定文案区分重名与版本冲突。
function conflictReason(data, editing = false) {
  switch (data.reason) {
    case 'ORG_PENDING_WRITES': return 'pending'
    case 'ORG_IN_USE': return 'inUse'
    case 'ORG_REVISION_CONFLICT': return 'revision'
    case 'ORG_NAME_CONFLICT': return 'duplicate'
    case undefined:
      if (editing) return data.msg === '该组织名称已存在，请使用其他名称' ? 'duplicate' : 'revision'
  }
  return 'unknown'
}

function clearOrgAccess() {
  listRequest++
  orgFailed.value = true
  orgLoading.value = false
  orgSubmitting.value = false
  blockedChange.value = null
  pendingRows.clear()
  actions.clear()
  orgList.value = []
  orgTotal.value = 0
  orgPage.value = 1
  keyword.value = ''
  appliedKeyword.value = ''
  ownership.value = null
  orgDialogVisible.value = false
  Object.assign(orgForm, { id: '', name: '', description: '', revision: '' })
  appsText.value = ''
  originalApps.value = null
  originalOrgName.value = null
  saveOutcome.value = ''
  orgNameFeedback.value = ''
  editConflict.value = ''
  markClean()
}

async function loadOrgList() {
  ownership.value = null
  // 回读使预检计数失效，不能清除刚收到的写入拒绝原因。
  if (!blockedChange.value?.conflict) blockedChange.value = null
  if (disposed || !access.resume()) return
  const seq = ++listRequest
  orgLoading.value = true
  orgFailed.value = false
  orgExpired.value = false
  try {
    const res = await request.post('/organization/list', { page: orgPage.value, pageSize: 100, keyword: appliedKeyword.value }, { silentError: true })
    if (seq !== listRequest || !access.active()) return
    const data = orgResult(res)
    if (data.code !== 0) throw data
    if (!Number.isSafeInteger(data.total) || data.total < 0 || !Array.isArray(data.list)) {
      throw new Error('organization list unavailable')
    }
    orgTotal.value = data.total
    orgList.value = data.list || []
    const lastPage = Math.max(1, Math.ceil(data.total / 100))
    if (!orgList.value.length && orgPage.value > lastPage) {
      orgPage.value = lastPage
      return loadOrgList()
    }
    // 列表读取不能证明一次中断的写入已成功，也不能解除冲突。
    if (orgDialogVisible.value && saveOutcome.value === 'saved') {
      orgDialogVisible.value = false
      saveOutcome.value = ''
    }
  } catch (error) {
    if (seq !== listRequest || !access.active()) return
    orgFailed.value = true
    const issue = readIssue(error)
    orgExpired.value = issue === 'expired'
    if (issue === 'denied' || orgExpired.value) return access.revoke()
    orgTotal.value = 0
    orgList.value = []
  } finally {
    if (seq === listRequest) orgLoading.value = false
  }
}

async function checkOwnership(row) {
  if (!access.active() || !isBuiltinAdmin.value || rowBusy(row) || !orgList.value.includes(row)) return
  // 每次打开对应独立状态。关闭或切换行后，旧请求不能覆盖新组织的结果。
  const current = reactive({ id: row.id, name: row.name, summary: null, failed: false })
  ownership.value = current
  try {
    const res = await request.post('/organization/ownership', { id: current.id }, { silentError: true })
    if (!access.active() || ownership.value !== current) return
    const data = orgResult(res)
    if (data.code !== 0) throw data
    if (data.id !== current.id ||
        !ownershipMetrics.every(key => Number.isSafeInteger(data[key]) && data[key] >= 0) ||
        data.assigned + data.conflicting + data.incomplete !== data.addresses) {
      current.failed = true
      return
    }
    current.summary = data
  } catch (error) {
    if (!access.active() || ownership.value !== current) return
    const issue = readIssue(error)
    if (issue === 'expired') {
      ownership.value = null
      return
    }
    current.denied = issue === 'denied'
    current.failed = true
  }
}

async function closeOrgDialog(done) {
  const current = access.capture()
  if (!current() || leavePending.value || !await confirmLeave() || !current() || orgSubmitting.value) return
  if (done) done()
  else orgDialogVisible.value = false
}

async function showOrgDialog(row = null) {
  const current = access.capture()
  if (!current() || leavePending.value || (orgDialogVisible.value && !await confirmLeave())) return
  if (!current() || orgSubmitting.value || orgFailed.value || orgLoading.value) return
  orgNameFeedback.value = ''
  editConflict.value = ''
  blockedChange.value = null
  originalOrgName.value = row?.name ?? null
  saveOutcome.value = ''
  orgFormRef.value?.clearValidate()
  originalApps.value = row ? row.businessApps?.join('\n') ?? null : ''
  appsText.value = originalApps.value ?? ''
  if (row) {
    Object.assign(orgForm, { id: row.id, name: row.name, description: row.description || '', revision: row.revision || 'initial' })
  } else {
    Object.assign(orgForm, { id: '', name: '', description: '', revision: '' })
  }
  orgDialogVisible.value = true
  markClean()
}

async function handleOrgSubmit() {
  const current = access.capture()
  const operation = 'organization-save'
  if (!current() || !orgDialogVisible.value || saveBlocked.value || leavePending.value) return
  orgNameFeedback.value = orgNameIssue(orgForm.name) ? 'invalid' : ''
  if (orgNameError.value) return focusFirstInvalidField(orgFormRef.value)
  const before = captureForm()
  if (!await orgFormRef.value.validate().catch(() => false)) {
    if (current() && before.unchanged() && orgDialogVisible.value) await focusFirstInvalidField(orgFormRef.value)
    return
  }
  if (!current() || !before.unchanged() || !orgDialogVisible.value || leavePending.value || saveBlocked.value) return
  const payload = { ...orgForm }
  if (isBuiltinAdmin.value && originalApps.value !== null && appsText.value !== originalApps.value) {
    const apps = appsText.value.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
    if (apps.length > 100 || apps.some(name => Array.from(name).length > 64)) {
      feedback.error(t('organization.businessAppsHint'), operation)
      return
    }
    payload.businessApps = apps
  }
  orgSubmitting.value = true
  try {
    const data = await orgWriteResult(request.post('/organization/save', payload, { silentError: true }))
    if (!current()) return
    if (data.code === 0) {
      markClean()
      saveOutcome.value = 'saved'
      feedback.success(orgForm.id ? t('common.updateSuccess') : t('common.createSuccess'), operation)
      await loadOrgList()
    } else if (data.code === 409 || data.code === 404) {
      const conflict = data.code === 404 ? 'missing' : conflictReason(data, true)
      if (conflict === 'duplicate') {
        orgNameFeedback.value = 'duplicate'
        return
      }
      editConflict.value = conflict
      await loadOrgList()
    } else if (isSaveUnconfirmed(data)) {
      saveOutcome.value = 'unconfirmed'
      await loadOrgList()
    } else {
      showSaveError(t, data, { fallback: 'common.saveFailed', operation })
    }
  } catch (error) {
    if (!current() || readIssue(error) === 'expired') return
    if (!isSaveUnconfirmed(error)) return showSaveError(t, error, { operation })
    saveOutcome.value = 'unconfirmed'
    await loadOrgList()
  } finally {
    if (current()) {
      orgSubmitting.value = false
      if (orgNameFeedback.value === 'duplicate' && orgDialogVisible.value) await focusFirstInvalidField(orgFormRef.value)
    }
  }
}

function referenceLabels(refs) {
  const labels = english.value
    ? { assets: 'Assets', tasks: 'Tasks', schedules: 'Schedules', history: 'History', tokens: 'Tokens', businessApps: 'Business apps' }
    : { assets: '资产', tasks: '任务', schedules: '定时计划', history: '历史记录', tokens: '授权', businessApps: '业务应用' }
  // 旧版会省略新增计数。只要出现就必须同时核验。
  if (refs && Object.hasOwn(refs, 'services')) labels.services = english.value ? 'MCP services' : 'MCP 服务'
  if (refs && Object.hasOwn(refs, 'pending')) labels.pending = english.value ? 'Pending writes' : '待核对的写入'
  return labels
}

function referenceSummary(id, refs, onlyBlocking = false) {
  const counts = Object.entries(referenceLabels(refs))
    .filter(([key]) => !onlyBlocking || refs[key] > 0)
    .map(([key, label]) => label + ' ' + refs[key])
  return [(english.value ? 'Organization ID ' : '组织编号 ') + id, ...counts].join(' · ')
}

async function handleDeleteOrg(row) {
  if (!row || rowBusy(row)) return
  const { id, name, status } = row
  const revision = row.revision || 'initial'
  const listVersion = listRequest
  const current = access.capture()
  const warnChanged = () => feedback.warning(english.value
    ? 'Could not verify this version. Refresh and try again.' : '无法核对该组织的最新版本，请刷新后重试。')
  // 预检和确认必须对应同一份列表中的唯一记录，即便刷新复用了行对象。
  function verified() {
    if (!current() || !isBuiltinAdmin.value) return false
    if (listVersion === listRequest && orgList.value.includes(row) &&
        typeof id === 'string' && id.trim() && typeof name === 'string' && name.trim() &&
        row.id === id && row.name === name && row.status === status && (row.revision || 'initial') === revision &&
        orgList.value.filter(item => item?.id === id).length === 1) return true
    warnChanged()
    return false
  }
  if (!verified()) return
  pendingRows.add(id)
  blockedChange.value = null
  try {
    const result = await orgWriteResult(request.post('/organization/ownership', { id, referencesOnly: true }, { silentError: true }))
    if (!verified()) return
    if (result.code === 409 && result.reason === 'ORG_PENDING_WRITES') {
      blockedChange.value = { id, name, conflict: 'pending' }
      return
    }
    if (result.code !== 0) throw result
    const refs = result.references
    const keys = Object.keys(referenceLabels(refs))
    if (result.id !== id || result.name !== name || result.revision !== revision ||
        !keys.every(key => Number.isSafeInteger(refs?.[key]) && refs[key] >= 0)) {
      warnChanged()
      return
    }
    if (keys.some(key => refs[key] > 0)) {
      blockedChange.value = { id, name, references: refs }
      return
    }
    const confirmed = await access.confirm(() => ({
      title: english.value ? `Delete “${name}”?` : `确认删除“${name}”？`,
      message: referenceSummary(id, refs),
      type: 'danger'
    }))
    if (!confirmed) return
  } catch (error) {
    if (!current() || readIssue(error) === 'expired') return
    feedback.error(readIssue(error) === 'denied' ? t('error.forbidden') : t('common.loadFailed'))
    return
  } finally {
    if (current()) pendingRows.delete(id)
  }
  if (verified()) await mutateRow(row, '/organization/delete', { confirmName: name }, 'common.deleteSuccess')
}

function handleOrgStatusChange(row, status) {
  return mutateRow(row, '/organization/updateStatus', { status }, 'common.statusUpdateSuccess')
}

async function mutateRow(row, path, payload, success) {
  if (!access.active() || rowBusy(row) || !orgList.value.includes(row)) return
  const { id, name, revision } = row
  if (ownership.value?.id === id) ownership.value = null
  blockedChange.value = null
  pendingRows.add(id)
  const current = access.capture()
  const operation = (payload.status ? 'organization-status-' : 'organization-delete-') + id
  let reload = true
  let saved = false
  actions.reset(id)
  try {
    const data = await orgWriteResult(request.post(path, {
      id, revision: revision || 'initial', ...payload
    }, { silentError: true }))
    if (!current()) return
    // 明确拒绝写入时不追加列表请求，保留已有读取结果。会话过期由拦截器提示。
    if (data.code === 401 || data.code === 403) throw data
    if (data.code === 0) {
      if (payload.status) saved = true
      else feedback.success(t(success), operation)
    } else if (data.code === 409) {
      clearFeedback(operation)
      blockedChange.value = { id, name, conflict: conflictReason(data) }
    } else showSaveError(t, data, { fallback: 'common.operationFailed', operation })
  } catch (error) {
    if (!current()) return
    const issue = readIssue(error)
    if (issue === 'expired' || issue === 'denied') {
      reload = false
      if (issue === 'denied') showSaveError(t, error, { operation })
    } else feedback.warning(t('accountFeedback.checkWrite'), operation)
  } finally {
    if (reload && current()) await loadOrgList()
    if (saved && current() && !orgFailed.value && !orgLoading.value) {
      const latest = orgList.value.find(item => item.id === id)
      if (latest?.status === payload.status) {
        clearFeedback(operation)
        actions.done(id, t('feedback.scopeSaved', { name }))
      } else if (latest) feedback.warning(t('feedback.statusChanged'), operation)
    }
    if (current()) pendingRows.delete(id)
  }
}
</script>

<style scoped lang="scss">
@use './lists' as lists;
@include lists.management;

// Keep the date and time clear of the fixed actions in the desktop table.
.management-card :deep(.el-table .row-actions .cell) { column-gap: 8px; }
.org-title { display: block; color: var(--ui-text); font-weight: 550; word-break: normal; overflow-wrap: anywhere; }
.org-delete-note { color: var(--ui-muted); margin: 0 0 12px; font-size: 13px; }
.ownership-heading {
  display: grid;
  gap: 4px;
  margin-bottom: 16px;
  overflow-wrap: anywhere;
}
.ownership-note {
  margin: 12px 0 0;
  color: var(--el-text-color-regular);
  font-size: 13px;
  line-height: 1.6;
}
.org-id {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  user-select: all;
}
.apps-hint {
  margin-top: 6px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}
</style>
