<template>
  <div class="space-engine-api-config">
    <PageHeading :title="$t('navigation.spaceEngineApiConfig')" />
    <p v-if="!user.isAdmin">{{ t('common.adminReadOnly') }}</p>
    <el-alert v-if="sessionEnded" type="warning" :closable="false" :title="t('auth.pageCleared')" />
    <ReadFailure v-else-if="failed" @retry="loadConfigs" />
    <el-card v-else shadow="never" v-loading="loading">

      <el-alert type="info" :closable="false" show-icon style="margin-bottom: var(--ui-gap)">
        <template #title>
          {{ $t('spaceEngine.apiConfigTip') || '各平台的配置单独保存。已保存的凭证仅显示掩码。保留掩码可沿用原值，输入新值后保存即可替换。' }}
        </template>
      </el-alert>

      <div v-if="ready" class="platform-cards">
        <el-card
          v-for="platform in platforms"
          :key="platform.key"
          shadow="never"
          class="platform-card"
        >
          <template #header>
            <div class="platform-header">
              <div class="platform-title">
                <span class="platform-name">{{ platform.name }}</span>
                <el-tag v-if="unconfirmed[platform.key]" type="warning" size="small">
                  {{ recoveryText('pending') }}
                </el-tag>
                <el-tag v-else-if="isConfigured(platform.key)" type="success" size="small">
                  {{ $t('spaceEngine.configured') || '已配置' }}
                </el-tag>
                <el-tag v-else type="info" size="small">
                  {{ $t('spaceEngine.notConfigured') || '未配置' }}
                </el-tag>
              </div>
              <el-switch
                v-model="configs[platform.key].status"
                :disabled="busy(platform.key)"
                :aria-label="platform.name + ' ' + $t('common.enabled')"
                active-value="enable"
                inactive-value="disable"
                :active-text="$t('common.enabled') || '启用'"
                inactive-text=""
                inline-prompt
              />
            </div>
          </template>

          <section v-if="unconfirmed[platform.key]" class="card-recovery" :aria-busy="saving[platform.key]">
            <ReadFailure :message="recoveryMessage(platform.key)" @retry="refreshPlatform(platform.key)" />
            <div v-if="canRecover(platform.key)" class="recovery-actions">
              <el-button type="primary" plain @click="recoverDraft(platform.key, 'edit')">
                {{ recoveryText('edit') }}
              </el-button>
              <el-button @click="recoverDraft(platform.key, 'discard')">
                {{ recoveryText('discard') }}
              </el-button>
            </div>
          </section>
          <el-form :disabled="busy(platform.key)" label-position="top" size="default" class="platform-form" :aria-label="platform.name + ' API'">
            <!-- 关联 username 字段：供浏览器自动填充与辅助技术识别凭证输入组 -->
            <input
              type="text"
              v-model="accounts[platform.key]"
              :name="`username-${platform.key}`"
              autocomplete="username"
              class="sr-only-username"
              :aria-label="$t('spaceEngine.account') || '账号'"
            />
            <el-form-item :label="$t('spaceEngine.apiKey') || 'API Key'">
              <el-input
                v-model="configs[platform.key].key"
                :name="`apikey-${platform.key}`"
                :placeholder="platform.keyPlaceholder"
                type="password"
                show-password
                clearable
                autocomplete="new-password"
                data-lpignore="true"
                data-form-type="other"
              />
            </el-form-item>

            <el-form-item
              v-if="platform.key === 'fofa'"
              :label="$t('spaceEngine.apiSecret') || 'API 邮箱/Secret'"
            >
              <el-input
                v-model="configs[platform.key].secret"
                name="apisecret-fofa"
                aria-describedby="email-privacy-hint"
                :placeholder="$t('spaceEngine.fofaSecretPlaceholder')"
                type="password"
                show-password
                clearable
                autocomplete="new-password"
                data-lpignore="true"
                data-form-type="other"
              />
              <p id="email-privacy-hint">{{ t('spaceEngine.emailPrivacyHint') }}</p>
            </el-form-item>

            <el-form-item
              v-if="platform.key === 'fofa'"
              :label="$t('spaceEngine.apiVersion') || 'API 版本'"
            >
              <el-select v-model="configs[platform.key].version" style="width: 100%">
                <el-option
                  v-for="opt in fofaVersionOptions"
                  :key="opt.value"
                  :label="opt.label"
                  :value="opt.value"
                />
              </el-select>
            </el-form-item>

            <!-- 测试结果提示 -->
            <el-form-item v-if="testResults[platform.key].visible" label-width="0">
              <el-alert
                :title="testResults[platform.key].message"
                :type="testResults[platform.key].type"
                :closable="true"
                show-icon
                @close="testResults[platform.key].visible = false"
              />
            </el-form-item>

            <el-form-item label-width="0" class="action-row">
              <el-button
                type="primary"
                :loading="saving[platform.key]"
                @click="handleSave(platform.key)"
              >
                {{ t(actions.has(platform.key) ? 'feedback.saved' : 'common.save') }}
              </el-button>
              <el-button
                :loading="testing[platform.key]"
                @click="handleTest(platform.key)"
              >
                {{ $t('spaceEngine.testConnection') }}
              </el-button>
              <el-button link type="primary" @click="openApiUrl(platform.applyUrl)">
                {{ $t('spaceEngine.applyApi') || '申请 API' }}
              </el-button>
            </el-form-item>
          </el-form>
        </el-card>
      </div>
    </el-card>
  </div>
