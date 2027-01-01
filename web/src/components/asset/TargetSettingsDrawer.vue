<template>
  <AppDrawer
    v-model="visible"
    :before-close="closeDrawer"
    :has-discard-guard="dirty"
    :locked="!!saving || leavePending"
    :title="registrationOnly ? label('registry') + ' · ' + draftTitle : draftTitle"
    :size="registrationOnly ? '480px' : '420px'"
    :append-to-body="registrationOnly"
    :destroy-on-close="registrationOnly"
    class="target-settings-drawer"
  >
    <el-form class="settings-body" :disabled="!user.isAdmin || recordChanged" @submit.prevent>
      <el-alert v-if="recordChanged" :title="label('draftRecordChanged')" type="warning" :closable="false" />
      <!-- 标签/备注/颜色（复用已有 /asset/target/update 能力，替代 open-asm 的 Scan Schedule 区块） -->
      <div v-if="!registrationOnly" class="settings-section" :inert="!!saving">
        <div class="section-title">{{ $t('asset.targetView.settings') }}</div>

        <div class="form-row">
          <label>{{ $t('asset.targetView.labels') }}</label>
          <el-select
            v-model="form.labels"
            :aria-label="$t('asset.targetView.labels')"
            multiple
            filterable
            allow-create
            default-first-option
            :reserve-keyword="false"
            class="form-input"
            :placeholder="$t('asset.targetView.labels')"
          >
            <el-option v-for="label in labelOptions" :key="label" :value="label" :label="label" />
          </el-select>
        </div>

        <div class="form-row">
          <label>{{ $t('asset.targetView.memo') }}</label>
          <el-input
            v-model="form.memo"
            :aria-label="$t('asset.targetView.memo')"
            type="textarea"
            :rows="3"
            class="form-input"
          />
        </div>

        <div class="form-row">
          <label>{{ $t('asset.targetView.colorTag') }}</label>
          <el-color-picker v-model="form.colorTag" :aria-label="$t('asset.targetView.colorTag')" class="form-color" />
        </div>

        <InlineFeedback v-bind="results.details || {}" />
        <div v-if="detailReview" class="detail-review">
          <el-alert :title="label(detailReview.notice)" type="warning" :closable="false" />
          <template v-if="detailReview.latest">
            <div v-for="(value, key) in detailReview.latest" :key="key">
              <strong>{{ $t('asset.targetView.' + key) }}</strong>
              <div>{{ Array.isArray(value) ? JSON.stringify(value) : value || label('unspecified') }}</div>
            </div>
            <el-button @click="reviewDetails(true)">{{ label('useLatest') }}</el-button>
            <el-button @click="reviewDetails(false)">{{ label('keepDraft') }}</el-button>
          </template>
          <el-button v-else :loading="saving === 'verify'" @click="verifyDetails">{{ label('checkDetails') }}</el-button>
        </div>
        <el-button v-if="canArchive" type="primary" :loading="saving === 'details'" :disabled="recordChanged || !!saving || !!detailReview || !detailsChanged" @click="handleSave">
          {{ results.details?.type === 'error' ? t('feedback.saveAgain') : label('saveDetails') }}
        </el-button>
      </div>

      <div class="settings-section" :class="{ 'registration-only': registrationOnly }" :inert="!!saving">
        <div v-if="!registrationOnly" class="section-title">{{ label('registry') }}</div>
        <p v-if="registrationOnly" class="registration-hint">{{ label('registryHint') }}</p>
        <div v-for="field in registrationFields" :key="field" class="form-row">
          <label :for="formId + field">{{ label(field) }} <span class="optional">{{ $t('common.optional') }}</span></label>
          <el-input v-model="registration[field]" :id="formId + field" :aria-label="label(field)"
            :placeholder="label(field + 'Hint')" clearable maxlength="200" />
        </div>
        <InlineFeedback v-bind="results.registration || {}" />
        <el-alert v-if="conflict" :title="label('conflict')" type="warning" :closable="false" />
        <el-button v-if="user.isAdmin && !registrationOnly"
          type="primary"
          :loading="saving === 'registration'"
          :disabled="registrationDisabled"
          class="save-btn"
          @click="saveRegistration"
        >
          {{ results.registration?.type === 'error' ? t('feedback.saveAgain') : label('saveRegistration') }}
        </el-button>
        <RegistrationHistory v-if="visible && user.isAdmin && meta?.id && !recordChanged"
          :key="user.loginRevision + ':' + meta.id" :target-id="meta.id" :revision="revision" />
      </div>

      <!-- Re-discover：重放该目标最近一次扫描任务（复用其扫描配置） -->
      <div v-if="user.isAdmin && !registrationOnly" class="settings-section">
        <div class="rediscover-row">
          <div class="rediscover-info">
            <div class="rediscover-title">{{ $t('asset.targetView.rediscover') }}</div>
            <div class="rediscover-sub">{{ $t('asset.targetView.rediscoverHint') }}</div>
          </div>
          <el-tooltip
            :content="$t('asset.targetView.rediscoverTip')"
            placement="top"
          >
            <span>
              <el-button :loading="rediscovering" :aria-label="$t('asset.targetView.rediscover')" @click="handleRediscover">
                <el-icon><Refresh /></el-icon>
              </el-button>
            </span>
          </el-tooltip>
        </div>
      </div>
    </el-form>

    <template v-if="user.isAdmin" #footer>
      <template v-if="registrationOnly">
        <el-button :disabled="!!saving" @click="closeDrawer()">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" class="save-btn" :loading="saving === 'registration'"
          :disabled="registrationDisabled" @click="saveRegistration">{{ results.registration?.type === 'error' ? t('feedback.saveAgain') : label('saveRegistration') }}</el-button>
      </template>
      <el-button v-else-if="canArchive" :disabled="!meta?.id || !!saving || recordChanged" @click="requestArchive">
        {{ label(meta?.archived ? 'restore' : 'archive') }}
      </el-button>
    </template>
  </AppDrawer>
  <InventoryArchiveDialog v-if="visible && canArchive && !registrationOnly" ref="archiveDialog"
    @recheck="recheckArchive" @done="archiveDone" />
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { successfulResponse } from '@/composables/useReadState'
import { ref, reactive, computed, watch, useId } from 'vue'
import { registrationFields, registrationValues } from './registrationReview'
import { onBeforeRouteUpdate } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { isSaveUnconfirmed } from '@/utils/taskRead'
import { Refresh } from '@element-plus/icons-vue'
import InventoryArchiveDialog from './InventoryArchiveDialog.vue'
import { useArchiveAccess } from './useArchiveAccess'
import { readInventoryTarget } from './readInventoryTarget'
import RegistrationHistory from './RegistrationHistory.vue'
import { useUserStore } from '@/stores/user'
import { useUnsavedForm } from '@/composables/useUnsavedForm'
import { useInventoryText } from '@/i18n/review-inventory'
import { updateAssetTarget, rediscoverAssetTarget, getAssetFilterOptions } from '@/api/asset'

