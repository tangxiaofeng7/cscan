<template>
  <div class="ai-config-page">
    <PageHeading :title="$t('navigation.aiConfig')">
      <el-button @click="handleFetchModels" :disabled="!ready || saving" :loading="fetchingModels">
        {{ $t('aiConfig.getModels') }}
      </el-button>
      <el-button @click="handleTest" :disabled="!ready || saving" :loading="testing">
        {{ $t('aiConfig.testConnection') }}
      </el-button>
      <el-button type="primary" @click="handleSave" :disabled="!ready || saving" :loading="saving">
        {{ t(hasFeedbackError('ai-settings') ? 'feedback.saveAgain' : 'aiConfig.saveConfig') }}
      </el-button>
    </PageHeading>
    <el-alert v-if="denied" :title="t('error.forbidden')" type="warning" show-icon :closable="false" />
    <el-alert v-else-if="disabled" :title="t('aiConfig.disabled')" type="warning" show-icon :closable="false" />
    <ReadFailure v-else-if="failed || (reloadMessage && !loading)" :message="reloadMessage ? t(reloadMessage) : ''" @retry="loadConfig()" />
    <el-card v-else v-loading="loading">

      <el-alert type="info" :closable="false" show-icon style="margin-bottom: var(--ui-gap)">
        <template #title>{{ $t('aiConfig.alertDescription') }}</template>
      </el-alert>

      <el-form v-if="ready" label-position="top" :disabled="saving">
        <el-form-item :label="$t('aiConfig.protocolType')">
          <el-radio-group v-model="form.protocol">
            <el-radio-button v-for="p in AI_PROTOCOLS" :key="p.value" :value="p.value">
              {{ p.label }}
            </el-radio-button>
          </el-radio-group>
        </el-form-item>

        <el-form-item :label="$t('aiConfig.serverAddress')">
          <el-input v-model="form.baseUrl" placeholder="http://127.0.0.1:8045" />
          <div class="hint-secondary" style="margin-top: 4px">{{ protocolHint(form.protocol) }}</div>
        </el-form-item>

        <el-form-item :label="$t('aiConfig.apiKey')">
          <el-input :key="keyInputVersion" v-model="form.apiKey" :disabled="saving || form.clearApiKey" autocomplete="new-password"
            :placeholder="saved.hasKey ? (english ? 'Configured. Leave blank to keep it.' : '已配置，留空保留原密钥') : $t('aiConfig.apiKeyPlaceholder')" show-password />
          <template v-if="saved.hasKey">
            <el-checkbox v-model="form.clearApiKey" @change="handleClearKey">
              {{ english ? 'Remove the stored key on save' : '保存时清除原密钥' }}
            </el-checkbox>
            <div class="hint-secondary">{{ keyHint }}</div>
          </template>
        </el-form-item>

        <el-form-item :label="$t('aiConfig.model')">
          <el-select v-model="form.model" :placeholder="$t('aiConfig.selectModel')" style="width: 100%" allow-create filterable>
            <el-option v-for="m in availableModels" :key="m" :label="m" :value="m" />
          </el-select>
          <div class="hint-secondary" style="margin-top: 4px">{{ $t('aiConfig.modelHint') }}</div>
        </el-form-item>

        <el-form-item :label="$t('aiConfig.lastUpdate')">
          <span class="text-secondary">{{ form.updateTime || $t('aiConfig.notSaved') }}</span>
        </el-form-item>
      </el-form>
    </el-card>
  </div>
</template>

