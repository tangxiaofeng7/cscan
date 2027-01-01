<template>
  <section class="setup-container">
    <h1>{{ t('setup.wizardTitle') }}</h1>
    <ol class="step-indicator">
      <li
        v-for="(step, index) in steps" :key="step.titleKey"
        :aria-current="index === currentStep ? 'step' : undefined"
        :class="{ active: index === currentStep, completed: index < currentStep }"
      >
        <span class="step-circle">
          <el-icon v-if="currentStep > index"><Check /></el-icon>
          <span v-else>{{ index + 1 }}</span>
        </span>
        <span class="step-title">{{ t(step.titleKey) }}</span>
      </li>
    </ol>

    <section v-if="currentStep === 0" class="step-content">
      <p>{{ t('setup.welcomeText') }}</p>
      <ul class="feature-list">
        <li><el-icon><Monitor /></el-icon>{{ t('setup.featureScan') }}</li>
        <li><el-icon><Search /></el-icon>{{ t('setup.featureAsset') }}</li>
        <li><el-icon><Bell /></el-icon>{{ t('setup.featureMonitor') }}</li>
      </ul>
      <el-button size="large" type="primary" class="start-btn" @click="handleNext">
        {{ t('setup.btnNext') }} <el-icon class="el-icon--right"><Right /></el-icon>
      </el-button>
    </section>

    <section v-else-if="currentStep === 1" class="step-content">
      <p>{{ t('setup.adminSetupDesc') }}</p>
      <el-form ref="formRef" :model="form" :rules="rules" :validate-on-rule-change="false" label-position="top" hide-required-asterisk @submit.prevent="handleSubmit">
        <el-form-item prop="username" :label="t('auth.username')">
          <el-input
            v-model="form.username" :placeholder="t('auth.pleaseEnterUsername')" :prefix-icon="User"
            size="large" name="username" autocomplete="username"
          />
        </el-form-item>
        <el-form-item prop="password" :label="t('auth.password')">
          <el-input
            :key="registerFields.keys.password" v-model="form.password" type="password" :placeholder="t('auth.pleaseEnterPassword')"
            :prefix-icon="Lock" size="large" name="password" autocomplete="new-password" show-password
          />
          <div v-if="form.password" class="password-strength">
            <span
              v-for="i in 4" :key="i" class="strength-bar"
              :style="{ background: i <= passwordStrengthLevel ? strengthColor : '' }"
            />
            <span :style="{ color: strengthColor }">{{ t('setup.passwordStrength') }} · {{ strengthLabel }}</span>
          </div>
        </el-form-item>
        <el-form-item prop="confirmPassword" :label="t('auth.confirmPassword')">
          <el-input
            :key="registerFields.keys.confirmPassword" v-model="form.confirmPassword" type="password" :placeholder="t('auth.pleaseConfirmPassword')"
            :prefix-icon="Lock" size="large" name="confirm-password" autocomplete="new-password" show-password
          />
        </el-form-item>
        <div class="wizard-footer">
          <el-button size="large" :disabled="submitting" @click="handlePrev">{{ t('setup.btnPrev') }}</el-button>
          <el-button type="primary" size="large" native-type="submit" :loading="submitting">
            {{ t('setup.btnSubmit') }}
          </el-button>
        </div>
      </el-form>
    </section>

    <section v-else class="step-content complete-step" role="status">
      <el-icon :size="54"><CircleCheckFilled /></el-icon>
      <h2>{{ t('setup.completeSuccess') }}</h2>
      <p>{{ t('setup.completeDesc') }}</p>
    </section>
  </section>
</template>

