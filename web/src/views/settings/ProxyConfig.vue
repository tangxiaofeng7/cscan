<template>
  <div class="proxy-page">
    <AdminPrompt :pending="access.prompt.value" />
    <PageHeading :title="t('navigation.proxyConfig')" :description="text('description')">
      <el-button v-if="tab === 'nodes'" type="primary" :disabled="busy" @click="edit()">
        <Plus :size="16" aria-hidden="true" />{{ text('add') }}
      </el-button>
      <el-button v-if="tab === 'nodes'" class="import-action" :disabled="busy" @click="importing = true">
        <ListPlus :size="16" aria-hidden="true" />{{ text('batchImport') }}
      </el-button>
      <el-button :disabled="busy" @click="history = true">{{ text('history') }}</el-button>
    </PageHeading>
    <el-alert v-if="access.denied.value" :title="t('error.forbidden')" type="error" show-icon :closable="false" />
    <ReadFailure v-else-if="failed" @retry="load" />
    <p v-else-if="!ready" role="status">{{ t('common.loading') }}</p>
    <template v-else>
      <el-tabs v-model="tab" class="proxy-tabs" :before-leave="() => !busy">
        <el-tab-pane v-for="key in sections" :key="key" :name="key" :label="text(key)" />
      </el-tabs>
      <ProxyRequestLogs v-if="tab === 'requests'" :access="access" />
      <template v-else>
        <ScanRouteCard :nodes="config.nodes" :filtered-nodes="filteredNodes" :selectable-ids="selectableIds"
          :enabled="config.scanRoute.enabled" :node-ids="config.scanRoute.nodeIds" :phases="config.scanRoute.phases"
          :disabled="busy" @switch="switchScan" @pick="changeScanNodes" @phases="changeScanPhases" />
        <el-card shadow="never" class="pool">
          <div class="pool-head">
            <div>
              <h2>{{ text('pool') }} <span>{{ config.nodes.length }}</span></h2>
              <p>{{ text('statusHint') }}</p>
              <p v-if="status.failed.value">{{ text('statusUnavailable') }}</p>
            </div>
            <el-button :loading="status.checking.value" :disabled="busy || !checkable.length" @click="checkNodes()">
              {{ text('checkAll') }}
            </el-button>
          </div>
          <div v-if="config.nodes.length" class="pool-toolbar">
            <el-input v-model="search" class="pool-search" clearable :disabled="busy" :aria-label="text('search')"
              :placeholder="text('searchHint')" autocomplete="off">
              <template #prefix><Search :size="16" aria-hidden="true" /></template>
            </el-input>
            <el-select v-model="protocol" class="node-filter" clearable :disabled="busy" :placeholder="text('protocol')"
              :aria-label="text('protocol')">
              <el-option v-for="p in protocols" :key="p" :label="p.toUpperCase()" :value="p" />
            </el-select>
            <el-select v-model="state" class="node-filter" clearable :disabled="busy" :placeholder="text('fEnabled')"
              :aria-label="text('fEnabled')">
              <el-option v-for="item in ['enabled', 'disabled', 'usable', 'unusable', 'unchecked']" :key="item"
                :label="item === 'enabled' || item === 'disabled' ? t('common.' + item) : text(item)" :value="item" />
            </el-select>
            <span v-if="keyword || protocol || state" role="status">{{ text('matches', { count: filteredNodes.length }) }}</span>
          </div>
          <div v-if="config.nodes.length" class="bulk">
            <el-checkbox :model-value="allSelected" :indeterminate="!!selection.length && !allSelected" :disabled="busy || !visibleNodes.length"
              @change="selectPage">{{ text('selectPage') }}</el-checkbox>
            <template v-if="selection.length">
              <span role="status">{{ text('selected', { count: selection.length }) }}</span>
              <el-button link :disabled="busy || !canEnable" type="primary" @click="batch('enable')">{{ text('enable') }}</el-button>
              <el-button link :disabled="busy || !canDisable" type="primary" @click="batch('disable')">{{ text('disable') }}</el-button>
              <el-button link :disabled="busy || protectedSelection" type="danger" @click="batch('removeSelected')">{{ text('removeSelected') }}</el-button>
              <span v-if="protectedSelection" role="status">{{ text('scanProtected') }}</span>
            </template>
            <el-button v-else link class="clear-all" :disabled="busy || config.scanRoute.enabled" type="danger"
              :title="config.scanRoute.enabled ? text('scanProtected') : ''" @click="batch('clearPool')">{{ text('clearPool') }}</el-button>
          </div>
          <el-empty v-if="!config.nodes.length" :description="text('empty')" :image-size="80" />
          <el-empty v-else-if="!filteredNodes.length" :description="text('noMatches')" :image-size="72">
            <el-button :disabled="busy" @click="resetFilters">{{ text('clearSearch') }}</el-button>
          </el-empty>
          <ul v-else class="node-list">
            <li v-for="node in visibleNodes" :key="node.id">
              <el-checkbox :model-value="selection.includes(node.id)" :aria-label="text('selectNode', { name: node.name })"
                :disabled="busy" @change="toggleSelection(node.id, $event)" />
              <div class="identity">
                <strong>{{ node.name }}</strong>
                <el-tag v-if="scanBound(node.id)" size="small" type="warning">{{ text('scanRoute') }}</el-tag>
                <p v-if="node.remark" class="remark">{{ node.remark }}</p>
              </div>
              <div class="address"><code>{{ nodeAddress(node) }}</code><p v-if="node.username">{{ node.username }}</p></div>
              <div class="state">
                <el-tag :type="node.enabled ? 'success' : 'info'" size="small">
                  {{ t(node.enabled ? 'common.enabled' : 'common.disabled') }}
                </el-tag>
                <span v-if="node.protocol === 'socks4'" class="hint">{{ text('recordOnly') }}</span>
                <ProxyNodeStatus v-else :status="status.statuses.value[node.id]" />
              </div>
              <div class="actions">
                <el-button link type="primary" :disabled="busy" @click="edit(node)">{{ t('common.edit') }}</el-button>
                <el-button link type="primary" class="remark-action" :disabled="busy" @click="edit(node, true)">
                  {{ text(node.remark ? 'editRemark' : 'addRemark') }}
                </el-button>
                <el-button link type="primary" :disabled="busy || node.protocol === 'socks4'" @click="checkNodes(node.id)">{{ text('check') }}</el-button>
                <el-button link type="danger" :disabled="busy || scanBound(node.id)"
                  :title="scanBound(node.id) ? text('scanProtected') : undefined"
                  @click="remove(node)">{{ t('common.delete') }}</el-button>
              </div>
              <form v-if="remarkOnly && draft?.id === node.id" class="remark-editor" @submit.prevent="submit">
                <el-input ref="remarkInputs" v-model="draft.remark" type="textarea" :rows="2" maxlength="256"
                  show-word-limit :aria-label="text('remarkFor', { name: node.name })" :placeholder="text('remark')"
                  :disabled="saving || leavePending" @keydown.esc.stop="closeEditor" />
                <div class="remark-buttons">
                  <el-button :disabled="saving || leavePending" @click="closeEditor">{{ t('common.cancel') }}</el-button>
                  <el-button type="primary" :loading="saving" :disabled="leavePending || draft.remark.trim() === node.remark"
                    @click="submit">{{ t('common.save') }}</el-button>
                </div>
              </form>
            </li>
          </ul>
          <el-pagination v-if="filteredNodes.length > 10" v-model:current-page="page" v-model:page-size="pageSize"
            class="pool-pagination" size="small" :page-sizes="[10, 20, 50]" :total="filteredNodes.length"
            :pager-count="5" :disabled="busy" layout="total, sizes, prev, pager, next" />
        </el-card>
      </template>
    </template>

    <ProxyImportDrawer v-if="importing" :access="access" :config="config" :accept="acceptImport"
      @close="importing = false" @conflict="reload" />
    <AppDrawer v-if="draft && !remarkOnly" :model-value="true" :title="text(existing ? 'edit' : 'add')"
      size="460px" :locked="saving || leavePending" :has-discard-guard="dirty" :before-close="closeEditor">
      <el-form :model="draft" :disabled="saving || leavePending" label-position="top" @submit.prevent="submit">
        <el-form-item :label="t('common.name')" required>
          <el-input v-model="draft.name" maxlength="64" />
        </el-form-item>
        <div class="protocol-port">
          <el-form-item :label="text('protocol')" required>
            <el-select v-model="draft.protocol" @change="p => { if (p === 'socks4') draft.enabled = false }">
              <el-option v-for="p in protocols" :key="p" :label="p.toUpperCase()" :value="p" />
            </el-select>
          </el-form-item>
          <el-form-item :label="text('port')" required>
            <el-input-number v-model="draft.port" :controls="false" :min="1" :max="65535" />
          </el-form-item>
        </div>
        <el-form-item :label="text('host')" required>
          <el-input v-model="draft.host" maxlength="253" placeholder="proxy.example.com" />
        </el-form-item>
        <el-form-item :label="text('username')">
          <el-input v-model="draft.username" maxlength="128" autocomplete="off" />
        </el-form-item>
        <el-form-item :label="text('password')">
          <el-input v-model="draft.password" type="password" autocomplete="new-password" :aria-label="text('password')"
            :disabled="draft.clearPassword"
            :placeholder="existing?.hasPassword && !draft.clearPassword ? text('keep') : ''" />
          <el-checkbox v-if="existing?.hasPassword" v-model="draft.clearPassword" @change="draft.password = ''">
            {{ text('clear') }}
          </el-checkbox>
        </el-form-item>
        <el-form-item :label="text('remark')">
          <el-input v-model="draft.remark" type="textarea" maxlength="256" :rows="2" />
        </el-form-item>
        <el-form-item :label="t('common.enabled')">
          <el-switch v-model="draft.enabled" :disabled="scanBound(draft.id) || draft.protocol === 'socks4'" />
          <p v-if="draft.protocol === 'socks4'" class="hint">{{ text('recordOnly') }}</p>
          <p v-if="scanBound(draft.id)" class="hint">{{ text('scanProtected') }}</p>
        </el-form-item>
        <el-alert v-if="problem && (attempted || problem === 'changed')" :title="text(problem)"
          type="warning" show-icon :closable="false" />
      </el-form>
      <template #footer>
        <el-button :disabled="saving || leavePending" @click="closeEditor">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" :disabled="leavePending || !dirty" @click="submit">{{ t('common.save') }}</el-button>
      </template>
    </AppDrawer>
    <ProxyHistoryCard v-if="history" @close="history = false" />
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { clearFeedback, feedback } from '@/utils/feedback'
import { Plus, Search, ListPlus } from 'lucide-vue-next'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, successfulResponse } from '@/composables/useReadState'
import { useUnsavedForm } from '@/composables/useUnsavedForm'
import { useUserStore } from '@/stores/user'
import { getProxyConfig, saveProxyConfig } from '@/api/proxy'
import { AdminPrompt, responseCode, showSaveError, useAdminAccess } from './saveFeedback'
import ScanRouteCard from './ScanRouteCard.vue'
import ProxyHistoryCard from './ProxyHistoryCard.vue'
import ProxyNodeStatus from './ProxyNodeStatus.vue'
import ProxyImportDrawer from './ProxyImportDrawer.vue'
import ProxyRequestLogs from './ProxyRequestLogs.vue'
import { SCAN_PHASES } from './scanPhases'
import { useProxyStatus } from './useProxyStatus'
import messages from './proxyMessages'

