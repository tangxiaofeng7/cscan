<template>
  <div class="branding-config-page">
    <PageHeading :title="t('navigation.brandingConfig')" :description="t('settings.brandingTip')" />
    <el-alert v-if="detached" type="warning" :closable="false" :title="t(forbidden ? 'error.forbidden' : 'auth.pageCleared')" />
    <ReadFailure v-else-if="failed" @retry="loadBrandingConfig" />
    <div v-else-if="ready" class="branding-layout">
      <div v-if="recovery" class="branding-recovery" v-loading="refreshing">
        <ReadFailure :message="caption(recovery)" @retry="reloadSaved" />
      </div>
      <el-form label-position="top" class="identity-panel" :disabled="locked" @submit.prevent="handleBrandingSave">
        <h2>{{ caption('identity') }}</h2>
        <el-form-item :label="t('settings.brandingTitle')">
          <el-input
            v-model="brandingForm.title"
            :placeholder="t('settings.brandingTitlePlaceholder')"
            maxlength="32" show-word-limit
          />
        </el-form-item>
        <el-form-item :label="t('settings.brandingLogo')">
          <div class="branding-logo-editor">
            <div v-loading="logoReading" class="branding-logo-preview">
              <img :src="brandingPreviewSrc" :alt="t('settings.brandingLogo')" />
            </div>
            <div class="branding-logo-actions">
              <el-upload
                :disabled="locked"
                :show-file-list="false"
                :before-upload="handleBrandingLogoBeforeUpload"
                :http-request="handleBrandingLogoSelect"
                accept="image/png,image/jpeg,image/gif,image/webp,image/svg+xml"
              >
                <span class="el-button" :class="{ 'is-disabled': locked }">
                  <span><Upload :size="15" aria-hidden="true" />{{ t('settings.uploadLogo') }}</span>
                </span>
              </el-upload>
              <el-button text @click="resetBrandingLogo" :disabled="locked || (!brandingForm.logoData && !logoReading)">
                <RotateCcw :size="14" />{{ t('settings.resetLogo') }}
              </el-button>
              <p>{{ t('settings.brandingLogoHint') }}</p>
            </div>
          </div>
        </el-form-item>
        <footer>
          <el-button type="primary" native-type="submit" :disabled="locked || logoReading" :loading="brandingSubmitting">
            <Check v-if="!brandingSubmitting" :size="16" />{{ t(hasFeedbackError('branding') ? 'feedback.saveAgain' : 'common.save') }}
          </el-button>
          <el-button v-if="changed || logoReading" :disabled="locked" @click="restoreSaved">
            <Undo2 :size="15" />{{ caption('discard') }}
          </el-button>
        </footer>
      </el-form>
      <BrandPreview class="preview-panel" :logo="brandingPreviewSrc" :title="previewTitle" />
    </div>
  </div>
</template>