<script setup>
import { ref, reactive, computed, onBeforeUnmount } from 'vue'
import { feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { User, Lock, Check, Monitor, Search, Bell, CircleCheckFilled, Right } from '@element-plus/icons-vue'
import { register as apiRegister } from '@/api/auth'
import { successfulResponse } from '@/composables/useReadState'
import { passwordRule, revalidateErrors, useCredentialReset, validateCredentials } from '@/utils/validators'

const { t, locale } = useI18n()

const emit = defineEmits(['completed'])

const currentStep = ref(0)
const submitting = ref(false)
let completionTimer
onBeforeUnmount(() => clearTimeout(completionTimer))
const formRef = ref()
revalidateErrors(locale, formRef)

const steps = [
  { titleKey: 'setup.stepWelcome' },
  { titleKey: 'user.admin' },
  { titleKey: 'setup.stepComplete' },
]

const form = reactive({
  username: '',
  password: '',
  confirmPassword: '',
})
const registerFields = useCredentialReset(form)

const validateConfirmPassword = (rule, value, callback) => {
  if (!value) {
    callback(new Error(t('auth.pleaseConfirmPassword')))
  } else if (value !== form.password) {
    callback(new Error(t('auth.passwordMismatch')))
  } else {
    callback()
  }
}

const rules = computed(() => ({
  username: [{ required: true, whitespace: true, message: t('auth.pleaseEnterUsername'), trigger: 'blur' }],
  password: [
    { required: true, message: t('auth.pleaseEnterPassword'), trigger: 'blur' },
    passwordRule(locale),
  ],
  confirmPassword: [{ validator: validateConfirmPassword, trigger: 'blur' }],
}))

// Password strength evaluation (0-4)
const passwordStrengthLevel = computed(() => {
  const pwd = form.password
  if (!pwd) return 0
  let level = 0
  if (Array.from(pwd).length >= 8 && new TextEncoder().encode(pwd).length <= 72) level++
  if (/[A-Z]/.test(pwd) && /[a-z]/.test(pwd)) level++
  if (/[0-9]/.test(pwd)) level++
  if (/[^A-Za-z0-9]/.test(pwd) || pwd.length >= 16) level++
  return level
})

const strengthColor = computed(() => {
  const level = passwordStrengthLevel.value
  if (level <= 1) return 'var(--el-color-danger)'
  if (level <= 2) return 'var(--el-color-warning)'
  return 'var(--el-color-success)'
})

const strengthLabel = computed(() => {
  const level = passwordStrengthLevel.value
  if (level <= 1) return t('setup.passwordWeak')
  if (level <= 2) return t('setup.passwordMedium')
  return t('setup.passwordStrong')
})

function handleNext() {
  currentStep.value = Math.min(currentStep.value + 1, steps.length - 1)
}

function handlePrev() {
  form.password = form.confirmPassword = ''
  currentStep.value = Math.max(currentStep.value - 1, 0)
}

async function handleSubmit() {
  if (submitting.value) return
  const credentials = await validateCredentials(formRef, form)
  if (!credentials || submitting.value || currentStep.value !== 1) return
  submitting.value = true
  const { username, password } = credentials
  try {
    const res = await apiRegister({ username: username.trim(), password })
    if (successfulResponse(res)) {
      form.password = form.confirmPassword = ''
      feedback.success(t('auth.registerSuccess'))
      currentStep.value = steps.length - 1
      completionTimer = setTimeout(() => emit('completed'), 1800)
    } else {
      const failure = res?.code === 0 ? res.data : res
      if ([401, 403].includes(failure?.code)) registerFields.clearSubmitted(password)
      const reason = failure?.code === 403 ? 'accountFeedback.registrationClosed'
        : failure?.msg === '用户名已存在' ? 'accountFeedback.usernameTaken' : 'auth.registerFailed'
      feedback.error(t(reason))
    }
  } catch (error) {
    // HTTP 401 的提示已由全局拦截器处理。
    if (error?.response?.status === 401) registerFields.clearSubmitted(password)
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.setup-container { width: 100%; }
h1 {
  font-size: clamp(22px, 2.2vw, 28px);
  line-height: 1.3;
  font-weight: 700;
}

.step-indicator {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  list-style: none;
  margin-block: 24px;
}
.step-indicator li {
  display: flex;
  align-items: center;
  flex-direction: column;
  gap: 8px;
  position: relative;
  color: var(--entry-muted);
  text-align: center;
  padding-inline: 3px;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.step-indicator li + li::before {
  content: "";
  position: absolute;
  width: calc(100% - 44px);
  height: 2px;
  top: 14px;
  left: calc(-50% + 22px);
  background: var(--entry-line);
}

.step-circle {
  width: 30px;
  height: 30px;
  border-radius: 50%;
  display: grid;
  place-items: center;
  background: var(--ui-bg, hsl(var(--muted)));
  font-weight: 600;
}

.step-indicator :is(.active, .completed) .step-circle {
  background: var(--entry-primary);
  color: var(--el-color-primary-contrast, white);
}

.step-indicator .active .step-circle {
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--entry-primary) 11%, transparent);
}
.step-indicator :is(.active, .completed) .step-title {
  font-weight: 600;
  color: var(--entry-ink);
}
.step-indicator .completed + li::before {
  background: var(--entry-primary);
}

.step-content p {
  font-size: 14px;
  line-height: 1.65;
  color: var(--entry-muted);
  margin-bottom: 18px;
}

.feature-list {
  margin-bottom: 24px;
  padding: 12px 16px;
  border-radius: 10px;
  background: var(--ui-bg, hsl(var(--muted)));
}

.feature-list li {
  display: flex;
  align-items: center;
  gap: 12px;
  padding-block: 9px;
  font-size: 14px;
  line-height: 1.45;
}

.feature-list .el-icon {
  font-size: 19px;
  color: var(--entry-primary);
}

.password-strength {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  line-height: 1.35;
  padding-top: 8px;
}

.strength-bar {
  flex: 1;
  background: var(--entry-line);
  height: 4px;
  border-radius: 3px;
}

.complete-step {
  padding-block: 20px;
  text-align: center;
}

.complete-step .el-icon { color: var(--el-color-success); }
.complete-step h2 { font-size: 18px; margin-block: 12px; }
.start-btn { width: 100%; }

.wizard-footer {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
}

.wizard-footer .el-button { flex: 1; margin: 0; }
.wizard-footer .el-button, .start-btn {
  height: 44px;
  font-weight: 600;
}

@media (prefers-reduced-motion: no-preference) {
  .step-content { animation: step-in .22s ease-out; }
}
@keyframes step-in {
  from { opacity: 0; transform: translateY(6px); }
}
</style>