const { t } = useI18n()
const { t: text } = useI18n({ useScope: 'local', messages })
const protocols = ['http', 'https', 'socks5', 'socks5h', 'socks4']
const sections = ['nodes', 'requests']
const tab = ref('nodes')
const importing = ref(false)
const selection = ref([])
const protocol = ref('')
const state = ref('')
const user = useUserStore()
const config = ref(null)
const status = useProxyStatus()
const draft = ref(null)
const remarkOnly = ref(false)
const remarkInputs = ref([])
const history = ref(false)
const search = ref('')
const page = ref(1)
const pageSize = ref(10)
const keyword = computed(() => search.value.trim().toLowerCase())

function nodeAddress({ protocol, host, port }) {
  return `${protocol}://${host.includes(':') ? '[' + host + ']' : host}:${port}`
}

// 扫描出口全选使用全部筛选结果，代理池批量管理只操作当前页。保存仍提交完整的节点列表。
const filteredNodes = computed(() => {
  const nodes = config.value?.nodes ?? []
  const query = keyword.value
  return nodes.filter(node => {
    if (protocol.value && node.protocol !== protocol.value) return false
    if (state.value) {
      const result = status.statuses.value[node.id]
      const health = result ? (result.ok ? 'usable' : 'unusable') : 'unchecked'
      if (state.value !== (node.enabled ? 'enabled' : 'disabled') && state.value !== health) return false
    }
    return !query || [node.name, nodeAddress(node), node.remark]
      .some(value => value.toLowerCase().includes(query))
  })
})
const visibleNodes = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return filteredNodes.value.slice(start, start + pageSize.value)
})
watch([keyword, pageSize, protocol, state], () => { page.value = 1 }, { flush: 'sync' })
watch([visibleNodes, tab], () => { selection.value = [] }, { flush: 'sync' })
function resetFilters() {
  search.value = protocol.value = state.value = ''
  page.value = 1
}
watch(() => filteredNodes.value.length, count => {
  page.value = Math.min(page.value, Math.max(1, Math.ceil(count / pageSize.value)))
})

