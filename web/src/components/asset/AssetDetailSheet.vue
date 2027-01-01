<template>
  <AppDrawer
    read-only
    v-model="visible"
    :title="asset?.host ? `${asset.host}:${asset.port}` : ''"
    size="min(640px, 100vw)"
    class="asset-detail-sheet"
  >
    <el-tabs v-model="activeTab" class="detail-tabs" @tab-change="handleTabChange">
      <el-tab-pane :label="$t('asset.assetDetail.details')" name="detail" lazy>
        <div v-loading="loading" class="detail-body">
          <el-alert v-if="failed" type="error" :title="t('common.loadFailed')" :closable="false">
            <el-button link @click="loadAssetDetail">{{ t('asset.attackSurface.retry') }}</el-button>
          </el-alert>
          <template v-if="asset">
            <div class="section">
              <div class="section-header general">
                <el-icon><MapLocation /></el-icon>
                {{ $t('asset.targetView.secGeneral') }}
              </div>
              <div class="kv"><label>Domain</label><span class="mono">{{ asset.host }}</span></div>
              <div class="kv">
                <label>HTTP</label>
                <span v-if="getStatusCodeText(asset.status)" class="cert-status" :class="`cert-${statusClass}`">{{ getStatusCodeText(asset.status) }}</span>
                <span v-else class="muted">-</span>
              </div>
              <div class="kv"><label>{{ $t('asset.targetView.pageTitleCol') }}</label><span>{{ asset.title || '-' }}</span></div>
              <div v-if="assetLabels.length" class="kv asset-labels">
                <label>{{ t('asset.targetView.labels') }}</label>
                <div class="ip-badges">
                  <span v-for="item in assetLabels" :key="item" class="ip-badge">{{ item }}</span>
                </div>
              </div>
              <div class="kv">
                <label>IP</label>
                <div v-if="asset.ips && asset.ips.length" class="ip-badges">
                  <span v-for="ip in asset.ips" :key="ip" class="ip-badge">{{ ip }}</span>
                </div>
                <span v-else class="muted">{{ $t('asset.targetView.noIps') }}</span>
              </div>
              <div v-if="screenshotUrl" class="screenshot-wrap">
                <ScreenshotHoverPreview
                  :src="screenshotUrl"
                  :alt="asset.title || asset.host"
                >
                  <el-image
                    :src="screenshotUrl"
                    :alt="asset.title || asset.host"
                    :preview-src-list="[screenshotUrl]"
                    fit="contain"
                    preview-teleported
                  >
                    <template #error>{{ $t('asset.screenshotsTab.loadFailed') }}</template>
                  </el-image>
                </ScreenshotHoverPreview>
              </div>
              <span v-else class="muted">{{ $t('asset.noScreenshot') }}</span>
            </div>

            <div class="section">
              <div class="section-header network">
                <el-icon><Connection /></el-icon>
                {{ $t('asset.targetView.secNetwork') }}
              </div>
              <div class="kv"><label>Host</label><span class="mono">{{ asset.host }}</span></div>
              <div class="kv"><label>Port</label><span class="mono">{{ asset.port }}</span></div>
              <div class="kv"><label>{{ $t('asset.targetView.server') }}</label><span>{{ asset.cname || asset.service || '-' }}</span></div>
            </div>

            <el-alert v-if="certFailed" type="warning" :title="label('certUnknown')" :closable="false" />
            <div v-if="cert" class="section">
              <div class="section-header cert">
                <el-icon><Lock /></el-icon>
                {{ $t('asset.targetView.secCertification') }}
              </div>
              <div class="kv">
                <label>SSL</label>
                <span class="cert-status" :class="`cert-${cert.status}`">
                  <el-icon><Lock /></el-icon>
                  {{ certStatusLabel(cert.status) }}
                </span>
              </div>
              <div class="kv"><label>{{ $t('asset.targetView.colIssuer') }}</label><span>{{ cert.issuerOrg || cert.issuerDn || '-' }}</span></div>
              <div class="kv"><label>CN</label><span class="mono">{{ cert.subjectCn || '-' }}</span></div>
              <div class="kv">
                <label>{{ $t('asset.targetView.colSans') }}</label>
                <div class="san-list">
                  <el-tag v-for="san in cert.sans.slice(0, 8)" :key="san" size="small">{{ san }}</el-tag>
                  <span v-if="cert.sans.length > 8" class="muted">+{{ cert.sans.length - 8 }}</span>
                  <span v-if="!cert.sans.length" class="muted">-</span>
                </div>
              </div>
              <div class="kv"><label>{{ $t('asset.targetView.colValidFrom') }}</label><span>{{ formatDate(cert.notBefore) }}</span></div>
              <div class="kv"><label>{{ $t('asset.targetView.colExpiresOn') }}</label><span>{{ formatDate(cert.notAfter) }}</span></div>
            </div>

            <div class="section">
              <div class="section-header tech">
                <el-icon><Files /></el-icon>
                {{ $t('asset.targetView.secTechnologies') }}
              </div>
              <div v-if="asset.technologies && asset.technologies.length" class="tech-list">
                <TechTag v-for="tech in asset.technologies" :key="tech" :tech="tech" />
              </div>
              <span v-else class="muted">-</span>
            </div>

            <div v-if="asset.httpHeader" class="section">
              <div class="section-header http">
                <el-icon><Document /></el-icon>
                {{ $t('asset.targetView.secHttpResponse') }}
              </div>
              <pre class="code-block">{{ asset.httpHeader }}</pre>
            </div>

            <div v-if="asset.httpBody" class="section">
              <div class="section-header http">
                <el-icon><Document /></el-icon>
                {{ $t('asset.targetView.secBody') }}
              </div>
              <pre class="code-block">{{ asset.httpBody }}</pre>
            </div>
          </template>
        </div>
      </el-tab-pane>

      <el-tab-pane :label="$t('asset.timeline.tab')" name="timeline" lazy>
        <div class="timeline-body">
          <AssetTimeline
            v-if="activeTab === 'timeline' && asset"
            :asset-id="asset.id"
            :host="asset.host"
            :port="asset.port"
          />
        </div>
      </el-tab-pane>
    </el-tabs>
  </AppDrawer>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useInventoryText } from '@/i18n/review-inventory'
