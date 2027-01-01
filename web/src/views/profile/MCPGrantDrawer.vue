<template>
  <AppDrawer :model-value="true" append-to-body destroy-on-close size="680px" :locked="saving"
    :title="t(review ? 'grantReview' : 'newGrant')" @update:model-value="emit('close')">
    <div ref="content" class="grant-form">
      <template v-if="review">
        <el-alert :title="t(review.payload.platformSummary ? 'platformNotice' : 'grantHint')"
          :type="review.payload.platformSummary ? 'warning' : 'info'" :closable="false" show-icon />
        <p v-if="hasSurfaceTools(review.payload.mcpTools)" class="jobs-review">{{ t('surfaceNotice') }}</p>
        <p v-if="hasJobTools(review.payload.mcpTools)" class="jobs-review">{{ t('jobsReview') }}</p>
        <p v-if="hasReconTools(review.payload.mcpTools)" class="jobs-review">{{ t('reconReview') }}</p>
        <dl class="review-meta">
          <div><dt>{{ t('grantName') }}</dt><dd>{{ review.payload.name }}</dd></div>
          <div v-if="review.payload.platformSummary">
            <dt>{{ t('platformBadge') }}</dt>
            <dd>{{ t('grantCount', { count: review.payload.mcpTools.filter(tool => platformTools.includes(tool)).length }) }}</dd>
          </div>
          <div><dt>{{ g('user.tokenExpireAt') }}</dt>
            <dd>{{ review.payload.expiresAt ? formatTime(review.payload.expiresAt) : g('user.tokenPermanent') }}</dd>
          </div>
        </dl>
        <h3>{{ g('grants.organizations') }} · {{ review.organizations.length }}</h3>
        <div v-for="org in review.organizations" :key="org.id" class="entry"><bdi>{{ org.name }}</bdi><code>{{ org.id }}</code></div>
        <h3>{{ t('grantTools') }} · {{ review.payload.mcpTools.length }}</h3>
        <div v-for="tool in review.payload.mcpTools" :key="tool" class="entry">
          <span>{{ te(tool) ? t(tool) : tool }}
            <el-tag v-if="platformTools.includes(tool)" type="warning" size="small">{{ t('platformScope') }}</el-tag>
            <el-tag v-else-if="personalTools.includes(tool)" size="small">{{ t('ownerScope') }}</el-tag>
          </span><code>{{ tool }}</code>
        </div>
      </template>
      <el-form v-else label-position="top" :disabled="saving" @submit.prevent="submit">
        <el-form-item :label="t('grantName')" required>
          <el-input v-model="name" :placeholder="t('nameHint')" autocomplete="off" maxlength="256" />
        </el-form-item>
        <el-form-item :label="g('apiTokens.lifetime')" required>
          <el-radio-group v-model="duration">
            <el-radio v-for="days in durations" :key="days" :value="days">{{ g('apiTokens.days', { count: days }) }}</el-radio>
            <el-radio value="custom">{{ g('user.tokenCustom') }}</el-radio>
            <el-radio value="permanent">{{ g('user.tokenPermanent') }}</el-radio>
          </el-radio-group>
          <p v-if="duration === 'permanent'">{{ g('apiTokens.noExpiry') }}</p>
        </el-form-item>
        <el-form-item v-if="duration === 'custom'" :label="g('user.tokenExpireAt')" required>
          <el-date-picker v-model="date" type="datetime" :placeholder="g('user.tokenPickTime')" />
        </el-form-item>
        <GrantOrganizationPicker v-model="orgIds" :disabled="saving" :limit="policy.orgLimit" @valid="orgValid = $event" />
        <h3>{{ t('grantTools') }}</h3>
        <p v-if="!policy.detailTransport">{{ t('limitedHint') }}</p>
        <MCPToolPicker v-model="tools" :groups="groups" :allowed="policy.grantableTools" :disabled="saving" />
        <div v-if="platformSelection" class="platform-confirm">
          <el-alert :title="t('platformNotice')" type="warning" :closable="false" show-icon />
          <el-checkbox v-model="confirmed">{{ t('platformConfirm') }}</el-checkbox>
        </div>
      </el-form>
      <el-alert v-if="error" type="error" :closable="false" show-icon :title="error" />
    </div>
    <template #footer>
      <el-button :disabled="saving" @click="back">{{ review ? g('grants.back') : t('cancel') }}</el-button>
      <el-button type="primary" :loading="saving" :disabled="!canSubmit" @click="submit">
        {{ review ? t('create') : g('grants.toReview') }}
      </el-button>
    </template>
  </AppDrawer>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import request from '@/api/request'
