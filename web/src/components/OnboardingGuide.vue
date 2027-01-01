<template>
  <div
    class="og-overlay" role="dialog" aria-modal="true" aria-labelledby="og-heading" :lang="locale"
    aria-describedby="og-intro" @keydown.tab="keepFocus" @keydown.esc.stop="dismiss"
  >
    <div class="og-card" tabindex="-1" ref="cardRef">
      <div class="og-header">
        <div class="og-title-row">
          <h2 id="og-heading" class="og-title">
            {{ brand ? t('setup.welcomeTitle') + ' ' + brand : t('onboarding.title') }}
          </h2>
          <button class="og-skip" :disabled="loading || skipping" type="button" @click="onSkip">{{ t('onboarding.skip') }}</button>
        </div>
        <span id="og-intro" class="og-subtitle">{{ t('onboarding.subtitle') }}</span>
      </div>

      <el-steps :active="active" finish-status="success" class="og-steps" align-center>
        <el-step :title="t('onboarding.step1')" />
        <el-step :title="t('onboarding.step2')" />
        <el-step :title="t('onboarding.step3')" />
      </el-steps>

      <div class="og-body" ref="bodyRef" tabindex="-1" :aria-label="t('onboarding.step' + (active + 1))" role="group">
        <!-- 步骤1：输入目标 -->
        <div v-show="active === 0" class="og-pane">
          <label for="og-target" class="og-label">{{ t('onboarding.targetLabel') }}</label>
          <el-input
            id="og-target"
            v-model="targets"
            type="textarea"
            :rows="4"
            :aria-invalid="!!targetErrorMsg"
            aria-describedby="og-help"
            :placeholder="t('onboarding.targetPlaceholder')"
            @keyup.enter.ctrl="next"
          />
          <p id="og-help" class="og-hint">{{ t('onboarding.targetHint') }}</p>
          <p v-if="targetErrorMsg" class="og-error" role="alert">{{ targetErrorMsg }}</p>
        </div>

        <!-- 步骤2：选择扫描方式 -->
        <div v-show="active === 1" class="og-pane">
          <span class="og-label">{{ t('onboarding.modeLabel') }}</span>
          <el-radio-group v-model="mode" :aria-label="t('onboarding.modeLabel')">
            <el-radio-button value="quick">{{ t('onboarding.modeQuick') }}</el-radio-button>
            <el-radio-button value="full">{{ t('onboarding.modeFull') }}</el-radio-button>
          </el-radio-group>
          <p class="og-hint">
            {{ mode === 'full' ? t('onboarding.modeFullHint') : t('onboarding.modeQuickHint') }}
          </p>
        </div>

        <!-- 步骤3：确认并开始 -->
        <div v-show="active === 2" class="og-pane">
          <ul class="og-summary">
            <li>
              <span class="og-summary-key">{{ t('onboarding.summaryTarget') }}</span>
              <span class="og-summary-val">{{ targetCount }} {{ t('onboarding.summaryTargets') }}</span>
            </li>
            <li>
              <span class="og-summary-key">{{ t('onboarding.summaryMode') }}</span>
              <span class="og-summary-val">{{ mode === 'full' ? t('onboarding.modeFull') : t('onboarding.modeQuick') }}</span>
            </li>
          </ul>
          <p class="og-hint">{{ t('onboarding.startHint') }}</p>
        </div>
      </div>

      <div class="og-footer">
        <el-button v-if="active > 0" :disabled="loading || skipping" @click="prev">{{ t('onboarding.prev') }}</el-button>
        <el-button v-if="active < 2" type="primary" :disabled="!canNext || skipping" @click="next">
          {{ t('onboarding.next') }}
        </el-button>
        <el-button v-else type="primary" :loading="loading" :disabled="skipping" @click="onStart">
          {{ t('onboarding.start') }}
        </el-button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { feedback } from '@/utils/feedback'
import { quickCreateTask } from '@/api/task'
import { completeOnboarding } from '@/api/auth'
import { successfulResponse } from '@/composables/useReadState'
import { splitTargets } from '@/utils/quickScan'
import { validateTargets, formatValidationErrors } from '@/utils/target'