const existing = computed(() => config.value?.nodes.find(node => node.id === draft.value?.id))
const saving = ref(false)
const attempted = ref(false)
const { ready, failed, run, invalidate } = useReadState()
const access = useAdminAccess(user, '/proxy-pool', () => {
  invalidate()
  closeDraft()
  config.value = null
  importing.value = false
  resetFilters()
  history.value = false
  status.clear()
})
const busy = computed(() => !ready.value || saving.value || !!draft.value || !!access.prompt.value ||
  importing.value || status.checking.value || history.value)
const { dirty, markClean, confirmLeave, leavePending } = useUnsavedForm({
  snapshot: () => draft.value,
  enabled: () => !!draft.value,
  blocked: () => saving.value,
  askDiscard: content => access.confirm(() => ({ ...content(), message: text('discard') }))
})

function validHost(host) {
  if (!host || host.length > 253) return false
  if (host.includes(':')) {
    if (!/^[\da-f:.]+$/i.test(host)) return false
    try {
      return new URL('http://[' + host + ']').hostname.startsWith('[')
    } catch { return false }
  }
  if (/^[\d.]+$/.test(host)) {
    const parts = host.split('.')
    return parts.length === 4 && parts.every(n => /^(0|[1-9]\d{0,2})$/.test(n) && Number(n) <= 255)
  }
  return host.split('.').every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label))
}

