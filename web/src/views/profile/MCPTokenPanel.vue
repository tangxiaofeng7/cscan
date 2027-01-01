<template>
  <section class="mcp-tokens">
    <header>
      <div>
        <div class="heading">
          <h2>{{ g('apiTokens.mcp') }}</h2>
          <el-tag v-if="quota" type="info" size="small" round>{{ g('apiTokens.quota', { used: usedCount, limit: quota.limit }) }}</el-tag>
        </div>
        <p>{{ t('grantIntro') }}</p>
      </div>
      <el-button type="primary" :icon="Plus" :disabled="!canIssue" @click="editing = true">{{ t('newGrant') }}</el-button>
    </header>
    <el-alert v-if="failure" type="error" show-icon :closable="false" :title="t(failure)">
      <el-button type="primary" link @click="reload">{{ t('retry') }}</el-button>
    </el-alert>
    <template v-else>
      <el-alert v-if="notice" type="warning" show-icon :closable="false" :title="notice" />
      <el-alert v-else-if="quotaFull" type="warning" show-icon :closable="false" :title="g('apiTokens.quotaFull')" />
      <el-alert v-else-if="policy && !policy.grantableTools.length" type="warning" show-icon :closable="false"
        :title="t(!policy.provider ? 'preview' : policy.config.enabled ? 'grantUnavailable' : 'paused')" />
      <details v-if="jobReferences.length" class="job-references">
        <summary>{{ t('jobReferences') }}</summary>
        <p>{{ t('jobReferenceHint') }}</p>
        <div v-for="job in jobReferences" :key="job.label" class="job-reference">
          <span>{{ t(job.label) }}<small>{{ formatTime(job.at) }}</small></span>
          <code>{{ job.field }} <bdi>{{ job.id }}</bdi></code>
          <el-button type="primary" link :disabled="locked" @click="copyJob(job)">
            {{ jobClipboard.has(job.label) ? t('copied') : t('copyJobId') }}
          </el-button>
        </div>
      </details>
      <form class="filters" @submit.prevent="search">
        <el-input v-model="query" clearable :prefix-icon="Search" :placeholder="g('apiTokens.search')" :aria-label="g('apiTokens.search')"
          :disabled="locked" maxlength="80" @clear="search" />
        <el-button native-type="submit" :disabled="locked">{{ t('search') }}</el-button>
        <el-checkbox v-if="isSuper" :model-value="allOwners" :disabled="locked" @change="owners">{{ t('allOwners') }}</el-checkbox>
      </form>
      <p v-if="allOwners">{{ t('emergency') }}</p>
      <el-skeleton v-if="loading" :rows="3" animated />
      <el-empty v-else-if="!rows.length" :description="keyword ? g('apiTokens.noResults') : t('grantEmpty')" :image-size="90">
        <el-button v-if="keyword" @click="query = ''; search()">{{ g('apiTokens.clearFilters') }}</el-button>
      </el-empty>
      <article v-for="row in rows" :key="row.id" class="grant">
        <div class="grant-head">
          <div class="heading">
            <strong><bdi>{{ row.name }}</bdi></strong>
            <el-tag size="small" :type="tone(row)">{{ stateLabel(row) }}</el-tag>
            <el-tag v-if="row.legacy" size="small" type="info">{{ t('legacy') }}</el-tag>
            <template v-if="!row.unverified">
              <el-tag v-if="hasSurfaceTools(row.mcpTools)" size="small" type="warning">{{ t('surfaceGrantBadge') }}</el-tag>
              <el-tag v-if="row.platformSummary" size="small" type="warning">{{ t('platformBadge') }}</el-tag>
              <el-tag v-if="hasJobTools(row.mcpTools)" size="small">{{ t('jobs') }}</el-tag>
              <el-tag v-if="hasReconTools(row.mcpTools)" size="small">{{ t('recon') }}</el-tag>
            </template>
            <code>{{ credentialPreview(row.prefix) }}</code>
          </div>
          <el-button v-if="canToggle(row)" :disabled="locked || (row.status === 'disable' && quotaFull)"
            :type="row.status === 'enable' ? 'danger' : 'primary'" link @click="pending = row">
            {{ t(row.status === 'enable' ? 'disable' : 'enable') }}
          </el-button>
        </div>
        <p v-if="allOwners">{{ t('owner') }} · <bdi>{{ row.owner || row.userId }}</bdi></p>
        <p v-if="row.legacy">{{ t('legacyHint') }} · <code>/api/mcp{{ row.serviceId ? '/' + row.serviceId : '' }}</code>
          <span v-if="row.serviceId && !row.serviceActive"> · {{ t('legacyPaused') }}</span>
        </p>
        <dl>
          <div><dt>{{ g('grants.organizations') }}</dt><dd>
            <el-tag v-for="org in row.organizations" :key="org.id" size="small" :title="org.id"
              :type="org.status === 'enable' && !org.outsideService ? 'info' : 'danger'">
              <bdi>{{ org.name || org.id }}</bdi>{{ org.status === 'enable' && !org.outsideService ? '' : ' · ' + t('unavailable') }}
            </el-tag>
          </dd></div>
          <div><dt>{{ g('user.tokenExpireAt') }}</dt><dd>{{ row.expiresAt ? formatTime(row.expiresAt) : g('user.tokenPermanent') }}</dd></div>
          <div><dt>{{ g('user.tokenLastUsed') }}</dt><dd>{{ row.lastUsedAt ? formatTime(row.lastUsedAt) : g('apiTokens.never') }}
            <span v-if="row.lastUsedIp">{{ row.lastUsedIp }}</span>
          </dd></div>
        </dl>
        <details v-if="!row.unverified && row.mcpTools?.length">
          <summary>{{ t('grantTools') }} · {{ t('grantCount', { count: row.mcpTools.length }) }}</summary>
          <p>{{ t('limitHint') }}</p>
          <p v-if="hasSurfaceTools(row.mcpTools)">{{ t('surfaceNotice') }}</p>
          <p v-if="row.platformSummary">{{ t('platformNotice') }}</p>
          <p v-if="hasJobTools(row.mcpTools)">{{ t('jobsReview') }}</p>
          <p v-if="hasReconTools(row.mcpTools)">{{ t('reconReview') }}</p>
          <div v-for="tool in row.mcpTools" :key="tool" class="tool">
            <span>{{ te(tool) ? t(tool) : tool }}
              <el-tag v-if="platformTools.includes(tool)" size="small" type="warning">{{ t('platformScope') }}</el-tag>
              <el-tag v-else-if="personalTools.includes(tool)" size="small">{{ t('ownerScope') }}</el-tag>
            </span> <code>{{ tool }}</code>
          </div>
        </details>
        <p v-else>{{ t('noSnapshot') }}</p>
      </article>
      <el-pagination v-if="total > pageSize" :total="total" :current-page="page" :page-size="pageSize"
        :disabled="locked" :pager-count="5" layout="prev, pager, next" @current-change="loadPage" />
    </template>
    <MCPGrantDrawer v-if="editing" :policy="policy" :format-time="formatTime"
      @issued="reveal" @close="editing = false" @reload="retryGrant" />
    <el-dialog v-if="secret" :model-value="true" append-to-body destroy-on-close width="min(540px, 94vw)"
      :title="t('issued')" :close-on-click-modal="false" @update:model-value="forget">
      <el-alert type="warning" :closable="false" :title="t('secretHint')" show-icon />
      <CredentialSecret ref="secretField" :value="secret" :aria-label="g('apiTokens.mcp')" class="mcp-reveal">
        <el-button @click="copy">{{ clipboard.has('copy') ? t('copied') : g('common.copy') }}</el-button>
      </CredentialSecret>
      <template #footer><el-button type="primary" @click="forget">{{ g('apiTokens.saved') }}</el-button></template>
    </el-dialog>
    <el-dialog v-if="pending" :model-value="true" append-to-body width="min(460px, 94vw)"
      :title="t(disabling ? 'disable' : 'enable')" :show-close="!saving" :close-on-click-modal="false"
      :close-on-press-escape="!saving" @update:model-value="pending = null">
      <bdi>{{ pending.name }}</bdi>
      <p v-if="allOwners">{{ t('owner') }} · <bdi>{{ pending.owner || pending.userId }}</bdi></p>
      <p>{{ t(disabling ? 'confirmDisable' : 'confirmEnable') }}</p>
      <el-alert v-if="!disabling && hasSurfaceTools(pending.mcpTools)" type="warning" :closable="false"
        :title="t('surfaceNotice')" show-icon />
      <template #footer>
        <el-button :disabled="saving" @click="pending = null">{{ t('cancel') }}</el-button>
        <el-button :loading="saving" :type="disabling ? 'danger' : 'primary'" @click="changeStatus">{{ t(disabling ? 'disable' : 'enable') }}</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus, Search } from '@element-plus/icons-vue'
