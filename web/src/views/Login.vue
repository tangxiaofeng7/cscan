<template>
  <main class="login-container" :lang="localeStore.currentLocale"
    :data-system-status="systemFailed ? 'failed' : systemReady ? 'ready' : 'checking'">
    <header class="login-banner">
      <div class="brand">
        <div class="emblem">
          <img class="login-logo" :src="brandingStore.logoSrc" alt="" />
        </div>
        <span :title="brandingStore.displayTitle">
          <BrandWordmark :title="brandingStore.displayTitle" :logo="brandingStore.logoSrc" />
        </span>
      </div>
      <p :key="localeStore.currentLocale" class="product-title">
        <span v-for="(char, i) in t('auth.loginTitle')" :key="i"
          :style="{ '--letter': i }" aria-hidden="true">{{ char }}</span>
        <span class="sr-only">{{ t('auth.loginTitle') }}</span>
      </p>
      <div class="controls">
        <button class="control-btn" type="button" :title="nextLanguage" :aria-label="nextLanguage" @click="localeStore.toggleLocale">
          <Languages :size="18" aria-hidden="true" />
          {{ localeStore.currentLocale === 'zh-CN' ? 'EN' : '中' }}
        </button>
        <button class="control-btn" type="button" :title="nextTheme" :aria-label="nextTheme" @click="themeStore.toggleTheme">
          <el-icon :size="18"><Sunny v-if="themeStore.isDark" /><Moon v-else /></el-icon>
        </button>
      </div>
    </header>

    <section class="login-box" :class="{ 'has-wizard': showSetupWizard }">
      <div class="login-panel">
        <div v-if="systemChecking" class="login-loading" role="status" :aria-label="t('common.loading')">
          <el-icon class="is-loading" :size="32"><Loading /></el-icon>
        </div>
        <SetupWizard v-else-if="showSetupWizard" @completed="onWizardCompleted" />
        <div v-else class="form-content">
          <ReadFailure v-if="systemFailed" class="system-status-error"
            :message="t('accountFeedback.systemUnavailable')" @retry="checkSystemStatus" />
          <el-alert v-if="registrationNotice" type="info" :closable="false" :title="t(registrationNotice)" />
          <div class="login-header">
            <h1>{{ t(isRegisterMode ? 'auth.createAccount' : 'auth.welcomeBack') }}</h1>
            <p>{{ t(isRegisterMode ? 'auth.registerSubtitle' : 'auth.loginSubtitle', { brand: brandingStore.displayTitle }) }}</p>
          </div>

          <el-form
            v-if="!isRegisterMode" ref="loginFormRef" :model="loginForm" :rules="loginRules"
            :validate-on-rule-change="false"
            class="login-form" label-position="top" hide-required-asterisk @submit.prevent="handleLogin"
          >
            <el-form-item prop="username" :label="t('auth.username')">
              <el-input
                ref="usernameInput" v-model="loginForm.username" :placeholder="t('auth.pleaseEnterUsername')" :prefix-icon="User"
                size="large" name="username" autocomplete="username"
              />
            </el-form-item>
            <el-form-item prop="password" :label="t('auth.password')">
              <el-input
                :key="loginFields.keys.password" v-model="loginForm.password" type="password" :placeholder="t('auth.pleaseEnterPassword')"
                :prefix-icon="Lock" size="large" name="password" autocomplete="current-password" show-password
              />
            </el-form-item>
            <el-button native-type="submit" type="primary" size="large" :loading="loginLoading" class="login-btn">
              {{ t('auth.login') }}
              <el-icon v-if="!loginLoading" class="el-icon--right"><Right /></el-icon>
            </el-button>
          </el-form>

          <el-form
            v-else ref="registerFormRef" :model="registerForm" :rules="registerRules"
            :validate-on-rule-change="false"
            class="login-form" label-position="top" hide-required-asterisk @submit.prevent="handleRegister"
          >
            <el-form-item prop="username" :label="t('auth.username')">
              <el-input
                ref="usernameInput" v-model="registerForm.username" :placeholder="t('auth.pleaseEnterUsername')" :prefix-icon="User"
                size="large" name="username" autocomplete="username"
              />
            </el-form-item>
            <el-form-item prop="password" :label="t('auth.password')">
              <el-input
                :key="registerFields.keys.password" v-model="registerForm.password" type="password" :placeholder="t('auth.pleaseEnterPassword')"
                :prefix-icon="Lock" size="large" name="password" autocomplete="new-password" show-password
              />
            </el-form-item>
            <el-form-item prop="confirmPassword" :label="t('auth.confirmPassword')">
              <el-input
                :key="registerFields.keys.confirmPassword" v-model="registerForm.confirmPassword" type="password" :placeholder="t('auth.pleaseConfirmPassword')"
                :prefix-icon="Lock" size="large" name="confirm-password" autocomplete="new-password" show-password
              />
            </el-form-item>
            <el-button native-type="submit" type="primary" size="large" :loading="registerLoading" class="login-btn">
              {{ t('auth.register') }}
            </el-button>
          </el-form>

          <div v-if="registerEnabled && !registrationNotice" class="form-footer">
            {{ t(isRegisterMode ? 'auth.hasAccount' : 'auth.noAccount') }}
            <button type="button" class="toggle-link" :disabled="loginLoading || registerLoading" @click="toggleMode">
              {{ t(isRegisterMode ? 'auth.login' : 'auth.register') }}
            </button>
          </div>
        </div>
      </div>
    </section>
  </main>