const { t } = useI18n()
const user = useUserStore()

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  meta: { type: Object, default: null },
  registrationOnly: Boolean,
})

const emit = defineEmits(['update:modelValue', 'saved', 'deleted', 'rediscovered', 'recheck'])

const visible = computed({
  get: () => props.modelValue,
  set: v => emit('update:modelValue', v),
})

const form = reactive({ labels: [], memo: '', colorTag: '' })
const draftId = ref('')
const draftTitle = ref('')
const recordChanged = computed(() => !!draftId.value && draftId.value !== props.meta?.id)
const saving = ref('')
const savedDetails = ref({})
const savedRegistration = ref({})
const revision = ref(0)
const formId = useId()
const conflict = ref(false)
const archiveDialog = ref()
const detailReview = ref(null)
const editorRevision = ref(0)
const { canArchive, captureArchiveAccess } = useArchiveAccess(() => {
  editorRevision.value++
  saving.value = ''
  detailReview.value = null
})
const label = useInventoryText()
const registration = reactive(registrationValues())
const record = computed(() => registrationValues(registration))
const detailChanges = computed(() => {
  const changes = {}
  if (JSON.stringify(form.labels) !== JSON.stringify(savedDetails.value.labels)) changes.labels = [...form.labels]
  if (form.memo !== savedDetails.value.memo) changes.memo = form.memo
  if ((form.colorTag || '') !== savedDetails.value.colorTag) changes.colorTag = form.colorTag || ''
  return changes
})
const detailsChanged = computed(() => Object.keys(detailChanges.value).length > 0)
const registrationChanged = computed(() => registrationFields.some(key =>
  record.value[key] !== savedRegistration.value[key]))