import AppDrawer from '@/components/common/AppDrawer.vue'
import GrantOrganizationPicker from '@/components/common/GrantOrganizationPicker.vue'
import { quotaRejected } from '@/composables/useCredentialQuota'
import { durations, expirySeconds } from '@/utils/credentialLifetime'
import MCPToolPicker from '../settings/mcp/MCPToolPicker.vue'
import messages from '../settings/mcp/messages'
import { hasJobTools, hasReconTools, hasSurfaceTools, personalTools, platformTools } from '../settings/mcp/catalog'
import { responseCode } from '../settings/saveFeedback'
import { reviewMCPGrant, mcpReceipt } from './mcpGrant'

const props = defineProps({ policy: { type: Object, required: true }, formatTime: { type: Function, required: true } })
const emit = defineEmits(['close', 'issued', 'reload'])
const { t, te } = useI18n({ useScope: 'local', messages })
const { t: g } = useI18n({ useScope: 'global' })
const content = ref(null)
const name = ref('')
const orgIds = ref([])
const orgValid = ref(false)
const tools = ref([])
const confirmed = ref(false)
const platformSelection = computed(() => platformTools.filter(name => tools.value.includes(name)).join(','))
watch(platformSelection, () => { confirmed.value = false }, { flush: 'sync' })
const duration = ref(30)
const date = ref(null)
const review = shallowRef(null)
// The form and review share one scroll container. Long selections must open
// at the reviewed scope and expiry, even if the last checkbox was at the end.
watch(review, () => {
  const body = content.value?.closest('.el-drawer__body')
  if (body) body.scrollTop = 0
}, { flush: 'post' })
const error = ref('')
const saving = ref(false)
const groups = computed(() => props.policy.toolGroups.map(group => ({
  ...group, tools: group.tools.filter(tool => props.policy.grantableTools.includes(tool))
})).filter(group => group.tools.length))
const canSubmit = computed(() => !saving.value && (!!review.value ||
  (name.value.trim() && orgValid.value && tools.value.length > 0 && (!platformSelection.value || confirmed.value))))
let disposed = false
onBeforeUnmount(() => { disposed = true })

function back() {
  if (saving.value) return
  error.value = ''
  if (!review.value) return emit('close')
  orgValid.value = false
  review.value = null
}

async function submit() {
  if (disposed || !canSubmit.value) return
  const issuing = !!review.value
  const payload = review.value?.payload ?? {
    kind: 'mcp', name: name.value.trim(), orgIds: [...orgIds.value], mcpTools: [...tools.value],
    ...(platformSelection.value && confirmed.value ? { platformSummary: true } : {}),
    expiresType: duration.value === 'permanent' ? 'permanent' : 'custom',
    expiresAt: expirySeconds(duration.value, date.value)
  }
  if (/cscan_(?:mcp|pat)_/i.test(payload.name) || /\p{Cc}/u.test(payload.name)) {
    error.value = t('invalidName')
    return
  }
  if (new TextEncoder().encode(payload.name).length > 256) {
    error.value = g('user.tokenNameLimit')
    return
  }
  if (payload.expiresType !== 'permanent' && !(payload.expiresAt * 1000 > Date.now())) {
    if (issuing) back()
    error.value = g('user.tokenFuture')
    return
  }
  error.value = ''
  saving.value = true
  try {
    const res = await request.post(issuing ? '/user/token/issue' : '/user/token/preview', payload, { silentError: true })
    if (disposed) return
    if (issuing) emit('issued', mcpReceipt(res, payload))
    else review.value = reviewMCPGrant(res, payload)
  } catch (reason) {
    if (disposed) return
    if (quotaRejected(reason)) return emit('reload', g('apiTokens.quotaFull'))
    if ([401, 403, 409].includes(responseCode(reason))) return emit('reload', t('grantChanged'))
    if (issuing && responseCode(reason) !== 400) return emit('reload', t('grantFailed'))
    review.value = null
    error.value = g('grants.previewFailed')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.grant-form { color: var(--ui-text); overflow-wrap: anywhere; font-size: 14px; }
.grant-form h3 { margin: 22px 0 8px; font-size: 14px; }
.grant-form p, dt, code { margin: 0 0 10px; color: var(--ui-muted); font-size: 13px; line-height: 1.6; }
.grant-form :deep(.el-radio) { margin-right: 18px; }
.review-meta { display: flex; gap: 18px; justify-content: space-between; flex-wrap: wrap; }
dt { margin: 0; }
dd { margin: 4px 0; font-weight: 600; }
.entry { padding: 9px 0; display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px 14px; border-bottom: 1px solid var(--ui-border); }
.entry code { margin: 0; }
.grant-form .el-alert { margin-top: 12px; }
.grant-form .jobs-review { margin: 10px 0 14px; color: var(--el-text-color-regular); }
.platform-confirm .el-checkbox { margin-top: 10px; height: auto; white-space: normal; line-height: 1.5; }
.platform-confirm :deep(.el-checkbox__label) { white-space: normal; overflow-wrap: anywhere; }
</style>
