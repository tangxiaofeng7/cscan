<template>
  <div class="notify-config-page">
    <AdminPrompt :pending="access.prompt.value" />
    <PageHeading :title="$t('navigation.notifyConfig')" :description="t('settings.notifyDeliveryHint')">
      <el-button type="primary" :disabled="!notifyReady || !providersReady || draftBusy || createConflict" @click="showNotifyDrawer()">
        <Plus :size="16" />{{ $t('settings.addNotifyChannelTitle') }}
      </el-button>
    </PageHeading>
    <div v-if="(notifyReady || createConflict) && providersReady && !denied && versionNotice" class="notify-version" role="alert">
      <span>{{ versionNotice }}</span>
      <el-button link type="primary" :disabled="notifyLoading" @click="loadNotifyConfigList">{{ t('common.refresh') }}</el-button>
    </div>
    <el-alert v-if="denied" :title="t('error.forbidden')" type="warning" show-icon :closable="false" />
    <ReadFailure v-else-if="notifyFailed || providersFailed" @retry="reload" />
    <p v-else-if="!notifyReady || !providersReady" role="status">{{ t('common.loading') }}</p>
    <div v-else class="notify-container">
      <!-- 左侧渠道列表 -->
      <div class="notify-list">
        <div class="notify-list-header">
          <span class="notify-list-title">{{ $t('settings.channelList') }}</span>
          <span v-if="!notifyLoading" class="notify-count">{{ notifyConfigList.length }}</span>
        </div>
        <div class="notify-list-content" v-loading="notifyLoading"
          role="region" :aria-label="$t('settings.channelList')" tabindex="0">
          <div
            v-for="(item, index) in notifyConfigList"
            :key="isCurrentChannel(item) ? item.id : index"
            class="notify-item"
            :class="{ active: selectedNotify === item }"
          >
            <button type="button" class="notify-select" @click="selectNotifyConfig(item)"
              :disabled="!isCurrentChannel(item)" :aria-pressed="selectedNotify === item">
              <span class="notify-item-icon"><Bell :size="18" aria-hidden="true" /></span>
              <span class="notify-item-info">
                <span class="notify-item-name">{{ item.name }}</span>
                <span class="notify-item-provider">{{ getProviderName(item.provider) }}</span>
                <span v-if="item.credentialsUnavailable" class="notify-item-warning">{{ t('settings.notifyCredentialsLabel') }}</span>
              </span>
            </button>
            <el-switch
              :model-value="item.status"
              :loading="item.saving"
              :disabled="!available(item) || !statusAllowed(item, item.status === 'enable' ? 'disable' : 'enable')"
              :aria-label="item.name + ' ' + $t('common.status')"
              active-value="enable"
              inactive-value="disable"
              size="small"
              @click.stop
              @change="value => handleNotifyStatusChange(item, value)"
            />
            <ActionMark :show="isCurrentChannel(item) && actions.has(item.id)" />
          </div>
          <el-empty v-if="notifyConfigList.length === 0" :description="$t('settings.noNotifyConfig')" />
        </div>
      </div>

      <!-- 右侧详情 -->
      <div class="notify-detail" v-if="notifyLoading || notifyConfigList.length">
        <template v-if="selectedNotify">
          <div class="notify-detail-header">
            <div class="notify-detail-title">
              <Bell :size="20" aria-hidden="true" />
              <span>{{ selectedNotify.name }}</span>
            </div>
            <div class="notify-detail-meta">
              {{ $t('common.updateTime') }}: {{ selectedNotify.updateTime }}
            </div>
          </div>

          <el-alert v-if="selectedNotify.credentialsUnavailable" class="notify-credentials" type="warning"
            :closable="false" show-icon :title="t('settings.notifyCredentialsUnavailable')">
            <el-button link type="primary" @click="loadNotifyConfigList">{{ t('common.refresh') }}</el-button>
          </el-alert>

          <div class="notify-detail-section">
            <div class="section-title">{{ $t('settings.basicInfo') }}</div>
            <div class="info-grid">
              <div class="info-item">
                <span class="info-label">{{ $t('settings.channelType') }}</span>
                <span class="info-value">
                  <el-tag>{{ getProviderName(selectedNotify.provider) }}</el-tag>
                </span>
              </div>
              <div class="info-item">
                <span class="info-label">{{ $t('common.status') }}</span>
                <span class="info-value">
                  <el-tag :type="selectedNotify.status === 'enable' ? 'success' : 'info'">
                    {{ selectedNotify.status === 'enable' ? $t('common.enabled') : $t('common.disabled') }}
                  </el-tag>
                </span>
              </div>
              <div class="info-item" v-if="selectedNotify.webUrl">
                <span class="info-label">{{ $t('settings.webUrl') }}</span>
                <span class="info-value">{{ selectedNotify.webUrl }}</span>
              </div>
            </div>
          </div>

          <div class="notify-detail-section">
            <div class="section-title">{{ $t('settings.notifyContent') }}</div>
            <div class="notify-preview">
              <div class="preview-item" v-for="field in notifyFields" :key="field.key">
                <el-checkbox :model-value="field.enabled" disabled>{{ field.label }}</el-checkbox>
              </div>
            </div>
            <div class="form-tip">{{ t('accountFeedback.templateHint') }}</div>
          </div>

          <div class="notify-detail-actions">
            <el-button type="primary" :disabled="!available(selectedNotify) || selectedNotify.config === undefined" @click="showNotifyDrawer(selectedNotify)">
              <Pencil :size="15" />{{ $t('common.edit') }}
            </el-button>
            <el-button :disabled="!available(selectedNotify) || selectedNotify.credentialsUnavailable" @click="handleTestNotify(selectedNotify)" :loading="selectedNotify.testing">
              <Send v-if="!selectedNotify.testing" :size="15" />{{ $t('settings.test') }}
            </el-button>
            <el-button type="danger" plain :disabled="!available(selectedNotify)" @click="handleDeleteNotify(selectedNotify)">
              <Trash2 :size="15" />{{ $t('common.delete') }}
            </el-button>
          </div>
        </template>
        <el-empty v-else :description="$t('settings.selectNotifyTip')" />
      </div>
    </div>

    <!-- 通知配置抽屉 -->
    <AppDrawer
      :model-value="notifyDrawerVisible"
      @close="closeEditor"
      :title="notifyForm.id ? $t('settings.editNotifyConfig') : $t('settings.addNotifyChannelTitle')"
      size="min(480px, 100%)"
      :locked="draftBusy"
    >
      <el-form :key="notifyFormVersion" ref="notifyFormRef" :model="notifyForm" :rules="notifyRules" :disabled="draftBusy"
        :validate-on-rule-change="false" label-position="top">
        <el-form-item :label="$t('settings.channelType')" prop="provider">
          <el-select v-model="notifyForm.provider" :placeholder="$t('settings.selectNotifyChannel')" @change="handleProviderChange" :disabled="draftBusy || !!notifyForm.id" style="width: 100%">
            <el-option v-for="p in notifyProviders" :key="p.id" :label="p.name" :value="p.id"
              :disabled="!notifyForm.id && readOnlyProviders.has(p.id)" style="height: auto">
              <div class="provider-option">
                <span class="provider-name">{{ p.name }}</span>
                <span class="provider-desc">{{ p.description }}</span>
              </div>
            </el-option>
          </el-select>
          <div v-if="duplicateProvider" class="form-tip" role="status">{{ t('settings.notifyDuplicate') }}</div>
        </el-form-item>

        <el-form-item :label="$t('settings.configName')" prop="name">
          <el-input v-model="notifyForm.name" :placeholder="$t('settings.enterConfigName')" />
        </el-form-item>

        <!-- 动态配置字段 -->
        <template v-if="currentProviderFields.length > 0">
          <el-divider>{{ $t('settings.channelConfig') }}</el-divider>
          <p v-if="notifyForm.provider === 'smtp'" class="form-tip">{{ t('settings.notifySmtpHint') }}</p>
          <el-form-item
            v-for="field in currentProviderFields"
            :key="field.name"
            :label="field.label"
            :prop="'configData.' + field.name"
            :rules="notifyFieldRules(field)"
          >
            <template v-if="isWriteOnly(field) || notifyForm.configuredSecrets.includes(field.name)">
              <el-input :key="secretInputRevision + ':' + notifyForm.clearSecrets.includes(field.name)"
                v-model="notifyForm.configData[field.name]" autocomplete="new-password"
                :type="field.type === 'textarea' ? 'textarea' : 'password'"
                :show-password="field.type !== 'textarea'" :disabled="draftBusy || notifyForm.clearSecrets.includes(field.name)"
                :placeholder="notifyForm.configuredSecrets.includes(field.name)
                  ? (locale.startsWith('en') ? 'Configured. Leave blank to keep it.' : '已配置，留空保留原值') : field.placeholder" />
              <el-checkbox v-if="notifyForm.configuredSecrets.includes(field.name)"
                :model-value="notifyForm.clearSecrets.includes(field.name)" @change="clear => setClearSecret(field.name, clear)">
                {{ locale.startsWith('en') ? 'Clear this value on save' : '保存时清除此项' }}
              </el-checkbox>
            </template>
            <el-input
              v-else-if="field.type === 'text'"
              v-model="notifyForm.configData[field.name]"
              :placeholder="field.placeholder"
            />
            <el-input
              v-else-if="field.type === 'textarea'"
              v-model="notifyForm.configData[field.name]"
              type="textarea"
              :rows="2"
              :placeholder="field.placeholder"
            />
            <el-input-number
              v-else-if="field.type === 'number'"
              v-model="notifyForm.configData[field.name]"
              :placeholder="field.placeholder"
              controls-position="right"
              style="width: 100%"
            />
            <el-switch
              v-else-if="field.type === 'switch'"
              v-model="notifyForm.configData[field.name]"
            />
            <el-select
              v-else-if="field.type === 'select'"
              v-model="notifyForm.configData[field.name]"
              :aria-label="field.label"
              :placeholder="field.placeholder || $t('common.pleaseSelect')"
              clearable
              style="width: 100%"
            >
              <el-option v-for="opt in field.options" :key="opt" :label="opt || $t('common.default')" :value="opt" />
            </el-select>
          </el-form-item>
          <div v-if="notifyForm.configuredSecrets.length" class="form-tip">
            {{ locale.startsWith('en')
              ? 'If the destination changes, re-enter or clear the associated credentials. Clearing a required value disables this channel.'
              : '更换目标后，请重新输入或清除关联凭据。清除必填项会停用此渠道。' }}
          </div>
        </template>

        <el-divider>{{ $t('settings.notifySettings') }}</el-divider>

        <el-form-item :label="$t('settings.webUrl')">
          <el-input v-model="notifyForm.webUrl" :placeholder="$t('settings.webUrlPlaceholder')" />
          <div class="form-tip">{{ $t('settings.webUrlTip') }}</div>
        </el-form-item>

        <el-form-item :label="$t('settings.notifyContent')">
          <div class="notify-fields-config">
            <el-checkbox v-model="notifyForm.fields.taskName">{{ $t('settings.fieldTaskName') }}</el-checkbox>
            <el-checkbox v-model="notifyForm.fields.status">{{ $t('settings.fieldStatus') }}</el-checkbox>
            <el-checkbox v-model="notifyForm.fields.assetCount">{{ $t('settings.fieldAssetCount') }}</el-checkbox>
            <el-checkbox v-model="notifyForm.fields.vulCount">{{ $t('settings.fieldVulCount') }}</el-checkbox>
            <el-checkbox v-model="notifyForm.fields.duration">{{ $t('settings.fieldDuration') }}</el-checkbox>
            <el-checkbox v-model="notifyForm.fields.time">{{ $t('settings.fieldTime') }}</el-checkbox>
            <el-checkbox v-model="notifyForm.fields.reportUrl">{{ $t('settings.fieldReportUrl') }}</el-checkbox>
          </div>
          <div class="form-tip">{{ t('accountFeedback.templateHint') }}</div>
          <div v-if="notifyForm.id" class="form-tip">{{ t('accountFeedback.templateReset') }}</div>
        </el-form-item>
      </el-form>

      <template #footer>
        <div class="drawer-footer">
          <el-button :disabled="draftBusy" @click="closeEditor">{{ $t('common.cancel') }}</el-button>
          <el-button @click="handleTestNotifyForm" :disabled="!canSubmit" :loading="notifyTesting">{{ $t('settings.test') }}</el-button>
          <el-button type="primary" :disabled="!canSubmit" :loading="notifySubmitting" @click="handleNotifySubmit">{{ $t('common.save') }}</el-button>
        </div>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { useActionFeedback } from '@/composables/useActionFeedback'
