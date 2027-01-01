<template>
  <section class="mcp-page" v-loading="loading">
    <PageHeading :title="globalText('navigation.mcpManagement')" :description="t('intro')">
      <template v-if="state && !loading">
        <el-tag :type="config.enabled ? 'success' : 'info'" round>{{ t(state.provider ? config.enabled ? 'on' : 'off' : 'previewOnly') }}</el-tag>
        <el-button :icon="Clock" @click="audit = true">{{ t('audit') }}</el-button>
        <el-button v-if="canConfigure" :icon="Setting" @click="settings = true">{{ t('config') }}</el-button>
      </template>
    </PageHeading>
    <el-alert v-if="error" class="mcp-read-error" type="error" :closable="false" :title="t(error)" show-icon>
      <el-button class="mcp-retry" type="primary" link :disabled="busy" @click="refresh">{{ t('retry') }}</el-button>
    </el-alert>
    <template v-else-if="state">
      <el-card shadow="never" class="access-card">
        <div class="line">
          <h2>{{ t('connection') }}</h2>
          <el-button type="primary" link :icon="Reading" @click="guide = true">{{ t('guide') }}</el-button>
        </div>
        <div class="endpoint">
          <div>
            <el-tag v-if="endpoint" type="primary" size="small">POST</el-tag>
            <code v-if="endpoint">{{ endpoint }}</code>
            <span v-else>{{ t(state.provider ? 'missingEndpoint' : 'previewOnly') }}</span>
          </div>
          <el-button type="primary" :icon="clipboard.has('url') ? Check : CopyDocument" :disabled="!canCopy"
            @click="copyURL">{{ t(clipboard.has('url') ? 'copied' : 'copy') }}</el-button>
        </div>
        <dl class="connection-meta">
          <div><dt>{{ t('transport') }}</dt><dd>Streamable HTTP</dd></div>
          <div><dt>{{ t('authMode') }}</dt><dd><code>X-API-Key</code></dd></div>
          <div v-if="state.provider">
            <dt>{{ t('credential') }}</dt>
            <dd><RouterLink class="profile-link" :to="{ path: '/profile', query: { tab: 'token', kind: 'mcp' } }">
              {{ t('profile') }}<el-icon><TopRight /></el-icon>
            </RouterLink></dd>
          </div>
        </dl>
        <el-alert v-if="state.provider && !endpoint" :title="t('noURL')" type="warning" :closable="false" show-icon />
      </el-card>

      <el-card shadow="never" class="capability-card">
        <div class="line">
          <div><h2>{{ t('capabilities') }}</h2><p>{{ t('expand') }}</p></div>
          <div class="catalog-search">
            <span class="subtle" role="status">{{ t('count', { count: state.available.length, total: state.tools.length }) }}</span>
            <el-input v-if="state.tools.length > 9" v-model="toolQuery" :prefix-icon="Search" clearable
              :aria-label="t('toolSearch')" :placeholder="t('toolSearch')" />
          </div>
        </div>
        <div v-if="visibleGroups.length" class="cap-grid table-head" aria-hidden="true">
          <span v-for="key in ['capability', 'contents', 'quantity', 'condition']" :key="key">{{ t(key) }}</span>
        </div>
        <div v-else class="empty-catalog" role="status">
          {{ t('noMatches') }} <el-button link type="primary" @mousedown.prevent @click="toolQuery = ''">{{ t('clearSearch') }}</el-button>
        </div>
        <details v-for="group in visibleGroups" :key="group.id" class="capability" :open="!!toolQuery.trim()">
          <summary class="cap-grid">
            <strong>
              <span class="symbol"><component :is="icons[group.id] || Layers" :size="17" aria-hidden="true" /></span>
              {{ te(group.id) ? t(group.id) : t('other') }}
            </strong>
            <span class="description">{{ te(group.id + 'Hint') ? t(group.id + 'Hint') : group.id }}</span>
            <span>{{ t('items', { count: group.tools.length }) }}</span>
            <el-tag :type="tones[toolStatus(state, group)] || 'info'" size="small">{{ t(toolStatus(state, group)) }}</el-tag>
            <el-icon class="arrow"><ArrowRight /></el-icon>
          </summary>
          <div class="expanded">
            <p v-if="group.platform" class="platform-notice">{{ t('platformNotice') }}</p>
            <p v-if="group.personal" class="jobs-notice">{{ t(group.id + 'Notice') }}</p>
            <div v-for="tool in group.tools" :key="tool">
              <code>{{ tool }}</code>
              <span>{{ te(tool) ? t(tool) : tool }}
                <small v-if="te(tool + 'Hint')" class="job-hint">{{ t(tool + 'Hint') }}</small>
              </span>
              <small>{{ t(toolStatus(state, { tools: [tool] })) }}</small>
            </div>
          </div>
        </details>
        <p class="network"><el-icon><InfoFilled /></el-icon>{{ networkHint }}</p>
      </el-card>

      <AppDrawer v-model="guide" :title="t('guideTitle')" size="550px" read-only destroy-on-close>
        <section class="guide">
          <div class="guide-params">
            <p>{{ t('endpoint') }} <code>{{ endpoint || t('missingEndpoint') }}</code></p>
            <p>{{ t('transport') }} <code>Streamable HTTP · POST</code></p>
            <p>{{ t('authMode') }} <code>X-API-Key: {{ t('guideKey') }}</code></p>
          </div>
          <h3>{{ t('guideTools') }}</h3><p>{{ t('guideToolsHint') }}</p>
          <template v-if="state.tools.length > 9"><h3>{{ t('guideScope') }}</h3><p>{{ t('guideScopeHint') }}</p></template>
          <template v-if="surfaceTools.length">
            <h3>{{ t('surface') }}</h3>
            <ul>
              <li v-for="name in surfaceTools" :key="name">{{ t(name) }} <code>{{ name }}</code></li>
            </ul>
            <p>{{ t('surfaceGuide') }}</p>
          </template>
          <template v-if="showJobs"><h3>{{ t('jobs') }}</h3><p>{{ t('jobsGuide') }}</p></template>
          <template v-if="showRecon"><h3>{{ t('recon') }}</h3><p>{{ t('reconGuide') }}</p></template>
          <h3>{{ t('guideImport') }}</h3><p>{{ t('guideImportHint') }}</p><p>{{ networkHint }}</p>
          <h3>{{ t('keep') }}</h3><p>{{ t('keepHint') }}</p>
        </section>
        <template #footer>
          <el-button @click="guide = false">{{ t('close') }}</el-button>
          <el-button type="primary" :icon="clipboard.has('guide') ? Check : CopyDocument" :disabled="!canCopy"
            @click="copyGuide">{{ t(clipboard.has('guide') ? 'copied' : 'copyGuide') }}</el-button>
        </template>
      </AppDrawer>

      <AppDrawer v-if="canConfigure" v-model="settings" :title="t('config')" size="580px" destroy-on-close
        has-discard-guard :locked="saving" :before-close="closeSettings">
        <div class="line service-control">
          <div><h2>{{ t('service') }}</h2><p>{{ t('serviceHint') }}</p></div>
          <el-switch v-model="draft.enabled" :aria-label="t('service')" :disabled="busy" />
        </div>
        <h3>{{ t('policy') }}</h3><p>{{ t('policyHint') }}</p>
        <p v-if="!state.detailTransport">{{ t('limitedHint') }}</p>
        <MCPToolPicker :groups="state.toolGroups" :allowed="state.tools" :model-value="draft.allowedTools"
          :disabled="busy" @update:model-value="setTools" />
        <el-alert v-if="!draft.allowedTools.length" type="warning" :title="t('toolEmpty')" :closable="false" />
        <template #footer>
          <el-button :disabled="busy" @click="closeSettings()">{{ t('cancel') }}</el-button>
          <el-button type="primary" :disabled="!dirty || busy" :loading="saving" @click="save">
            {{ hasFeedbackError('mcp-policy') ? globalText('feedback.saveAgain') : t('save') }}
          </el-button>
        </template>
      </AppDrawer>
      <AppDrawer v-model="audit" :title="t('audit')" size="1040px" read-only destroy-on-close @closed="resume = null">
        <div class="records">
          <MCPRecords v-if="audit" ref="panel" :tools="state.tools" :resume="resume" :refresh-key="version" :refreshing="loading" />
        </div>
        <template #footer><el-button @click="audit = false">{{ t('close') }}</el-button></template>
      </AppDrawer>
    </template>
  </section>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { ArrowRight, Check, Clock, CopyDocument, InfoFilled, Reading, Search, Setting, TopRight } from '@element-plus/icons-vue'