function fields({ id, name, protocol, host, port, username, enabled, remark }) {
  host = host.trim().toLowerCase()
  if (host.includes(':') && host.startsWith('[') && host.endsWith(']')) host = host.slice(1, -1)
  return { id, name: name.trim(), protocol, host, port, username: username.trim(), enabled, remark: remark.trim() }
}

function validate(node) {
  if (typeof node.id !== 'string' || !/^[a-f0-9]{24}$/.test(node.id) ||
      !protocols.includes(node.protocol) || typeof node.enabled !== 'boolean' ||
      (node.protocol === 'socks4' && node.enabled)) return 'invalid'
  if (!node.name || Array.from(node.name).length > 64 || /\p{Cc}/u.test(node.name)) return 'badName'
  if (!validHost(node.host)) return 'badHost'
  if (!Number.isInteger(node.port) || node.port < 1 || node.port > 65535) return 'badPort'
  if (/[:\p{Cc}]/u.test(node.username) || Array.from(node.username).length > 128 ||
      new TextEncoder().encode(node.username).length > 255) return 'badUsername'
  if (Array.from(node.remark).length > 256) return 'badRemark'
}

// 旧接口不返回 phases，此时按全部阶段经代理处理。
function validScanRoute({ enabled, nodeIds, phases = SCAN_PHASES } = {}, rows) {
  if (typeof enabled !== 'boolean' || !Array.isArray(nodeIds) || new Set(nodeIds).size !== nodeIds.length ||
      !nodeIds.every(id => rows.some(node => node.id === id))) return false
  if (!Array.isArray(phases) || !phases.length || new Set(phases).size !== phases.length ||
      !phases.every(key => SCAN_PHASES.includes(key))) return false
  return !enabled || (nodeIds.length > 0 && nodeIds.every(id => rows.some(node => node.id === id && node.enabled)))
}

