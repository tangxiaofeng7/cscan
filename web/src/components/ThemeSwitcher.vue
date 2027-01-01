<template>
  <button v-if="showSwitch" type="button" class="theme-switch-btn" :title="switchLabel"
    :aria-label="switchLabel" @click="theme.toggleTheme">
    <component :is="theme.isDark ? Moon : Sun" :size="17" aria-hidden="true" />
  </button>
  <button type="button" class="app-settings-btn" :title="t('theme.settings')" :aria-label="t('theme.settings')"
    aria-haspopup="dialog" :aria-expanded="open" @click="show">
    <Settings :size="17" :stroke-width="1.7" aria-hidden="true" />
  </button>
  <AppDrawer v-model="open" class="appearance-drawer" :title="t('theme.settings')" size="896px"
    append-to-body destroy-on-close :show-close="false" :locked="saving" @close="cancel">
    <template #header="{ close, titleId }">
      <div class="settings-heading">
        <div>
          <h2 :id="titleId">{{ t('theme.settings') }}</h2>
          <p>{{ t('appearance.hint') }}</p>
        </div>
        <button type="button" :disabled="saving" :aria-label="t('common.close')" @click="close">
          <X :size="16" aria-hidden="true" />
        </button>
      </div>
    </template>
    <ApplicationSettings v-model:language="language" :inert="saving" />
    <template #footer>
      <div class="settings-footer">
        <p>{{ t(canApplyShared ? 'theme.shared' : 'appearance.localHint') }}</p>
        <div class="settings-actions">
          <button type="button" class="copy" :disabled="saving" @click="copy">
            <component :is="clipboard.has('copy') ? Check : Clipboard" :size="16" aria-hidden="true" />{{ t(clipboard.has('copy') ? 'feedback.copied' : 'appearance.copy') }}
          </button>
          <button type="button" :disabled="saving" @click="reset">{{ t('theme.reset') }}</button>
          <button type="button" :disabled="saving" @click="finish(false)">{{ t('appearance.local') }}</button>
          <button v-if="canApplyShared" type="button" :disabled="saving" @click="finish(true)">
            {{ t('theme.apply') }}
          </button>
        </div>
      </div>
    </template>
  </AppDrawer>
</template>

<script setup>
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { clearFeedback, feedback } from '@/utils/feedback'
import { Check, Clipboard, Moon, Settings, Sun, X } from 'lucide-vue-next'
import { showSaveError } from '@/views/settings/saveFeedback'
import { useThemeStore } from '@/stores/theme'
import { useLocaleStore } from '@/stores/locale'
import { useAppearanceStore } from '@/stores/appearance'
import { locale as defaultLocale } from '@/config/application-defaults.json'
import ApplicationSettings from './appearance/ApplicationSettings.vue'
import AppDrawer from './common/AppDrawer.vue'

defineProps({ showSwitch: { type: Boolean, default: true } })

const { t } = useI18n()
const clipboard = useCopyFeedback({ successMessage: () => t('appearance.copied') })
const theme = useThemeStore()
const canApplyShared = computed(() => theme.canApplyShared())
const locale = useLocaleStore()
const appearance = useAppearanceStore()
const switchLabel = computed(() => t(theme.isDark ? 'theme.switchToLight' : 'theme.switchToDark'))
const open = ref(false)
const saving = ref(false)
const language = ref(defaultLocale)
let original

function show() {
  if (open.value) return
  original = { theme: theme.startEditing(), layout: { ...appearance.options } }
  try {
    language.value = localStorage.getItem('locale') || defaultLocale
  } catch {
    language.value = locale.currentLocale
  }
  open.value = true
}

function cancel() {
  if (!original) return
  clipboard.reset()
  open.value = false
  saving.value = false
  theme.restore(original.theme)
  Object.assign(appearance.options, original.layout)
  original = undefined
}
// 已打开的试色和保存都属于原登录和权限，恢复权限也不能重新启用旧回执。
watch(() => theme.accessRevision, cancel, { flush: 'sync' })
onBeforeUnmount(cancel)

function reset() {
  theme.reset()
  appearance.reset()
  language.value = defaultLocale
}

function copy() {
  if (!original || saving.value) return
  const config = { ...theme.snapshot(), layout: appearance.options, locale: language.value }
  return clipboard.copy(JSON.stringify(config, null, 2))
}

async function finish(shared) {
  if (!original || saving.value) return
  if (shared && !theme.canApplyShared()) return cancel()
  const editor = original
  const saveLocal = values => appearance.save(values, () => locale.changeLocale(language.value))
  let localSaved = true
  saving.value = true
  try {
    if (shared) {
      clearFeedback('shared-theme')
      const accepted = await theme.apply(saveLocal)
      if (original !== editor) return
      if (!accepted || !theme.canApplyShared()) return cancel()
      localSaved = accepted.localSaved
      if (!localSaved) Object.assign(appearance.options, editor.layout)
    } else {
      theme.applyLocal(saveLocal)
    }
    clipboard.reset()
    original = undefined
    open.value = false
    if (!localSaved) feedback.warning(t('theme.sharedOnly'), 'shared-theme')
    else if (shared) feedback.banner(t('feedback.theme'), 'shared-theme')
    else feedback.success(t('appearance.saved'), 'local-theme')
  } catch (error) {
    if (original !== editor) return
    if (shared) showSaveError(t, error, { fallback: 'theme.failed', operation: 'shared-theme' })
    else feedback.error(t('theme.localFailed'), 'local-theme')
  } finally {
    if (!original || original === editor) saving.value = false
  }
}
</script>

<style scoped>
.theme-switch-btn, .app-settings-btn {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  cursor: pointer;
  padding: 0;
  color: var(--ui-text);
  background: transparent;
  border: 0;
  border-radius: var(--style-radius-btn);
}
.theme-switch-btn:hover, .app-settings-btn:hover { background: var(--ui-soft); }
.app-settings-btn svg { transition: transform .3s ease-out; }
.app-settings-btn:hover svg { transform: rotate(45deg); }
</style>
<style lang="scss" src="./appearance/settings.scss"></style>