import { Activity, BarChart3, BookOpen, CalendarClock, ClipboardCheck, ClipboardList, FileBarChart, History, Layers, Network, Radar, ScanSearch, Server, ShieldCheck } from 'lucide-vue-next'
import AppDrawer from '@/components/common/AppDrawer.vue'
import PageHeading from '@/components/common/PageHeading.vue'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import { clearFeedback, feedback, hasFeedbackError } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import request from '@/api/request'
import MCPToolPicker from './mcp/MCPToolPicker.vue'
import MCPRecords from './mcp/MCPRecords.vue'
import messages from './mcp/messages'
import { readFailureKey } from './mcp/managementRead'
import { networkMessage, providerData, selection, toolStatus } from './mcp/provider'
import { filterGroups, hasJobTools, hasPlatformTools, hasReconTools, hasSurfaceTools } from './mcp/catalog'

const { t, te } = useI18n({ useScope: 'local', messages })
const { t: globalText } = useI18n({ useScope: 'global' })
const user = useUserStore()
const icons = {
  projects: Network, tasks: ClipboardList, statistics: BarChart3, inventory: Layers, surface: ScanSearch,
  ledger: BookOpen, changes: History, operations: CalendarClock, certificates: ShieldCheck,
  remediation: ClipboardCheck, reporting: FileBarChart, platform: Server, jobs: Activity, recon: Radar
}
const tones = { available: 'success', partial: 'warning', limited: 'warning' }
const clipboard = useCopyFeedback({ manualCopy: () => t('copyError') })
const state = shallowRef(null)
const toolQuery = ref('')
const surfaceTools = computed(() => state.value?.toolGroups.find(group => group.id === 'surface')
  ?.tools.filter(tool => state.value.available.includes(tool)) ?? [])