function snapshot({ revision, scanRoute, nodes }) {
  if (!Number.isSafeInteger(revision) || revision < 0 || !Array.isArray(nodes)) throw new Error('Invalid proxy settings')
  const rows = nodes.map(node => ({ ...fields(node), hasPassword: node.hasPassword }))
  if (rows.some(node => validate(node) || typeof node.hasPassword !== 'boolean' || (node.hasPassword && !node.username)) ||
      new Set(rows.map(node => node.id)).size !== rows.length ||
      new Set(rows.map(node => node.name.toLowerCase())).size !== rows.length) throw new Error('Invalid proxy list')
  if (!validScanRoute(scanRoute, rows)) throw new Error('Invalid scan route')
  return { revision, scanRoute: { enabled: scanRoute.enabled, nodeIds: [...scanRoute.nodeIds],
    phases: [...(scanRoute.phases ?? SCAN_PHASES)] }, nodes: rows }
}

function loadStatus() {
  return status.load(config.value.nodes.map(node => node.id), access.capture())
}

function load() {
  return access.read(run, getProxyConfig, res => {
    config.value = snapshot(res.data)
    loadStatus()
  }, () => { config.value = null })
}
onMounted(load)

function reload() {
  tab.value = 'nodes'
  importing.value = false
  return load()
}

// 导入只追加节点：回执必须保留原有节点、凭据状态和出口设置。
function acceptNodes(saved, imported, changed) {
  const before = config.value
  if (saved.revision !== before.revision + Number(changed) || saved.nodes.length !== before.nodes.length + imported ||
      JSON.stringify(before.scanRoute) !== JSON.stringify(saved.scanRoute) ||
      before.nodes.some((node, i) => JSON.stringify(fields(node)) !== JSON.stringify(fields(saved.nodes[i])) ||
        (node.hasPassword && !saved.nodes[i].hasPassword))) throw new Error('Invalid node receipt')
}

function acceptImport(data) {
  const count = config.value.nodes.length
  const saved = snapshot(data.config)
  acceptNodes(saved, data.imported, data.imported + data.updated > 0)
  config.value = saved
  if (data.imported) {
    resetFilters()
    page.value = Math.floor(count / pageSize.value) + 1
  }
}

const checkable = computed(() => (config.value?.nodes || []).filter(node => node.protocol !== 'socks4').map(node => node.id))

async function checkNodes(id) {
  if (busy.value || !access.active()) return
  if (!checkable.value.length || (id && !checkable.value.includes(id))) return
  const code = await status.check(id ? [id] : checkable.value, access.capture())
  if (code && access.active()) feedback.error(text('checkRejected'))
}

function edit(node, onlyRemark = false) {
  if (busy.value || !access.active()) return
  attempted.value = false
  remarkOnly.value = onlyRemark
  draft.value = {
    ...(node ? fields(node) : {
      id: Array.from(crypto.getRandomValues(new Uint8Array(12)), byte => byte.toString(16).padStart(2, '0')).join(''),
      name: '', protocol: 'http', host: '', port: 8080, username: '', enabled: true, remark: ''
    }),
    password: '', clearPassword: false
  }
  markClean()
  if (onlyRemark) nextTick(() => remarkInputs.value[0]?.focus())
}