import CredentialSecret from '@/components/common/CredentialSecret.vue'
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import { quotaRejected, useCredentialQuota } from '@/composables/useCredentialQuota'
import { credentialPreview } from '@/utils/credentialDisplay'
import { personalJobReferences } from '@/utils/mcpJobReferences'
import { feedback } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import request from '@/api/request'
import { responseCode } from '../settings/saveFeedback'
import { managementData, readFailureKey } from '../settings/mcp/managementRead'
import { providerData } from '../settings/mcp/provider'
import messages from '../settings/mcp/messages'
import MCPGrantDrawer from './MCPGrantDrawer.vue'
import { hasJobTools, hasReconTools, hasSurfaceTools, personalTools, platformTools } from '../settings/mcp/catalog'
import { mcpGrants } from './mcpGrant'

defineProps({ formatTime: { type: Function, required: true } })
const { t, te } = useI18n({ useScope: 'local', messages })
const { t: g } = useI18n({ useScope: 'global' })
const user = useUserStore()
const isSuper = computed(() => user.role === 'superadmin')
const policy = shallowRef(null)
const rows = shallowRef([])
const pageSize = 10
const page = ref(1)
const total = ref(0)
const allOwners = ref(false)
const query = ref('')
const keyword = ref('')
const loading = ref(false)
const saving = ref(false)
const failure = ref('')
const notice = ref('')
const editing = ref(false)
const pending = shallowRef(null)
const disabling = computed(() => pending.value?.status === 'enable')
const secret = ref('')
const secretField = ref(null)
const locked = computed(() => !!(saving.value || editing.value || secret.value || pending.value))
const { expired, quota, quotaFull, usedCount, setQuota } = useCredentialQuota(rows, row => row.canEdit)
const canIssue = computed(() => !locked.value && !loading.value && !failure.value && !!quota.value && !quotaFull.value &&
  !!policy.value?.grantableTools.length)