</template>

<script setup>
import { useActionFeedback } from '@/composables/useActionFeedback'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readList, successfulResponse } from '@/composables/useReadState'
import PageHeading from '@/components/common/PageHeading.vue'
import { reactive, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { clearFeedback, feedback } from '@/utils/feedback'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'

const actions = useActionFeedback()
const { t } = useI18n()
const { t: recoveryText } = useI18n({
  useScope: 'local',
  messages: {
    'zh-CN': {
      pending: '保存待核实',
      conflict: '配置已被其他操作更新，已保留输入。重新加载会用服务器上的最新配置替换当前草稿。',
      checking: '正在核实已保存的配置…',
      missing: '本次未查到配置。请再次重新加载核实。若查到记录，将恢复已保存的值。',
      absent: '连续两次未查到配置。可以保留输入继续编辑，或舍弃草稿。两项操作都不会提交配置。',
      edit: '保留草稿并编辑',
      discard: '舍弃草稿'
    },
    'en-US': {
      pending: 'Save unconfirmed',
      conflict: 'This entry changed elsewhere. Your edits are still here. Reload to replace them with the latest saved settings.',
      checking: 'Checking saved settings…',
      missing: 'No entry found. Retry to verify. If the entry appears, its saved values will replace this draft.',
      absent: 'Two checks found no entry. Keep editing or discard this draft. Neither action submits settings.',
      edit: 'Keep editing',
      discard: 'Discard draft'
    }
  }
})

// 平台定义
const platforms = [
  {
    key: 'fofa',
    name: 'Fofa',
    keyPlaceholder: t('spaceEngine.fofaKeyPlaceholder'),
    applyUrl: 'https://fofa.info/userInfo'
  },
  {
    key: 'hunter',
    name: 'Hunter',
    keyPlaceholder: t('spaceEngine.hunterKeyPlaceholder'),
    applyUrl: 'https://hunter.qianxin.com/home/myInfo'
  },
  {
    key: 'quake',
    name: 'Quake',
    keyPlaceholder: t('spaceEngine.quakeKeyPlaceholder'),
    applyUrl: 'https://quake.360.net/quake/#/personal?tab=message'
  }
]

// Fofa 版本选项（v4 对应 fofa.info，v5 对应 v5.fofa.info）
const fofaVersionOptions = [
  { value: 'v4', label: 'v4 (fofa.info)' },
  { value: 'v5', label: 'v5 (v5.fofa.info)' }
]

// 各平台配置
const configs = reactive({
  fofa: { id: '', key: '', secret: '', version: 'v4', status: 'disable' },
  hunter: { id: '', key: '', secret: '', version: '', status: 'disable' },
  quake: { id: '', key: '', secret: '', version: '', status: 'disable' }
})

// 各平台账号（仅前端持有，不提交后端）：为密码输入提供关联的 username 锚点，便于浏览器自动填充与辅助技术识别
const accounts = reactive({ fofa: '', hunter: '', quake: '' })

// 各平台 UI 状态
const { ready, loading, failed, run, invalidate } = useReadState()
const saving = reactive({ fofa: false, hunter: false, quake: false })
for (const { key } of platforms) {
  watch(() => configs[key], () => actions.reset(key), { deep: true, flush: 'sync' })
}
const testing = reactive({ fofa: false, hunter: false, quake: false })
const testResults = reactive({
  fofa: { visible: false, type: 'success', message: '' },
  hunter: { visible: false, type: 'success', message: '' },
  quake: { visible: false, type: 'success', message: '' }
})

const unconfirmed = reactive({})
const missingReads = reactive({})
const conflicts = reactive({})
const revisionRequired = reactive({})
function resetRecovery(platform) {
  missingReads[platform] = 0
  unconfirmed[platform] = conflicts[platform] = revisionRequired[platform] = false
}
const busy = platform => !user.isAdmin || !!(saving[platform] || testing[platform] || unconfirmed[platform])
const user = useUserStore()
const sessionEnded = ref(false)

// 草稿只属于本次登录及当前页面，离开时同时撤销所有回读和恢复操作。
function clearSession() {
  actions.clear()
  if (sessionEnded.value) return
  sessionEnded.value = true
  invalidate()
  for (const platform of Object.keys(configs)) {
    applyPlatform(platform)
    accounts[platform] = ''
    saving[platform] = testing[platform] = false
    resetRecovery(platform)
    testResults[platform].message = ''
    testResults[platform].visible = false
  }
}
function currentSession() {
  if (!sessionEnded.value && !user.isCurrentLogin()) clearSession()
  return !sessionEnded.value
}
watch([() => user.userId, () => user.loginSessionId, () => user.loginRevision], clearSession, { flush: 'sync' })
onBeforeUnmount(clearSession)
onMounted(loadConfigs)

// 仅凭后端已确认的记录判断是否已配置。
function isConfigured(platform) {
  const cfg = configs[platform]
  return !!cfg.id
}

// 打开申请 API 的外链
function openApiUrl(url) {
  window.open(url, '_blank', 'noopener,noreferrer')
}

function validWriteRevision(value) {
  return typeof value === 'string' && /^[0-9a-f]{24}$/.test(value)
}

function readPlatforms(res) {
  if (!successfulResponse(res)) throw new Error('Read failed')
  const payload = res.data ?? res
  const list = readList(res)
  if (payload.partial || payload.hasMore || (payload.total !== undefined && payload.total !== list.length)) {
    throw new Error('Incomplete configuration list')
  }
  const records = new Map()
  for (const item of list) {
    if (typeof item.platform !== 'string' || !item.platform.trim()) throw new TypeError('Missing platform')
    if (!Object.hasOwn(configs, item.platform)) continue
    if (records.has(item.platform) || typeof item.id !== 'string' || !item.id.trim() ||
        !['disable', 'enable'].includes(item.status) ||
        (item.revision !== undefined && item.revision !== 'initial' && !validWriteRevision(item.revision)) ||
        (item.key !== undefined && (typeof item.key !== 'string' || !isMaskedValue(item.key))) ||
        (item.secret !== undefined && (typeof item.secret !== 'string' || !isMaskedValue(item.secret))) ||
        (item.platform === 'fofa' && ![undefined, '', 'v1', 'v4', 'v5'].includes(item.version))) {
      throw new TypeError('Ambiguous configuration')
    }
    records.set(item.platform, item)
  }
  return records
}

const displayVersion = version => version === 'v5' ? 'v5' : 'v4'

function applyPlatform(platform, item) {
  const cfg = configs[platform]
  cfg.id = item?.id || ''
  cfg.revision = item?.revision
  cfg.key = item?.key || ''
  cfg.secret = item?.secret || ''
  cfg.status = item?.status || 'disable'
  if (platform === 'fofa') cfg.version = displayVersion(item?.version)
}

function loadConfigs() {
  if (!currentSession() || ready.value) return false
  return run(() => request.post('/onlineapi/config/list', {}), res => {
    if (!currentSession()) return
    const records = readPlatforms(res)
    for (const platform of Object.keys(configs)) applyPlatform(platform, records.get(platform))
  })
}

function recoveryMessage(platform) {
  if (saving[platform]) return recoveryText('checking')
  if (missingReads[platform] >= 2) return recoveryText('absent')
  if (missingReads[platform]) return recoveryText('missing')
  return conflicts[platform] ? recoveryText('conflict') : t('readState.unconfirmed')
}

function canRecover(platform) {
  return ready.value && unconfirmed[platform] && missingReads[platform] >= 2 &&
    !saving[platform] && !testing[platform]
}

// 只处理本地输入。原记录已不存在时不可再带旧 id 或脱敏占位符。
function recoverDraft(platform, action) {
  if (!currentSession() || !canRecover(platform) || !['edit', 'discard'].includes(action)) return
  if (action === 'discard') {
    applyPlatform(platform)
    accounts[platform] = ''
  } else {
    const draft = configs[platform]
    draft.id = ''
    draft.revision = undefined
    if (isMaskedValue(draft.key)) draft.key = ''
    if (isMaskedValue(draft.secret)) draft.secret = ''
  }
  testResults[platform].visible = false
  resetRecovery(platform)
}

// 自动回读需核对提交的状态和版本。手动重新加载可以恢复同一条记录的已保存值。
async function refreshPlatform(platform, expected) {
  if (!currentSession() || !ready.value || (!expected && (!unconfirmed[platform] || saving[platform]))) return false
  saving[platform] = true
  try {
    const response = await request.post('/onlineapi/config/list', {})
    if (!currentSession() || !ready.value) return false
    const records = readPlatforms(response)
    const saved = records.get(platform)
    if (!saved) {
      // 只有提交后的连续两次完整读取才允许恢复，至少一次由用户主动触发。
      missingReads[platform] = expected ? 1 : Math.min(2, (missingReads[platform] || 0) + 1)
      unconfirmed[platform] = true
      return false
    }
    missingReads[platform] = 0
    const draft = configs[platform]
    const id = expected?.id || draft.id
    // 已观察到版本后，不能用无版本的旧快照解除保护。冲突时原版本也已过期。
    if (saved.revision !== undefined) revisionRequired[platform] = true
    if (((draft.revision || revisionRequired[platform]) && !saved.revision) ||
        (conflicts[platform] && draft.revision && saved.revision === draft.revision)) {
      throw new Error('Stale configuration')
    }
    if ((id && saved.id !== id) || (draft.key && !saved.key) ||
        (platform === 'fofa' && draft.secret && !saved.secret)) {
      throw new Error('Missing saved configuration')
    }
    if (expected && (saved.revision !== expected.revision || saved.status !== expected.status ||
        (platform === 'fofa' && displayVersion(saved.version) !== displayVersion(expected.version)))) {
      throw new Error('Save not confirmed')
    }
    applyPlatform(platform, saved)
    resetRecovery(platform)
    return true
  } catch {
    if (currentSession() && ready.value) {
      missingReads[platform] = 0
      unconfirmed[platform] = true
    }
    return false
  } finally {
    saving[platform] = false
  }
}

// 空值和固定掩码均沿用原凭据，同时兼容旧版的前后四位掩码。
function isMaskedValue(v) {
  if (!v) return true
  if (v === '****') return true
  return /^.{4}\*\*\*\*.{4}$/.test(v)
}

// 只有明确的写入前拒绝可以继续编辑。带版本、嵌套结果或其他字段的回执仍需核实。
function isCredentialStorageRefusal(res) {
  return res?.code === 503 && res.reason === 'CREDENTIAL_STORAGE_UNAVAILABLE' &&
    Object.keys(res).every(key => key === 'code' || key === 'reason' || (key === 'msg' && typeof res.msg === 'string'))
}

// 保存单个平台配置
async function handleSave(platform) {
  if (!user.isAdmin || !currentSession() || !ready.value || saving[platform] || unconfirmed[platform]) return false
  const operation = 'platform-' + platform
  actions.reset(platform)
  const cfg = configs[platform]
  if (!cfg.id && isMaskedValue(cfg.key.trim())) {
    feedback.warning(t('common.enterApiKey'), operation)
    return false
  }
  missingReads[platform] = 0
  saving[platform] = true
  try {
    const data = {
      platform,
      status: cfg.status || 'disable'
    }
    // 仅在用户输入了新凭证（非脱敏值）时才提交，避免把脱敏占位符回写覆盖真实凭证
    if (!isMaskedValue(cfg.key)) {
      data.key = cfg.key
    }
    if (platform === 'fofa' && !isMaskedValue(cfg.secret)) {
      data.secret = cfg.secret
    }
    if (platform === 'fofa') {
      // 前端传 v4，后端识别为默认版本（fofa.info）
      data.version = cfg.version === 'v4' ? 'v1' : cfg.version
    }
    if (cfg.id) {
      data.id = cfg.id
      if (cfg.revision !== undefined) data.revision = cfg.revision
    }

    const res = await request.post('/onlineapi/config/save', data, { validateStatus: status => status === 200 })
    if (!currentSession() || !ready.value) return false
    if (isCredentialStorageRefusal(res)) {
      feedback.error(t('spaceEngine.credentialStorageUnavailable'), operation)
      return false
    }
    const code = res?.code === 0 && res.data !== undefined ? res.data?.code : res?.code
    if (code === 0) {
      testResults[platform].visible = false
      const { id, status, version } = data
      const revision = res.revision
      // 旧服务端可以全程不带版本。新服务端每次成功写入必须产生新版本。
      if (data.revision !== undefined || revision !== undefined) {
        revisionRequired[platform] = true
        if (!validWriteRevision(revision) || revision === data.revision) {
          unconfirmed[platform] = true
          return false
        }
      }
      if (!await refreshPlatform(platform, { id, status, version, revision }) || !currentSession() || !ready.value) return false
      clearFeedback(operation)
      actions.done(platform, t('feedback.scopeSaved', { name: platforms.find(item => item.key === platform).name }))
      return true
    }
    if (code === 409) {
      conflicts[platform] = unconfirmed[platform] = true
      return false
    }
    if (!Number.isInteger(code) || code >= 500) unconfirmed[platform] = true
    feedback.error(t('spaceEngine.saveFailed'), operation)
  } catch {
    if (currentSession() && ready.value) unconfirmed[platform] = true
  } finally {
    saving[platform] = false
  }
  return false
}

// 测试连接：先保存当前配置，再发起一次最小查询以验证凭证是否可用
async function handleTest(platform) {
  if (!ready.value || busy(platform)) return
  const cfg = configs[platform]
  // 测试前要求必须填写 Key
  if (isMaskedValue(cfg.key.trim())) {
    feedback.warning(t('spaceEngine.fillKeyFirst'))
    return
  }
  if (cfg.status !== 'enable') {
    feedback.warning(t('spaceEngine.enableFirst'))
    return
  }

  testing[platform] = true
  testResults[platform].visible = false
  try {
    // 当前接口只能使用持久化凭据。单击测试不能静默覆盖已保存的密钥。
    const action = await ElMessageBox.confirm(
      t('spaceEngine.confirmCredentialWrite', { platform }),
      t('spaceEngine.testConnection'),
      {
        type: 'warning',
        confirmButtonText: t('spaceEngine.testConnection'),
        cancelButtonText: t('common.cancel'),
        autofocus: false
      }
    ).catch(() => 'cancel')
    if (action !== 'confirm' || !currentSession() || !user.isAdmin || !ready.value) return
    // 先保存（确保后端使用最新凭证进行测试）
    if (!await handleSave(platform)) return

    // 通过搜索接口发起一次最小查询来验证凭证
    const testQuery = platform === 'fofa' ? 'domain="fofa.info"' : (platform === 'hunter' ? 'domain="qianxin.com"' : 'domain="360.net"')
    const res = await request.post('/onlineapi/search', {
      platform,
      query: testQuery,
      page: 1,
      pageSize: 1
    })
    if (res.code === 0) {
      testResults[platform] = {
        visible: true,
        type: 'success',
        message: t('spaceEngine.connectSuccess')
      }
    } else {
      testResults[platform] = {
        visible: true,
        type: 'error',
        message: t('spaceEngine.connectFailed', { msg: res.msg || t('spaceEngine.unknownError') })
      }
    }
  } catch (e) {
    testResults[platform] = {
      visible: true,
      type: 'error',
      message: t('spaceEngine.connectFailed', { msg: e?.message || t('spaceEngine.networkError') })
    }
  } finally {
    testing[platform] = false
  }
}
</script>

<style lang="scss" scoped>
.space-engine-api-config {
  // 视觉隐藏但保留在可访问性树中：作为浏览器自动填充与辅助技术的 username 锚点
  .sr-only-username {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }

  .platform-cards {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(300px, 100%), 1fr));
    gap: var(--ui-gap);
  }

  .platform-card {
    display: flex;
    flex-direction: column;
    min-width: 0;

    :deep(.el-card__body) {
      flex: 1;
      display: flex;
      flex-direction: column;
    }
    :deep(.el-card__header) {
      padding: 14px var(--ui-gap);
      background: var(--el-fill-color-lighter);
    }

    .platform-header {
      display: flex;
      flex-wrap: wrap;
      gap: 8px;
      align-items: center;
      justify-content: space-between;
    }

    .platform-title {
      display: flex;
      align-items: center;
      gap: 10px;
    }

    .platform-name {
      font-size: 16px;
      font-weight: 600;
    }

    .platform-form {
      flex: 1;
      display: flex;
      flex-direction: column;
    }

    #email-privacy-hint {
      margin: 4px 0 0;
      color: var(--el-text-color-regular);
      font-size: 13px;
      line-height: 1.5;
      overflow-wrap: anywhere;
    }

    .recovery-actions {
      display: flex;
      flex-wrap: wrap;
      gap: 8px;
      margin-bottom: var(--ui-gap);
      .el-button { margin-left: 0; }
    }

    .action-row {
      margin-top: auto;
      margin-bottom: 0;

      :deep(.el-form-item__content) {
        gap: 8px;
      }
      .el-button {
        margin-left: 0;
        padding-inline: 10px;
      }
    }
  }
}
</style>