async function closeEditor() {
  if (await confirmLeave()) closeDraft()
}

// 关闭编辑器时一并重置未保存基线：基线保存着表单快照，输入过的密码不能在关闭后继续留在内存。
function closeDraft() {
  draft.value = null
  remarkOnly.value = false
  markClean()
}

const selectableIds = computed(() => new Set((config.value?.nodes ?? [])
  .filter(node => node.enabled)
  .map(node => node.id)))
const scanBound = id => config.value.scanRoute.enabled && config.value.scanRoute.nodeIds.includes(id)
const usableIds = ids => ids.filter(id => selectableIds.value.has(id))
const currentScan = () => ({ enabled: config.value.scanRoute.enabled, nodeIds: [...config.value.scanRoute.nodeIds],
  phases: [...config.value.scanRoute.phases] })

const allSelected = computed(() => !!visibleNodes.value.length && selection.value.length === visibleNodes.value.length)
const selected = computed(() => visibleNodes.value.filter(row => selection.value.includes(row.id)))
const protectedSelection = computed(() => selected.value.some(row => scanBound(row.id)))
const canEnable = computed(() => selected.value.every(row => row.protocol !== 'socks4') && selected.value.some(row => !row.enabled))
const canDisable = computed(() => !protectedSelection.value && selected.value.some(row => row.enabled))
function selectPage(value) {
  selection.value = value ? visibleNodes.value.map(node => node.id) : []
}

function toggleSelection(id, checked) {
  selection.value = checked ? [...selection.value, id] : selection.value.filter(key => key !== id)
}

async function batch(action) {
  if (busy.value || !access.active()) return
  const ids = new Set((action === 'clearPool' ? config.value.nodes : selected.value).map(row => row.id))
  if (!ids.size || (action === 'enable' ? !canEnable.value : Array.from(ids).some(scanBound))) return
  const remove = action === 'removeSelected' || action === 'clearPool'
  const confirmed = await access.confirm(() => ({
    message: text(action + 'Confirm', { count: ids.size }), confirmText: text(action), type: remove ? 'danger' : 'primary'
  }))
  if (!confirmed || !access.active()) return
  const nodes = config.value.nodes.filter(node => !remove || !ids.has(node.id)).map(node =>
    ids.has(node.id) ? { ...fields(node), enabled: action === 'enable' } : fields(node))
  const route = currentScan()
  if (remove) route.nodeIds = route.nodeIds.filter(id => !ids.has(id))
  return save(nodes, route)
}

const problem = computed(() => {
  if (!draft.value) return undefined
  const node = fields(draft.value)
  const issue = validate(node)
  if (issue) return issue
  if (config.value.nodes.some(row => row.id !== node.id && row.name.toLowerCase() === node.name.toLowerCase())) return 'duplicate'
  if (!node.enabled && scanBound(node.id)) return 'scanProtected'
  const { password, clearPassword } = draft.value
  // 逗号不会被 URL 转义，nuclei 又按逗号拆分代理列表，含逗号的密码无法可靠地交给工具。
  if (password && (!node.username || password.includes(',') || new TextEncoder().encode(password).length > 255)) return 'badPassword'
  if (existing.value?.hasPassword && !password && !clearPassword &&
      ['protocol', 'host', 'port', 'username'].some(key => node[key] !== existing.value[key])) return 'changed'
  return undefined
})

function submit() {
  if (!draft.value || !dirty.value || saving.value || leavePending.value || !access.active()) return
  attempted.value = true
  if (problem.value) return
  const node = fields(draft.value)
  if (draft.value.clearPassword) node.clearPassword = true
  else if (draft.value.password) node.password = draft.value.password
  const nodes = config.value.nodes.map(fields)
  if (existing.value) nodes[nodes.findIndex(row => row.id === node.id)] = node
  else nodes.push(node)
  return save(nodes, currentScan())
}