<script setup>
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useUnsavedForm } from '@/composables/useUnsavedForm'
import PageHeading from '@/components/common/PageHeading.vue'
import BrandPreview from './BrandPreview.vue'
import { RotateCcw, Upload, Check, Undo2 } from 'lucide-vue-next'
import { ref, reactive, shallowRef, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { clearFeedback, feedback, hasFeedbackError } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { DEFAULT_LOGO, DEFAULT_TITLE, useBrandingStore } from '@/stores/branding'

const { t } = useI18n()
const { t: caption } = useI18n({
  useScope: 'local',
  messages: {
    'zh-CN': {
      identity: '品牌信息', discard: '撤销更改',
      invalid: '品牌配置无效。请核对标题是否超过 32 个字符，并选择可正常显示的图片。',
      conflict: '其他操作已更新配置，当前输入已保留。重新加载会用最新配置替换草稿。',
      uncertain: '无法确认保存结果，当前输入已保留。重新加载会用服务器上的配置替换草稿。'
    },
    'en-US': {
      identity: 'Brand identity', discard: 'Discard changes',
      invalid: 'Invalid branding settings. Check that the title has at most 32 characters and the image opens correctly.',
      conflict: 'The settings were updated elsewhere. Your edits are still here. Reload to replace them with the latest settings.',
      uncertain: 'Save not confirmed. Your edits are still here. Reload to replace them with the saved settings.'
    }
  }
})
const brandingStore = useBrandingStore()
const { ready, failed, run, invalidate } = useReadState()
let logoRevision = 0
const logoReading = ref(false)

const brandingSubmitting = ref(false)
const refreshing = ref(false)
const recovery = ref('')
const detached = ref(false)
const forbidden = ref(false)
const locked = computed(() => !ready.value || brandingSubmitting.value || refreshing.value || !!recovery.value)
// 公开页头可独立更新。编辑基线与原始版本只取本页确认过的快照。
const baseline = shallowRef(null)
const brandingForm = reactive({ logoData: '', title: '' })
const brandingPreviewSrc = computed(() => brandingForm.logoData || DEFAULT_LOGO)
const previewTitle = computed(() => brandingForm.title.trim() || DEFAULT_TITLE)

const changed = computed(() => !!baseline.value && (brandingForm.logoData !== baseline.value.logoData ||
  brandingForm.title !== baseline.value.title))

// 编辑基线可能在写入回执到达时改变。只跟踪相对该基线尚未处理的内容。
const pendingDraft = computed(() => changed.value || !!recovery.value)
const busy = () => brandingSubmitting.value || refreshing.value || logoReading.value
const { markClean } = useUnsavedForm({
  snapshot: () => pendingDraft.value ? { ...brandingForm, recovery: recovery.value } : {},
  enabled: () => !detached.value,
  blocked: () => !detached.value && busy()
})
markClean()
usePageRefresh(() => pendingDraft.value ? reloadSaved() : loadBrandingConfig())

function detachEditor() {
  detached.value = true
  invalidate()
  invalidateLogoRead()
  baseline.value = null
  recovery.value = ''
  brandingForm.title = brandingForm.logoData = ''
}
function currentEditor() {
  if (!detached.value && !brandingStore.canEdit()) detachEditor()
  return !detached.value
}

watch(() => brandingStore.sessionVersion, detachEditor, { flush: 'sync' })
onBeforeUnmount(detachEditor)
onMounted(loadBrandingConfig)

function acceptSnapshot(res, submitted) {
  if (typeof res.config?.logoData !== 'string' || typeof res.config.title !== 'string') {
    throw new TypeError('Incomplete branding settings')
  }
  baseline.value = { logoData: res.config.logoData, title: res.config.title, revision: res.revision }
  recovery.value = ''
  if (submitted && (submitted.title !== brandingForm.title || submitted.logoData !== brandingForm.logoData)) return
  invalidateLogoRead()
  brandingForm.logoData = baseline.value.logoData
  brandingForm.title = baseline.value.title
}

function loadBrandingConfig() {
  if (!currentEditor() || busy() || pendingDraft.value) return false
  return run(() => brandingStore.load(), res => {
    if (currentEditor()) acceptSnapshot(res)
  })
}

async function reloadSaved() {
  if (!currentEditor() || busy() || !pendingDraft.value) return
  refreshing.value = true
  try {
    const res = await brandingStore.load({ baseline: baseline.value, conflict: recovery.value === 'conflict' })
    if (!currentEditor()) return
    if (!successfulResponse(res)) throw new Error('Unconfirmed read')
    acceptSnapshot(res)
  } catch {
    if (currentEditor()) feedback.error(t('readState.failed'))
  } finally {
    refreshing.value = false
  }
}

function invalidateLogoRead() {
  ++logoRevision
  logoReading.value = false
}

function restoreSaved() {
  if (!currentEditor() || locked.value || !baseline.value) return
  invalidateLogoRead()
  brandingForm.logoData = baseline.value.logoData
  brandingForm.title = baseline.value.title
}

async function handleBrandingLogoBeforeUpload(file) {
  if (!currentEditor() || locked.value) return false
  invalidateLogoRead()
  const maxBytes = 512 * 1024
  if (file.size > maxBytes) {
    feedback.error(t('settings.brandingLogoTooLarge'))
    return false
  }
  const revision = logoRevision
  logoReading.value = true
  let url
  try {
    if (!['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/svg+xml'].includes(file.type)) {
      throw new Error('Unsupported image')
    }
    url = URL.createObjectURL(file)
    const image = new Image()
    image.src = url
    await image.decode()
    return revision === logoRevision && currentEditor() && !locked.value
  } catch {
    if (revision === logoRevision && currentEditor()) feedback.error(t('settings.brandingLogoReadError'))
    return false
  } finally {
    if (url) URL.revokeObjectURL(url)
    if (revision === logoRevision) logoReading.value = false
  }
}

function handleBrandingLogoSelect(options) {
  if (!currentEditor() || locked.value) return
  const revision = ++logoRevision
  logoReading.value = true
  const reader = new FileReader()
  function finish(data) {
    if (revision !== logoRevision || !currentEditor() || locked.value) return
    logoReading.value = false
    if (typeof data === 'string' && data) brandingForm.logoData = data
    else feedback.error(t('settings.brandingLogoReadError'))
  }
  reader.onload = () => finish(reader.result)
  reader.onerror = reader.onabort = () => finish(null)
  try {
    reader.readAsDataURL(options.file)
  } catch {
    finish(null)
  }
}

function resetBrandingLogo() {
  if (!currentEditor() || locked.value) return
  invalidateLogoRead()
  brandingForm.logoData = ''
}

async function handleBrandingSave() {
  if (!currentEditor() || locked.value || logoReading.value || !baseline.value) return
  invalidateLogoRead()
  clearFeedback('branding')
  brandingSubmitting.value = true
  try {
    const submitted = { ...brandingForm }
    const payload = {
      logoData: submitted.logoData || '',
      title: (submitted.title || '').trim()
    }
    if (baseline.value.revision !== undefined) payload.revision = baseline.value.revision
    const res = await brandingStore.save(payload)
    if (!currentEditor() || !ready.value) return
    if (successfulResponse(res)) {
      acceptSnapshot(res, submitted)
      feedback.banner(t('feedback.brand'), 'branding')
    } else if ([401, 403].includes(res?.code)) {
      forbidden.value = res.code === 403
      detachEditor()
    } else if (res?.code === 409) {
      recovery.value = 'conflict'
    } else if (res?.incomplete && payload.revision === undefined) {
      // 旧服务回执缺字段时，只有重新读到未变的原配置才允许手工再次提交。
      const latest = await brandingStore.load()
      if (!currentEditor()) return
      if (successfulResponse(latest) && latest.revision === undefined &&
          latest.config?.title === baseline.value.title && latest.config?.logoData === baseline.value.logoData) {
        feedback.error(t('common.saveFailed'), 'branding')
      } else recovery.value = 'uncertain'
    } else if (res?.code === 400) {
      feedback.error(caption('invalid'), 'branding')
    } else if (res?.code >= 400 && res.code < 500) {
      feedback.error(t('common.saveFailed'), 'branding')
    } else {
      recovery.value = 'uncertain'
    }
  } catch {
    if (currentEditor() && ready.value) recovery.value = 'uncertain'
  } finally {
    brandingSubmitting.value = false
  }
}
</script>

<style scoped>
.branding-recovery { grid-column: 1 / -1; }
.branding-layout {
  container-type: inline-size;
  display: grid;
  grid-template-columns: minmax(0, 0.9fr) minmax(0, 1.1fr);
  gap: var(--ui-gap);
  color: var(--ui-text);
}
.identity-panel,
.preview-panel {
  padding: clamp(16px, 2vw, 24px);
  background: var(--ui-surface);
  border-radius: 12px;
  border: 1px solid var(--ui-border);
  min-width: 0;
}
.identity-panel {
  display: flex;
  flex-direction: column;
  gap: 24px;
}
.identity-panel h2 {
  font-size: 18px;
  line-height: 1.5;
  font-weight: 600;
  margin: 0;
}
.identity-panel .el-form-item { margin: 0; }
.identity-panel :deep(.el-form-item__label) {
  color: var(--ui-text);
  font-weight: 500;
  font-size: 14px;
}
.identity-panel :deep(.el-input__wrapper) { min-height: 38px; }
.branding-logo-editor {
  display: flex;
  align-items: center;
  gap: 16px;
  width: 100%;
}
.branding-logo-preview {
  flex-shrink: 0;
  width: clamp(88px, 10cqw, 120px);
  aspect-ratio: 1;
  display: grid;
  place-items: center;
  border: 1px solid var(--ui-border);
  border-radius: 10px;
  background: hsl(var(--muted));
}
.branding-logo-preview img {
  width: 64%;
  height: 64%;
  object-fit: contain;
}
.branding-logo-actions, footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.branding-logo-actions .el-button.is-text { padding-inline: 6px; }
.branding-logo-actions p {
  width: 100%;
  line-height: 1.6;
  font-size: 13px;
  margin: 0;
  color: var(--ui-muted);
}
.identity-panel :deep(.el-button > span) { gap: 6px; align-items: center; }
footer {
  border-top: 1px solid var(--ui-border);
  padding-top: 22px;
  margin-top: auto;
}
footer .el-button { margin: 0; min-height: 36px; }
footer .el-button--primary { min-width: 88px; }
@container (max-width: 740px) {
  .identity-panel, .preview-panel { grid-column: 1 / -1; }
}
@container (max-width: 420px) {
  .branding-logo-editor { align-items: flex-start; flex-direction: column; }
}
</style>
