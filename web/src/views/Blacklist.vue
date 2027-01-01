<template>
  <div class="blacklist-page">
    <PageHeading :title="$t('blacklist.globalBlacklist')" :description="$t('blacklist.configDesc')" />
    <ReadFailure v-if="failed" @retry="loadBlacklistConfig" />
    <el-card v-else v-loading="loading">

      <div v-if="ready" class="blacklist-content">
        <p v-if="!user.isAdmin">{{ t('common.adminReadOnly') }}</p>
        <h2>{{ $t('blacklist.blacklistRules') }}</h2>
        <p id="blacklist-scope">{{ $t('blacklist.globalRulesHint') }}</p>

        <!-- 支持的规则类型 -->
        <div class="rule-types">
          <span class="rule-label">{{ $t('blacklist.supportedRuleTypes') }}</span>
          <span class="rule-example"><el-tag type="info" effect="plain">*.gov</el-tag>{{ $t('blacklist.domain') }}</span>
          <span class="rule-example"><el-tag type="info" effect="plain">*cdn*</el-tag>{{ $t('blacklist.keyword') }}</span>
          <span class="rule-example"><el-tag type="info" effect="plain">192.168.1.1</el-tag>IP</span>
          <span class="rule-example"><el-tag type="info" effect="plain">10.0.0.0/8</el-tag>CIDR</span>
        </div>

        <!-- 规则编辑区域 -->
        <div class="rules-editor">
          <el-input
            v-model="blacklistRules"
            type="textarea"
            :rows="12"
            :aria-label="$t('blacklist.blacklistRules')"
            :aria-invalid="ruleErrors ? 'true' : undefined"
            :aria-describedby="ruleErrors ? 'blacklist-errors blacklist-scope' : 'blacklist-scope'"
            :placeholder="$t('blacklist.rulesPlaceholder')"
            class="rules-textarea"
            :disabled="!user.isAdmin || saving || checking"
            @input="ruleErrors = null"
          />
          <div v-if="ruleErrors" id="blacklist-errors" class="is-error" role="alert">
            <div v-if="ruleErrors.invalid.length">{{ t('blacklist.invalidLines', { lines: ruleErrors.invalid.join(', ') }) }}</div>
            <div v-if="ruleErrors.duplicate.length">{{ t('blacklist.duplicateLines', { lines: ruleErrors.duplicate.join(', ') }) }}</div>
          </div>
        </div>

        <el-alert v-if="conflict" id="blacklist-conflict" type="warning" :closable="false"
          :title="t('blacklist.editConflict')" />
        <!-- 操作按钮 -->
        <div class="actions">
          <InlineFeedback v-if="!conflict && !ruleErrors" v-bind="status" />
          <el-switch
            v-model="blacklistEnabled"
            :aria-label="$t('blacklist.globalBlacklist')"
            :active-text="$t('common.enable')"
            :inactive-text="$t('common.disable')"
            :disabled="!user.isAdmin || saving || checking"
          />
          <el-button v-if="user.isAdmin && unconfirmed" type="primary" @click="verifySave" :loading="checking">
            {{ t('feedback.verify') }}
          </el-button>
          <el-button v-else-if="user.isAdmin" type="primary" @click="saveBlacklist" :loading="saving" :disabled="conflict">
            {{ t(saveError ? 'feedback.saveAgain' : 'blacklist.saveRules') }}
          </el-button>
        </div>
      </div>
    </el-card>
  </div>
</template>