const showJobs = computed(() => hasJobTools(state.value?.available))
const showRecon = computed(() => hasReconTools(state.value?.available))
const visibleGroups = computed(() => filterGroups(state.value?.toolGroups ?? [], toolQuery.value, key => te(key) ? t(key) : key))
const config = computed(() => state.value?.config)
const endpoint = computed(() => state.value?.publicEndpoint || '')
const networkHint = computed(() => state.value ? t(networkMessage(state.value)) : '')
const canConfigure = computed(() => !!state.value?.canConfigure)
const canCopy = computed(() => !!endpoint.value && state.value.available.length > 0 && !loading.value)
const guide = ref(false)
const settings = ref(false)
const audit = ref(false)
const draft = ref(null)
const loading = ref(false)
const saving = ref(false)
const waitingForPanel = ref(false)
const error = ref('')
const version = ref(0)
const panel = ref(null)
const resume = shallowRef(null)
const busy = computed(() => loading.value || saving.value || waitingForPanel.value)
const dirty = computed(() => !!config.value && (config.value.enabled !== draft.value.enabled ||
  config.value.allowedTools.length !== draft.value.allowedTools.length ||
  config.value.allowedTools.some(name => !draft.value.allowedTools.includes(name))))
let generation = 0
let disposed = false

function resetDraft() {
  draft.value = { enabled: config.value.enabled, allowedTools: [...config.value.allowedTools] }
}
function setTools(values) {
  if (!canConfigure.value || busy.value || !draft.value) return
  draft.value.allowedTools = selection(state.value.tools.filter(tool => values.includes(tool)))
}
function accept(res) {
  state.value = providerData(res, import.meta.env.VITE_LOCAL_CONSOLE === '1')
  resetDraft()
  clipboard.reset()
  if (!canConfigure.value) settings.value = false
  version.value++
}
async function confirmDiscard() {
  if (saving.value) return false
  if (!dirty.value) return true
  const id = generation
  try {
    await ElMessageBox.confirm(t('unsaved'), { type: 'warning', confirmButtonText: t('discardOk'), cancelButtonText: t('cancel') })
    if (disposed || !config.value || id !== generation) return false
    resetDraft()
    return true
  } catch { return false }
}
onBeforeRouteLeave(confirmDiscard)
async function closeSettings(done) {
  if (!await confirmDiscard()) return
  if (done) done()
  else settings.value = false
}
function clearSettings(reason) {
  clipboard.reset()
  guide.value = settings.value = false
  state.value = draft.value = null
  error.value = readFailureKey(reason)
}
watch([() => user.token, () => user.loginRevision, () => user.loginSessionId, () => user.userId, () => user.role,
  () => user.canAccess('/settings-mcp')], () => {
  ++generation
  loading.value = saving.value = waitingForPanel.value = audit.value = false
  resume.value = null
  clearSettings({ code: user.canAccess('/settings-mcp') ? 401 : 403 })
}, { flush: 'sync' })
onBeforeUnmount(() => { disposed = true; ++generation })