import ActionMark from '@/components/common/ActionMark.vue'
import { ref, reactive, computed, onMounted } from 'vue'
import { clearFeedback, feedback } from '@/utils/feedback'
import { Plus, Bell, Pencil, Trash2, Send } from 'lucide-vue-next'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readList, successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useI18n } from 'vue-i18n'
import { revalidateErrors } from '@/utils/validators'
import { getNotifyProviders, getNotifyConfigList, saveNotifyConfig, deleteNotifyConfig, testNotifyConfig } from '@/api/notify'
import { useUserStore } from '@/stores/user'
import { responseCode, showSaveError, AdminPrompt, useAdminAccess, useAdminValidation } from './saveFeedback'

const actions = useActionFeedback()
const { t, locale, getLocaleMessage } = useI18n()

const { run: readChannels, loading: notifyLoading, failed: notifyFailed, ready: notifyReady, invalidate: invalidateChannels } = useReadState()
const { run: readProviders, failed: providersFailed, ready: providersReady, invalidate: invalidateProviders } = useReadState()
const access = useAdminAccess(useUserStore(), '/settings-notify', clearAccess)
const denied = access.denied
const notifyConfigList = ref([])
const providerDefinitions = ref([])
// Only translate the built-in metadata. Keep customized labels and all saved values intact.
const notifyProviders = computed(() => {
  if (locale.value === 'zh-CN') return providerDefinitions.value
  const defaults = getLocaleMessage('zh-CN').notifyProviders || {}
  const translations = getLocaleMessage(locale.value).notifyProviders || {}
  return providerDefinitions.value.map(provider => {
    const id = provider.id
    if (!Object.hasOwn(defaults, id) || !Object.hasOwn(translations, id)) return provider
    const localize = (key, original) =>
      typeof original === 'string' && defaults[id][key] === original ? translations[id][key] ?? original : original
    return {
      ...provider,
      name: localize('name', provider.name),
      description: localize('description', provider.description),
      configFields: provider.configFields?.map(field => ({
        ...field,
        label: localize(field.name, field.label),
        placeholder: localize(field.name + 'Hint', field.placeholder)
      }))
    }
  })
})
const notifyDrawerVisible = ref(false)
const notifySubmitting = ref(false)
const notifyTesting = ref(false)
const draftBusy = computed(() => notifySubmitting.value || notifyTesting.value)
const notifyFormRef = ref()
const notifyFormVersion = ref(0)
revalidateErrors(locale, notifyFormRef)
const selectedNotifyId = ref('')
let selectionVersion = 0
// 只有唯一、有效的编号可以定位详情、提交操作或核对回执。
const channelsById = computed(() => {
  const index = new Map()
  for (const row of notifyConfigList.value) {
    const id = row?.id
    if (typeof id !== 'string' || !id || id.trim() !== id) continue
    index.set(id, index.has(id) ? undefined : row)
  }
  return index
})
const selectedNotify = computed(() => channelsById.value.get(selectedNotifyId.value))
const notifyForm = ref(defaultNotifyForm())
const validateNotify = useAdminValidation(notifyFormRef, notifyForm)
// Element Plus 的显示密码开关属于控件，清除字段值不会重置它。
const secretInputRevision = ref(0)
const currentProviderFields = computed(() =>
  notifyProviders.value.find(p => p.id === notifyForm.value.provider)?.configFields || []
)
const createConflict = ref(false)
const duplicateProvider = computed(() => !notifyForm.value.id &&
  notifyConfigList.value.some(row => row.provider === notifyForm.value.provider))