const registrationDisabled = computed(() => recordChanged.value || !!saving.value || !registrationChanged.value || conflict.value)
const rediscovering = ref(false)
const results = reactive({ details: null, registration: null })
watch(form, () => { results.details = null }, { flush: 'sync' })
watch(registration, () => { results.registration = null }, { flush: 'sync' })
const { dirty, markClean, confirmLeave, leavePending } = useUnsavedForm({
  enabled: () => visible.value,
  blocked: () => !!saving.value,
  snapshot: () => ({
    details: detailChanges.value,
    registration: registrationChanged.value ? registration : null,
  })
})

// A change of target or list mode can unmount the drawer without changing the route path.
onBeforeRouteUpdate((to, from) => {
  if (to.path !== from.path || !visible.value) return true
  if (to.query.id === from.query.id && to.query.view === from.query.view &&
    to.query.targetId === from.query.targetId) return true
  return !leavePending.value && confirmLeave(to)
})

async function closeDrawer(done = () => { visible.value = false }) {
  if (!leavePending.value && await confirmLeave()) done()
}
// 标签候选：资产过滤选项（任务标签传播/手工标签）∪ 当前目标已有标签，对齐新建任务的标签建议体验
const labelOptions = ref([])
let labelOptionsLoaded = false

watch([() => props.modelValue, () => props.meta?.id, editorRevision],
  async ([open, id, session], [wasOpen, , previousSession], onCleanup) => {
    if (!open) return
    // A refresh or an embedding parent can replace the record without a router transition.
    // A previous session's input must never follow a change of identity or access.
    if (wasOpen && session === previousSession && draftId.value) {
      // 读取失败导致的空记录不代表用户要离开。保留回执和草稿，recordChanged 禁止写入。
      if (!recordChanged.value || !id) return
      let current = true
      onCleanup(() => { current = false })
      if (saving.value || leavePending.value || (dirty.value && !await confirmLeave()) || !current) return
    }
    results.details = results.registration = null
    detailReview.value = null
    draftId.value = id || ''
    draftTitle.value = props.meta?.targetValue || ''
    form.labels = [...(props.meta?.labels || [])]
    form.memo = props.meta?.memo || ''
    form.colorTag = props.meta?.colorTag || ''
    savedDetails.value = copyDetails(form)
    Object.assign(registration, registrationValues(props.meta?.registration))
    savedRegistration.value = { ...registration }
    revision.value = props.meta?.registrationRevision ?? 0
    conflict.value = false
    markClean()
    if (user.isAdmin && !props.registrationOnly) loadLabelOptions()
  }, { immediate: true })

async function loadLabelOptions() {
  const current = new Set([...(props.meta?.labels || []), ...(form.labels || [])])
  if (!labelOptionsLoaded) {
    try {
      const res = await getAssetFilterOptions({})
      for (const label of (res?.data?.labels || res?.labels || [])) current.add(label)
      labelOptionsLoaded = true
    } catch (err) {
      console.error('[TargetSettingsDrawer] loadLabelOptions error:', err)
    }
  }
  labelOptions.value = [...current].sort()
}

// 编辑、请求、回读和下一次保存的基线各自持有标签副本。只比较本次实际写入的字段。
function copyDetails(source, fields = source) {
  return Object.fromEntries(Object.keys(fields).map(key => [
    key, key === 'labels' ? [...source.labels] : source[key]
  ]))
}