const clipboard = useCopyFeedback({
  manualCopy: () => { secretField.value?.select(); return t('copyError') }
})
const jobClipboard = useCopyFeedback({ isCurrent: current })
const jobReferences = computed(() => allOwners.value || loading.value || !current()
  ? [] : personalJobReferences(user, policy.value?.grantableTools))
function copyJob(job) {
  if (!locked.value && current() && job.until > Date.now() && jobReferences.value.includes(job)) {
    jobClipboard.copy(job.id, job.label)
  }
}
let generation = 0
let disposed = false
function current() {
  return !disposed && user.canAccess('/settings-mcp') && user.isCurrentLogin?.() !== false
}
function forget() {
  secret.value = ''
  clipboard.reset()
}
function detach() {
  generation++
  disposed = true
  jobClipboard.reset()
  forget()
  editing.value = loading.value = saving.value = false
  pending.value = policy.value = null
  rows.value = []
  query.value = keyword.value = notice.value = ''
  failure.value = 'accessDenied'
}
watch([() => user.token, () => user.userId, () => user.loginSessionId, () => user.loginRevision, () => user.role,
  () => user.canAccess('/settings-mcp')], detach, { flush: 'sync' })
onBeforeUnmount(detach)
function copy() {
  if (current()) clipboard.copy(secret.value)
  else forget()
}
function stateLabel(row) {
  if (row.status === 'revoked') return g('user.tokenRevoked')
  if (row.unverified && row.status === 'enable') return t('replace')
  return expired(row) ? g('user.tokenExpired') : t(row.status === 'enable' ? 'on' : 'off')
}
function tone(row) {
  if (row.unverified && row.status === 'enable') return 'warning'
  return row.status === 'enable' && !expired(row) ? 'success' : 'info'
}
function canToggle(row) {
  if (expired(row)) return false
  if (row.status === 'enable') return row.canEdit || (isSuper.value && allOwners.value)
  return row.status === 'disable' && !row.unverified && row.canEdit && !!row.mcpTools?.length && (!row.serviceId || row.serviceActive)
}
function search() {
  if (locked.value) return
  keyword.value = query.value.trim()
  return loadPage(1)
}
function owners(value) {
  if (isSuper.value && !locked.value) {
    allOwners.value = value
    search()
  }
}
async function loadPage(number, policyNeeded = false) {
  if (!current()) return
  const id = ++generation
  page.value = number
  rows.value = []
  total.value = 0
  loading.value = true
  failure.value = ''
  const params = { kind: 'mcp', page: number, pageSize, keyword: keyword.value, allOwners: allOwners.value }
  try {
    const [res, config] = await Promise.all([
      request.post('/user/token/list', params, { silentError: true }),
      policyNeeded || !policy.value ? request.post('/mcp/config/get', {}, { silentError: true }) : null
    ])
    if (id !== generation || !current()) return
    if (config !== null || policyNeeded || !policy.value) policy.value = providerData(config)
    const data = mcpGrants(res, params, user.userId)
    if (!data.list.length && number > 1) return loadPage(Math.max(1, Math.ceil(data.total / pageSize)))
    rows.value = data.list
    total.value = data.total
    setQuota(data)
  } catch (reason) {
    if (id !== generation) return
    failure.value = readFailureKey(reason)
    policy.value = null
    if ([401, 403].includes(responseCode(reason))) forget()
  } finally {
    if (id === generation) loading.value = false
  }
}
function reload() {
  if (!locked.value) {
    notice.value = ''
    return loadPage(page.value, true)
  }
}
function reveal(value) {
  if (!current() || !editing.value) return
  editing.value = false
  secret.value = value
  notice.value = query.value = keyword.value = ''
  allOwners.value = false
  loadPage(1)
}
function retryGrant(message) {
  if (!current()) return
  editing.value = false
  notice.value = message
  loadPage(page.value, true)
}
async function changeStatus() {
  const row = pending.value
  if (!current() || saving.value || !row || !rows.value.includes(row) || !canToggle(row) || (!disabling.value && quotaFull.value)) return
  const id = generation
  saving.value = true
  notice.value = ''
  try {
    const params = { kind: 'mcp', id: row.id, status: disabling.value ? 'disable' : 'enable', revision: row.revision }
    managementData(await request.post('/user/token/setStatus', params, { silentError: true }))
    if (id === generation && current()) feedback.success(g('common.statusUpdateSuccess'))
  } catch (reason) {
    if (id === generation && current()) notice.value = quotaRejected(reason) ? g('apiTokens.quotaFull')
      : responseCode(reason) === 409 ? g('apiTokens.changed') : t('statusFailed')
  } finally {
    if (id === generation && current()) {
      pending.value = null
      saving.value = false
      await loadPage(page.value)
    }
  }
}
onMounted(reload)
defineExpose({ locked })
</script>