// 回读会替换列表对象。在途操作与冲突绑定到渠道及版本，不能被相同旧版本解除。
const busyVersions = reactive(new Map())
const conflictedVersions = reactive(new Set())
const readOnlyProviders = computed(() => new Set(
  notifyConfigList.value.filter(row => !hasRevision(row) || row.credentialsUnavailable).map(row => row.provider)
))
const versionNotice = computed(() => {
  if (createConflict.value) return t('settings.notifyDuplicate')
  if (notifyConfigList.value.some(row => row.conflict)) return t('settings.notifyConflict')
  if (notifyConfigList.value.some(row => !hasRevision(row))) return t('settings.notifyRevisionMissing')
  return ''
})

function isCurrentChannel(row) {
  return !!row && channelsById.value.get(row.id) === row
}

function hasRevision(row) {
  return isCurrentChannel(row) && typeof row.revision === 'string' && !!row.revision.trim()
}

function revisionKey(row) {
  return JSON.stringify([row.id, row.revision])
}

// 同一次访问中只记住曾经保密的字段名，防止旧版列表在字段降级或删除后回显原值。
const knownSecrets = new Map()
const knownChannelSecrets = new Map()

function providerSchema(provider) {
  if (!provider) return null
  // 文案、顺序和语言变化不影响草稿。校验规则与可写字段变化则必须重新输入。
  const fields = (provider.configFields || []).map(field => [
    field.name, field.type, !!field.required, [...(field.options || [])].sort()
  ])
  return JSON.stringify(fields.sort(([a], [b]) => a.localeCompare(b)))
}

