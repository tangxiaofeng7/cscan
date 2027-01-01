<template>
  <div class="registration-config-page">
    <PageHeading :title="$t('settings.registration.title')" :description="$t('settings.registration.description')" />
    <el-card shadow="never" v-loading="loading">
      <el-alert v-if="restricted" :title="restricted === 'denied' ? t('error.forbidden') : notice('restricted')" type="error" show-icon :closable="false" />
      <ReadFailure v-else-if="failed" @retry="loadConfig" />
      <section v-else-if="ready" class="registration-options">
        <p v-if="!configured">{{ t('accountFeedback.notConfigured') }}</p>
        <div class="option">
          <UserRoundPlus aria-hidden="true" :size="20" />
          <div>
            <strong>{{ $t('settings.registration.enabled') }}</strong>
            <p>{{ config.enabled ? $t('settings.registration.enabledHint') : $t('settings.registration.disabledHint') }}</p>
          </div>
          <ActionMark :show="actions.has('enabled')" />
          <el-switch
            :loading="pendingField === 'enabled'"
            :model-value="config.enabled"
            :disabled="saving"
            :aria-label="$t('settings.registration.enabled')"
            @change="value => handleSave('enabled', value)"
          />
        </div>
        <div class="option">
          <ShieldCheck aria-hidden="true" :size="20" />
          <div>
            <strong>{{ $t('settings.registration.requireApproval') }}</strong>
            <p>{{ config.requireApproval ? $t('settings.registration.requireApprovalHint') : $t('settings.registration.noApprovalHint') }}</p>
          </div>
          <ActionMark :show="actions.has('requireApproval')" />
          <el-switch
            :loading="pendingField === 'requireApproval'"
            :model-value="config.requireApproval"
            :disabled="!config.enabled || saving"
            :aria-label="$t('settings.registration.requireApproval')"
            @change="value => handleSave('requireApproval', value)"
          />
        </div>
        <p v-if="config.updateTime" class="update-time"><Clock3 :size="14" />{{ $t('common.updateTime') }} {{ config.updateTime }}</p>
      </section>
    </el-card>
  </div>
</template>