async function switchScan(value) {
  if (busy.value || !access.active()) return
  const enabled = value === 'pool'
  if (enabled === config.value.scanRoute.enabled) return
  const nodeIds = enabled ? usableIds(config.value.scanRoute.nodeIds) : [...config.value.scanRoute.nodeIds]
  if (enabled && !nodeIds.length) return feedback.warning(text('scanEmpty'))
  // 在确认框里说明将从列表中移除的已停用节点数量。
  const dropped = enabled ? config.value.scanRoute.nodeIds.length - nodeIds.length : 0
  const message = dropped ? text('scanOnDropped', { count: dropped }) : text(enabled ? 'scanOn' : 'scanOff')
  if (await access.confirm(() => ({ message })) && access.active()) {
    return save(config.value.nodes.map(fields), { ...currentScan(), enabled, nodeIds }, 'route')
  }
}

async function changeScanNodes(ids) {
  if (busy.value || !access.active()) return
  const nodeIds = usableIds(ids)
  if (config.value.scanRoute.enabled && !nodeIds.length) return feedback.warning(text('scanEmpty'))
  if (nodeIds.length === config.value.scanRoute.nodeIds.length &&
      config.value.scanRoute.nodeIds.every(id => nodeIds.includes(id))) return
  const dropped = ids.length - nodeIds.length
  const message = text(dropped ? 'scanNodesDropped' : 'scanNodes', { count: nodeIds.length, dropped })
  if (await access.confirm(() => ({ message })) && access.active()) {
    return save(config.value.nodes.map(fields), { ...currentScan(), nodeIds }, 'route')
  }
}

// 全部取消后出口不再承担任何流量，这样的选择没有意义，保存前拦截。
function changeScanPhases(phases) {
  if (busy.value || !access.active()) return
  if (!phases.length) return feedback.warning(text('scanPhaseEmpty'))
  const current = config.value.scanRoute.phases
  if (phases.length === current.length && phases.every(key => current.includes(key))) return
  return save(config.value.nodes.map(fields), { ...currentScan(), phases: [...phases] }, 'route')
}

async function remove(node) {
  if (busy.value || !access.active() || scanBound(node.id)) return
  if (await access.confirm(() => ({ message: text('remove', { name: node.name }), confirmText: t('common.delete') })) && access.active()) {
    return save(config.value.nodes.filter(row => row.id !== node.id).map(fields),
      { ...currentScan(), nodeIds: config.value.scanRoute.nodeIds.filter(id => id !== node.id) })
  }
}

function matchesReceipt(saved, nodes, scanRoute) {
  if (saved.scanRoute.enabled !== scanRoute.enabled || saved.scanRoute.nodeIds.length !== scanRoute.nodeIds.length ||
      !scanRoute.nodeIds.every(id => saved.scanRoute.nodeIds.includes(id)) ||
      saved.scanRoute.phases.length !== scanRoute.phases.length ||
      !scanRoute.phases.every(key => saved.scanRoute.phases.includes(key))) return false
  if (saved.nodes.length !== nodes.length) return false
  return nodes.every(node => {
    const row = saved.nodes.find(item => item.id === node.id)
    const previous = config.value.nodes.find(item => item.id === node.id)
    const hasPassword = !node.clearPassword && !!(node.password || previous?.hasPassword)
    return row?.hasPassword === hasPassword && Object.keys(fields(node)).every(key => row[key] === node[key])
  })
}