import { useI18n } from 'vue-i18n'
import { MapLocation, Connection, Lock, Files, Document } from '@element-plus/icons-vue'
import AssetTimeline from './AssetTimeline.vue'
import TechTag from '@/components/common/TechTag.vue'
import ScreenshotHoverPreview from '@/components/common/ScreenshotHoverPreview.vue'
import { getAssetDetail, getAssetTargetCerts } from '@/api/asset'
import { formatScreenshotUrl } from '@/utils/screenshot'
import { getStatusCodeText } from './targetViewUtils'

const props = defineProps({
  modelValue: { type: Boolean, default: false },
  assetId: { type: String, default: '' },
  targetId: { type: String, default: '' },
  expectedTls: { type: Object, default: null },
})

const emit = defineEmits(['update:modelValue'])

const { t } = useI18n()
const label = useInventoryText()
const visible = computed({
  get: () => props.modelValue,
  set: v => emit('update:modelValue', v),
})

const activeTab = ref('detail')
const asset = ref(null)
const screenshotUrl = computed(() => formatScreenshotUrl(asset.value?.screenshot))
const assetLabels = computed(() => Array.isArray(asset.value?.labels)
  ? [...new Set(asset.value.labels.filter(item => typeof item === 'string' && item.trim()))]
  : [])
const loading = ref(false)
const failed = ref(false)
const cert = ref(null)
const certFailed = ref(false)
let sequence = 0

const statusClass = computed(() => {
  const code = parseInt(asset.value?.status)
  if (code >= 200 && code < 300) return 'valid'
  if (code >= 300 && code < 500) return 'expiring'
  return 'expired'
})

function certStatusLabel(status) {
  const map = {
    valid: 'asset.targetView.sslValid',
    expiring: 'asset.targetView.sslExpiring',
    expired: 'asset.targetView.sslExpired',
  }
  return map[status] ? t(map[status]) : label('unknown')
}

function formatDate(ms) {
  if (!ms) return '-'
  return new Date(ms).toLocaleString()
}