function updateProviders(providers) {
  const id = notifyForm.value.provider
  if (notifyDrawerVisible.value && id) {
    const previous = providerDefinitions.value.find(p => p.id === id)
    const next = providers.find(p => p.id === id)
    if (!next || providerSchema(previous) !== providerSchema(next)) {
      closeEditor()
      feedback.warning(t('settings.notifyConflict'))
    }
  }
  for (const provider of providers) {
    const hidden = knownSecrets.get(provider.id) || new Set()
    for (const field of provider.configFields || []) {
      if (isWriteOnly(field)) hidden.add(field.name)
    }
    knownSecrets.set(provider.id, hidden)
  }
  providerDefinitions.value = providers
}

function unavailableCredentials(item) {
  return Object.hasOwn(item, 'credentialsUnavailable') && item.credentialsUnavailable !== false
}

// Only keep the presence flag for write-only fields, even with a legacy response.
function channelConfig(item) {
  const configured = new Set(Array.isArray(item.configuredSecrets) ? item.configuredSecrets : [])
  let config
  try {
    const data = JSON.parse(item.config ?? '{}')
    if (!data || typeof data !== 'object' || Array.isArray(data)) throw new TypeError('Invalid channel')
    const provider = providerDefinitions.value.find(p => p.id === item.provider)
    if (!provider) throw new TypeError('Missing provider')
    const channel = JSON.stringify([item.id, item.provider])
    const previous = knownChannelSecrets.get(channel) || new Set()
    for (const field of configured) previous.add(field)
    knownChannelSecrets.set(channel, previous)
    const hidden = new Set([...secretFields, ...previous, ...knownSecrets.get(provider.id)])
    for (const field of hidden) {
      if (Object.hasOwn(data, field) && data[field]) configured.add(field)
      delete data[field]
    }
    config = JSON.stringify(data)
  } catch {
    // An invalid snapshot cannot become an editable empty configuration.
    config = undefined
  }
  return { config, configuredSecrets: [...configured] }
}

function channelRow(item) {
  const key = revisionKey(item)
  const { id, revision, name, provider, status, messageTemplate, webUrl, updateTime } = item
  const credentialsUnavailable = unavailableCredentials(item)
  // 读取失败时只保留展示和原样停用所需的元数据。空对象不能作为可编辑的配置。
  const fields = credentialsUnavailable ? { config: undefined, configuredSecrets: [] } : channelConfig(item)
  return {
    id, revision, name, provider, status, messageTemplate, webUrl, updateTime, credentialsUnavailable, ...fields,
    get testing() { return busyVersions.get(key) === 'testing' },
    get saving() { return busyVersions.get(key) === 'saving' },
    get conflict() { return conflictedVersions.has(key) }
  }
}

function lockRow(row, operation, current = access.capture()) {
  const key = revisionKey(row)
  busyVersions.set(key, operation)
  return () => { if (current()) busyVersions.delete(key) }
}

function available(row) {
  return hasRevision(row) && !row.conflict && !row.saving && !row.testing
}

function statusAllowed(row, status) {
  return !row.credentialsUnavailable || (row.status === 'enable' && status === 'disable')
}

function currentRow(snapshot) {
  const row = channelsById.value.get(snapshot.id)
  return row?.revision === snapshot.revision ? row : undefined
}

function canActOnRow(row) {
  return access.active() && notifyReady.value && providersReady.value && !notifyDrawerVisible.value && !draftBusy.value && available(row)
}

const canSubmit = computed(() => {
  if (!notifyReady.value || !providersReady.value || !notifyDrawerVisible.value || draftBusy.value) return false
  // 新建同类渠道也不能绕过缺少版本或凭据不可用时的只读限制。
  if (!notifyForm.value.id) return !createConflict.value && !readOnlyProviders.value.has(notifyForm.value.provider)
  const row = currentRow(notifyForm.value)
  return !!row && row.config !== undefined && available(row)
})

// Clear the old draft too, since an outstanding validation may still hold it.
function closeEditor() {
  notifyDrawerVisible.value = false
  notifyForm.value.configData = {}
  notifyForm.value.clearSecrets = []
  notifyForm.value = defaultNotifyForm()
}