<script setup>
import { useActionFeedback } from '@/composables/useActionFeedback'
import ActionMark from '@/components/common/ActionMark.vue'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { successfulResponse, useReadState } from '@/composables/useReadState'
import { UserRoundPlus, ShieldCheck, Clock3 } from 'lucide-vue-next'
import { ref, onMounted, onScopeDispose, watch } from 'vue'
import { clearFeedback, feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { getRegistrationConfig, saveRegistrationConfig } from '@/api/auth'
import { useUserStore } from '@/stores/user'
import { responseCode, showSaveError } from './saveFeedback'

const actions = useActionFeedback()
const { t } = useI18n()
const { t: notice } = useI18n({
  useScope: 'local',
  messages: {
    'zh-CN': {
      restricted: '登录状态或权限已变化，已清除本页配置。请确认权限后重新进入。',
      conflict: '注册配置已变更，本次修改未保存。正在重新读取，请核对后再操作。',
      changed: '回读时发现配置版本已变化，已显示最新读取的设置，请核对。'
    },
    'en-US': {
      restricted: 'Your session or permissions changed. Check your access and reopen this page.',
      conflict: 'Registration settings changed. Your change was not saved. Review the settings after they reload.',
      changed: 'The version changed during verification. Review the latest settings shown here.'
    }
  }
})

const user = useUserStore()
const config = ref(null)
const configured = ref(false)
const saving = ref(false)
const pendingField = ref('')
const restricted = ref('')
const { loading, failed, ready, run, invalidate } = useReadState()
let revision
let versionRequired = false
let generation = 0
let disposed = false

onMounted(loadConfig)
onScopeDispose(() => { disposed = true })
const allowed = () => user.canAccess('/registration-config', true)
watch([() => user.token, () => user.userId, () => user.role, () => user.loginSessionId, () => user.loginRevision,
  allowed], () => restrict(), { flush: 'sync' })

function clearConfig() {
  config.value = null
  configured.value = false
  revision = undefined
}

function restrict(code) {
  actions.clear()
  ++generation
  invalidate()
  clearConfig()
  restricted.value = code === 403 ? 'denied' : 'restricted'
}

function current(id) {
  if (disposed || id !== generation || restricted.value) return false
  if (!allowed()) {
    restrict(403)
    return false
  }
  if (user.isCurrentLogin?.() === false) {
    restrict()
    return false
  }
  return true
}

function issuedRevision(value) {
  return typeof value === 'string' && /^[0-9a-f]{24}$/.test(value)
}

function readSnapshot(res) {
  const data = res.config
  if (typeof data?.enabled !== 'boolean' || typeof data.requireApproval !== 'boolean' ||
      (data.updateTime !== undefined && typeof data.updateTime !== 'string') ||
      (res.configured !== undefined && typeof res.configured !== 'boolean')) {
    throw new Error('Incomplete registration settings')
  }
  // Only an older server may omit revision. Never fall back to an unconditional
  // write after receiving a versioned response, even if the next read is broken.
  if (Object.hasOwn(res, 'revision')) versionRequired = true
  const exists = res.configured ?? (res.revision !== 'absent')
  if (versionRequired && (res.revision === 'absent'
    ? exists || data.enabled || !data.requireApproval
    : !exists || (res.revision !== 'legacy' && !issuedRevision(res.revision)))) {
    throw new Error('Invalid registration revision')
  }
  return { config: data, configured: exists, revision: res.revision }
}

function applySnapshot(snapshot) {
  config.value = snapshot.config
  configured.value = snapshot.configured
  revision = snapshot.revision
}

function sameSettings(left, right) {
  return left.enabled === right.enabled && left.requireApproval === right.requireApproval
}

function loadConfig() {
  // A separate refresh supersedes any earlier save and its verification read.
  ++generation
  return readConfig()
}

function readConfig(receipt, operation) {
  const id = generation
  if (!current(id)) return false
  return run(async () => {
    try {
      // 读取失败由页内告警或重试入口呈现，会话失效仍由拦截器处理。
      const res = await getRegistrationConfig({ silentError: true })
      if (!successfulResponse(res)) throw res
      return res
    } catch (error) {
      if (current(id)) {
        const code = responseCode(error)
        if ([401, 403].includes(code)) restrict(code)
        else if (receipt) showSaveError(t, error, { operation })
      }
      throw error
    }
  }, res => {
    if (!current(id)) return
    const snapshot = readSnapshot(res)
    if (receipt && receipt.revision === snapshot.revision &&
        (!sameSettings(receipt.config, snapshot.config) || receipt.config.updateTime !== snapshot.config.updateTime)) {
      throw new Error('Inconsistent registration readback')
    }
    applySnapshot(snapshot)
  }, clearConfig)
}

async function handleSave(field, value) {
  const id = generation
  if (!current(id) || !ready.value || saving.value ||
      !['enabled', 'requireApproval'].includes(field) || typeof value !== 'boolean' ||
      config.value[field] === value || (field === 'requireApproval' && !config.value.enabled)) return
  const { enabled, requireApproval } = config.value
  const next = { enabled, requireApproval, [field]: value }
  if (revision !== undefined) next.revision = revision
  saving.value = true
  const operation = 'registration-' + field
  actions.reset(field)
  pendingField.value = field
  try {
    const res = await saveRegistrationConfig(next)
    if (!current(id)) return
    if (!successfulResponse(res)) throw res
    const receipt = readSnapshot(res)
    if (!receipt.configured || !sameSettings(receipt.config, next) ||
        (versionRequired && (!issuedRevision(receipt.revision) || receipt.revision === next.revision))) {
      throw new Error('Invalid registration save receipt')
    }
    if (versionRequired) {
      if (!await readConfig(receipt, operation) || !current(id)) return
      if (receipt.revision !== revision) {
        feedback.warning(notice('changed'), operation)
        return
      }
    } else {
      applySnapshot(receipt)
    }
    clearFeedback(operation)
    actions.done(field, t('feedback.scopeSaved', { name: t('settings.registration.' + field) }))
  } catch (error) {
    if (!current(id)) return
    const code = responseCode(error)
    if ([401, 403].includes(code)) return restrict(code)
    if (code === 409) feedback.warning(notice('conflict'), operation)
    else showSaveError(t, error, { reloading: true, operation })
    await readConfig()
  } finally {
    saving.value = false
    pendingField.value = ''
  }
}
</script>

<style scoped>
.option {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto auto;
  gap: var(--ui-gap);
  align-items: center;
  padding-block: var(--ui-gap);
  font-size: 14px;
  color: var(--ui-text);
}
.option:first-child { padding-top: 4px; }
.option strong { font-size: 15px; font-weight: 550; }
.option svg { color: var(--ui-muted); }
.option + .option {
  border-top: 1px solid var(--ui-border);
}
.option .el-switch {
  flex: none;
}
.option p {
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--ui-muted);
  line-height: 1.6;
}

.update-time {
  border-top: 1px solid var(--ui-border);
  display: flex;
  align-items: center;
  gap: 8px;
  padding-top: 16px;
  font-size: 13px;
  color: var(--ui-muted);
}
</style>