defineProps({ brand: String })
const emit = defineEmits(['finished', 'unavailable'])
const router = useRouter()
const { t, locale } = useI18n()

const active = ref(0)
const targets = ref('')
const mode = ref('quick')
const loading = ref(false)
const skipping = ref(false)
const cardRef = ref(null)
const bodyRef = ref(null)
let disposed = false
let redirectTimer

const targetList = computed(() => splitTargets(targets.value))
const targetCount = computed(() => targetList.value.length)
const targetErrors = computed(() => validateTargets(targets.value))
const targetErrorMsg = computed(() => targetErrors.value.length ? formatValidationErrors(targetErrors.value) : '')
const canNext = computed(() => (active.value === 0 ? (targetCount.value > 0 && targetErrors.value.length === 0) : true))

function next() {
  if (active.value === 0 && (targetCount.value === 0 || targetErrors.value.length > 0)) return
  if (active.value < 2) active.value += 1
}
function prev() {
  if (active.value > 0) active.value -= 1
}

async function onStart() {
  if (disposed || loading.value || skipping.value) return
  if (targetCount.value === 0) {
    feedback.warning(t('onboarding.invalid'))
    return
  }
  if (targetErrors.value.length > 0) {
    feedback.warning(formatValidationErrors(targetErrors.value))
    return
  }
  loading.value = true
  try {
    const res = await quickCreateTask({ targets: targetList.value.join('\n'), mode: mode.value })
    if (disposed) return
    if (res?.code === 404) {
      emit('unavailable')
    } else if (res && res.code === 0 && res.taskId) {
      // 完成标记属于个人偏好，保存失败不影响已经确认的操作。
      const completed = await saveGuidePreference()
      if (disposed) return
      feedback.success(t('onboarding.success'))
      if (!completed) feedback.warning(locale.value === 'en-US'
        ? 'Could not save your guide preference. The guide may appear again next time.'
        : '未能保存引导完成状态，下次登录时可能再次显示。')
      const taskId = res.taskId
      redirectTimer = setTimeout(() => {
        if (disposed) return
        router.push(`/task/detail?id=${taskId}`)
        emit('finished')
      }, 1200)
    } else {
      feedback.error((res && res.msg) || t('onboarding.failed'))
      loading.value = false
    }
  } catch (e) {
    if (disposed) return
    if (e?.response?.status === 404 || e?.code === 404) emit('unavailable')
    else feedback.error(t('onboarding.failed'))
    loading.value = false
  }
}

async function saveGuidePreference() {
  try {
    return successfulResponse(await completeOnboarding())
  } catch {
    return false
  }
}
async function onSkip() {
  if (disposed || loading.value || skipping.value) return
  skipping.value = true
  const completed = await saveGuidePreference()
  if (disposed) return
  if (completed) feedback.info(t('onboarding.skipped'))
  else feedback.warning(t('onboarding.skipFailed'))
  emit('finished')
}

// Escape only dismisses this dialog. Explicitly skipping persists the choice.
function dismiss() {
  if (!loading.value && !skipping.value) emit('finished')
}

function keepFocus(event) {
  const controls = Array.from(cardRef.value.querySelectorAll('button, textarea, input'))
    .filter(el => !el.disabled && el.tabIndex >= 0 && el.getClientRects().length)
  const first = controls[0]
  const last = controls.at(-1)
  const edge = event.shiftKey ? first : last
  if (!first || event.target === edge || event.target === cardRef.value) {
    event.preventDefault()
    const destination = event.shiftKey ? last : first
    destination?.focus()
  }
}

watch(active, () => {
  bodyRef.value?.scrollTo?.(0, 0)
  bodyRef.value?.focus()
}, { flush: 'post' })

let opener
onMounted(async () => {
  opener = document.activeElement
  await nextTick()
  cardRef.value?.focus()
})

onBeforeUnmount(() => {
  disposed = true
  clearTimeout(redirectTimer)
  opener?.focus?.({ preventScroll: true })
})
</script>

<style scoped>
.og-overlay {
  position: fixed;
  inset: 0;
  z-index: 2000;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  place-items: center;
  background: rgb(11 26 55 / 40%);
  backdrop-filter: blur(3px);
  padding: 12px;
}