// 旧表单不能借用回读的新版本提交，尤其不能把清除凭据的意图带到另一版配置。
function markConflict(snapshot) {
  if (!snapshot.id) createConflict.value = true
  else {
    conflictedVersions.add(revisionKey(snapshot))
    if (!currentRow(snapshot)) feedback.warning(t('settings.notifyConflict'))
  }
  if (notifyForm.value === snapshot) closeEditor()
}

const secretFields = new Set(['webhookUrl', 'url', 'headers', 'bodyTemplate', 'password', 'secret', 'botToken', 'token'])
function isWriteOnly(field) {
  return field.type === 'password' || secretFields.has(field.name)
}

function setClearSecret(name, checked) {
  const form = notifyForm.value
  form.clearSecrets = form.clearSecrets.filter(item => item !== name)
  if (checked) {
    form.clearSecrets.push(name)
    delete form.configData[name]
  }
}

function defaultNotifyForm() {
  return {
    id: '',
    name: '',
    provider: '',
    configData: {},
    configuredSecrets: [],
    clearSecrets: [],
    messageTemplate: '',
    webUrl: '',
    status: 'enable',
    fields: templateFields('')
  }
}

const notifyRules = computed(() => ({
  provider: [{ required: true, message: t('settings.selectNotifyChannel'), trigger: 'change' }],
  name: [{ required: true, whitespace: true, message: t('settings.enterConfigName'), trigger: 'blur' }]
}))