<script setup>
import { useSaveStatus } from '@/composables/useSaveStatus'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { useUserStore } from '@/stores/user'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readConfig, successfulResponse } from '@/composables/useReadState'
import { ref, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import PageHeading from '@/components/common/PageHeading.vue'
import request from '@/api/request'

const { t } = useI18n()
const user = useUserStore()
const { ready, loading, failed, run } = useReadState()
const saving = ref(false)
const checking = ref(false)
const unconfirmed = ref(false)
const blacklistRules = ref('')
const blacklistEnabled = ref(true)
const ruleErrors = ref(null)
const conflict = ref(false)
const { status, confirm, reset, error: saveError } = useSaveStatus(() => [blacklistRules.value, blacklistEnabled.value], saving)
// A fresh edit replaces the pending draft. A check never submits or overwrites it.
watch([blacklistRules, blacklistEnabled], () => { unconfirmed.value = false }, { flush: 'sync' })
let revision

function validRevision(value) {
  return typeof value === 'string' && value.length > 0 && value.trim() === value
}

function readRuleErrors(res) {
  const errors = res?.data?.errors
  if (res?.code !== 400 || !Array.isArray(errors) || !errors.length) return null
  const lineCount = blacklistRules.value.split('\n').length
  const groups = { invalid: [], duplicate: [] }
  let previous = 0
  for (const issue of errors) {
    if (!Number.isSafeInteger(issue?.line) || issue.line <= previous || issue.line > lineCount ||
        !['invalid', 'duplicate'].includes(issue.reason)) return null
    groups[issue.reason].push(issue.line)
    previous = issue.line
  }
  return groups
}

function readSettings(res) {
  const config = readConfig(res.data)
  if (typeof config.rules !== 'string' || !['enable', 'disable'].includes(config.status) ||
      (Object.hasOwn(config, 'revision') && !validRevision(config.revision))) {
    throw new TypeError('Invalid blacklist settings')
  }
  return config
}

function loadBlacklistConfig() {
  return run(() => request.post('/blacklist/config/get', {}), res => {
    const config = readSettings(res)
    unconfirmed.value = false
    revision = config.revision
    conflict.value = false
    blacklistRules.value = config.rules
    blacklistEnabled.value = config.status === 'enable'
    reset()
  })
}

function markUnconfirmed() {
  unconfirmed.value = true
  saveError.value = t('feedback.notConfirmed')
}

async function verifySave() {
  if (!user.isAdmin || !ready.value || !unconfirmed.value || checking.value || saving.value) return
  checking.value = true
  try {
    const res = await request.post('/blacklist/config/get', {}, { silentError: true })
    if (!ready.value || !user.isAdmin || !unconfirmed.value) return
    if (!successfulResponse(res)) throw new Error('Read failed')
    const config = readSettings(res)
    if (revision !== undefined && config.revision === undefined) throw new Error('Missing revision')
    unconfirmed.value = false
    if (config.rules === blacklistRules.value && (config.status === 'enable') === blacklistEnabled.value) {
      revision = config.revision
      confirm()
    } else if (config.revision !== revision) {
      conflict.value = true
    } else {
      saveError.value = t('feedback.notApplied')
    }
  } catch (error) {
    if (ready.value && user.isAdmin && unconfirmed.value && !error?.sessionExpiredHandled) {
      saveError.value = t('feedback.verifyFailed')
    }
  } finally {
    checking.value = false
  }
}

async function saveBlacklist() {
  if (!user.isAdmin || !ready.value || saving.value || checking.value || unconfirmed.value || conflict.value) return
  saveError.value = ''
  saving.value = true
  ruleErrors.value = null
  const expected = revision
  try {
    const res = await request.post('/blacklist/config/save', {
      ...(expected === undefined ? {} : { revision: expected }),
      rules: blacklistRules.value,
      status: blacklistEnabled.value ? 'enable' : 'disable'
    }, { silentError: true })
    if (!ready.value || expected !== revision) return
    if (res?.code === 409 || res?.data?.code === 409) {
      conflict.value = true
    } else if (successfulResponse(res)) {
      const next = res.data?.revision
      if (expected !== undefined || next !== undefined) {
        if (!validRevision(next) || next === expected || next === 'initial') {
          markUnconfirmed()
          return
        }
        revision = next
      }
      confirm()
    } else {
      ruleErrors.value = readRuleErrors(res)
      if (!ruleErrors.value) saveError.value = t('feedback.failed')
    }
  } catch (error) {
    if (ready.value && !error?.sessionExpiredHandled) markUnconfirmed()
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  loadBlacklistConfig()
})
</script>

<style scoped>

.blacklist-content {
  max-width: 100%;
}

.blacklist-content h2 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
  color: var(--ui-text);
}

#blacklist-scope {
  margin: 6px 0 var(--ui-gap);
  font-size: 13px;
  color: var(--ui-muted);
  line-height: 1.6;
}

.rule-types {
  display: flex;
  align-items: center;
  gap: 8px 16px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}

.rule-label {
  font-size: 13px;
  color: var(--el-text-color-secondary);
}

.rule-example {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--ui-muted);
}

.rules-editor {
  margin-bottom: 20px;
}

#blacklist-errors {
  margin-top: 8px;
  color: var(--el-color-danger);
  font-size: 13px;
  line-height: 1.6;
  overflow-wrap: anywhere;
}

.rules-textarea :deep(.el-textarea__inner) {
  min-height: clamp(180px, 32dvh, 460px);
  font-family: 'Monaco', 'Menlo', 'Ubuntu Mono', 'Consolas', monospace;
  font-size: 13px;
  line-height: 1.6;
  background: var(--el-fill-color-lighter);
  color: var(--el-text-color-primary);
  border: 1px solid var(--el-border-color);
  resize: vertical;
}

.rules-textarea :deep(.el-textarea__inner):focus {
  border-color: var(--el-color-primary);
}

.rules-textarea :deep(.el-textarea__inner)::placeholder {
  color: var(--el-text-color-secondary);
  opacity: 1;
}

.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 12px;
}
.actions .inline-feedback {
  flex: 1 1 180px;
}
@media (max-width: 480px) {
  .actions .inline-feedback {
    position: static;
    flex-basis: 100%;
    min-height: 1.6em;
    justify-content: flex-end;
  }
}
</style>