<style scoped>
.mcp-tokens { color: var(--ui-text); font-size: 14px; line-height: 1.55; overflow-wrap: anywhere; }
header, .grant-head, .filters, .heading, .tool { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
header, .grant-head, .tool { justify-content: space-between; }
header { margin-bottom: 16px; }
h2 { font-size: 17px; margin: 0; }
p, code, dt { color: var(--ui-muted); font-size: 13px; margin: 4px 0 0; }
.filters { margin: 14px 0; }
.filters .el-input { width: min(310px, 100%); }
.job-references { border: 1px solid var(--ui-border); border-radius: 8px; padding: 10px 14px; }
.job-reference { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 14px; padding: 10px 0; font-size: 13px; }
.job-reference + .job-reference { border-top: 1px solid var(--ui-border); }
.job-reference:last-child { padding-bottom: 2px; }
.job-reference span { flex: 1 1 150px; }
.job-reference small { display: block; color: var(--ui-muted); font-size: 12px; }
.job-reference code { flex: 2 1 370px; min-width: 0; margin: 0; }
.job-reference bdi { user-select: all; color: var(--ui-text); }
.grant { padding: 16px 0; border-top: 1px solid var(--ui-border); }
.heading { min-width: 0; }
.heading strong { font-size: 15px; }
dl { display: grid; grid-template-columns: 2fr 1fr 1fr; gap: 8px 18px; margin: 10px 0; }
dd { display: flex; flex-wrap: wrap; gap: 4px; margin: 4px 0 0; font-size: 13px; }
dd .el-tag { max-width: 100%; }
dd :deep(.el-tag__content) { overflow: hidden; text-overflow: ellipsis; }
summary { color: var(--ui-ink, var(--el-color-primary)); cursor: pointer; font-size: 13px; }
.tool { margin-top: 6px; font-size: 13px; }
.el-pagination { justify-content: flex-end; margin: 16px 0 0; }
.mcp-reveal { margin-top: 16px; }
@media (max-width: 700px) {
  .job-reference { display: grid; grid-template-columns: minmax(0, 1fr) auto; }
  .job-reference code { grid-area: 2 / 1 / 3 / -1; }
  .job-reference .el-button { min-height: 36px; }
  dl { grid-template-columns: 1fr 1fr; }
  dl > div:first-child { grid-column: 1 / -1; }
  .filters .el-input { flex: 1 1 140px; }
  .el-pagination { justify-content: center; overflow: auto; }
}
</style>