function validateWebhook(_, value, done) {
  // Required fields are checked separately. An empty replacement keeps the stored secret.
  if (value == null || value === '') return done()
  // URL also normalizes missing slashes and whitespace. Reject those before parsing.
  if (/^https?:\/\/[^/?#]/i.test(value) && !/[\s\\]/.test(value)) {
    try {
      if (new URL(value).hostname) return done()
    } catch {
      // Never include the supplied address or the parser's diagnostic in feedback.
    }
  }
  done(new Error(t('settings.notifyInvalidWebhook')))
}

function notifyFieldRules(field) {
  const rules = []
  if (field.required && !notifyForm.value.configuredSecrets.includes(field.name)) {
    rules.push({ required: true, message: t('settings.notifyFieldRequired', { field: field.label }), trigger: 'blur' })
  }
  if (field.name === 'webhookUrl' || (field.name === 'url' && notifyForm.value.provider === 'webhook')) {
    rules.push({ trigger: 'blur', validator: validateWebhook })
  }
  return rules
}

// 服务端空模板使用默认正文。状态图标和状态文本是独立占位符。
function templateFields(template = '') {
  const has = key => !template || template.includes('{{' + key + '}}')
  return {
    taskName: has('taskName'), status: has('status'), assetCount: has('assetCount'),
    vulCount: has('vulCount'), duration: has('duration'), time: has('startTime') || has('endTime'),
    reportUrl: has('reportUrl')
  }
}

const notifyFields = computed(() => {
  const fields = templateFields(selectedNotify.value?.messageTemplate)
  return Object.entries(fields).map(([key, enabled]) => ({
    key, enabled, label: t('settings.field' + key[0].toUpperCase() + key.slice(1))
  }))
})

onMounted(reload)
usePageRefresh(reload)

function clearChannels() {
  notifyConfigList.value = []
  selectedNotifyId.value = ''
  closeEditor()
}

function clearAccess() {
  actions.clear()
  invalidateChannels()
  invalidateProviders()
  clearChannels()
  providerDefinitions.value = []
  notifySubmitting.value = false
  notifyTesting.value = false
  createConflict.value = false
  knownSecrets.clear()
  knownChannelSecrets.clear()
  busyVersions.clear()
  conflictedVersions.clear()
}

let providerRead
function reload() {
  if (!access.resume()) return false
  providerRead = access.read(readProviders, getNotifyProviders, res => {
    updateProviders(readList(res))
  }, () => {
    closeEditor()
    providerDefinitions.value = []
  })
  return Promise.all([providerRead, loadNotifyConfigList()])
}

let listRequest = 0
function loadNotifyConfigList() {
  if (!access.active()) return false
  const request = ++listRequest
  const current = access.capture()
  const afterCreateConflict = createConflict.value
  // 两项读取并行，拒绝需立即处理。只有拿到本轮字段定义后才将成功的渠道响应写入页面。
  const definitions = providerRead
  return access.read(readChannels, async () => {
    const res = await getNotifyConfigList()
    if (successfulResponse(res)) {
      // 即使提供者定义仍在读取，也立即清除本次列表已判为不可用的草稿。
      if (request === listRequest && current() && notifyDrawerVisible.value) {
        const form = notifyForm.value
        if (readList(res).some(row => unavailableCredentials(row) &&
          (form.id ? row.id === form.id : row.provider === form.provider))) closeEditor()
      }
      await definitions
    }
    return res
  }, res => {
    if (!providersReady.value) return
    notifyConfigList.value = readList(res).map(channelRow)
    if (!selectedNotify.value) selectedNotifyId.value = ''
    if (afterCreateConflict) createConflict.value = false
    const form = notifyForm.value
    if (notifyDrawerVisible.value && form.id) {
      const row = currentRow(form)
      if (!row || row.config === undefined || row.provider !== form.provider ||
          row.configuredSecrets.length !== form.configuredSecrets.length ||
          row.configuredSecrets.some(field => !form.configuredSecrets.includes(field))) {
        closeEditor()
        feedback.warning(t('settings.notifyConflict'))
      }
    }
  }, clearChannels)
}

function getProviderName(providerId) {
  const provider = notifyProviders.value.find(p => p.id === providerId)
  return provider ? provider.name : providerId
}

function handleProviderChange() {
  secretInputRevision.value++
  notifyForm.value.configData = {}
  notifyForm.value.configuredSecrets = []
  notifyForm.value.clearSecrets = []
}

function selectNotifyConfig(item) {
  if (!isCurrentChannel(item)) return
  selectionVersion++
  selectedNotifyId.value = item.id
}

function showNotifyDrawer(row = null) {
  if (!access.active() || !notifyReady.value || !providersReady.value || draftBusy.value) return
  if (row ? !available(row) || row.credentialsUnavailable : createConflict.value) return
  if (row) {
    if (row.config === undefined) {
      feedback.error(t('common.loadFailed'))
      return
    }
    const configData = JSON.parse(row.config)
    if (Array.isArray(configData.toAddresses)) configData.toAddresses = configData.toAddresses.join('\n')
    notifyForm.value = {
      id: row.id,
      revision: row.revision,
      name: row.name,
      provider: row.provider,
      configData,
      configuredSecrets: [...row.configuredSecrets],
      clearSecrets: [],
      initialConfig: JSON.stringify(configData),
      messageTemplate: row.messageTemplate || '',
      webUrl: row.webUrl || '',
      status: row.status,
      fields: templateFields(row.messageTemplate)
    }
  } else {
    notifyForm.value = defaultNotifyForm()
  }
  // 每次打开都隔离上一份草稿的校验状态，包括还没完成的校验。
  notifyFormVersion.value++
  notifyDrawerVisible.value = true
}

// 根据字段配置生成消息模板
function generateMessageTemplate() {
  const fields = notifyForm.value.fields
  const { id, messageTemplate } = notifyForm.value
  const saved = templateFields(messageTemplate)
  if (id && Object.keys(saved).every(key => saved[key] === fields[key])) return messageTemplate
  let template = '{{statusEmoji}} {{statusTitle}}\n\n'
  if (fields.taskName) template += '任务名称: {{taskName}}\n'
  if (fields.status) template += '任务状态: {{status}}\n'
  if (fields.assetCount) template += '发现资产: {{assetCount}}\n'
  if (fields.vulCount) template += '发现漏洞: {{vulCount}}\n'
  if (fields.duration) template += '执行时长: {{duration}}\n'
  if (fields.time) template += '开始时间: {{startTime}}\n结束时间: {{endTime}}\n'
  if (fields.reportUrl) template += '报告地址: {{reportUrl}}'
  return template.trim()
}

// 只有通知接口的明确业务拒绝能确认未写入或未发送。传输失败、异常回执走通用提示。
function storageRefused(res) {
  const result = res?.data
  return res?.code === 0 && result?.code === 503 && result.reason === 'CREDENTIAL_STORAGE_UNAVAILABLE' &&
    typeof result.msg === 'string' && Object.keys(result).every(key => ['code', 'msg', 'reason'].includes(key)) &&
    Object.keys(res).every(key => key === 'code' || key === 'data' || (key === 'msg' && typeof res.msg === 'string'))
}

function notificationError(res, fallback) {
  if (storageRefused(res)) {
    if (fallback === 'settings.testFailed') return t('settings.notifyStorageTestFailed')
    if (fallback === 'common.saveFailed' || fallback === 'common.statusUpdateFailed') return t('settings.notifyStorageSaveFailed')
  }
  const code = responseCode(res)
  const msg = res?.code === 0 ? res.data?.msg : res?.msg
  const zh = locale.value === 'zh-CN'
  // 只展示已知原因和受限的业务码，渠道响应正文可能含有凭据。
  if (code === 400 && msg === '请重新输入凭据') {
    return zh ? '请重新输入凭据' : 'Re-enter the credentials.'
  }
  if (fallback === 'settings.testFailed' && code === 500 && typeof msg === 'string') {
    const rejected = /^通知渠道拒绝请求（错误码 (-?[0-9]{1,6})）$/.exec(msg)
    if (rejected) return zh ? `通知渠道拒绝请求（错误码 ${rejected[1]}）` : `Channel rejected the request (code ${rejected[1]}).`
    if (msg === '通知渠道回执无效') return zh ? '通知渠道回执无效' : 'Invalid channel response.'
    if (msg === '通知渠道回执读取失败') return zh ? '通知渠道回执读取失败' : 'Could not read the channel response.'
  }
  return t(fallback)
}

// 统一处理 HTTP 与业务冲突。原始请求、配置及渠道响应均不进入提示和全局异常。
async function channelRequest(snapshot, send, failure, { operation, reloadOnError = false, draftTest = false }) {
  const current = access.capture()
  if (!current()) return
  let res
  try {
    res = await send()
  } catch (error) {
    if (!current()) return
    if ([401, 403].includes(responseCode(error))) return access.revoke()
    if (responseCode(error) === 409) {
      markConflict(snapshot)
      return
    }
    if (draftTest && notifyForm.value !== snapshot) return
    showSaveError(t, {
      code: error?.code, message: error?.message, isAxiosError: true,
      response: error?.response && { status: error.response.status }
    }, { operation })
    if (reloadOnError && notifyReady.value && error?.message !== 'Unauthorized') {
      await loadNotifyConfigList()
    }
    return
  }
  if (!current()) return
  if ([401, 403].includes(responseCode(res))) return access.revoke()
  if (responseCode(res) === 409) return markConflict(snapshot)
  if (draftTest && notifyForm.value !== snapshot) return
  if (res?.code === 0 && res.data !== undefined && res.data?.code === undefined) {
    feedback.error(t(failure === 'settings.testFailed' ? failure : 'settings.notifyUnconfirmed'), operation)
    return
  }
  if (successfulResponse(res)) return res
  feedback.error(notificationError(res, failure), operation)
}

function submitDraft(submit) {
  if (!access.active() || !notifyFormRef.value || !canSubmit.value) return
  const current = access.capture()
  const form = notifyForm.value
  return validateNotify(() => {
    if (current() && form === notifyForm.value && canSubmit.value) return submit(form, current)
  })
}

function handleNotifySubmit() {
  return submitDraft(saveChannel)
}

async function saveChannel(form, current) {
  notifySubmitting.value = true
  try {
    const messageTemplate = generateMessageTemplate()
    const data = {
      id: form.id,
      ...(form.id ? { revision: form.revision } : {}),
      name: form.name.trim(),
      provider: form.provider,
      config: JSON.stringify(form.configData),
      clearSecrets: [...form.clearSecrets],
      keepConfig: !!form.id && !form.clearSecrets.length && form.initialConfig === JSON.stringify(form.configData),
      messageTemplate,
      webUrl: form.webUrl,
      status: form.status
    }

    const operation = 'channel-save'
    const selection = selectionVersion
    const response = await channelRequest(form, () => saveNotifyConfig(data), 'common.saveFailed', { operation })
    if (!response || !current()) return
    feedback.success(t('common.operationSuccess'), operation)
    if (notifyForm.value === form) closeEditor()
    if (!data.id && selection === selectionVersion) selectedNotifyId.value = ''
    if (!await loadNotifyConfigList() || !current() || data.id || selection !== selectionVersion) return
    // 并发创建时首行可能属于其他渠道。旧版回执没有编号和版本时留待手动选择。
    const receipt = response.data ?? response
    const created = channelsById.value.get(receipt.id)
    if (created && hasRevision(created) && created.revision === receipt.revision &&
        created.provider === data.provider && created.name === data.name) {
      selectedNotifyId.value = created.id
    }
  } finally {
    if (current()) notifySubmitting.value = false
  }
}

async function handleNotifyStatusChange(row, status) {
  if (!canActOnRow(row) || !statusAllowed(row, status)) return
  const current = access.capture()
  const { id, revision, name, provider } = row
  const target = { id, revision }
  actions.reset(id)
  const unlock = lockRow(target, 'saving', current)
  const data = {
    ...target,
    name,
    provider,
    config: '{}',
    keepConfig: true,
    messageTemplate: row.messageTemplate,
    webUrl: row.webUrl,
    status
  }
  try {
    const key = 'channel-status-' + id
    if (!await channelRequest(target, () => saveNotifyConfig(data), 'common.statusUpdateFailed',
      { reloadOnError: true, operation: key }) || !current()) return
    if (!await loadNotifyConfigList() || !current() || !providersReady.value) return
    const latest = channelsById.value.get(id)
    if (latest && latest.provider === provider && latest.status === status) {
      clearFeedback(key)
      actions.done(id, t('feedback.scopeSaved', { name }))
    } else if (latest) feedback.warning(t('feedback.statusChanged'), key)
  } finally {
    unlock()
  }
}

async function runNotifyTest(snapshot, data) {
  const current = access.capture()
  const draftTest = snapshot === notifyForm.value
  const operation = 'channel-test'
  const res = await channelRequest(snapshot, () => testNotifyConfig(data), 'settings.testFailed', { draftTest, operation })
  if (res && current() && (!draftTest || snapshot === notifyForm.value)) feedback.success(t('settings.testSuccess'), operation)
}

async function handleTestNotify(row) {
  if (!canActOnRow(row) || row.credentialsUnavailable) return
  const target = { id: row.id, revision: row.revision }
  const unlock = lockRow(target, 'testing')
  try {
    await runNotifyTest(target, {
      ...target,
      provider: row.provider,
      config: '{}',
      messageTemplate: row.messageTemplate
    })
  } finally {
    unlock()
  }
}

async function handleTestNotifyForm() {
  if (!access.active() || !canSubmit.value) return
  if (!notifyForm.value.provider) {
    feedback.warning(t('settings.selectChannelFirst'))
    return
  }
  return submitDraft(testChannel)
}

async function testChannel(form, current) {
  notifyTesting.value = true
  try {
    await runNotifyTest(form, {
      id: form.id,
      ...(form.id ? { revision: form.revision } : {}),
      clearSecrets: [...form.clearSecrets],
      provider: form.provider,
      config: JSON.stringify(form.configData),
      messageTemplate: generateMessageTemplate()
    })
  } finally {
    if (current()) notifyTesting.value = false
  }
}

async function handleDeleteNotify(row) {
  if (!canActOnRow(row) || channelsById.value.get(row.id) !== row ||
      (selectedNotifyId.value && selectedNotify.value !== row)) return
  const current = access.capture()
  const selection = selectionVersion
  const { id, revision, name, provider, status, credentialsUnavailable } = row
  const target = { id, revision }
  const confirmed = await access.confirm(() => ({
    message: [t('settings.confirmDeleteNotify'), name, provider, id].join(' · '),
    type: 'danger'
  }))
  if (!confirmed || !current() || selection !== selectionVersion || !canActOnRow(row) ||
      channelsById.value.get(id) !== row || row.revision !== revision || row.name !== name ||
      row.provider !== provider || row.status !== status || row.credentialsUnavailable !== credentialsUnavailable) return
  const unlock = lockRow(target, 'saving', current)
  try {
    const operation = 'channel-delete-' + id
    if (!await channelRequest(target, () => deleteNotifyConfig(id, revision), 'common.deleteFailed', { operation }) || !current()) return
    feedback.success(t('common.deleteSuccess'), operation)
    if (selectedNotifyId.value === id && selectedNotify.value?.revision === revision) selectedNotifyId.value = ''
    await loadNotifyConfigList()
  } finally {
    unlock()
  }
}
</script>

<style scoped>
.notify-version {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
  color: var(--el-color-warning-dark-2);
}
/* 通知配置左右分栏布局 */
.notify-container {
  display: grid;
  grid-template-columns: clamp(240px, 25%, 340px) minmax(0, 1fr);
  gap: var(--ui-gap);
}

.notify-list, .notify-detail {
  min-width: 0;
  min-height: 0;
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
}

.notify-list {
  display: flex;
  flex-direction: column;
}

.notify-list:only-child {
  grid-column: 1 / -1;
}

.notify-list-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px;
  border-bottom: 1px solid var(--el-border-color-light);
}