async function handleSave() {
  if (!visible.value || props.registrationOnly || !canArchive.value || detailReview.value || recordChanged.value ||
      leavePending.value || saving.value || !props.meta?.id || !detailsChanged.value) return
  const changes = detailChanges.value
  await submitChanges('details', changes, () => {
    Object.assign(savedDetails.value, copyDetails(changes))
  })
}

function needsDetailReview(targetId, submitted, code) {
  const conflict = [404, 409, 40001, 40002].includes(code)
  if (!conflict && !isSaveUnconfirmed({ code }) && code >= 400) return false
  detailReview.value = { targetId, submitted, notice: conflict ? 'detailsConflict' : 'detailsUnconfirmed' }
  return true
}

// 只核对本次提交的字段。资料登记有独立的草稿和版本号，不能在此覆盖。
async function verifyDetails() {
  const review = detailReview.value
  const current = captureArchiveAccess()
  if (!review || review.latest || !current() || !visible.value || recordChanged.value || saving.value || leavePending.value) return
  const active = () => current() && review === detailReview.value && visible.value && props.meta?.id === review.targetId
  saving.value = 'verify'
  try {
    const meta = await readInventoryTarget(review.targetId)
    if (!active()) return
    const latest = {}
    for (const key of Object.keys(review.submitted)) {
      const value = key === 'labels' && meta[key] === null ? [] : meta[key]
      const valid = key === 'labels' ? Array.isArray(value) && value.every(tag => typeof tag === 'string') : typeof value === 'string'
      if (!valid) throw new Error('Missing target field')
      latest[key] = key === 'labels' ? [...value] : value
    }
    if (JSON.stringify(latest) === JSON.stringify(review.submitted)) {
      Object.assign(savedDetails.value, latest)
      detailReview.value = null
      results.details = { type: 'info', message: label('detailsMatched') }
      emit('recheck', review.targetId)
    } else {
      review.latest = latest
      review.notice = 'detailsDiffer'
    }
  } catch {
    if (active()) review.notice = 'detailsCheckFailed'
  } finally {
    if (current()) saving.value = ''
  }
}

function reviewDetails(adoptLatest) {
  const review = detailReview.value
  if (!review?.latest || !canArchive.value || !visible.value || recordChanged.value || saving.value || leavePending.value) return
  Object.assign(savedDetails.value, copyDetails(review.latest))
  if (adoptLatest) Object.assign(form, copyDetails(review.latest))
  detailReview.value = null
  emit('recheck', review.targetId)
}

async function saveRegistration() {
  if (!user.isAdmin || !visible.value || leavePending.value || !props.meta?.id || registrationDisabled.value) return
  if (props.registrationOnly && !user.canAccess('/asset-management/space-search', true)) return
  const submitted = record.value
  await submitChanges('registration', {
    registration: submitted, registrationRevision: revision.value,
  }, () => {
    savedRegistration.value = submitted
    Object.assign(registration, submitted)
    revision.value++
  })
}