async function refresh() {
  if (disposed || busy.value || !user.canAccess('/settings-mcp')) return
  if (dirty.value && !await confirmDiscard()) return
  if (disposed || busy.value || !user.canAccess('/settings-mcp')) return
  const id = ++generation
  loading.value = true
  error.value = ''
  try {
    const res = await request.post('/mcp/config/get', {})
    if (id !== generation) return
    accept(res)
  } catch (reason) {
    if (id !== generation) return
    if ([401, 403].includes(Number(reason?.response?.status ?? reason?.code))) {
      resume.value = null
      audit.value = false
    } else resume.value = panel.value?.appliedQuery() ?? resume.value
    clearSettings(reason)
    return
  } finally {
    if (id === generation) loading.value = false
  }
  waitingForPanel.value = true
  try {
    await nextTick()
    if (id === generation) await panel.value?.whenLoaded()
  } finally {
    if (id === generation) waitingForPanel.value = false
  }
}
async function save() {
  if (disposed || busy.value || !dirty.value || !canConfigure.value) return
  const id = generation
  saving.value = true
  try {
    const input = { enabled: draft.value.enabled, allowedTools: [...draft.value.allowedTools], revision: config.value.revision }
    const summary = t(input.enabled ? 'saveEnabled' : 'saveDisabled', { count: input.allowedTools.length })
    const opening = input.enabled ? input.allowedTools.filter(name =>
      !config.value.enabled || !config.value.allowedTools.includes(name)) : []
    const notices = [
      hasSurfaceTools(opening) && t('surfaceNotice'),
      hasPlatformTools(opening) && t('platformNotice'),
      hasJobTools(opening) && t('jobsNotice'),
      hasReconTools(opening) && t('reconNotice')
    ].filter(Boolean)
    const ok = await ElMessageBox.confirm(notices.length ? summary + ' ' + notices.join(' ') : summary,
      t('saveTitle'), { type: 'warning', confirmButtonText: t('apply'), cancelButtonText: t('cancel') }).catch(() => false)
    if (!ok || id !== generation || !canConfigure.value) return
    clearFeedback('mcp-policy')
    const res = await request.post('/mcp/config/save', input, { silentError: true })
    if (id !== generation) return
    accept(res)
    settings.value = false
    feedback.banner(globalText('feedback.mcp'), 'mcp-policy')
  } catch (reason) {
    if (id === generation && !reason?.sessionExpiredHandled && reason?.code !== 401) {
      feedback.error((reason?.response?.status ?? reason?.code) === 409 ? t('conflict') : t('saveFailed'), 'mcp-policy')
    }
  } finally { if (id === generation) saving.value = false }
}
function copyURL() {
  if (canCopy.value) return clipboard.copy(endpoint.value, 'url')
}
function copyGuide() {
  if (!canCopy.value) return
  return clipboard.copy(['cscan MCP', endpoint.value, 'Streamable HTTP · POST', 'X-API-Key: ' + t('guideKey'),
    '', t('guideToolsHint'), ...(state.value.tools.length > 9 ? [t('guideScopeHint')] : []),
    ...(surfaceTools.value.length ? ['', t('surface'), ...surfaceTools.value.map(name => t(name) + ' ' + name),
      t('surfaceGuide'), ''] : []),
    ...(showJobs.value ? [t('jobsGuide')] : []), ...(showRecon.value ? [t('reconGuide')] : []),
    t('guideImportHint'), networkHint.value, t('keepHint')].join('\n'), 'guide')
}
usePageRefresh(refresh)
onMounted(refresh)
</script>

