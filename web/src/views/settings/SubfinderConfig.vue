<template>
  <div class="subfinder-config-page">
    <PageHeading :title="$t('navigation.subdomainConfig')" :description="$t('settings.subfinderTip')" />
    <el-alert v-if="sessionEnded" type="warning" :closable="false" :title="t(sessionNotice)" />
    <ReadFailure v-else-if="failed" @retry="loadSubfinderProviders" />
    <el-skeleton v-else-if="loading" :rows="4" animated />
    <el-card v-else-if="ready" class="management-card stacked-rows" shadow="never">
      <p v-if="!canWrite">{{ t('common.adminReadOnly') }}</p>
      <el-table :data="subfinderProviders" v-fit-table max-height="var(--list-height, 55dvh)">
        <el-table-column prop="name" :label="$t('settings.dataSource')" width="130">
          <template #default="{ row }"><strong>{{ row.name }}</strong></template>
        </el-table-column>
        <el-table-column prop="description" :label="$t('common.description')" width="180" show-overflow-tooltip />
        <el-table-column prop="keyFormat" :label="$t('settings.keyFormat')" width="140">
          <template #default="{ row }">
            <span class="field-label">{{ $t('settings.keyFormat') }}</span>{{ row.keyFormat || '—' }}
          </template>
        </el-table-column>
        <el-table-column :label="$t('settings.apiKeyColumn')" min-width="200">
          <template #default="{ row }">
            <span class="field-label">{{ $t('settings.apiKeyColumn') }}</span>
            <span v-if="row.issue" role="alert">{{ t(row.issue) }}</span>
            <el-input v-else :disabled="!canWrite || row.saving" v-model="row.keyInput" @input="actions.reset(row.provider)" type="password" autocomplete="new-password" :aria-label="row.name + ' ' + t('settings.apiKeyColumn')" :placeholder="row.maskedKey || row.keyFormat" size="small" clearable />
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.status')" width="70" class-name="row-status">
          <template #default="{ row }">
            <el-switch v-if="!row.issue" :disabled="!canWrite || row.saving" v-model="row.enabled" @change="actions.reset(row.provider)" :aria-label="row.name + ' ' + t('common.status')" size="small" />
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation')" width="140" class-name="row-actions">
          <template #default="{ row }">
            <el-button v-if="row.issue && canWrite" :loading="row.saving" type="primary" link size="small" @click="refreshRow(row)">
              {{ t('common.refresh') }}
            </el-button>
            <el-button v-else-if="canWrite" :loading="row.saving" type="primary" link size="small" @click="saveSubfinderProvider(row)">
              {{ t(actions.has(row.provider) ? 'feedback.saved' : hasFeedbackError('provider-' + row.provider) ? 'feedback.retry' : 'common.save') }}
            </el-button>
            <el-button type="success" link size="small" @click="openApiUrl(row.url)">{{ $t('settings.applyApi') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup>
import { useActionFeedback } from '@/composables/useActionFeedback'
import { useUserStore } from '@/stores/user'
import { vFitTable } from '@/directives/fitTable'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { readList, successfulResponse, useReadState } from '@/composables/useReadState'
import PageHeading from '@/components/common/PageHeading.vue'
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { clearFeedback, feedback, hasFeedbackError } from '@/utils/feedback'
import { responseCode, showSaveError } from './saveFeedback'
import { useI18n } from 'vue-i18n'
import { getSubfinderProviderList, getSubfinderProviderInfo, saveSubfinderProvider as saveSubfinderProviderApi } from '@/api/subfinder'

const actions = useActionFeedback()
const { t } = useI18n()
const user = useUserStore()
const { loading, failed, ready, run, invalidate } = useReadState()
const subfinderProviders = ref([])
const sessionEnded = ref(false)
const sessionNotice = ref('auth.pageCleared')
const path = '/settings-subfinder'
const canWrite = computed(() => user.isAdmin && user.canAccess(path, true))
const maskedKey = /^(?:\*{4}|.{4}\*{4}.{4})$/u
const validRevision = value => typeof value === 'string' && value.trim().length > 0

function clearSession(notice = 'auth.pageCleared') {
  if (sessionEnded.value) return
  actions.clear()
  sessionNotice.value = notice
  sessionEnded.value = true
  invalidate()
  for (const row of subfinderProviders.value) {
    row.keyInput = ''
    clearFeedback('provider-' + row.provider)
  }
  subfinderProviders.value = []
}

function active() {
  if (sessionEnded.value) return false
  if (!user.isCurrentLogin()) clearSession()
  else if (!user.canAccess(path)) clearSession('auth.accessChanged')
  return !sessionEnded.value
}

watch([() => user.token, () => user.userId, () => user.loginSessionId, () => user.loginRevision],
  () => clearSession(), { flush: 'sync' })
watch([() => user.role, () => user.isAdmin, () => user.canAccess(path), canWrite,
  () => JSON.stringify([user.menuPaths, user.managedPaths])], () => clearSession('auth.accessChanged'), { flush: 'sync' })
onBeforeUnmount(() => clearSession())
onMounted(loadSubfinderProviders)

// 目录和已保存状态必须完整读取，不能把失败或部分返回的记录当成未配置项。
function providerRows(response) {
  if (!successfulResponse(response)) throw new Error('Read failed')
  const payload = response.data ?? response
  const rows = readList(response)
  const names = new Set()
  if (payload.partial || payload.hasMore || (payload.total !== undefined && payload.total !== rows.length)) {
    throw new Error('Incomplete list')
  }
  for (const row of rows) {
    if (typeof row.provider !== 'string' || !row.provider || row.provider.trim() !== row.provider || names.has(row.provider)) {
      throw new Error('Invalid provider')
    }
    names.add(row.provider)
  }
  return rows
}

function providerStates(response) {
  const states = new Map()
  for (const row of providerRows(response)) {
    if (!validRevision(row.revision) || !['enable', 'disable'].includes(row.status) || !Array.isArray(row.keys) ||
        row.keys.some(key => typeof key !== 'string' || !maskedKey.test(key))) {
      throw new Error('Invalid saved state')
    }
    // 兼容旧版局部掩码，但不把密钥的首尾字符带入页面。
    states.set(row.provider, { enabled: row.status === 'enable', maskedKey: row.keys.length ? '****' : '', revision: row.revision })
  }
  return states
}

function loadSubfinderProviders() {
  if (!active() || loading.value || ready.value) return
  subfinderProviders.value = []
  return run(async () => {
    const catalog = providerRows(await getSubfinderProviderInfo())
    if (!active()) return
    const states = providerStates(await getSubfinderProviderList())
    if (!active()) return
    return { code: 0, list: catalog.map(({ provider, name, description, keyFormat, url }) => {
      const state = states.get(provider)
      return { provider, name, description, keyFormat, url, keyInput: '', configured: !!state, saving: false, issue: '',
        enabled: state?.enabled ?? false, maskedKey: state?.maskedKey ?? '', revision: state?.revision }
    }) }
  }, result => { subfinderProviders.value = result.list })
}

function canEdit(row) {
  return active() && canWrite.value && ready.value && subfinderProviders.value.includes(row)
}

function requireRefresh(row, issue) {
  row.keyInput = ''
  row.issue = issue
  clearFeedback('provider-' + row.provider)
}

function handleFailure(row, error) {
  const code = responseCode(error)
  if (code === 401 || code === 403) return clearSession(code === 403 ? 'auth.accessChanged' : 'auth.pageCleared')
  if (code === 409) return requireRefresh(row, 'settings.providerConflict')
  showSaveError(t, error, { operation: 'provider-' + row.provider })
}

// 冲突后只恢复用户指定的这一行，保留其他行的草稿和在途操作。
async function refreshRow(row) {
  if (!canEdit(row) || row.saving || !row.issue) return
  const provider = row.provider
  row.saving = true
  try {
    const response = await getSubfinderProviderList()
    if (!canEdit(row) || row.provider !== provider) return
    if (!successfulResponse(response)) return handleFailure(row, response)
    const state = providerStates(response).get(provider)
    if (!state || (row.issue === 'settings.providerConflict' && state.revision === row.revision)) {
      return feedback.error(t('asset.getDataFailed'), 'provider-' + provider)
    }
    Object.assign(row, state, { configured: true, keyInput: '', issue: '' })
    clearFeedback('provider-' + provider)
  } catch (error) {
    if (canEdit(row) && row.provider === provider) handleFailure(row, error)
  } finally {
    row.saving = false
  }
}

async function saveSubfinderProvider(row) {
  if (!canEdit(row) || row.saving || row.issue) return
  const { provider, revision, configured } = row
  if (configured && !validRevision(revision)) return requireRefresh(row, 'settings.providerUnconfirmed')
  actions.reset(row.provider)
  const operation = 'provider-' + row.provider
  const key = row.keyInput.trim()
  // 预置记录可能没有密钥。已有记录允许停用，启用必须有新密钥或已保存的密钥。
  if (maskedKey.test(key) || (!key && (!row.configured || (row.enabled && !row.maskedKey)))) {
    feedback.warning(t('common.enterApiKey'), operation)
    return
  }

  row.saving = true
  try {
    const res = await saveSubfinderProviderApi({
      provider,
      keys: key ? [key] : [],
      status: row.enabled ? 'enable' : 'disable',
      ...(configured ? { revision } : {})
    })
    if (!canEdit(row) || row.provider !== provider || row.revision !== revision) return
    const receipt = res?.code === 0 && res.data !== undefined ? res.data : res
    if (receipt?.code !== 0) return handleFailure(row, res)
    if (!validRevision(receipt.revision) || receipt.revision === revision ||
        (receipt.provider !== undefined && receipt.provider !== provider)) {
      return requireRefresh(row, 'settings.providerUnconfirmed')
    }
    // 保存回执不含脱敏值。只更新本行，用固定掩码，避免刷新整表时丢弃其他草稿。
    row.configured = true
    row.revision = receipt.revision
    if (key) row.maskedKey = '****'
    row.keyInput = ''
    clearFeedback(operation)
    actions.done(row.provider, t('feedback.scopeSaved', { name: row.name }))
  } catch (error) {
    if (canEdit(row) && row.provider === provider && row.revision === revision) handleFailure(row, error)
  } finally {
    row.saving = false
  }
}

function openApiUrl(url) {
  window.open(url, '_blank', 'noopener,noreferrer')
}
</script>

<style scoped lang="scss">
@use './lists' as lists;
@include lists.management($stack-width: 1240px);
@media (max-width: 1240px) {
  .stacked-rows :deep(.row-actions .el-button) { min-height: 36px; margin: 0; }
  .stacked-rows :deep(.el-input) { margin-top: 4px; }
  .stacked-rows :deep(.el-input__wrapper) { min-height: 36px; }
}
</style>