.notify-list-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--ui-text);
}

.notify-count {
  font-size: 13px;
  padding: 2px 8px;
  border-radius: 6px;
  background: hsl(var(--muted));
  color: var(--ui-muted);
}

.notify-list-content {
  flex: 1;
  overflow-y: auto;
  padding: 8px;
  max-height: max(360px, calc(100dvh - 320px));
}

.notify-list-content:focus-visible {
  outline: 2px solid var(--el-color-primary);
  outline-offset: -2px;
}

.notify-list-content :deep(.el-empty__description) {
  max-width: 100%;
  overflow-wrap: anywhere;
}

.notify-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-right: 12px;
  border-radius: 8px;
  border: 1px solid transparent;
  transition: background-color 0.2s, border-color 0.2s;
  margin-bottom: 4px;
}

.notify-select {
  display: flex;
  align-items: center;
  flex: 1;
  min-width: 0;
  gap: 12px;
  padding: 12px 0 12px 12px;
  font: inherit;
  text-align: left;
  background: transparent;
  border: 0;
  border-radius: 8px;
  cursor: pointer;
}

.notify-item:hover {
  background: var(--el-fill-color-light);
}

.notify-item.active {
  background: var(--el-color-primary-light-9);
  border: 1px solid var(--el-color-primary-light-5);
}