<style scoped lang="scss">
.mcp-page { min-height: 260px; color: var(--el-text-color-primary); container-type: inline-size; }
.line, .endpoint, .endpoint > div, .cap-grid strong, .profile-link, .network { display: flex; align-items: center; gap: 10px; }
.line, .endpoint { justify-content: space-between; flex-wrap: wrap; }
h2, h3 { margin: 0; font-size: 16px; font-weight: 600; }
h3 { margin: 20px 0 6px; font-size: 14px; }
p, .subtle, dt { color: var(--el-text-color-regular); font-size: 13px; line-height: 1.7; }
p { margin: 4px 0 0; }
code { overflow-wrap: anywhere; font-size: 13px; }
.access-card { margin-bottom: 16px; }
.access-card .el-alert { margin-top: 15px; }
.endpoint, .service-control, .guide-params { border: 1px solid var(--el-border-color-lighter); background: var(--el-fill-color-lighter); border-radius: var(--ui-radius, 10px); padding: 13px 16px; }
.endpoint { margin: 15px 0 18px; }
.endpoint > div { flex: 1; min-width: 0; }
.endpoint code { font-size: 15px; line-height: 1.6; user-select: all; }
.connection-meta { display: flex; gap: 15px; margin: 0; flex-wrap: wrap; }
.connection-meta > div { flex: 1 1 auto; display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.connection-meta > div + div { border-left: 1px solid var(--el-border-color-lighter); padding-left: 22px; }
dd { margin: 0; color: var(--el-text-color-primary); font-size: 14px; }
.profile-link { color: var(--ui-ink, var(--el-color-primary)); text-decoration: none; gap: 4px; }
.profile-link:hover { text-decoration: underline; }
.capability-card .line { margin-bottom: 17px; }
.catalog-search { display: flex; align-items: center; gap: 8px 14px; flex-wrap: wrap; min-width: 0; }
.catalog-search .el-input { width: min(100%, 252px); }
.empty-catalog { padding: 24px 0; text-align: center; font-size: 14px; }
.platform-notice, .jobs-notice { padding: 8px 0; color: var(--el-text-color-primary); }
.job-hint { display: block; margin-top: 3px; font-size: 12px; line-height: 1.55; overflow-wrap: anywhere; }
.cap-grid { display: grid; grid-template-columns: 1.18fr 2fr .54fr .9fr 16px; align-items: center; gap: 14px; padding: 0 12px; font-size: 13px; color: var(--el-text-color-regular); }
.table-head { min-height: 39px; background: var(--el-fill-color-light); font-size: 12px; border-radius: 7px; }
.capability { border-bottom: 1px solid var(--el-border-color-lighter); }
summary { min-height: 61px; list-style: none; cursor: pointer; }
summary::-webkit-details-marker { display: none; }
summary:hover, details[open] { background: var(--el-fill-color-lighter); }
summary strong { font-size: 14px; color: var(--el-text-color-primary); font-weight: 600; }
summary .el-tag { justify-self: start; }
.symbol { width: 34px; height: 34px; display: grid; place-items: center; color: var(--el-color-primary); background: var(--el-color-primary-light-9); border-radius: 9px; flex: none; }
details[open] .arrow { transform: rotate(90deg); }
.expanded { padding: 0 15px 10px 56px; }
.expanded > div { border-top: 1px dashed var(--el-border-color-light); display: grid; grid-template-columns: minmax(180px, 1fr) 2fr auto; gap: 13px; align-items: center; padding: 10px 0; font-size: 13px; color: var(--el-text-color-regular); }
.expanded code { color: var(--ui-ink, var(--el-color-primary)); }
small { font-size: 12px; }
.network { margin: 15px 0 0; align-items: flex-start; }
.network .el-icon { flex: none; margin-top: 4px; color: var(--el-color-warning); }
.records { container-type: inline-size; }
.guide { user-select: text; }
.guide-params p { margin: 3px 0; }
@container (max-width: 850px) {
  .connection-meta > div { display: block; }
  .connection-meta > div + div { padding-left: 14px; }
  .cap-grid { padding: 0 4px; gap: 8px; }
  .expanded { padding-left: 12px; }
}
@container (max-width: 680px) {
  .catalog-search, .catalog-search .el-input { width: 100%; }
  .table-head { display: none; }
  .endpoint { align-items: stretch; flex-direction: column; padding: 12px; }
  .endpoint > div { align-items: flex-start; flex-direction: column; }
  .endpoint code { font-size: 13px; max-width: 100%; }
  .connection-meta { display: grid; gap: 12px; }
  .connection-meta > div, .connection-meta > div + div { display: flex; justify-content: space-between; border-left: 0; padding: 0; gap: 5px; }
  summary.cap-grid { grid-template-columns: 1fr auto auto 16px; gap: 7px; padding: 13px 0; }
  .description { grid-column: 1 / -1; grid-row: 2; }
  .symbol { width: 28px; height: 28px; }
  .expanded > div { grid-template-columns: 1fr auto; gap: 4px; }
  .expanded span { grid-column: 1 / -1; grid-row: 2; }
}
@container (max-width: 390px) {
  summary.cap-grid { grid-template-columns: 1fr auto 16px; }
  summary.cap-grid > span:nth-child(3) { display: none; }
  .cap-grid strong { font-size: 13px; gap: 5px; }
}
</style>