async function save(nodes, scanRoute, section) {
  if (!ready.value || saving.value || !access.active()) return
  const operation = section === 'route' ? 'routing' : 'proxy'
  clearFeedback(operation)
  const current = access.capture()
  const { revision } = config.value
  saving.value = true
  try {
    const res = await saveProxyConfig({ revision, scanRoute, nodes })
    if (!current()) return
    if (!successfulResponse(res)) throw res
    const saved = snapshot(res.data)
    if (saved.revision <= revision || !matchesReceipt(saved, nodes, scanRoute)) {
      throw new Error('Invalid save receipt')
    }
    const addedId = draft.value && !existing.value ? draft.value.id : null
    config.value = saved
    if (addedId) {
      if (!filteredNodes.value.some(node => node.id === addedId)) resetFilters()
      page.value = Math.floor(filteredNodes.value.findIndex(node => node.id === addedId) / pageSize.value) + 1
    } else if (!saved.nodes.length) resetFilters()
    status.keep(saved.nodes.map(node => node.id))
    closeDraft()
    if (section === 'route') feedback.banner(t('feedback.route'), operation)
    else feedback.success(t('common.saveSuccess'), operation)
  } catch (error) {
    if (!current()) return
    const code = responseCode(error)
    if (code === 401 || code === 403) return access.revoke()
    if (code === 409) {
      closeDraft()
      feedback.warning(text('conflict'), operation)
      await load()
    } else if (code === 400) feedback.error(text('invalid'), operation)
    else showSaveError(t, error, { operation })
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.proxy-page { color: var(--ui-text); font-size: 14px; }
h2 { margin: 0; font-size: 15px; font-weight: 600; }
h2 span, p, .hint { font-size: 13px; color: var(--ui-muted); line-height: 1.6; font-weight: 400; }
h2 span { margin-inline-start: 8px; }
p, .hint { margin: 5px 0 0; overflow-wrap: anywhere; }
li, .protocol-port, .pool-head, .state { display: grid; gap: var(--ui-gap); align-items: center; }
.pool { margin-block-start: var(--ui-gap); }
.pool-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 16px; margin-block-start: 16px; }
.proxy-tabs :deep(.el-tabs__header) { margin-bottom: var(--ui-gap); }
.proxy-tabs :deep(.el-tabs__content) { display: none; }
.pool-search { flex: 1 1 240px; max-width: 400px; }
.node-filter { width: 144px; max-width: 100%; }
.bulk { display: flex; flex-wrap: wrap; gap: 6px 14px; align-items: center; color: var(--ui-muted); font-size: 13px; margin-top: 10px; }
.bulk .el-button + .el-button { margin-inline-start: 0; }
.clear-all { margin-inline-start: auto; }
.address { min-width: 0; }
.pool-toolbar span { color: var(--ui-muted); font-size: 13px; }
.node-list { padding: 0; margin: 14px 0 0; }
.pool-head { grid-template-columns: minmax(0, 1fr) auto; }
li {
  grid-template-columns: auto minmax(0, 1fr) minmax(0, 1fr) minmax(134px, 0.7fr) minmax(148px, auto);
  padding: 14px 0;
  border-top: 1px solid var(--ui-border);
  overflow-wrap: anywhere;
}
li:last-child { padding-bottom: 0; }
.identity .el-tag { margin-inline-start: 8px; }
.remark { white-space: pre-wrap; }
.remark-editor {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  grid-column: 1 / -1;
  align-items: end;
  gap: 12px;
}
.remark-editor :deep(textarea) { padding-bottom: 22px; }
.remark-buttons { display: flex; justify-content: flex-end; }
.pool-pagination { justify-content: flex-end; border-top: 1px solid var(--ui-border); padding-top: 14px; }
.state { gap: 6px; justify-items: start; align-content: center; }
code { font-size: 13px; color: var(--ui-muted); }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.actions .el-button + .el-button { margin-inline-start: 0; }
.protocol-port { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.protocol-port .el-input-number { width: 100%; }
@media (max-width: 960px) {
  .proxy-tabs :deep(.el-tabs__item) { padding-inline: 8px; font-size: 13px; }
  .proxy-tabs :deep(.el-tabs__item:nth-child(2)) { padding-inline-start: 0; }
  .proxy-tabs :deep(.el-tabs__item:last-child) { padding-inline-end: 0; }
  .pool-head, .remark-editor { grid-template-columns: minmax(0, 1fr); }
  .pool-search { flex-basis: 100%; max-width: none; }
  .node-filter { flex: 1; min-width: 90px; }
  .pool-pagination { justify-content: center; }
  li { grid-template-columns: auto minmax(0, 1fr) auto; gap: 8px; }
  .state { grid-area: 1 / 3; justify-self: end; justify-items: end; max-width: 34vw; }
  .address, .actions { grid-column: 1 / -1; }
}
</style>