async function loadAssetDetail() {
  const seq = ++sequence
  const { assetId: id, targetId } = props
  const current = () => seq === sequence && visible.value && props.assetId === id && props.targetId === targetId
  loading.value = false
  failed.value = false
  asset.value = null
  cert.value = null
  certFailed.value = false
  if (!id || !visible.value) return
  loading.value = true
  try {
    const response = await getAssetDetail({ id })
    if (!current()) return
    if (response?.code !== 0 || response.data?.id !== id) throw new Error('Invalid asset detail')
    asset.value = response.data
  } catch {
    if (current()) failed.value = true
    return
  } finally {
    if (current()) loading.value = false
  }
  const { host, port } = asset.value
  if (props.expectedTls?.status === 'unavailable') {
    certFailed.value = true
    return
  }
  if (!host || !(port > 0)) return
  try {
    const response = await getAssetTargetCerts({ targetId, host, port, page: 1, pageSize: 1 })
    if (!current()) return
    const list = response?.data?.list ?? response?.list
    if (response?.code !== 0 || !Array.isArray(list)) throw new Error('Invalid certificate response')
    const row = list.find(item => item?.host === host && item.port === port)
    if (props.expectedTls && (!row || ['issuerOrg', 'status', 'notAfter', 'subjectCn'].some(key =>
      props.expectedTls[key] != null && row[key] != null && props.expectedTls[key] !== row[key]))) certFailed.value = true
    else if (row) cert.value = { ...row, sans: row.sans || [] }
    else if (list.length || response.total > 0) certFailed.value = true
  } catch {
    if (current()) certFailed.value = true
  }
}

function handleTabChange(tab) {
  if (tab === 'detail' && visible.value && !asset.value && !loading.value) loadAssetDetail()
}

watch([visible, () => props.assetId, () => props.targetId, () => props.expectedTls], () => {
  activeTab.value = 'detail'
  loadAssetDetail()
}, { immediate: true, deep: true })
onBeforeUnmount(() => { sequence++ })
</script>

<style scoped lang="scss">
.detail-tabs {
  :deep(.el-tabs__header) {
    margin-bottom: 18px;
  }
}

.detail-body {
  display: flex;
  flex-direction: column;
  gap: var(--ui-gap);
  min-height: 120px;
  overflow-wrap: anywhere;
}

.timeline-body {
  min-height: 120px;
}

.section {
  & + .section {
    border-top: 1px solid var(--ui-border);
    padding-top: var(--ui-gap);
  }

  .section-header {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 14px;
    font-weight: 600;
    margin-bottom: 10px;

    color: var(--ui-text);

    .el-icon {
      color: var(--ui-primary);
    }
  }
}

.kv {
  display: flex;
  gap: 12px;
  padding: 4px 0;
  font-size: 13px;
  line-height: 1.55;
  align-items: flex-start;

  label {
    width: min(90px, 30%);
    flex-shrink: 0;
    color: var(--el-text-color-secondary);
  }

  > :not(label) {
    min-width: 0;
  }

  span,
  .mono {
    color: var(--el-text-color-primary);
    word-break: break-all;
  }
}

.mono {
  font-family: var(--el-font-family-mono, monospace);
}

.muted {
  color: var(--el-text-color-secondary);
}

.ip-badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;

  .ip-badge {
    display: inline-flex;
    max-width: 100%;
    padding: 1px 6px;
    border-radius: 3px;
    font-size: 11px;
    line-height: 16px;
    background: var(--el-fill-color);
    border: 1px solid var(--el-border-color-lighter);
    color: var(--el-text-color-regular);
  }
}

.screenshot-wrap {
  margin-top: 8px;

  .el-image {
    width: 100%;
    border-radius: 6px;
    border: 1px solid var(--el-border-color-lighter);
  }
}

.detail-screenshot-hover-preview {
  width: min(50vw, 960px);
  height: min(50vh, 620px);
  max-width: calc(100vw - 32px);
  max-height: calc(100vh - 32px);
}

.cert-status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 6px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 500;
  line-height: 18px;

  &.cert-valid { background: rgba(103, 194, 58, 0.1); color: #67c23a; }
  &.cert-expiring { background: rgba(230, 162, 60, 0.1); color: #e6a23c; }
  &.cert-expired { background: rgba(245, 108, 108, 0.1); color: #f56c6c; }
}

.san-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
}

.tech-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.code-block {
  max-height: 260px;
  overflow: auto;
  padding: 10px;
  border-radius: 6px;
  background: var(--el-fill-color-darker, #1e1e1e);
  color: var(--el-text-color-primary);
  font-family: var(--el-font-family-mono, monospace);
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
  margin: 0;
  border: 1px solid var(--el-border-color-lighter);
}
</style>