async function submitChanges(section, payload, onSaved) {
  const targetId = props.meta.id
  const session = editorRevision.value
  const current = captureArchiveAccess()
  if (section === 'details' && !current()) return
  // 父页重读失败时 meta 可能暂时为空。仍要把未知回执绑定到原稿，防止切回时再次写入。
  const active = () => user.isAdmin && visible.value && session === editorRevision.value &&
    (section === 'details' ? current() && targetId === draftId.value : targetId === props.meta?.id)
  results[section] = null
  saving.value = section
  try {
    const request = { targetId, ...payload }
    if (section === 'details') request.expected = copyDetails(savedDetails.value, payload)
    const res = await updateAssetTarget(request)
    if (!active()) return
    const code = res?.code === 0 ? res.data?.code : res?.code
    if (code === 409 && section === 'registration') {
      conflict.value = true
      return
    }
    if (!successfulResponse(res)) {
      if (section === 'details' && needsDetailReview(targetId, payload, code)) return
      results[section] = { type: 'error', message: t(code === 403 ? 'error.forbidden' : 'feedback.failed') }
      return
    }
    onSaved()
    const message = section === 'registration' ? label('registrationSaved') : t('feedback.details')
    // The registration-only drawer closes on save. The full editor stays open.
    if (props.registrationOnly) feedback.success(message, 'registration')
    else results[section] = { message }
    if (targetId === props.meta?.id) emit('saved')
  } catch (err) {
    if (!active() || err?.sessionExpiredHandled) return
    if (section === 'details' && needsDetailReview(targetId, payload, err?.response?.status ?? err?.code)) return
    if (section === 'registration' && err?.response?.status === 409) conflict.value = true
    else results[section] = { type: 'error', message: t(err?.response?.status === 403 ? 'error.forbidden' : 'feedback.connectionFailed') }
  } finally {
    if (session === editorRevision.value) saving.value = ''
  }
}

// 重新发现目标：重放该目标最近一次扫描任务（复用原扫描配置，生成新任务并入队）
async function handleRediscover() {
  try {
    await ElMessageBox.confirm(
      t('asset.targetView.rediscoverConfirm', { name: props.meta?.targetValue || '' }),
      t('asset.targetView.rediscover'),
      { type: 'warning', confirmButtonText: t('common.confirm'), cancelButtonText: t('common.cancel') }
    )
  } catch {
    return
  }
  rediscovering.value = true
  try {
    const res = await rediscoverAssetTarget({ targetId: props.meta?.id })
    if (res?.code === 0) {
      feedback.success(t('asset.targetView.rediscoverStarted'))
      emit('rediscovered')
    } else {
      feedback.error(res?.msg || t('asset.targetView.rediscoverFailed'))
    }
  } catch (err) {
    console.error('[TargetSettingsDrawer] rediscover error:', err)
    feedback.error(String(err?.msg || err?.message || err))
  } finally {
    rediscovering.value = false
  }
}

async function requestArchive() {
  const target = props.meta
  const current = captureArchiveAccess()
  if (!current() || props.registrationOnly || recordChanged.value || leavePending.value || !target?.id || !await confirmLeave()) return
  if (current() && target === props.meta && visible.value) {
    archiveDialog.value?.open([target], !!target.archived)
  }
}

function recheckArchive(ids) {
  const id = props.meta?.id
  if (visible.value && canArchive.value && !props.registrationOnly && ids.includes(id)) emit('recheck', id)
}

function archiveDone(ids) {
  if (!ids.includes(props.meta?.id)) return
  visible.value = false
  emit('deleted')
}
</script>

<style scoped lang="scss">
.settings-body {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.settings-section {
  .section-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--el-text-color-primary);
    margin-bottom: 12px;
  }
}

.form-row {
  margin-bottom: 12px;

  label {
    display: block;
    font-size: 12px;
    color: var(--el-text-color-secondary);
    margin-bottom: 6px;
  }

  .form-input {
    width: 100%;
  }
}

.settings-section .save-btn {
  margin-top: 4px;
}

.detail-review {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  margin-bottom: 12px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  .el-button { margin-left: 0; }
}

.rediscover-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;

  .rediscover-info {
    flex: 1 1 140px;
    overflow-wrap: anywhere;

    .rediscover-title {
      font-size: 13px;
      font-weight: 500;
    }

    .rediscover-sub {
      font-size: 12px;
      color: var(--el-text-color-secondary);
      margin-top: 2px;
    }
  }
}

.optional { font-weight: 400; margin-left: 4px; font-size: 12px; color: var(--el-text-color-secondary); }
.registration-hint { margin: 0 0 18px; color: var(--el-text-color-regular); line-height: 1.6; font-size: 13px; }
.registration-only {
  .form-row { min-width: 0; margin-bottom: 20px; }
  .form-row label { color: var(--el-text-color-primary); font-size: 14px; font-weight: 500; }
}
</style>