.notify-item-icon {
  flex-shrink: 0;
  width: 36px;
  height: 36px;
  border-radius: 8px;
  background: var(--el-color-primary-light-8);
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--el-color-primary);
}

.notify-item-info {
  flex: 1;
  min-width: 0;
}

.notify-item-name {
  display: block;
  font-size: 14px;
  font-weight: 500;
  color: var(--el-text-color-primary);
  white-space: normal;
  overflow-wrap: anywhere;
}

.notify-item-provider {
  display: block;
  overflow-wrap: anywhere;
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-top: 2px;
}

.notify-item-warning {
  display: block;
  font-size: 12px;
  color: var(--el-color-warning-dark-2);
}

.notify-credentials {
  margin-bottom: 16px;
}

.notify-detail {
  padding: clamp(16px, 2vw, 28px);
  overflow-wrap: anywhere;
}

.notify-detail-header {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 24px;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--el-border-color-light);
}

.notify-detail-title {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 12px;
  font-size: 18px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.notify-detail-meta {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.notify-detail-title svg {
  flex-shrink: 0;
}

.notify-detail-section {
  margin-bottom: 24px;
}

.section-title {
  font-size: 14px;
  font-weight: 500;
  color: var(--el-text-color-primary);
  margin-bottom: 12px;
}

.info-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(180px, 100%), 1fr));
  gap: 16px;
}

.info-item:nth-child(3) {
  grid-column: 1 / -1;
}

.info-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.info-label {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.info-value {
  font-size: 14px;
  color: var(--el-text-color-primary);
}

.notify-preview {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(140px, 100%), 1fr));
  gap: 6px;
}

.notify-detail-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 24px;
  padding-top: 16px;
  border-top: 1px solid var(--el-border-color-light);
}

/* 抽屉样式 */
.provider-option {
  display: flex;
  flex-direction: column;
  padding-block: 8px;
  line-height: 1.5;
  white-space: normal;
  overflow-wrap: anywhere;
}

.provider-name {
  font-size: 14px;
}

.provider-desc {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.form-tip {
  line-height: 1.6;
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-top: 4px;
}

.notify-fields-config {
  width: 100%;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(140px, 100%), 1fr));
  gap: 6px;
}

.notify-fields-config .el-checkbox, .preview-item .el-checkbox {
  margin: 0;
  white-space: normal;
  min-height: 32px;
  height: auto;
}

.drawer-footer {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}

.drawer-footer .el-button, .notify-detail-actions .el-button {
  margin-left: 0;
}

.notify-detail-actions :deep(.el-button > span) {
  gap: 6px;
}

@media (max-width: 900px) {
  .notify-container {
    grid-template-columns: minmax(0, 1fr);
  }
  .notify-list:not(:only-child) .notify-list-content {
    max-height: 34dvh;
  }
  .info-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .notify-detail-section {
    margin-bottom: 16px;
  }
  .notify-detail-actions .el-button {
    padding-inline: 10px;
  }
}
</style>
