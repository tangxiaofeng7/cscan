import { onScopeDispose } from 'vue'
import { useI18n } from 'vue-i18n'
import { clearFeedback, feedback } from '@/utils/feedback'
import { useActionFeedback } from './useActionFeedback'

// Keep the existing legacy copy path for browsers without the clipboard API.
// Explicit permission denials and one-time tokens must never use it.
function copySelection(text) {
  const previous = document.activeElement
  const input = document.createElement('textarea')
  try {
    input.value = text
    input.style.cssText = 'position:fixed;left:-99999px;top:0'
    document.body.appendChild(input)
    input.focus({ preventScroll: true })
    input.select()
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    input.value = ''
    input.remove()
    previous?.focus?.({ preventScroll: true })
  }
}

// A manual-copy hint can also select the current field. Never keep the text
// or its owner in the global feedback queue.
export function useCopyFeedback({ legacy = false, isCurrent, successMessage, manualCopy } = {}) {
  const { t } = useI18n({ useScope: 'global' })
  const actions = useActionFeedback()
  let version = 0
  const reset = () => {
    ++version
    actions.clear()
  }
  onScopeDispose(reset)

  async function copy(text, id = 'copy') {
    if (!text) return
    const attempt = ++version
    actions.reset(id)
    let success = false
    try {
      await navigator.clipboard.writeText(text)
      success = true
    } catch (error) {
      if (legacy && version === attempt && !['NotAllowedError', 'SecurityError'].includes(error?.name)) {
        success = copySelection(text)
      }
    }
    if (version !== attempt || (isCurrent && !isCurrent())) return
    if (success) {
      clearFeedback('clipboard')
      actions.done(id, successMessage?.() ?? t('feedback.copied'))
    } else if (manualCopy) {
      feedback.warning(manualCopy(), 'clipboard')
    } else feedback.error(t('feedback.copyFailed'), 'clipboard')
  }
  return { copy, reset, has: actions.has }
}
