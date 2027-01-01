<template>
  <div class="profile-page">
    <PageHeading :title="$t('auth.personalCenter')" />
    <el-card shadow="never" class="profile-card">

      <el-alert v-if="profileDenied" type="warning" :closable="false" :title="t('error.forbidden')" />
      <ReadFailure v-else-if="profileFailed" :message="pendingProfileUpdate ? t('readState.unconfirmed') : undefined"
        @retry="loadProfile" />
      <el-tabs v-model="activeTab" class="profile-tabs" @tab-change="syncTab">
        <!-- Tab 1: 个人信息 -->
        <el-tab-pane :label="$t('profile.tabInfo')" name="info">
          <div class="account-details">
            <el-form ref="profileFormRef" :model="profileForm" :rules="profileRules" :disabled="!editable || profileSaving"
              label-position="top" class="profile-form" v-loading="profileLoading">
              <el-form-item :label="$t('profile.avatar')">
                <div class="avatar-updater">
                  <AccountAvatar :name="profileForm.username" :src="profileForm.avatar" />
                  <el-upload
                    :show-file-list="false"
                    :before-upload="handleAvatarBeforeUpload"
                    :http-request="handleAvatarUpload"
                    :accept="'image/png,image/jpeg,image/gif,image/webp'"
                    class="avatar-upload-btn"
                  >
                    <span class="el-button el-button--small">{{ $t('user.changeAvatar') }}</span>
                    <template #tip>
                      <div class="avatar-tip">{{ $t('user.avatarTip', 'JPG/PNG/GIF/WebP, 最大 2MB') }}</div>
                    </template>
                  </el-upload>
                  <el-button v-if="profileForm.avatar" text type="danger" size="small" @click="clearAvatar">
                    {{ $t('common.delete') }}
                  </el-button>
                </div>
              </el-form-item>
              <el-form-item :label="$t('profile.username')" prop="username">
                <!-- 显式 false 会覆盖表单的禁用状态，普通用户应继承表单设置。 -->
                <el-input v-model="profileForm.username" :disabled="isAdmin || undefined" />
              </el-form-item>
              <el-form-item :label="$t('profile.email')" prop="email">
                <el-input v-model="profileForm.email" :placeholder="$t('profile.emailPlaceholder', '可选')" />
              </el-form-item>
              <el-form-item :label="$t('profile.phone')" prop="phone">
                <el-input v-model="profileForm.phone" :placeholder="$t('profile.phonePlaceholder', '可选')" />
              </el-form-item>
              <el-form-item>
                <el-button type="primary" :loading="profileSaving" :disabled="avatarUploading || !editable" @click="handleSaveProfile">
                  {{ t(hasFeedbackError('profile') ? 'feedback.saveAgain' : 'profile.save') }}
                </el-button>
              </el-form-item>
            </el-form>
            <aside class="account-summary">
              <h2>{{ userStore.username }}</h2>
              <dl>
                <dt>{{ $t('profile.role') }}</dt>
                <dd><el-tag disable-transitions class="profile-role">{{ roleLabel }}</el-tag></dd>
                <dt>{{ $t('profile.status') }}</dt>
                <dd>
                  <el-tag v-if="profileReady && status === 'enable'" type="success">{{ t('common.enabled') }}</el-tag>
                  <el-tag v-else-if="profileReady && status === 'disable'" type="danger">{{ t('common.disabled') }}</el-tag>
                  <el-tag v-else-if="profileReady && status === 'pending'" type="warning">{{ t('userManagement.status.pending') }}</el-tag>
                  <el-tag v-else type="info">{{ t('accountFeedback.statusUnavailable') }}</el-tag>
                </dd>
                <template v-if="profileReady && userStore.profile.lastLoginTime">
                  <dt>{{ $t('profile.lastLogin') }}</dt>
                  <dd>{{ formatTime(userStore.profile.lastLoginTime) }}</dd>
                </template>
                <template v-if="profileReady && userStore.profile.createTime">
                  <dt>{{ $t('profile.createTime') }}</dt>
                  <dd>{{ formatTime(userStore.profile.createTime) }}</dd>
                </template>
              </dl>
            </aside>
          </div>
        </el-tab-pane>

        <!-- Tab 2: 修改密码 -->
        <el-tab-pane :label="$t('profile.tabPassword')" name="password">
          <el-alert type="warning" :closable="false" class="pwd-alert">
            <template #title>
              {{ $t('profile.passwordChangeNotice', '修改密码后将自动退出登录，且所有个人 Token 会被吊销。') }}
            </template>
          </el-alert>
          <el-form ref="pwdFormRef" :model="pwdForm" :rules="pwdRules" :disabled="!editable || pwdSaving"
            :validate-on-rule-change="false" label-position="top" class="pwd-form">
            <el-form-item :label="$t('user.oldPassword')" prop="oldPassword">
              <el-input :key="passwordInputVersion" v-model="pwdForm.oldPassword" type="password" show-password />
            </el-form-item>
            <el-form-item :label="$t('user.newPassword')" prop="newPassword">
              <el-input :key="passwordInputVersion" v-model="pwdForm.newPassword" type="password" show-password />
            </el-form-item>
            <el-form-item :label="$t('user.confirmPassword')" prop="confirmPassword">
              <el-input :key="passwordInputVersion" v-model="pwdForm.confirmPassword" type="password" show-password />
            </el-form-item>
            <el-form-item>
              <el-button type="primary" :loading="pwdSaving" @click="handleChangePassword">
                {{ $t('profile.tabPassword') }}
              </el-button>
            </el-form-item>
          </el-form>
        </el-tab-pane>

        <!-- Tab 3: API Token -->
        <el-tab-pane :label="$t('profile.tabToken')" name="token">
          <el-radio-group v-if="mcpAccess" class="token-purpose" :model-value="mcpMode ? 'mcp' : 'api'"
            :aria-label="t('apiTokens.purpose')" :disabled="tokenCreating || mcpPanel?.locked" @change="choosePurpose">
            <el-radio-button value="api">API Token</el-radio-button>
            <el-radio-button value="mcp">{{ t('apiTokens.mcp') }}</el-radio-button>
          </el-radio-group>
          <MCPTokenPanel v-if="mcpMode && activeTab === 'token' && editable" ref="mcpPanel" :format-time="formatTime" />
          <template v-else-if="!mcpMode">
          <div class="token-toolbar">
            <div class="token-intro">
              <div>
                <h2>{{ t('apiTokens.title') }}</h2>
                <el-tag v-if="tokensReady && quota" type="info" size="small" round>
                  {{ t('apiTokens.quota', { used: usedCount, limit: quota.limit }) }}
                </el-tag>
              </div>
              <p>{{ t(localPreview ? 'apiTokens.preview' : orgLimit ? 'grants.intro' : 'apiTokens.intro') }}</p>
            </div>
            <div class="token-actions">
              <el-button type="primary" :icon="Plus" :disabled="!canCreateToken" @click="showCreateTokenDialog"
                :title="createDenied ? t('error.forbidden') : undefined">{{ t('user.tokenCreate') }}</el-button>
              <el-button link type="primary" :icon="Reading" @click="guideVisible = true">{{ t('apiTokens.guide') }}</el-button>
            </div>
          </div>
          <template v-if="profileReady">
            <el-alert v-if="tokensDenied || (!tokensFailed && scopesDenied)" type="warning" :closable="false"
              :title="t('error.forbidden')" />
            <ReadFailure v-else-if="tokensFailed || scopesFailed" @retry="retryTokenReads" />
            <el-alert v-else-if="createDenied" type="warning" :closable="false" :title="t('apiTokens.checkAccess')">
              <el-button type="primary" link @click="loadScopes">{{ t('readState.retry') }}</el-button>
            </el-alert>
            <el-alert v-else-if="quotaFull" type="warning" :closable="false" :title="t('apiTokens.quotaFull')" />
            <el-skeleton v-if="tokensLoading" animated :rows="3" />
            <PersonalTokenList v-else-if="tokensReady" :tokens="tokens" :clock="tokenClock" :editable="editable && !localPreview" :quota-full="quotaFull"
              :format-time="formatTime" :scope-label="scopeLabel" :completed="actions.has" :org-names="orgNames"
              :show-resources="!!orgLimit" @toggle="handleToggleStatus" />
          </template>
          </template>
        </el-tab-pane>
      </el-tabs>
    </el-card>

    <AppDrawer v-model="guideVisible" :title="t('apiTokens.guideTitle')" read-only size="620px" destroy-on-close>
      <div class="token-guide">
        <p>{{ t('apiTokens.guideAuth') }}</p>
        <code>Authorization: Bearer &lt;API_TOKEN&gt;</code>
        <p>{{ t('apiTokens.guideLimits') }}</p>
        <p v-if="orgLimit">{{ t('grants.guide') }}</p>
        <p>{{ t('apiTokens.guideSecrets') }}</p>
        <template v-if="scopesReady && scopeGroups.length">
          <h3>{{ t('apiTokens.guideRoutes') }}</h3>
          <TokenScopePicker :groups="scopeGroups" read-only />
        </template>
      </div>
    </AppDrawer>

    <AppDrawer v-model="tokenDialogVisible" :title="$t('user.tokenCreate')" size="720px"
      append-to-body destroy-on-close :locked="tokenCreating">
      <ol v-if="orgLimit" class="token-steps" :aria-label="t('user.tokenCreate')">
        <li v-for="(title, index) in ['resources', 'permissions', 'review']" :key="title"
          :aria-current="tokenStep === index ? 'step' : undefined" :class="{ done: tokenStep > index }">
          <span>{{ index + 1 }}</span>{{ t('grants.' + title) }}
        </li>
      </ol>
      <el-form ref="tokenFormRef" :model="tokenForm" :rules="tokenRules" :disabled="tokenCreating" label-position="top"
        class="token-form" @submit.prevent="handleCreateToken">
        <section v-show="!orgLimit || tokenStep === 0" :aria-label="t('grants.resources')">
          <el-form-item :label="t('user.tokenName')" prop="name">
            <el-input v-model="tokenForm.name" :placeholder="t('user.tokenNamePlaceholder')" autocomplete="off"
              @keydown.enter="submitTokenName" />
          </el-form-item>
          <el-form-item :label="t('apiTokens.lifetime')" prop="expiresType">
            <el-radio-group v-model="tokenForm.expiresType">
              <el-radio v-for="days in durations" :key="days" :value="days">{{ t('apiTokens.days', { count: days }) }}</el-radio>
              <el-radio value="custom">{{ t('user.tokenCustom') }}</el-radio>
              <el-radio value="permanent">{{ t('user.tokenPermanent') }}</el-radio>
            </el-radio-group>
            <p v-if="tokenForm.expiresType === 'permanent'" class="scope-tip">{{ t('apiTokens.noExpiry') }}</p>
          </el-form-item>
          <el-form-item v-if="tokenForm.expiresType === 'custom'" :label="t('user.tokenExpireAt')" prop="expiresAt">
            <el-date-picker v-model="tokenForm.expiresAt" type="datetime" :placeholder="t('user.tokenPickTime')" style="width:100%" />
          </el-form-item>
          <template v-if="orgLimit">
            <el-form-item :label="t('grants.range')">
              <el-radio-group class="resource-mode" :model-value="tokenForm.resourceMode" @change="changeResourceMode">
                <el-radio-button value="organizations" :disabled="!orgGroups.length">{{ t('grants.bound') }}</el-radio-button>
                <el-radio-button value="account">{{ t('grants.account') }}</el-radio-button>
              </el-radio-group>
              <p v-if="orgBound" class="scope-tip">{{ t('grants.orgHint') }}</p>
            </el-form-item>
            <GrantOrganizationPicker v-if="orgBound && tokenDialogVisible && tokenStep === 0" v-model="tokenForm.orgIds"
              :limit="orgLimit" :disabled="tokenCreating" @valid="orgSelectionValid = $event" />
            <el-alert v-else-if="!orgBound" :title="t('grants.accountHint')" :closable="false" type="warning" show-icon />
          </template>
        </section>
        <section v-if="!orgLimit || tokenStep === 1" :aria-label="t('grants.permissions')">
          <div v-if="orgLimit" class="token-scope-heading">
            <strong>{{ tokenForm.name }}</strong>
            <span>{{ orgBound ? t('grants.count', { count: tokenForm.orgIds.length }) : t('grants.account') }}</span>
          </div>
          <el-form-item :label="t('apiTokens.access')">
            <el-radio-group v-model="tokenForm.scopeMode">
              <el-radio value="read">{{ t('apiTokens.readOnly') }}</el-radio>
              <el-radio v-for="preset in presets" :key="preset" :value="preset">{{ t('grants.' + preset) }}</el-radio>
              <el-radio value="custom">{{ t('user.tokenScopeCustom') }}</el-radio>
              <el-radio v-if="!orgBound" value="all">{{ t('user.tokenScopeAll') }}</el-radio>
            </el-radio-group>
            <p v-if="orgBound" class="scope-tip">{{ t('grants.permissionsHint') }}</p>
            <p v-else-if="tokenForm.scopeMode === 'read'" class="scope-tip">{{ t('apiTokens.readHint') }}</p>
            <el-alert v-else-if="tokenForm.scopeMode === 'all'" type="warning" show-icon :closable="false"
              :title="t('apiTokens.allHint')" />
          </el-form-item>
          <el-form-item v-if="tokenForm.scopeMode === 'custom'" :label="t('user.tokenScopeGroups')">
            <TokenScopePicker v-model="tokenForm.scopes" :groups="offeredGroups" />
          </el-form-item>
          <TokenScopePicker v-else-if="orgLimit" :groups="presetGroups" read-only />
        </section>
        <TokenGrantReview v-if="orgLimit && tokenStep === 2 && review" :review="review" :scope-label="scopeLabel" :format-time="formatTime" />
        <el-alert v-if="grantError" class="token-error" type="error" show-icon :closable="false" :title="t(grantError)" />
      </el-form>
      <template #footer>
        <el-button v-if="orgLimit && tokenStep" :disabled="tokenCreating" @click="previousTokenStep">{{ t('grants.back') }}</el-button>
        <el-button v-else :disabled="tokenCreating" @click="tokenDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :disabled="!canCreateToken || (orgBound && !orgSelectionValid)" :loading="tokenCreating" @click="handleCreateToken">
          {{ t(!orgLimit || tokenStep === 2 ? 'apiTokens.create' : tokenStep ? 'grants.toReview' : 'grants.next') }}
        </el-button>
      </template>
    </AppDrawer>

    <!-- Token 明文展示对话框：仅在新建后显示，可复制 -->
    <el-dialog v-model="tokenRevealVisible" :title="$t('user.tokenCreated', 'Token 已创建')" width="min(560px, 94vw)" append-to-body destroy-on-close :close-on-click-modal="false">
      <el-alert type="warning" :closable="false">
        <template #title>{{ $t('user.tokenCreatedWarn') }}</template>
      </el-alert>
      <CredentialSecret v-if="tokenRevealVisible" ref="revealField" :value="currentRevealToken"
        :aria-label="t('profile.tabToken')" class="token-reveal">
        <el-button @click="copyCurrentToken">{{ t(clipboard.has('copy') ? 'feedback.copied' : 'common.copy') }}</el-button>
      </CredentialSecret>
      <template #footer>
        <el-button type="primary" @click="tokenRevealVisible = false">{{ t('apiTokens.saved') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import AppDrawer from '@/components/common/AppDrawer.vue'
import CredentialSecret from '@/components/common/CredentialSecret.vue'
import { useActionFeedback } from '@/composables/useActionFeedback'
import PersonalTokenList from './profile/PersonalTokenList.vue'
import MCPTokenPanel from './profile/MCPTokenPanel.vue'
import GrantOrganizationPicker from '@/components/common/GrantOrganizationPicker.vue'
import TokenGrantReview from './profile/TokenGrantReview.vue'
import TokenScopePicker from './profile/TokenScopePicker.vue'
import { grantReview, groupScopes, organizationGroups, personalToken, readScopeGroups, routeGranted, supportsReadOnly, useScopeLabels } from './profile/tokenAccess'
import { quotaRejected, useCredentialQuota } from '@/composables/useCredentialQuota'
import { durations, expirySeconds } from '@/utils/credentialLifetime'
import { ref, reactive, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { useRouter } from 'vue-router'
import { clearFeedback, feedback, hasFeedbackError } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { Plus, Reading } from '@element-plus/icons-vue'
import { usePageRefresh } from '@/composables/usePageRefresh'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readList, successfulResponse } from '@/composables/useReadState'
import { useAvatarEditor } from '@/composables/useAvatarEditor'
import AccountAvatar from './settings/AccountAvatar.vue'
import { responseCode, showSaveError } from './settings/saveFeedback'
import { accountWriteSucceeded } from './settings/useAccountWriteRecovery'
import { useUserStore } from '@/stores/user'
import {
  getUserProfile,
  updateUserProfile,
  changeUserPassword,
  createUserToken,
  previewUserToken,
  listUserTokens,
  setUserTokenStatus,
  getUserTokenScopes
} from '@/api/auth'
import { passwordError, usernameError, revalidateErrors } from '@/utils/validators'
import { focusFirstInvalidField } from '@/utils/formFocus'

const router = useRouter()
const actions = useActionFeedback()
const { t, locale } = useI18n()
const { permissionLabel } = useScopeLabels()
const userStore = useUserStore()

const activeTab = ref('info')
const localPreview = import.meta.env.VITE_LOCAL_CONSOLE === '1'
const mcpPanel = ref(null)
const purpose = ref('api')
const mcpAccess = computed(() => !localPreview && !!userStore.canAccess?.('/settings-mcp'))
const mcpMode = computed(() => mcpAccess.value && purpose.value === 'mcp')
watch(() => router.currentRoute?.value, route => {
  if (route?.path !== '/profile') return
  purpose.value = route.query.kind === 'mcp' ? 'mcp' : 'api'
  activeTab.value = ['password', 'token'].includes(route.query.tab) ? route.query.tab : 'info'
}, { immediate: true })

function choosePurpose(value) {
  const route = router.currentRoute?.value
  if (route?.path !== '/profile' || !mcpAccess.value || tokenCreating.value || mcpPanel.value?.locked) return
  router.replace({ path: route.path, query: { ...route.query, tab: 'token', kind: value === 'mcp' ? 'mcp' : undefined }, hash: route.hash })
}

function syncTab(tab) {
  const route = router.currentRoute?.value
  if (route?.path !== '/profile' || tab !== activeTab.value || (route.query.tab || 'info') === tab) return
  router.replace({ path: route.path, query: { ...route.query, tab: tab === 'info' ? undefined : tab }, hash: route.hash })
}

// 只允许当前请求更新错误状态。会话失效由拦截器提示，权限拒绝不提供重复读取。
function useProfileRead() {
  const state = useReadState()
  const code = ref()
  const denied = computed(() => state.failed.value && code.value === 403)
  function run(fetch, apply, reset) {
    let failure
    return state.run(async () => {
      const res = await fetch().catch(error => ({ code: responseCode(error) }))
      failure = responseCode(res)
      return res
    }, res => {
      if (currentProfile()) apply(res)
    }, () => {
      if (!currentProfile()) return
      if (failure === 401) return detachProfile()
      code.value = failure
      reset(failure)
    })
  }
  return { ...state, run, denied }
}

// ============== Tab 1: 个人信息 ==============
const profileFormRef = ref()
const profileForm = reactive({ username: '', email: '', phone: '', avatar: '' })
let savedProfile = {}
const pendingProfileUpdate = ref(null)
const profileSaving = ref(false)
const {
  loading: profileLoading, ready: profileReady, failed: profileFailed, denied: profileDenied,
  run: readProfile, invalidate: invalidateProfile
} = useProfileRead()
const status = ref('')
const editable = computed(() => profileReady.value && status.value === 'enable')
const { avatarUploading, invalidateUpload, clearAvatar, handleAvatarBeforeUpload, handleAvatarUpload } =
  useAvatarEditor(() => currentProfile() && editable.value && !profileSaving.value ? profileForm : null)

let detached = false
function clearProfile() {
  status.value = ''
  savedProfile = {}
  pendingProfileUpdate.value = null
  Object.assign(profileForm, { username: '', email: '', phone: '', avatar: '' })
  clearPrivateDrafts()
}

function detachProfile() {
  if (detached) return
  detached = true
  invalidateProfile()
  invalidateUpload()
  clearProfile()
}

// 本页只属于打开它的登录批次。其他标签的存储变化可能先于 storage 事件到达。
function currentProfile() {
  if (!detached && userStore.isCurrentLogin?.() === false) detachProfile()
  return !detached
}
watch([
  () => userStore.loginSessionId, () => userStore.loginRevision,
  () => userStore.token, () => userStore.userId, () => userStore.role
], detachProfile, { flush: 'sync' })
onBeforeUnmount(detachProfile)

const isAdmin = computed(() => userStore.isAdmin)
const roleLabel = computed(() => {
  const role = userStore.role
  return ['superadmin', 'admin', 'user'].includes(role) ? t(`roleManagement.defaults.${role}.displayName`) : role || '—'
})

function emailError(input, language) {
  const value = input.trim()
  if (!value) return ''
  const parts = value.split('@')
  if (new TextEncoder().encode(value).length > 254 || parts.length !== 2 ||
      parts.some(part => !part || /[\s<>()\[\],:;"\\]|^\.|\.$|\.\./.test(part))) {
    return language === 'en-US' ? 'Enter a valid email address of up to 254 UTF-8 bytes.' : '请输入有效邮箱，长度不超过 254 字节'
  }
  return ''
}

function phoneError(input, language) {
  const value = input.trim()
  if (!value) return ''
  const digits = value.replace(/\D/g, '').length
  if (value.length > 32 || digits < 7 || digits > 15 || !/^\+?[0-9() -]+$/.test(value)) {
    return language === 'en-US' ? 'Use 7 to 15 digits and up to 32 characters in total.' : '请输入 7 至 15 位数字，总长度不超过 32 个字符'
  }
  return ''
}

function fieldRule(check, required = false) {
  return {
    required, trigger: 'blur',
    validator: (_rule, value, done) => {
      const message = check(value ?? '', locale.value)
      done(message ? new Error(message) : undefined)
    }
  }
}
const profileRules = {
  username: [fieldRule(usernameError, true)],
  email: [fieldRule(emailError)],
  phone: [fieldRule(phoneError)]
}

async function handleSaveProfile() {
  if (!currentProfile() || !profileFormRef.value || !editable.value || avatarUploading.value || profileSaving.value) return
  const original = savedProfile
  const submitted = { ...profileForm }
  const current = () => currentProfile() && original === savedProfile && editable.value && !avatarUploading.value
  profileSaving.value = true
  let invalid = false
  try {
    invalid = !await profileFormRef.value.validate().catch(() => false)
    if (invalid || !current()) return
    if (Object.keys(submitted).some(key => submitted[key] !== profileForm[key])) return
    for (const key of ['username', 'email', 'phone']) {
      if (submitted[key] !== original[key]) profileForm[key] = submitted[key] = submitted[key].trim()
    }
    const changes = Object.fromEntries(Object.entries(submitted).filter(([key, value]) => original[key] !== value))
    if (!Object.keys(changes).length) return
    const res = await updateUserProfile(changes)
    if (!current()) return
    if (successfulResponse(res)) {
      pendingProfileUpdate.value = changes
      await loadProfile()
    } else {
      const fallback = res?.msg === '用户名已存在' ? 'accountFeedback.usernameTaken' : 'common.operationFailed'
      showSaveError(t, res, { fallback, operation: 'profile' })
    }
  } catch (error) {
    if (current()) showSaveError(t, error, { fallback: 'common.saveFailed', operation: 'profile' })
  } finally {
    profileSaving.value = false
    if (invalid && current() && activeTab.value === 'info') await focusFirstInvalidField(profileFormRef.value)
  }
}

async function loadProfile({ fresh = true, keepDraft = true } = {}) {
  if (!currentProfile()) return false
  // 重读资料时先使旧列表、范围及在途请求失效，不沿用上一次的启用状态。
  if (fresh) clearTokenData()
  // 已提交字段在本页只用于核对，不能作为未保存草稿覆盖下一次回读。
  const draft = !pendingProfileUpdate.value && keepDraft && savedProfile.status === 'enable'
    ? Object.fromEntries(Object.entries(profileForm).filter(([key, value]) => savedProfile[key] !== value)) : null
  let preserve = !!pendingProfileUpdate.value || (draft && Object.keys(draft).length > 0)
  invalidateUpload()
  const initial = !fresh && userStore.takeLoginProfile?.()
  const loaded = await readProfile(() => initial ? Promise.resolve(initial) : getUserProfile({ fresh }), res => {
    const identityChanged = (res.id && res.id !== userStore.userId) || (res.role && res.role !== userStore.role)
    if (res.status !== 'enable' || identityChanged) preserve = false
    if (identityChanged || !['enable', 'disable', 'pending'].includes(res.status) ||
        typeof res.username !== 'string' || !res.username.trim()) throw new Error('Invalid profile')
    status.value = res.status
    if (res.status !== 'enable') clearPrivateDrafts()
    profileForm.username = res.username
    profileForm.email = res.email || ''
    profileForm.phone = res.phone || ''
    profileForm.avatar = res.avatar || ''
    savedProfile = { ...profileForm, status: res.status }
    userStore.setUsername(res.username)
    userStore.setAvatar(profileForm.avatar)
    userStore.setProfile({
      email: res.email || '',
      phone: res.phone || '',
      status: res.status || '',
      lastLoginTime: res.lastLoginTime || 0,
      createTime: res.createTime || 0
    })
    // 刷新其他页签时不丢失尚未提交的个人资料，已保存的基线仍来自本次回执。
    if (draft && res.status === 'enable') Object.assign(profileForm, draft)
    const submitted = pendingProfileUpdate.value
    pendingProfileUpdate.value = null
    if (submitted && res.status === 'enable') {
      if (Object.entries(submitted).every(([key, value]) => savedProfile[key] === value)) {
        feedback.success(t('feedback.profile'), 'profile')
      } else feedback.error(t('common.saveFailed'), 'profile')
    }
  }, code => {
    if (!preserve || code === 403 || code === 404) return clearProfile()
    // 仅保留同一账号的资料草稿。重新确认账号状态后才允许读取可选数据。
    status.value = ''
    clearPrivateDrafts()
  })
  if (loaded) await readTokenTab()
  return loaded
}

// ============== Tab 2: 修改密码 ==============
const pwdFormRef = ref()
const pwdForm = reactive({ oldPassword: '', newPassword: '', confirmPassword: '' })
const pwdSaving = ref(false)
const passwordInputVersion = ref(0)
watch(activeTab, (_, previous) => {
  if (previous === 'password') passwordInputVersion.value++
}, { flush: 'sync' })

function clearPrivateDrafts() {
  passwordInputVersion.value++
  Object.assign(pwdForm, { oldPassword: '', newPassword: '', confirmPassword: '' })
  clearTokenData()
}

const pwdRules = computed(() => ({
  oldPassword: [{ required: true, message: t('user.pleaseEnterOldPassword'), trigger: 'blur' }],
  newPassword: [
    { required: true, message: t('user.pleaseEnterNewPassword'), trigger: 'blur' },
    fieldRule(passwordError)
  ],
  confirmPassword: [
    { required: true, message: t('user.pleaseConfirmPassword'), trigger: 'blur' },
    {
      validator: (rule, value, callback) => {
        if (value !== pwdForm.newPassword) callback(new Error(t('user.passwordMismatch')))
        else callback()
      },
      trigger: 'blur'
    }
  ]
}))

async function handleChangePassword() {
  if (!currentProfile() || !editable.value || pwdSaving.value || !pwdFormRef.value) return
  const submitted = { ...pwdForm }
  pwdSaving.value = true
  try {
    if (!await pwdFormRef.value.validate().catch(() => false)) return
    if (!currentProfile() || !editable.value || Object.keys(submitted).some(k => pwdForm[k] !== submitted[k])) return
    const { loginRevision, loginSessionId, userId, role } = userStore
    const res = await changeUserPassword({
      oldPassword: submitted.oldPassword,
      newPassword: submitted.newPassword
    })
    if (accountWriteSucceeded(res)) {
      // 离开页面不影响原登录失效。回执不能让后续登录退出。
      if (userStore.loginRevision !== loginRevision || userStore.loginSessionId !== loginSessionId ||
          userStore.userId !== userId || userStore.role !== role || !userStore.isCurrentLogin()) return detachProfile()
      // Logout clears old session feedback synchronously. Only post the neutral
      // confirmation after that cleanup, while the original page still owns it.
      const notify = currentProfile()
      userStore.logout()
      if (notify) feedback.success(t('profile.passwordChanged'))
      router.push('/login')
    } else if (currentProfile()) {
      const fallback = responseCode(res) === 409 ? 'accountFeedback.accountChanged'
        : res?.msg === '原密码错误' ? 'accountFeedback.incorrectPassword'
        : res?.msg === '新密码不能与原密码相同' ? 'accountFeedback.samePassword'
        : 'user.passwordResetFailed'
      showSaveError(t, res, { fallback })
    }
  } catch (error) {
    if (currentProfile()) showSaveError(t, error, { fallback: 'user.passwordResetFailed' })
  } finally {
    pwdSaving.value = false
  }
}

// ============== Tab 3: Token ==============
const tokens = ref([])
const {
  loading: tokensLoading, ready: tokensReady, failed: tokensFailed, denied: tokensDenied,
  run: readTokens, invalidate: invalidateTokens
} = useProfileRead()
const {
  ready: scopesReady, failed: scopesFailed, denied: scopesDenied,
  run: readScopes, invalidate: invalidateScopes
} = useProfileRead()
const createDenied = ref(false)
const guideVisible = ref(false)
const { clock: tokenClock, expired: tokenExpired, quota, usedCount, quotaFull, setQuota } = useCredentialQuota(tokens)
const canCreateToken = computed(() => !localPreview && editable.value && tokensReady.value && scopesReady.value &&
  !createDenied.value && !quotaFull.value)
let pendingScopes
const tokenDialogVisible = ref(false)
const tokenCreating = ref(false)
const tokenFormRef = ref()
const scopeGroups = ref([])
const orgLimit = ref(0)
const orgNames = ref({})
const orgSelectionValid = ref(false)
const tokenStep = ref(0)
const review = ref(null)
const grantError = ref('')
const orgGroups = computed(() => organizationGroups(scopeGroups.value))
const blankToken = () => ({
  name: '', expiresType: 30, expiresAt: null, scopeMode: 'read', scopes: [], orgIds: [],
  resourceMode: orgLimit.value && orgGroups.value.length ? 'organizations' : 'account'
})
const tokenForm = reactive(blankToken())
const orgBound = computed(() => !!orgLimit.value && tokenForm.resourceMode === 'organizations')
const offeredGroups = computed(() => orgBound.value ? orgGroups.value : scopeGroups.value)
const scopePresets = {
  organization: ['organization:read'],
  task: ['task:read'],
  organizationTasks: ['organization:read', 'task:read'],
  asset: ['asset:read']
}
const presets = computed(() => {
  if (!orgBound.value) return []
  const available = orgGroups.value.flatMap(groupScopes)
  return Object.keys(scopePresets).filter(key => scopePresets[key].length < available.length &&
    scopePresets[key].every(scope => available.includes(scope)))
})
const presetGroups = computed(() => {
  if (tokenForm.scopeMode === 'all') return offeredGroups.value
  const scopes = selectedScopes(tokenForm.scopeMode)
  return offeredGroups.value.flatMap(group => {
    const routes = group.routes?.filter(route => routeGranted(group, route, scopes)) || []
    if (!routes.length) return []
    const actions = group.actions.filter(action => scopes.includes(group.value + ':' + action))
    return [{ ...group, routes, actions }]
  })
})
revalidateErrors(locale, profileFormRef, pwdFormRef, tokenFormRef)

function tokenNameError(input) {
  const name = input.trim()
  if (!name) return t('user.tokenNameRequired')
  return new TextEncoder().encode(name).length > 256 ? t('user.tokenNameLimit') : ''
}

function tokenExpirySeconds() {
  return expirySeconds(tokenForm.expiresType, tokenForm.expiresAt)
}

const tokenRules = {
  name: [fieldRule(tokenNameError, true)],
  expiresAt: [{
    trigger: 'change', required: true,
    validator: (_rule, _value, done) => done(tokenExpirySeconds() === null ? new Error(t('user.tokenFuture')) : undefined)
  }]
}
const tokenRevealVisible = ref(false)
const currentRevealToken = ref('')
const revealField = ref()
const clipboard = useCopyFeedback({
  isCurrent: () => currentProfile() && tokenRevealVisible.value,
  successMessage: () => t('accountFeedback.copyDone'),
  manualCopy: () => {
    revealField.value?.select()
    return t('accountFeedback.copyFailed')
  }
})
watch(tokenRevealVisible, open => {
  clipboard.reset()
  if (!open) currentRevealToken.value = ''
}, { flush: 'sync' })

function clearScopes() {
  scopeGroups.value = []
  orgLimit.value = 0
  tokenForm.scopes = []
}

function clearTokenData() {
  invalidateTokens()
  invalidateScopes()
  pendingScopes = null
  actions.clear()
  guideVisible.value = false
  tokens.value = []
  orgNames.value = {}
  clearScopes()
  clearTokenDraft()
}

function clearTokenDraft() {
  tokenDialogVisible.value = false
  tokenRevealVisible.value = false
  currentRevealToken.value = ''
  resetTokenForm()
}

function resetTokenForm() {
  tokenStep.value = 0
  review.value = null
  orgSelectionValid.value = false
  grantError.value = ''
  Object.assign(tokenForm, blankToken())
}

function changeResourceMode(mode) {
  if (tokenCreating.value || mode === tokenForm.resourceMode) return
  tokenForm.resourceMode = mode
  tokenForm.scopes = []
  tokenForm.scopeMode = 'read'
  tokenForm.orgIds = []
  orgSelectionValid.value = false
  grantError.value = ''
}

function previousTokenStep() {
  if (!tokenCreating.value && tokenStep.value > 0) {
    review.value = null
    grantError.value = ''
    tokenStep.value--
  }
}

function closeFailedTokenForm(code) {
  if (code === 403) clearTokenDraft()
  else tokenDialogVisible.value = false
}

function canReadTokenTab() {
  return currentProfile() && editable.value && activeTab.value === 'token' && !mcpMode.value
}

function retryTokenReads() {
  if (tokensFailed.value && !tokensDenied.value) loadTokens()
  if (scopesFailed.value && !scopesDenied.value) loadScopes()
}

function loadTokens() {
  if (!canReadTokenTab()) return false
  return readTokens(listUserTokens, res => {
    tokens.value = readList(res).filter(personalToken)
    orgNames.value = (res.data ?? res).orgNames || {}
    setQuota(res.data ?? res)
  }, code => {
    tokens.value = []
    orgNames.value = {}
    closeFailedTokenForm(code)
  })
}

function showCreateTokenDialog() {
  if (!currentProfile() || !canCreateToken.value) return
  resetTokenForm()
  tokenDialogVisible.value = true
}

watch(() => tokenForm.scopeMode, (mode) => {
  if (mode === 'custom' && !scopesDenied.value && !scopeGroups.value.length) loadScopes()
})

function loadScopes() {
  if (!canReadTokenTab()) return false
  if (pendingScopes) return pendingScopes
  // 页签首次打开和切换到自定义范围可能发生在同一次读取期间。
  const request = readScopes(getUserTokenScopes, res => {
    const data = res.data ?? res
    if (!data.groups && !data.list) throw new TypeError('Missing scopes')
    scopeGroups.value = readScopeGroups(data)
    if (data.orgLimit !== undefined && (!Number.isSafeInteger(data.orgLimit) || data.orgLimit <= 0)) throw new TypeError('Invalid organization limit')
    orgLimit.value = data.orgLimit ?? 0
    createDenied.value = false
  }, code => {
    clearScopes()
    closeFailedTokenForm(code)
  }).finally(() => {
    if (pendingScopes === request) pendingScopes = null
  })
  pendingScopes = request
  return request
}

function scopeLabel(value) {
  if (value === '*') return t('user.tokenScopeAll', '全部')
  const [g, a] = value.split(':')
  const group = scopeGroups.value.find(x => x.value === g) || { value: g }
  return permissionLabel(group, a)
}

function selectedScopes(mode) {
  if (mode === 'all') return orgBound.value ? [] : ['*']
  if (mode === 'read') return offeredGroups.value.filter(supportsReadOnly).map(group => group.value + ':read')
  if (presets.value.includes(mode)) return [...scopePresets[mode]]
  const allowed = offeredGroups.value.flatMap(groupScopes)
  if (mode !== 'custom' || tokenForm.scopes.some(scope => !allowed.includes(scope))) return []
  return [...tokenForm.scopes]
}

function submitTokenName(event) {
  if (event.isComposing) return
  event.preventDefault()
  if (!event.repeat) handleCreateToken()
}

async function handleCreateToken() {
  const form = tokenFormRef.value
  if (!form || !tokenDialogVisible.value || tokenCreating.value || !currentProfile() || !canCreateToken.value) return
  if (orgBound.value && !orgSelectionValid.value) return
  const mode = tokenForm.scopeMode
  const step = tokenStep.value
  const current = () => currentProfile() && tokenDialogVisible.value && form === tokenFormRef.value &&
    canCreateToken.value && tokenForm.scopeMode === mode && step === tokenStep.value
  tokenCreating.value = true
  grantError.value = ''
  try {
    const valid = await form.validate().catch(() => false)
    if (!current()) return
    if (!valid) {
      review.value = null
      tokenStep.value = 0
      return
    }
    const expiresAt = tokenExpirySeconds()
    const error = tokenNameError(tokenForm.name)
    if (error || expiresAt === null) {
      tokenStep.value = 0
      feedback.error(error || t('user.tokenFuture'))
      return
    }
    if (orgLimit.value && step === 0) {
      tokenStep.value = 1
      return
    }
    const scopes = selectedScopes(mode)
    if (!scopes.length) {
      feedback.error(t('user.tokenScopeEmpty'))
      return
    }
    if (mode === 'custom' && !offeredGroups.value.some(group => group.routes?.length
      ? group.routes.some(route => routeGranted(group, route, scopes))
      : groupScopes(group).some(scope => scopes.includes(scope)))) {
      feedback.error(t('apiTokens.noAccess'))
      return
    }
    const payload = {
      name: tokenForm.name.trim(), expiresType: expiresAt ? 'custom' : 'permanent', expiresAt, scopes
    }
    if (orgLimit.value && step === 1) {
      payload.resourceMode = tokenForm.resourceMode
      if (orgBound.value) payload.orgIds = [...tokenForm.orgIds]
      const response = await previewUserToken(payload)
      if (!current()) return
      if (!successfulResponse(response)) throw response
      review.value = grantReview(response, payload, offeredGroups.value)
      tokenStep.value = 2
      return
    }
    if (orgLimit.value && (step !== 2 || !review.value)) return
    const submitted = orgLimit.value ? { ...review.value.payload } : payload
    if (orgBound.value) submitted.reviewedRoutes = [...review.value.routes]
    if (submitted.expiresAt && submitted.expiresAt * 1000 <= Date.now()) {
      tokenStep.value = 0
      review.value = null
      grantError.value = 'user.tokenFuture'
      return
    }
    const res = await createUserToken(submitted)
    if (!current()) return
    const result = res?.data ?? res
    if (successfulResponse(res)) {
      clearTokenDraft()
      const approved = submitted.orgIds || []
      const issued = result.orgIds ?? []
      if (typeof result.token === 'string' && result.token.trim() &&
          Array.isArray(issued) && approved.length === issued.length && approved.every(id => issued.includes(id))) {
        currentRevealToken.value = result.token
        tokenRevealVisible.value = true
      } else feedback.error(t('apiTokens.invalidReceipt'))
      loadTokens()
    } else {
      showCreateError(res)
    }
  } catch (error) {
    if (!current()) return
    if (orgLimit.value && step === 1 && ![401, 403].includes(responseCode(error))) {
      grantError.value = 'grants.previewFailed'
    } else showCreateError(error)
  } finally {
    tokenCreating.value = false
  }
}

function showCreateError(error) {
  if (orgBound.value && responseCode(error) === 409) {
    review.value = null
    tokenStep.value = 0
    grantError.value = 'grants.routesChanged'
    loadScopes()
    return
  }
  if (quotaRejected(error)) {
    feedback.warning(t('apiTokens.quotaFull'))
    tokenDialogVisible.value = false
    loadTokens()
    return
  }
  if (responseCode(error) === 403) {
    // 拒绝本次创建后，等用户重读可用范围。保留本人资料和已有列表。
    createDenied.value = true
    clearTokenDraft()
  }
  showSaveError(t, error, { fallback: 'common.operationFailed' })
}

// 切换启用/禁用，作用于已存在的 PAT
async function handleToggleStatus(row, val) {
  const current = () => !localPreview && currentProfile() && editable.value && tokensReady.value && tokens.value.includes(row)
  if (!current() || !personalToken(row) || row._statusLoading || !['enable', 'disable'].includes(row.status) || tokenExpired(row)) return
  if (val && quotaFull.value) return
  const target = val ? 'enable' : 'disable'
  const operation = 'token-status-' + row.id
  actions.reset(row.id)
  row._statusLoading = true
  try {
    const res = await setUserTokenStatus({ id: row.id, status: target })
    if (!current()) return
    if (accountWriteSucceeded(res)) {
      clearFeedback(operation)
      row.status = target
      actions.done(row.id, t('common.statusUpdateSuccess'))
    } else handleStatusError(res, operation)
  } catch (error) {
    if (current()) handleStatusError(error, operation)
  } finally {
    row._statusLoading = false
  }
}

function handleStatusError(error, operation) {
  if (quotaRejected(error) || responseCode(error) === 409) {
    feedback.warning(t(quotaRejected(error) ? 'apiTokens.quotaFull' : 'apiTokens.changed'), operation)
    loadTokens()
  } else showSaveError(t, error, { fallback: 'common.operationFailed', operation })
}

function copyCurrentToken() {
  if (!currentProfile() || !tokenRevealVisible.value) return
  return clipboard.copy(currentRevealToken.value)
}

// ============== 通用工具 ==============
function formatTime(unix) {
  if (!unix) return '-'
  const d = new Date(unix * 1000)
  const pad = n => (n < 10 ? '0' + n : n)
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// 首次进入、切换页签和刷新都以当前资料和当前页签为准。
function readTokenTab() {
  if (!canReadTokenTab()) return
  const pending = []
  if (!tokensReady.value && !tokensLoading.value && !tokensFailed.value) pending.push(loadTokens())
  if (!scopesReady.value && !scopesFailed.value) pending.push(loadScopes())
  return Promise.all(pending)
}
watch(mcpMode, () => {
  clearTokenData()
  if (!mcpMode.value) readTokenTab()
}, { flush: 'sync' })
watch(activeTab, tab => {
  if (tab === 'token') return readTokenTab()
  guideVisible.value = false
  clearTokenDraft()
})

function loadPage(fresh) {
  if (!currentProfile() || profileSaving.value || avatarUploading.value || pwdSaving.value || tokenCreating.value || mcpPanel.value?.locked) return
  return loadProfile({ fresh, keepDraft: fresh })
}
usePageRefresh(() => loadPage(true))
onMounted(() => loadPage(false))
</script>

<style lang="scss" scoped>
.token-purpose { margin: 0 0 18px; }
.token-steps {
  list-style: none; display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; margin: 0 0 22px; padding: 0;
  li { display: flex; align-items: center; gap: 8px; font-size: 13px; font-weight: 500; padding: 0 0 12px;
    border-bottom: 2px solid var(--ui-border); color: var(--ui-muted); }
  span { display: grid; place-items: center; flex-shrink: 0; width: 24px; height: 24px; background: var(--el-fill-color); border-radius: 50%; }
  [aria-current], .done { color: var(--el-color-primary); border-color: var(--el-color-primary); }
  [aria-current] span { color: var(--el-color-white); background: var(--el-color-primary); }
  .done span { background: var(--el-color-primary-light-9); }
  @media (max-width: 540px) { li { flex-direction: column; text-align: center; font-size: 12px; gap: 4px; } }
}
.token-scope-heading { display: flex; gap: 8px; justify-content: space-between; flex-wrap: wrap; padding: 12px 14px;
  background: var(--el-fill-color-lighter); border-radius: var(--ui-radius); margin-bottom: 18px;
  font-size: 13px; overflow-wrap: anywhere; color: var(--ui-text); span { color: var(--ui-muted); } }
.token-error { margin-top: 14px; }
.profile-page {
  width: 100%;
}
.profile-card {
  width: 100%;
}
.account-details {
  display: grid;
  grid-template-columns: minmax(0, 620px) minmax(310px, 380px);
  gap: clamp(24px, 4vw, 60px);
  margin-top: 8px;
  @media (max-width: 880px) {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--ui-gap);
  }
}
.account-summary {
  align-self: start;
  border-radius: var(--ui-radius);
  padding: var(--ui-gap);
  background: var(--el-fill-color-lighter);
  color: var(--ui-text);
  overflow-wrap: anywhere;
  h2 {
    margin: 0 0 16px;
    padding-bottom: 14px;
    border-bottom: 1px solid var(--ui-border);
    font-size: 18px;
    font-weight: 600;
  }
  dl {
    display: grid;
    align-items: center;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 16px;
    margin: 0;
    font-size: 14px;
  }
  dt { color: var(--ui-muted); }
  dd { margin: 0; text-align: end; font-variant-numeric: tabular-nums; }
  .profile-role {
    max-width: 100%;
    height: auto;
    min-height: 24px;
    white-space: normal;
    overflow-wrap: anywhere;
    line-height: 1.4;
  }
}
.profile-form .el-form-item:last-child { margin-bottom: 0; }
.pwd-form { max-width: 620px; margin-top: 12px; }
.avatar-updater {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  .avatar-tip { color: var(--ui-muted); font-size: 12px; line-height: 1.6; margin-top: 6px; }
}
.pwd-alert { margin-bottom: 16px; }
.token-toolbar, .token-actions, .token-intro > div {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px 14px;
  .el-button { margin: 0; }
}
.token-toolbar { justify-content: space-between; margin: 8px 0 20px; }
.token-intro h2 { margin: 0; font-size: 16px; font-weight: 600; }
.token-intro p, .scope-tip { width: 100%; margin: 6px 0 0; color: var(--ui-muted); font-size: 13px; line-height: 1.6; }
.token-actions { flex-direction: row-reverse; }
.token-table { margin-top: 16px; }
.token-reveal { margin-top: 16px; }
.token-reveal :deep(input) { font-family: monospace; }
.token-form .el-radio-group:not(.resource-mode) { gap: 4px 20px; }
.token-form .resource-mode { gap: 0; }
.token-form .el-radio { margin: 0; }
.token-guide {
  line-height: 1.7;
  font-size: 14px;
  p { margin: 0 0 14px; }
  h3 { margin: 24px 0 12px; font-size: 15px; }
  > code { display: block; background: var(--el-fill-color-light); border-radius: var(--ui-radius); padding: 12px; margin-bottom: 16px; overflow-wrap: anywhere; }
}
</style>
