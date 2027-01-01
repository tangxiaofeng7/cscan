import { nextTick, reactive, watch } from 'vue'
import { focusFirstInvalidField } from '@/utils/formFocus'

export function usernameError(value, locale = 'zh-CN') {
  if (typeof value === 'string' && value.trim()) return ''
  return locale === 'en-US' ? 'Enter a username.' : '请输入用户名'
}

// Match the Go validator. Count Unicode code points for the minimum and UTF-8
// bytes for the storage limit. Never truncate or trim a password.
export function passwordError(value, locale = 'zh-CN') {
  const english = locale === 'en-US'
  if (typeof value !== 'string' || Array.from(value).length < 8) {
    return english ? 'Use at least 8 characters.' : '密码长度不能少于8位'
  }
  if (new TextEncoder().encode(value).length > 72) {
    return english ? 'Use at most 72 UTF-8 bytes.' : '密码长度不能超过72字节'
  }
  if (!/[A-Z]/.test(value) || !/[a-z]/.test(value) || !/[0-9]/.test(value)) {
    return english ? 'Include an uppercase letter, a lowercase letter and a number.' : '密码必须包含大写字母、小写字母和数字'
  }
  return ''
}

export function passwordRule(locale) {
  return {
    trigger: 'blur',
    validator(_, value, done) {
      const error = value && passwordError(value, locale.value)
      done(error ? new Error(error) : undefined)
    }
  }
}

// Only translate errors already visible. Validating untouched inputs on a
// language change makes an empty form look as if it has been submitted.
export function revalidateErrors(locale, ...forms) {
  watch(locale, () => {
    for (const form of forms) {
      const fields = form.value?.fields?.filter(f => f.validateState === 'error').map(f => f.prop)
      if (fields?.length) form.value.validateField(fields).catch(() => {})
    }
  }, { flush: 'post' })
}

// Only clear the submitted values. Let the old inputs discard their text
// before remounting them with Element Plus password visibility reset.
export function useCredentialReset(model) {
  const keys = reactive({ password: 0, confirmPassword: 0 })
  function clearSubmitted(password) {
    for (const field of Object.keys(keys)) {
      if (model[field] !== password) continue
      model[field] = ''
      nextTick(() => { keys[field]++ })
    }
  }
  return { keys, clearSubmitted }
}

// Bind validation to this mounted form and its inputs. Two submits can otherwise
// both finish validation before the first request starts.
const validating = new WeakSet()
export async function validateCredentials(formRef, model) {
  const form = formRef.value
  if (!form || validating.has(form)) return
  const { username, password, confirmPassword } = model
  const trigger = form.$el?.ownerDocument?.activeElement
  validating.add(form)
  try {
    let valid
    try {
      valid = await form.validate()
    } catch {
      valid = false
    }
    if (form !== formRef.value || model.username !== username ||
        model.password !== password || model.confirmPassword !== confirmPassword) return
    if (valid !== false) return { username, password }
    if (trigger && trigger === form.$el?.ownerDocument?.activeElement) await focusFirstInvalidField(form)
  } finally {
    validating.delete(form)
  }
}