<script setup>
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readConfig, successfulResponse } from '@/composables/useReadState'
import PageHeading from '@/components/common/PageHeading.vue'
import { ref, reactive, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { feedback, hasFeedbackError } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import { responseCode, showSaveError, useAdminAccess } from './settings/saveFeedback'
import { getAIConfig, saveAIConfig, getSavedAIModels, testSavedAIConnection } from '@/api/ai'
import { AI_PROTOCOLS, DEFAULT_AI_CONFIG, testConnection, protocolHint, fetchModels } from '@/utils/aiClient'

const { t, locale } = useI18n()
const english = computed(() => locale.value.startsWith('en'))

const { ready: loaded, loading, failed, run, invalidate } = useReadState()
const disabled = ref(false)
const reloadMessage = ref('')
const ready = computed(() => loaded.value && !disabled.value && !reloadMessage.value)
const saving = ref(false)
const testing = ref(false)
const fetchingModels = ref(false)
const availableModels = ref([])

const form = reactive({ ...DEFAULT_AI_CONFIG, clearApiKey: false, updateTime: '' })
const saved = reactive({ id: '', revision: '', hasKey: false, baseUrl: '', protocol: '' })
let conflict = null
const targetChanged = computed(() => saved.baseUrl !== form.baseUrl || saved.protocol !== form.protocol)
const keepSavedKey = computed(() => saved.hasKey && !form.clearApiKey && !form.apiKey.trim())
const keyHint = computed(() => {
  if (form.clearApiKey) return t('aiConfig.skipSavedKey')
  return t(targetChanged.value ? 'aiConfig.targetChanged' : 'aiConfig.useSavedKey')
})
const keyInputVersion = ref(0)
watch(() => [form.protocol, form.baseUrl], () => {
  keyInputVersion.value++
  form.apiKey = ''
  form.clearApiKey = false
}, { flush: 'sync' })
// 保留用户当前选择，清除其他服务或凭据返回的候选项。
watch(() => [form.protocol, form.baseUrl, form.apiKey, form.clearApiKey], () => {
  availableModels.value = form.model ? [form.model] : []
}, { flush: 'sync' })

function handleClearKey(clear) {
  if (clear) {
    keyInputVersion.value++
    form.apiKey = ''
  }
}

function missingKeyForAction() {
  const issue = keyInputIssue()
  if (issue) {
    feedback.warning(t(issue))
    return true
  }
  if (targetChanged.value && keepSavedKey.value) {
    feedback.warning(keyHint.value)
    return true
  }
  return false
}

// 修改、重新读取或保存配置后，上一次获取模型和测试连接的回执都已过期。
let revision = 0
function invalidateActions() {
  ++revision
  fetchingModels.value = false
  testing.value = false
}
watch(form, invalidateActions, { flush: 'sync' })

function resetConfig() {
  keyInputVersion.value++
  Object.assign(form, DEFAULT_AI_CONFIG, { clearApiKey: false, updateTime: '' })
  Object.assign(saved, { id: '', revision: '', hasKey: false, baseUrl: '', protocol: '' })
  availableModels.value = []
}

const access = useAdminAccess(useUserStore(), '/ai-config', () => {
  invalidate()
  invalidateActions()
  saving.value = false
  disabled.value = false
  reloadMessage.value = ''
  conflict = null
  resetConfig()
})
const denied = access.denied

onMounted(() => loadConfig())

const validId = value => typeof value === 'string' && /^[0-9a-f]{24}$/.test(value)
const validRevision = value => value === 'initial' || validId(value)

function validSettings(data) {
  if (data.status !== 'enable' || !AI_PROTOCOLS.some(item => item.value === data.protocol) ||
      !['baseUrl', 'model', 'apiKey'].every(key => typeof data[key] === 'string') ||
      typeof data.hasApiKey !== 'boolean' || (data.updateTime !== undefined && typeof data.updateTime !== 'string')) return false
  if (data.id === '' && data.revision === '') return !data.baseUrl && !data.model && !data.apiKey && !data.hasApiKey
  return validId(data.id) && validRevision(data.revision)
}

function matchesSave(data, expected) {
  return validId(data.id) && (!expected.id || expected.id === data.id) && data.revision === expected.revision &&
    data.protocol === expected.protocol && data.baseUrl === expected.baseUrl && data.model === expected.model &&
    data.hasApiKey === expected.hasApiKey && data.apiKey === ''
}

function requireReload(message) {
  if (message === 'aiConfig.saveConflict' || message === 'aiConfig.savedConfigChanged') {
    conflict = { id: saved.id, revision: saved.revision }
  }
  invalidateActions()
  invalidate()
  resetConfig()
  reloadMessage.value = message
}

function loadConfig(expected) {
  if (!access.active() || disabled.value || loading.value || (saving.value && !expected)) return false
  invalidateActions()
  form.apiKey = ''
  return access.read(run, () => getAIConfig({ silentError: true }), res => {
    const data = readConfig(res.data)
    if (data.status === 'disable') {
      resetConfig()
      disabled.value = true
      reloadMessage.value = ''
      conflict = null
      return
    }
    if (!validSettings(data) || (conflict && data.id === conflict.id && data.revision === conflict.revision) ||
        (expected && !matchesSave(data, expected))) {
      throw new TypeError('Invalid settings')
    }
    disabled.value = false
    reloadMessage.value = ''
    conflict = null
    Object.assign(saved, {
      id: data.id, revision: data.revision, hasKey: data.hasApiKey || !!data.apiKey,
      baseUrl: data.baseUrl, protocol: data.protocol
    })
    Object.assign(form, {
      protocol: data.protocol, baseUrl: data.baseUrl, model: data.model,
      apiKey: '', clearApiKey: false, updateTime: data.updateTime || ''
    })
    availableModels.value = data.model ? [data.model] : []
  }, () => {
    resetConfig()
    if (expected) reloadMessage.value = 'aiConfig.saveUnconfirmed'
  })
}

async function runSavedAction(action) {
  const { id, revision: version } = saved
  if (!validId(id) || !validRevision(version)) return requireReload('aiConfig.savedConfigChanged')
  const { protocol, baseUrl, model } = form
  try {
    const res = await action({ id, revision: version, protocol, baseUrl, model })
    if (!successfulResponse(res)) throw res
    // 成功回执是扁平结构。错误字段或嵌套结果即使附带成功码，也不能确认成功。
    const fields = action === getSavedAIModels ? ['code', 'msg', 'models'] : ['code', 'msg']
    if (!Object.keys(res).every(key => fields.includes(key)) ||
        (Object.hasOwn(res, 'msg') && typeof res.msg !== 'string')) {
      throw Object.assign(new Error('Invalid settings receipt'), { reason: 'INVALID_RESPONSE' })
    }
    return res.models
  } catch (error) {
    // 上游拒绝只看 status。控制台撤权必须清除同一会话中后来输入的草稿。
    if (!access.active()) return
    const code = responseCode(error)
    if (code === 401 || code === 403) return access.revoke()
    if (code === 409 && !saving.value && ready.value && saved.id === id && saved.revision === version) {
      return requireReload('aiConfig.savedConfigChanged')
    }
    throw error
  }
}

function actionErrorKey(error, action) {
  const reason = error?.reason ?? error?.code
  if (reason === 'NO_MODEL') return 'aiConfig.modelRequired'
  if (['TIMEOUT', 'ECONNABORTED', 'ETIMEDOUT'].includes(reason)) return 'error.requestTimeout'
  if (reason === 'ERR_NETWORK') return 'error.networkError'
  if (reason === 'NETWORK') return keepSavedKey.value ? 'aiConfig.serverCannotConnect' : 'aiConfig.cannotConnect'
  if (reason === 'INVALID_URL') return 'aiConfig.invalidServiceUrl'
  if (reason === 'BLOCKED_TARGET') return 'aiConfig.blockedTarget'
  if (reason === 'HTTP' && [401, 403].includes(error.status)) {
    return action === 'models' ? 'aiConfig.modelsDenied' : 'aiConfig.connectionDenied'
  }
  if (action === 'test') return 'aiConfig.connectionFailed'
  if (reason === 'EMPTY') return 'aiConfig.noModels'
  if (reason === 'INVALID_RESPONSE' || [404, 405].includes(error?.status)) return 'aiConfig.modelsUnavailable'
  return 'aiConfig.fetchModelsFailed'
}

function maskedCredential(value) {
  return /^(?:\*{4}|[!-~]{4}\*{4}[!-~]{4}|<redacted>)$|^\[redacted\](?:\s|$)/i.test(value.trim())
}

function validModelOption(id) {
  if (typeof id !== 'string' || !id || id !== id.trim()) return false
  const key = form.apiKey.trim()
  const safe = value => !!value.trim() && !maskedCredential(value) && !(key && value.includes(key)) &&
    !/[\p{Cc}\p{Cs}<>|]|\[redacted\]|\bbearer\s+|\b(?:authorization|api[-_]?key|token|password)\s*[:=]/iu.test(value)
  // 与服务端一致，检查每层文本。两次解码后仍有百分号的标识不可安全展示。
  let value = id
  try {
    for (let depth = 0; value.includes('%'); depth++) {
      if (depth === 2 || !safe(value)) return false
      value = decodeURIComponent(value)
    }
    return safe(value)
  } catch {
    return false
  }
}

async function handleFetchModels() {
  if (!access.active() || !ready.value || saving.value || fetchingModels.value) return
  if (missingKeyForAction()) return
  if (!form.baseUrl) {
    feedback.warning(t('aiConfig.pleaseConfigBaseUrl'))
    return
  }

  const request = revision
  fetchingModels.value = true
  try {
    const models = keepSavedKey.value ? await runSavedAction(getSavedAIModels) : await fetchModels(form)
    if (!access.active() || request !== revision || !ready.value) return
    if (!Array.isArray(models) || !models.every(validModelOption) || new Set(models).size !== models.length) {
      return feedback.error(t('aiConfig.modelsUnavailable'))
    }
    if (!models.length) return feedback.error(t('aiConfig.noModels'))
    availableModels.value = form.model && !models.includes(form.model) ? [form.model, ...models] : models
    feedback.success(t('aiConfig.modelsLoaded', { count: models.length }))
  } catch (e) {
    if (!access.active() || request !== revision || !ready.value) return
    feedback.error(t(actionErrorKey(e, 'models')))
  } finally {
    if (request === revision) fetchingModels.value = false
  }
}

function keyInputIssue() {
  if (form.apiKey === '') return ''
  if (form.clearApiKey) return 'aiConfig.keyChoiceConflict'
  return /\p{Cc}/u.test(form.apiKey) || !form.apiKey.trim() || maskedCredential(form.apiKey)
    ? 'aiConfig.invalidKeyInput' : ''
}

async function handleSave() {
  if (!access.active() || !ready.value || saving.value) return
  if (missingKeyForAction()) return
  if (!form.baseUrl) {
    feedback.warning(t('aiConfig.pleaseConfigBaseUrl'))
    return
  }

  invalidateActions()
  const request = revision
  saving.value = true
  const fields = {
    id: saved.id, revision: saved.revision,
    protocol: form.protocol, baseUrl: form.baseUrl, model: form.model
  }
  const hasApiKey = !form.clearApiKey && (saved.hasKey || form.apiKey !== '')
  try {
    const res = await saveAIConfig({ ...fields, apiKey: form.apiKey, clearApiKey: form.clearApiKey })
    if (!access.active()) return
    if ([401, 403].includes(responseCode(res))) return access.revoke()
    if (request !== revision || !ready.value) return
    if (responseCode(res) === 409) return requireReload('aiConfig.saveConflict')
    if (successfulResponse(res)) {
      if (!validId(res.revision) || res.revision === fields.revision || typeof res.msg !== 'string' || Object.hasOwn(res, 'data')) {
        return requireReload('aiConfig.saveUnconfirmed')
      }
      if (await loadConfig({ ...fields, revision: res.revision, hasApiKey }) && access.active() && ready.value) {
        feedback.success(t('aiConfig.saveSuccess'), 'ai-settings')
      }
    } else {
      showSaveError(t, res, { fallback: 'aiConfig.saveFailed', operation: 'ai-settings' })
    }
  } catch (e) {
    if (!access.active()) return
    if ([401, 403].includes(responseCode(e))) return access.revoke()
    if (request !== revision || !ready.value) return
    if (responseCode(e) === 409) return requireReload('aiConfig.saveConflict')
    showSaveError(t, e, { fallback: 'aiConfig.saveFailed', operation: 'ai-settings' })
  } finally {
    saving.value = false
  }
}

async function handleTest() {
  if (!access.active() || !ready.value || saving.value || testing.value) return
  if (missingKeyForAction()) return
  if (!form.baseUrl) {
    feedback.warning(t('aiConfig.pleaseConfigBaseUrl'))
    return
  }
  if (keepSavedKey.value && !form.model?.trim()) {
    feedback.warning(t('aiConfig.modelRequired'))
    return
  }

  const request = revision
  testing.value = true
  try {
    if (keepSavedKey.value) await runSavedAction(testSavedAIConnection)
    else await testConnection(form)
    if (!access.active() || request !== revision || !ready.value) return
    feedback.success(t('aiConfig.connectionSuccess'))
  } catch (e) {
    if (!access.active() || request !== revision || !ready.value) return
    feedback.error(t(actionErrorKey(e, 'test')))
  } finally {
    if (request === revision) testing.value = false
  }
}
</script>

<style scoped>
.ai-config-page .el-form {
  max-width: 720px;
}
.hint-secondary {
  line-height: 1.6;
  overflow-wrap: anywhere;
}
</style>
