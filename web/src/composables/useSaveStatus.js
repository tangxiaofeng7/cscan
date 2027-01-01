import { computed, ref, toValue, watch } from 'vue'
import { useI18n } from 'vue-i18n'

// Use the time of the confirmed receipt. A later edit invalidates the label
// immediately, including changes made through a switch, reset or preset.
export function useSaveStatus(draft, saving) {
  const { t, locale } = useI18n({ useScope: 'global' })
  const savedAt = ref(null)
  const current = computed(() => JSON.stringify(toValue(draft)))
  const baseline = ref(current.value)
  const error = ref('')
  watch(current, () => { error.value = '' }, { flush: 'sync' })

  function reset() {
    savedAt.value = null
    error.value = ''
    baseline.value = current.value
  }

  function confirm() {
    reset()
    savedAt.value = new Date()
  }

  const status = computed(() => {
    if (saving.value) return { type: 'info', message: t('feedback.saving') }
    if (error.value) return { type: 'error', message: error.value }
    if (current.value !== baseline.value) return { type: 'info', message: t('feedback.unsaved') }
    if (!savedAt.value) return {}
    const time = savedAt.value.toLocaleTimeString(locale.value, { hour12: false })
    return { type: 'success', message: t('feedback.savedAt', { time }) }
  })
  return { status, confirm, reset, error }
}