.og-card {
  --gutter: clamp(16px, 4vw, 26px);
  display: flex;
  flex-direction: column;
  width: min(560px, 100%);
  max-height: calc(100vh - 24px);
  max-height: calc(100dvh - 24px);
  overflow-y: auto;
  overscroll-behavior: contain;
  background: var(--ui-surface, hsl(var(--card)));
  border: 1px solid var(--ui-border, hsl(var(--border)));
  border-radius: var(--style-radius-dialog, 14px);
  box-shadow: var(--style-shadow-dialog, 0 20px 60px #0c183344);
  color: var(--ui-text, hsl(var(--foreground)));
  outline: none;
}

.og-header {
  padding: var(--gutter) var(--gutter) 0;
  display: grid;
  gap: 6px;
}

.og-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.og-title {
  overflow-wrap: anywhere;
  font-size: 20px;
  font-weight: 650;
  line-height: 1.3;
}

.og-skip {
  flex-shrink: 0;
  background: none;
  border: none;
  color: var(--ui-muted);
  font-size: 13px;
  cursor: pointer;
  padding: 6px;
  border-radius: 6px;
}

.og-skip:hover {
  color: var(--ui-primary);
  background: var(--ui-soft);
}

.og-subtitle, .og-hint, .og-summary-key {
  font-size: 13px;
  line-height: 1.6;
  color: var(--ui-muted);
}

.og-steps {
  margin: 22px var(--gutter);
  flex-shrink: 0;
}

.og-steps :deep(.el-step__title) {
  font-size: 13px;
  line-height: 1.4;
  padding-top: 8px;
}
.og-steps :deep(.el-step__title.is-wait) { color: var(--ui-muted); }

.og-steps :deep(.el-step__head.is-process) {
  color: var(--ui-primary);
  border-color: var(--ui-primary);
}

.og-steps :deep(.is-process .el-step__icon) {
  color: var(--el-color-primary-contrast, white);
  background: var(--ui-primary);
  border-color: var(--ui-primary);
  box-shadow: 0 0 0 4px var(--ui-soft);
}

.og-body {
  min-height: 165px;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 2px var(--gutter);
  outline: none;
}

.og-pane {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.og-label {
  font-size: 14px;
  font-weight: 600;
}

.og-hint { margin: 0; }

.og-error {
  font-size: 13px;
  color: var(--el-color-danger);
  margin: 0;
  line-height: 1.5;
  white-space: pre-line;
  overflow-wrap: anywhere;
}

.og-summary {
  list-style: none;
  margin: 0;
  padding: 0;
  border: 1px solid var(--ui-border);
  border-radius: 9px;
  background: var(--ui-bg);
}

.og-summary li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 14px;
}
.og-summary li + li { border-top: 1px solid var(--ui-border); }

.og-summary-val {
  font-size: 14px;
  font-weight: 600;
}

.og-footer {
  background: var(--ui-surface);
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 22px;
  padding: 16px var(--gutter);
  border-top: 1px solid var(--ui-border);
}
.og-footer .el-button {
  margin: 0;
  min-width: 84px;
  height: 36px;
}

@media (max-width: 540px) {
  .og-steps :deep(.el-step__title) { font-size: 12px; }
  .og-steps :deep(.el-step__title:lang(en)) { padding-inline: 5px; }
  .og-pane :deep(.el-textarea__inner) { font-size: 16px; }
  .og-footer .el-button { height: 40px; flex: 1; }
}
@media (max-height: 490px) {
  .og-card { --gutter: 16px; }
  .og-header { gap: 0; padding-top: 8px; }
  .og-subtitle { display: none; }
  .og-steps { margin-block: 10px; }
  .og-body { flex-shrink: 0; min-height: 0; overflow-y: visible; }
  .og-pane { gap: 5px; }
  .og-pane :deep(.el-textarea__inner) { height: 64px; }
  .og-footer { position: sticky; bottom: 0; margin-top: 8px; padding-block: 9px; }
}
@media (prefers-reduced-motion: no-preference) {
  .og-card { animation: guide-in .22s ease-out; }
}
@keyframes guide-in {
  from { transform: translateY(8px); opacity: 0; }
}
</style>
