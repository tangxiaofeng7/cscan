<template>
  <div class="high-risk-filter-page">
    <PageHeading :title="$t('navigation.highRiskFilter')">
      <span v-if="!user.isAdmin">{{ t('common.adminReadOnly') }}</span>
      <InlineFeedback v-if="ready" :type="filterWarning ? 'warning' : filterError ? 'error' : 'success'"
        :message="filterWarning ? t(filterWarning) : filterError || (filterSaved ? t('feedback.filter') : '')" />
      <el-button v-if="user.isAdmin && requiresReload && ready" @click="loadFilterConfig" :disabled="saving">
        {{ t('readState.retry') }}
      </el-button>
      <el-button v-else-if="user.isAdmin" type="primary" @click="saveConfig" :disabled="!ready" :loading="saving">
        {{ t(filterError ? 'feedback.saveAgain' : 'highRiskFilter.saveConfig') }}
      </el-button>
    </PageHeading>
    <ReadFailure v-if="failed" @retry="loadFilterConfig" />
    <el-card v-else v-loading="loading">

      <el-alert type="info" :closable="false" show-icon style="margin-bottom: var(--ui-gap)">
        <template #title>
          {{ $t('highRiskFilter.alertDescription') }}
        </template>
      </el-alert>

      <el-form v-if="ready" label-width="160px" :disabled="!user.isAdmin || saving || requiresReload">
        <el-form-item :label="$t('highRiskFilter.enableFilter')">
          <el-switch v-model="filterConfig.enabled" />
          <span class="hint-secondary" style="margin-left: 10px">
            {{ $t('highRiskFilter.enableFilterHint') }}
          </span>
        </el-form-item>

        <template v-if="filterConfig.enabled">
          <el-divider content-position="left">{{ $t('highRiskFilter.newAssetNotify') }}</el-divider>
          <el-form-item :label="$t('highRiskFilter.newAssetNotifyLabel')">
            <el-switch v-model="filterConfig.newAssetNotify" />
            <span class="hint-secondary" style="margin-left: 10px">
              {{ $t('highRiskFilter.newAssetNotifyHint') }}
            </span>
          </el-form-item>

          <el-divider content-position="left">{{ $t('highRiskFilter.newRiskNotify') }}</el-divider>
          <el-form-item :label="$t('highRiskFilter.newRiskNotifyLabel')">
            <el-switch v-model="filterConfig.newRiskNotify" />
            <span class="hint-secondary" style="margin-left: 10px">
              {{ $t('highRiskFilter.newRiskNotifyHint') }}
            </span>
          </el-form-item>

          <el-divider content-position="left">{{ $t('highRiskFilter.fixedNotify') }}</el-divider>
          <el-form-item :label="$t('highRiskFilter.fixedNotifyLabel')">
            <el-switch v-model="filterConfig.fixedNotify" />
            <span class="hint-secondary" style="margin-left: 10px">
              {{ $t('highRiskFilter.fixedNotifyHint') }}
            </span>
          </el-form-item>

          <el-divider content-position="left">{{ $t('highRiskFilter.highRiskFingerprints') }}</el-divider>
          <el-form-item :label="$t('highRiskFilter.selectFingerprint')">
            <el-select 
              v-model="filterConfig.highRiskFingerprints" 
              multiple 
              filterable 
              remote
              :remote-method="searchFingerprints"
              :reserve-keyword="false"
              allow-create
              default-first-option
              :placeholder="$t('highRiskFilter.fingerprintPlaceholder')"
              style="width: 100%"
              :loading="fingerprintLoading"
            >
              <el-option-group v-if="matchingFingerprints.length > 0" :label="$t('highRiskFilter.existingFingerprints')">
                <el-option v-for="fp in matchingFingerprints" :key="fp" :label="fp" :value="fp" />
              </el-option-group>
              <el-option-group v-if="customFingerprints.length > 0" :label="$t('highRiskFilter.fingerprintLibrary')">
                <el-option v-for="fp in customFingerprints" :key="'custom-' + fp" :label="fp" :value="fp" />
              </el-option-group>
            </el-select>
            <span v-if="libraryFailed" role="alert">{{ t('highRiskFilter.fingerprintLibrary') }} · {{ t('common.loadFailed') }}</span>
            <div class="hint-secondary">
              {{ $t('highRiskFilter.fingerprintHint') }}
            </div>
          </el-form-item>

          <el-divider content-position="left">{{ $t('highRiskFilter.highRiskPorts') }}</el-divider>
          <el-form-item :label="$t('highRiskFilter.selectPort')">
            <el-select 
              :key="portOptionsRevision"
              v-model="filterConfig.highRiskPorts"
              multiple 
              filterable 
              allow-create
              default-first-option
              :placeholder="$t('highRiskFilter.portPlaceholder')"
              style="width: 100%"
              :loading="portLoading"
              :reserve-keyword="false"
            >
              <el-option-group :label="$t('highRiskFilter.existingPorts')">
                <el-option v-for="port in existingPorts" :key="port.value" :label="port.label" :value="port.value" />
              </el-option-group>
            </el-select>
            <div class="hint-secondary">
              {{ $t('highRiskFilter.portHint') }}
            </div>
          </el-form-item>

          <el-divider content-position="left">{{ $t('highRiskFilter.highRiskSeverity') }}</el-divider>
          <el-form-item :label="$t('highRiskFilter.vulnSeverity')">
            <el-checkbox-group v-model="filterConfig.highRiskPocSeverities">
              <el-checkbox value="critical">{{ $t('highRiskFilter.critical') }}</el-checkbox>
              <el-checkbox value="high">{{ $t('highRiskFilter.high') }}</el-checkbox>
              <el-checkbox value="medium">{{ $t('highRiskFilter.medium') }}</el-checkbox>
              <el-checkbox value="low">{{ $t('highRiskFilter.low') }}</el-checkbox>
            </el-checkbox-group>
            <div class="hint-secondary">
              {{ $t('highRiskFilter.severityHint') }}
            </div>
          </el-form-item>
        </template>

        <!-- 空状态提示：当过滤器未启用时显示 -->
        <el-empty v-if="!filterConfig.enabled" :description="$t('highRiskFilter.disabledHint') || 'High-risk filter is currently disabled. Enable it to configure notification rules.'" style="padding: 40px 0" />
      </el-form>
    </el-card>

    <!-- 当前配置预览 -->
    <el-card style="margin-top: var(--ui-gap)" v-if="ready && filterConfig.enabled">
      <template #header>
        <span>{{ $t('highRiskFilter.configPreview') }}</span>
      </template>
      <el-descriptions :column="1" border>
        <el-descriptions-item :label="$t('highRiskFilter.newAssetNotifyLabel')">
          <el-tag :type="filterConfig.newAssetNotify ? 'success' : 'info'" size="small">
            {{ filterConfig.newAssetNotify ? $t('highRiskFilter.enabled') : $t('highRiskFilter.disabled') }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('highRiskFilter.newRiskNotifyLabel')">
          <el-tag :type="filterConfig.newRiskNotify ? 'success' : 'info'" size="small">
            {{ filterConfig.newRiskNotify ? $t('highRiskFilter.enabled') : $t('highRiskFilter.disabled') }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('highRiskFilter.fixedNotifyLabel')">
          <el-tag :type="filterConfig.fixedNotify ? 'success' : 'info'" size="small">
            {{ filterConfig.fixedNotify ? $t('highRiskFilter.enabled') : $t('highRiskFilter.disabled') }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('highRiskFilter.highRiskFingerprints')">
          <el-tag v-for="fp in filterConfig.highRiskFingerprints" :key="fp" style="margin-right: 5px; margin-bottom: 5px">
            {{ fp }}
          </el-tag>
          <span v-if="filterConfig.highRiskFingerprints.length === 0" class="text-secondary">{{ $t('highRiskFilter.notConfigured') }}</span>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('highRiskFilter.highRiskPorts')">
          <el-tag v-for="port in filterConfig.highRiskPorts" :key="port" type="warning" style="margin-right: 5px; margin-bottom: 5px">
            {{ port }}
          </el-tag>
          <span v-if="filterConfig.highRiskPorts.length === 0" class="text-secondary">{{ $t('highRiskFilter.notConfigured') }}</span>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('highRiskFilter.vulnSeverity')">
          <el-tag v-for="level in filterConfig.highRiskPocSeverities" :key="level" :type="getSeverityType(level)" style="margin-right: 5px">
            {{ getSeverityLabel(level) }}
          </el-tag>
          <span v-if="filterConfig.highRiskPocSeverities.length === 0" class="text-secondary">{{ $t('highRiskFilter.notConfigured') }}</span>
        </el-descriptions-item>
      </el-descriptions>
    </el-card>
  </div>
</template>

<script setup>
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { useUserStore } from '@/stores/user'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readConfig, readList } from '@/composables/useReadState'
import PageHeading from '@/components/common/PageHeading.vue'
import { computed, ref, reactive, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import request from '@/api/request'

const { t } = useI18n()
const user = useUserStore()

const { ready, loading, failed, run } = useReadState()
const saving = ref(false)
const { run: readLibrary, invalidate: invalidateLibrary, loading: fingerprintLoading, failed: libraryFailed } = useReadState()
const { run: readAssetNames, invalidate: invalidateAssetNames } = useReadState()
const { run: readPorts, invalidate: invalidatePorts, loading: portLoading } = useReadState()

// 从数据库获取的已有数据
const existingFingerprints = ref([])
const customFingerprints = ref([])
const keyword = ref('')
const canReadAssets = computed(() => user.isAdmin && user.canAccess('/asset-management/space-search'))
const canReadLibrary = computed(() => user.isAdmin && user.canAccess('/fingerprint'))
const matchingFingerprints = computed(() => {
  if (!canReadAssets.value) return []
  const query = keyword.value.toLowerCase()
  return existingFingerprints.value.filter(name => name.toLowerCase().includes(query))
})
const portRecords = ref([])
const portOptionsRevision = ref(0)
function replacePortRecords(ports = []) {
  // Element Plus 会缓存已选项的服务名和数量。移除旧候选时重建选择框，保留绑定的端口号。
  if (portRecords.value.length) portOptionsRevision.value++
  portRecords.value = ports
}
const existingPorts = computed(() => portRecords.value.map(item => ({
  label: `${item.port} (${item.service || t('highRiskFilter.unknownService')}) - ${t('highRiskFilter.portCount', item.count)}`,
  value: item.port
})))

// 过滤配置
const filterConfig = reactive({
  enabled: false,
  highRiskFingerprints: [],
  highRiskPorts: [],
  highRiskPocSeverities: [],
  newAssetNotify: false,
  newRiskNotify: true,
  fixedNotify: true
})

onMounted(() => {
  if (user.isAdmin) {
    searchFingerprints('')
    if (canReadAssets.value) {
      loadExistingFingerprints()
      loadExistingPorts()
    }
  }
  loadFilterConfig()
})

watch(canReadLibrary, allowed => {
  if (allowed) return
  invalidateLibrary()
  customFingerprints.value = []
}, { flush: 'sync' })

// 权限恢复后也不能沿用先前会话的候选和在途请求。已保存的过滤条件独立保留。
watch([canReadAssets, () => user.loginRevision, () => user.loginSessionId, () => user.userId, () => user.role], () => {
  invalidateAssetNames()
  invalidatePorts()
  existingFingerprints.value = []
  replacePortRecords()
}, { flush: 'sync' })

// The library endpoint caps pages at 100. Search it by name independently of the asset suggestions.
function searchFingerprints(query) {
  keyword.value = query.trim()
  customFingerprints.value = []
  if (!canReadLibrary.value) return
  return readLibrary(() => request.post('/fingerprint/list', {
    page: 1, pageSize: 100, keyword: keyword.value
  }, { silentError: true }), res => {
    const names = readList(res).map(item => item.name)
    if (names.some(name => typeof name !== 'string' || !name)) throw new TypeError('Invalid library name')
    customFingerprints.value = [...new Set(names)]
  })
}

function loadExistingFingerprints() {
  if (!canReadAssets.value) return
  return readAssetNames(() => request.post('/asset/fingerprints/list', { limit: 500 }), res => {
    const names = readList(res).map(item => typeof item === 'string' ? item : item.name)
    if (names.some(name => typeof name !== 'string' || !name)) throw new TypeError('Invalid asset name')
    existingFingerprints.value = [...new Set(names)]
  }, () => {
    existingFingerprints.value = []
  })
}

// 加载已有端口（从扫描结果中）
function loadExistingPorts() {
  if (!canReadAssets.value) return
  return readPorts(() => request.post('/asset/ports/stats', {}), res => {
    const ports = readList(res)
    if (ports.some(item => !Number.isSafeInteger(item.port) || !Number.isSafeInteger(item.count) ||
        (item.service != null && typeof item.service !== 'string'))) {
      throw new TypeError('Invalid port statistics')
    }
    replacePortRecords(ports)
  }, replacePortRecords)
}

const filterSaved = ref(false)
const filterError = ref('')
const filterWarning = ref('')
const requiresReload = computed(() => !!filterWarning.value && filterWarning.value !== 'feedback.statusChanged')
let revision
let versionRequired = false
let generation = 0
const issuedRevision = value => typeof value === 'string' && /^[0-9a-f]{24}$/.test(value)

watch(filterConfig, () => {
  filterSaved.value = false
  filterError.value = ''
  if (!requiresReload.value) filterWarning.value = ''
}, { flush: 'sync' })

watch([() => user.isAdmin, () => user.loginRevision, () => user.loginSessionId, () => user.userId, () => user.role], () => {
  if (!saving.value) return
  ++generation
  filterWarning.value = 'readState.unconfirmed'
}, { flush: 'sync' })

// 加载已保存的过滤配置
function loadFilterConfig() {
  ++generation
  filterSaved.value = false
  return readFilterConfig()
}

function validFilter(config) {
  if (typeof config?.enabled !== 'boolean' || typeof config.newAssetNotify !== 'boolean') return false
  for (const key of ['newRiskNotify', 'fixedNotify']) {
    if (config[key] != null && typeof config[key] !== 'boolean') return false
  }
  return ['highRiskFingerprints', 'highRiskPorts', 'highRiskPocSeverities'].every(key =>
    Object.hasOwn(config, key) && (config[key] == null || Array.isArray(config[key])))
}

function readFilterConfig() {
  const current = generation
  return run(() => request.post('/notify/highrisk/config/get', {}), res => {
    if (current !== generation) return
    const result = Object.hasOwn(res, 'data') ? readConfig(res.data) : res
    // A versioned endpoint cannot silently revert to unconditional writes.
    if (Object.hasOwn(result, 'revision')) versionRequired = true
    if (versionRequired && (result.code !== 0 ||
        !['absent', 'legacy'].includes(result.revision) && !issuedRevision(result.revision))) {
      throw new TypeError('Invalid notification settings revision')
    }
    const config = result.config
    if (!validFilter(config)) throw new TypeError('Invalid notification settings')
    revision = result.revision
    filterWarning.value = ''
    filterError.value = ''
    Object.assign(filterConfig, {
      enabled: config.enabled, newAssetNotify: config.newAssetNotify,
      highRiskFingerprints: config.highRiskFingerprints ?? [],
      highRiskPorts: config.highRiskPorts ?? [],
      highRiskPocSeverities: config.highRiskPocSeverities ?? [],
      newRiskNotify: config.newRiskNotify ?? true, fixedNotify: config.fixedNotify ?? true
    })
  })
}

// 保存配置
async function saveConfig() {
  if (!user.isAdmin) return
  if (!ready.value || saving.value || requiresReload.value) return
  const current = generation
  filterSaved.value = false
  filterError.value = ''
  filterWarning.value = ''
  saving.value = true
  try {
    const res = await request.post('/notify/highrisk/config/save', {
      ...(revision === undefined ? {} : { revision }),
      enabled: filterConfig.enabled,
      highRiskFingerprints: filterConfig.highRiskFingerprints,
      highRiskPorts: filterConfig.highRiskPorts,
      highRiskPocSeverities: filterConfig.highRiskPocSeverities,
      newAssetNotify: filterConfig.newAssetNotify,
      newRiskNotify: filterConfig.newRiskNotify,
      fixedNotify: filterConfig.fixedNotify
    }, { silentError: true })
    if (!ready.value || current !== generation) return
    // response.Success 将业务回执放在 data 里。写入失败时保留当前草稿。
    const result = res?.code === 0 && Object.hasOwn(res, 'data') ? res.data : res
    if (result?.code === 409) {
      filterWarning.value = 'task.reviewConflict'
      return
    }
    if (!Number.isInteger(result?.code)) {
      filterWarning.value = 'readState.unconfirmed'
      return
    }
    if (result.code !== 0) {
      filterError.value = t(result.code === 403 ? 'error.forbidden' : 'feedback.failed')
      return
    }
    if (Object.hasOwn(result, 'revision')) versionRequired = true
    if ((versionRequired && (!issuedRevision(result.revision) || result.revision === revision)) ||
        ((versionRequired || Object.hasOwn(result, 'config')) && !validFilter(result.config))) {
      filterWarning.value = 'readState.unconfirmed'
      return
    }
    if (!await readFilterConfig() || current !== generation) return
    if (result.revision !== revision) {
      filterWarning.value = 'feedback.statusChanged'
      return
    }
    filterSaved.value = true
  } catch (e) {
    if (ready.value && current === generation && !e?.sessionExpiredHandled && e?.code !== 401) {
      const code = e?.response?.status ?? e?.code
      if (code === 409) filterWarning.value = 'task.reviewConflict'
      else filterError.value = t(code === 403 ? 'error.forbidden' : 'feedback.connectionFailed')
    }
  } finally {
    saving.value = false
  }
}

function getSeverityType(level) {
  const types = { critical: 'danger', high: 'warning', medium: '', low: 'info' }
  return types[level] || 'info'
}

function getSeverityLabel(level) {
  const labels = { 
    critical: t('highRiskFilter.critical'), 
    high: t('highRiskFilter.high'), 
    medium: t('highRiskFilter.medium'), 
    low: t('highRiskFilter.low') 
  }
  return labels[level] || level
}
</script>

<style scoped>
.high-risk-filter-page .el-form {
  max-width: 1000px;
}
.el-form :deep(.el-form-item__label) {
  height: auto;
  min-height: var(--el-component-size, 32px);
  align-items: center;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.hint-secondary {
  line-height: 1.6;
  overflow-wrap: anywhere;
}
.el-switch + .hint-secondary {
  flex: 1 1 160px;
}
.el-select + .hint-secondary,
.el-checkbox-group + .hint-secondary {
  flex-basis: 100%;
  margin-top: 4px;
}
.el-checkbox-group {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 16px;
}
.el-checkbox {
  margin: 0;
}
.el-descriptions :deep(.el-tag__content) {
  white-space: normal;
  overflow-wrap: anywhere;
}
.el-descriptions .el-tag {
  max-width: 100%;
  height: auto;
  min-height: 22px;
  line-height: 1.5;
}
</style>