</template>

<script setup>
import { ref, reactive, computed, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { loginDestination } from '@/utils/loginDestination'
import { feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { useUserStore } from '@/stores/user'
import { useThemeStore } from '@/stores/theme'
import { useLocaleStore } from '@/stores/locale'
import { useBrandingStore } from '@/stores/branding'
import { Sunny, Moon, Loading, User, Lock, Right } from '@element-plus/icons-vue'
import { register as apiRegister } from '@/api/auth'
import { Languages } from 'lucide-vue-next'
import SetupWizard from '@/components/SetupWizard.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { successfulResponse, useReadState } from '@/composables/useReadState'
import { passwordRule, revalidateErrors, useCredentialReset, validateCredentials } from '@/utils/validators'
import BrandWordmark from '@/components/common/BrandWordmark.vue'

const router = useRouter()
const { t, locale } = useI18n()
const userStore = useUserStore()
const themeStore = useThemeStore()
const localeStore = useLocaleStore()
const brandingStore = useBrandingStore()

const nextLanguage = computed(() => localeStore.currentLocale === 'zh-CN' ? 'English' : '简体中文')
const nextTheme = computed(() => t(themeStore.isDark ? 'theme.switchToLight' : 'theme.switchToDark'))

const isRegisterMode = ref(false)
const usernameInput = ref()
const loginFormRef = ref()
const registerFormRef = ref()
revalidateErrors(locale, loginFormRef, registerFormRef)
const loginLoading = ref(false)
const registerLoading = ref(false)
const systemHasUsers = ref(null) // null=未检测, false=无用户(首次部署), true=已有用户
const { failed: systemFailed, ready: systemReady, run: readSystemStatus } = useReadState()
const systemChecking = computed(() => !systemReady.value && !systemFailed.value)
let statusRequest
const registrationNotice = ref('')
const registerEnabled = ref(false) // 注册开关（后端 /system/status 返回，默认关闭）

const showSetupWizard = computed(() => systemReady.value && systemHasUsers.value === false)

const loginForm = reactive({
  username: '',
  password: ''
})
const loginFields = useCredentialReset(loginForm)

const registerForm = reactive({
  username: '',
  password: '',
  confirmPassword: ''
})
const registerFields = useCredentialReset(registerForm)

// 检测系统是否已有用户（首次部署时显示引导式注册向导）
async function checkSystemStatus() {
  if (statusRequest || loginLoading.value || registerLoading.value) return false
  registerEnabled.value = false
  systemHasUsers.value = null
  isRegisterMode.value = false
  registerForm.password = registerForm.confirmPassword = ''
  const controller = new AbortController()
  statusRequest = controller
  const timer = setTimeout(() => controller.abort(), 10000)
  try {
    return await readSystemStatus(async () => {
      const res = await fetch('/api/v1/system/status', {
        method: 'POST', signal: controller.signal,
        headers: { 'Content-Type': 'application/json' }, body: '{}'
      })
      if (res.ok !== true) throw new Error('System status unavailable')
      return res.json()
    }, data => {
      // 旧版只返回 hasUsers，未明确开放时隐藏普通注册入口。
      if (controller.signal.aborted || typeof data.hasUsers !== 'boolean' ||
          (data.isFirstDeploy !== undefined && data.isFirstDeploy !== !data.hasUsers) ||
          (data.registerEnabled !== undefined && typeof data.registerEnabled !== 'boolean') ||
          (!data.hasUsers && data.registerEnabled === false)) {
        throw new Error('Invalid system status')
      }
      systemHasUsers.value = data.hasUsers
      registerEnabled.value = data.hasUsers && data.registerEnabled === true
    })
  } finally {
    clearTimeout(timer)
    statusRequest = undefined
  }
}

onMounted(checkSystemStatus)
onBeforeUnmount(() => statusRequest?.abort())

// 向导完成后刷新系统状态，切回登录界面
function onWizardCompleted() {
  systemHasUsers.value = true
  // 首装完成后注册默认关闭，需管理员显式开启
  registerEnabled.value = false
}

const validateConfirmPassword = (rule, value, callback) => {
  if (!value) {
    callback(new Error(t('auth.pleaseConfirmPassword')))
  } else if (value !== registerForm.password) {
    callback(new Error(t('auth.passwordMismatch')))
  } else {
    callback()
  }
}

const loginRules = computed(() => ({
  username: [{ required: true, whitespace: true, message: t('auth.pleaseEnterUsername'), trigger: 'blur' }],
  password: [{ required: true, message: t('auth.pleaseEnterPassword'), trigger: 'blur' }]
}))

const registerRules = computed(() => ({
  username: [{ required: true, whitespace: true, message: t('auth.pleaseEnterUsername'), trigger: 'blur' }],
  password: [
    { required: true, message: t('auth.pleaseEnterPassword'), trigger: 'blur' },
    passwordRule(locale)
  ],
  confirmPassword: [{ validator: validateConfirmPassword, trigger: 'blur' }]
}))

function toggleMode() {
  // 注册关闭时禁止切入注册模式（入口已隐藏，此处兜底）
  if (!isRegisterMode.value && (!systemReady.value || !registerEnabled.value || registrationNotice.value)) return
  loginForm.password = registerForm.password = registerForm.confirmPassword = ''
  isRegisterMode.value = !isRegisterMode.value
  nextTick(() => usernameInput.value?.focus())
}

async function handleLogin() {
  if (loginLoading.value || systemChecking.value) return
  const credentials = await validateCredentials(loginFormRef, loginForm)
  if (!credentials || loginLoading.value || systemChecking.value || isRegisterMode.value) return
  loginLoading.value = true
  try {
    const res = await userStore.login(credentials)
    if (successfulResponse(res)) {
      feedback.success(t('auth.loginSuccess'))
      router.replace(loginDestination(router))
      return
    }
    loginFields.clearSubmitted(credentials.password)
    if (res?.code === 403) {
      feedback.error(t('error.forbidden'))
    } else if (res?.code === 429) {
      feedback.warning(t('error.loginThrottled'))
    } else if (res?.code === 10004) {
      feedback.warning(t('login.pendingApproval'))
    } else if (res?.code === 10003) {
      feedback.error(t('login.accountDisabled'))
    } else if (res?.code === 401 || res?.code === 10002) {
      feedback.error(t('accountFeedback.invalidCredentials'))
    } else {
      feedback.error(t('auth.loginFailed'))
    }
  } catch (e) {
    if ([401, 403].includes(e?.response?.status) || e?.code === 'INVALID_LOGIN_RESPONSE') loginFields.clearSubmitted(credentials.password)
    if (e?.code === 401) feedback.warning(t('auth.tabChanged'))
    else if (e?.code === 'INVALID_LOGIN_RESPONSE') feedback.error(t('auth.loginFailed'))
    // 网络异常已由全局响应拦截器统一提示，此处仅兜底防止未处理拒绝
  } finally {
    loginLoading.value = false
  }
}

async function handleRegister() {
  if (registerLoading.value || !isRegisterMode.value || !registerEnabled.value || registrationNotice.value) return
  const credentials = await validateCredentials(registerFormRef, registerForm)
  if (!credentials || registerLoading.value || !isRegisterMode.value || !registerEnabled.value || !systemReady.value) return
  registerLoading.value = true
  credentials.username = credentials.username.trim()
  try {
    const res = await apiRegister(credentials)
    if (successfulResponse(res)) {
      isRegisterMode.value = false
      loginForm.username = credentials.username
      loginForm.password = ''
      registerForm.password = registerForm.confirmPassword = ''
      // 旧服务仅返回中文消息。状态无法确认时让用户手动登录。
      if (res.status !== 'enable') {
        registrationNotice.value = res.status === 'pending' || (!res.status && typeof res.msg === 'string' && res.msg.includes('审核'))
          ? 'login.pendingApproval' : 'accountFeedback.registered'
        return
      }
      const loginRes = await userStore.login(credentials).catch(() => null)
      if (successfulResponse(loginRes)) {
        feedback.success(t('auth.registerSuccess'))
        router.replace(loginDestination(router))
      } else if (loginRes?.code === 10004) registrationNotice.value = 'login.pendingApproval'
      else if (loginRes?.code === 10003) registrationNotice.value = 'login.accountDisabled'
      else registrationNotice.value = 'accountFeedback.loginAfterRegister'
    } else {
      const failure = res?.code === 0 ? res.data : res
      if (failure?.code === 403) {
        registerEnabled.value = false
        isRegisterMode.value = false
        loginForm.password = registerForm.password = registerForm.confirmPassword = ''
      } else if (failure?.code === 401) registerFields.clearSubmitted(credentials.password)
      const reason = failure?.code === 403 ? 'accountFeedback.registrationClosed'
        : failure?.msg === '用户名已存在' ? 'accountFeedback.usernameTaken' : 'auth.registerFailed'
      feedback.error(t(reason))
    }
  } catch (e) {
    // HTTP 401 的提示已由全局拦截器处理。
    if (e?.response?.status === 401) registerFields.clearSubmitted(credentials.password)
  } finally {
    registerLoading.value = false
  }
}
</script>

<style scoped>
.login-container {
  --entry-primary: var(--ui-ink, var(--el-color-primary));
  --entry-ink: var(--ui-text, hsl(var(--foreground)));
  --entry-muted: var(--ui-muted, hsl(var(--muted-foreground)));
  --entry-surface: var(--ui-surface, hsl(var(--card)));
  --entry-line: var(--ui-border, hsl(var(--border)));
  min-height: 100vh;
  min-height: 100dvh;
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
  background: var(--entry-surface);
  color: var(--entry-ink);
}

.login-banner {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 16px;
  padding: 32px 16px;
  text-align: center;
  color: #fafafa;
  background: #101012;
}

.controls {
  position: absolute;
  inset: 20px 24px auto auto;
  justify-self: end;
  display: flex;
  align-items: center;
  gap: 4px;
}

.control-btn,
.toggle-link {
  cursor: pointer;
  border: none;
  color: var(--entry-muted);
  background: transparent;
  font: inherit;
}

.control-btn {
  display: flex;
  gap: 5px;
  align-items: center;
  justify-content: center;
  height: 34px;
  padding: 0 9px;
  border-radius: 7px;
  font-size: 12px;
  font-weight: 600;
  color: var(--entry-ink);
}

.control-btn:hover {
  background: var(--ui-soft, hsl(var(--muted)));
  color: var(--entry-primary);
}

.control-btn:focus-visible,
.toggle-link:focus-visible {
  outline: 2px solid var(--entry-primary);
  outline-offset: 2px;
}

.login-box {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  place-items: center;
  padding: 64px 32px;
}

.brand {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 26px;
  max-width: 100%;
  font-size: 28px;
  font-weight: 700;
  line-height: 1.25;
  min-width: 0;
}

.brand span {
  max-width: 100%;
  overflow-wrap: anywhere;
  text-wrap: balance;
}

.emblem {
  position: relative;
  flex: none;
  display: grid;
  place-items: center;
  width: clamp(224px, min(29vw, 40vh), 320px);
  aspect-ratio: 1;
  border-radius: 50%;
  border: 1px solid rgb(255 255 255 / 10%);
}

.emblem::before, .emblem::after {
  content: '';
  position: absolute;
  border-radius: inherit;
  border: 1px solid rgb(255 255 255 / 15%);
  inset: 12.5%;
}

.emblem::after {
  inset: 25%;
  border-color: rgb(255 255 255 / 20%);
  background: var(--entry-surface);
}

.login-logo {
  position: relative;
  z-index: 1;
  width: 35%;
  height: 35%;
  object-fit: contain;
}

.product-title {
  margin: 0;
  max-width: 330px;
  text-wrap: balance;
  font-size: 14px;
  letter-spacing: .06em;
  color: #b4b4bd;
  line-height: 1.6;
}

.product-title:lang(en) { letter-spacing: 0; }
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
}

@media (prefers-reduced-motion: no-preference) {
  .product-title span[aria-hidden] {
    --speed: 92ms;
    animation: type-letter var(--speed) steps(1, end) calc(var(--letter) * var(--speed) + 150ms) backwards;
  }
  .product-title:lang(en) span[aria-hidden] { --speed: 40ms; }
}

@keyframes type-letter {
  from { opacity: 0; }
  1% { opacity: 1; box-shadow: 2px 0 currentColor; }
  to { opacity: 1; box-shadow: none; }
}

.login-panel {
  width: min(100%, 448px);
  min-width: 0;
}

.has-wizard .login-panel { width: min(100%, 492px); }

.login-loading { display: grid; place-items: center; min-height: 300px; color: var(--entry-primary); }
.form-content { width: 100%; }
.system-status-error :deep(.el-alert__content) {
  min-width: 0;
  flex: 1;
}
.system-status-error :deep(.el-alert__title) {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 12px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}
.system-status-error :deep(.el-button) {
  margin-inline-start: 0;
  min-height: 32px;
}

.login-header { margin-bottom: 32px; text-align: center; }
.form-content > .el-alert { margin-bottom: 20px; }
.login-header h1 {
  font-size: 24px;
  letter-spacing: -.015em;
  line-height: 1.25;
  font-weight: 600;
}

.login-header p {
  margin: 9px 0 0;
  font-size: 14px;
  line-height: 1.6;
  color: var(--entry-muted);
  overflow-wrap: anywhere;
}

.login-panel :deep(.el-form-item) {
  margin-bottom: 18px;
}

.login-panel :deep(.el-form-item__label) {
  color: var(--entry-ink);
  font-size: 14px;
  font-weight: 500;
  margin-bottom: 8px;
  line-height: 1.5;
}

.login-panel :deep(.el-input__wrapper) {
  min-height: 40px;
}

.login-panel :deep(.el-input__prefix) {
  font-size: 17px;
  color: var(--entry-muted);
}

.login-panel :deep(.el-form-item__error) {
  position: static;
  line-height: 1.35;
  padding-top: 5px;
}

.login-panel .login-btn {
  width: 100%;
  height: 40px;
  font-size: 14px;
  font-weight: 600;
  margin-top: 7px;
}

.form-footer {
  text-align: center;
  margin-top: 22px;
  font-size: 14px;
  color: var(--entry-muted);
}

.toggle-link {
  font-weight: 600;
  color: var(--entry-primary);
  padding: 4px;
}
.toggle-link:hover { text-decoration: underline; }

@media (max-width: 1023px) {
  .login-container {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto 1fr;
  }
  .login-banner {
    display: grid;
    grid-template-columns: minmax(0, max-content) auto 1fr;
    padding: 12px 20px;
    border-bottom: 1px solid var(--entry-line);
    background: var(--entry-surface);
    color: var(--entry-ink);
    text-align: start;
  }
  .brand { flex-direction: row; font-size: 18px; gap: 8px; }
  .brand span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .emblem { width: 32px; border: 0; }
  .emblem::before, .emblem::after { display: none; }
  .login-logo { width: 100%; height: 100%; }
  .product-title {
    font-size: 13px;
    color: var(--entry-muted);
    padding-left: 16px;
    border-left: 1px solid var(--entry-line);
  }
  .controls { position: static; }
  .login-box { padding: 32px 24px 72px; }
}

@media (max-width: 640px) {
  .login-banner {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 4px 8px;
    padding: 12px 16px;
  }
  .controls { grid-area: 1 / 2; }
  .product-title {
    grid-column: 1 / -1;
    max-width: none;
    border: 0;
    padding-left: 40px;
  }
  .login-box { padding: 28px 20px 48px; }
  .system-status-error :deep(.el-button) { min-height: 44px; }
  .login-header { margin-bottom: 24px; }
  .login-panel :deep(.el-input__inner) { font-size: 16px; }
}

@media (max-height: 670px) {
  .login-box { padding-bottom: 20px; }
  .login-header { margin-bottom: 20px; }
}
@media (max-width: 640px) and (max-height: 670px) {
  .login-box { padding-block: 12px; }
}
</style>
