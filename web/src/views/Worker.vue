<template>
  <div class="worker-page">
    <PageHeading :title="$t('navigation.workerNodes')">
      <el-button type="primary" @click="openInstallDialog">
        <el-icon><Download /></el-icon>{{ $t('worker.installWorker') }}
      </el-button>
    </PageHeading>

    <el-card class="worker-table">
      <div class="table-toolbar">
        <el-switch
          v-model="autoRefresh"
          :aria-label="$t('worker.autoRefresh')"
          :active-text="$t('worker.autoRefresh')"
          @change="toggleAutoRefresh"
        />
        <span v-if="loading" class="loading-hint">{{ $t('worker.queryingStatus') }}</span>
      </div>
      <el-alert v-if="logAccessDenied" type="warning" :title="$t('auth.accessChanged')" :closable="false" show-icon />
      <ReadFailure v-if="failed" @retry="loadData" />
      <el-table v-else :data="tableData" v-loading="loading" v-fit-table max-height="var(--list-height, 55dvh)">
        <el-table-column prop="name" :label="$t('worker.workerName')" :min-width="compact ? 192 : 160">
          <template #default="{ row }">
            <span class="worker-name">{{ row.name }}</span>
            <div v-if="compact" class="worker-summary">
              <span>{{ row.status === 'running' ? $t('worker.running') : $t('worker.offline') }}</span>
              <strong v-if="row.status === 'running' && row.healthStatus">{{ getHealthStatusText(row.healthStatus) }}</strong>
              <small>{{ $t('worker.lastResponse') }} · {{ row.updateTime || '—' }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column v-if="!compact" prop="status" :label="$t('worker.status')" width="120">
          <template #default="{ row }">
            <div>
              <el-tag :type="row.status === 'running' ? 'success' : 'danger'">
                {{ row.status === 'running' ? $t('worker.running') : $t('worker.offline') }}
              </el-tag>
              <el-tag
                v-if="row.healthStatus && row.healthStatus !== 'healthy' && row.status === 'running'"
                :type="getHealthStatusType(row.healthStatus)"
                size="small"
                style="margin-left: 4px"
              >
                {{ getHealthStatusText(row.healthStatus) }}
              </el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column v-if="!compact" prop="updateTime" :label="$t('worker.lastResponse')" width="176" />
        <el-table-column prop="ip" :label="$t('worker.ipAddress')" width="130">
          <template #default="{ row }">
            {{ row.ip || '-' }}
          </template>
        </el-table-column>
        <el-table-column prop="cpuLoad" :label="$t('worker.cpuLoad')" width="110">
          <template #default="{ row }">
            <el-progress v-if="validLoad(row.cpuLoad)" :percentage="Math.round(row.cpuLoad)" :stroke-width="10" :color="getLoadColor(row.cpuLoad)" />
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column prop="memUsed" :label="$t('worker.memUsage')" width="110">
          <template #default="{ row }">
            <el-progress v-if="validLoad(row.memUsed)" :percentage="Math.round(row.memUsed)" :stroke-width="10" :color="getLoadColor(row.memUsed)" />
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column prop="taskCount" :label="$t('worker.executedTasks')" width="95" />
        <el-table-column prop="runningCount" :label="$t('worker.runningTasks')" width="90">
          <template #default="{ row }">
            <el-tag v-if="row.runningCount > 0" type="warning">
              {{ row.runningCount }}
            </el-tag>
            <span v-else>0</span>
          </template>
        </el-table-column>
        <el-table-column prop="concurrency" :label="$t('worker.concurrency')" :width="locale === 'en-US' ? 142 : 110">
          <template #default="{ row }">
            <div class="concurrency-cell">
              <button type="button"
                class="editable-name"
                :disabled="row.status !== 'running'"
                :aria-label="$t('worker.clickToEditConcurrency') + ' ' + row.name + ' ' + (row.concurrency || 5)"
                @click="openConcurrencyDialog(row)"
                :title="$t('worker.clickToEditConcurrency')"
              >
                {{ row.concurrency || 5 }}
                <el-icon class="edit-icon"><Edit /></el-icon>
              </button>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation')" width="156" :fixed="compact || locale === 'en-US' ? false : 'right'">
          <template #default="{ row }">
            <el-button
              v-if="canReadLogs"
              link
              size="small"
              type="primary"
              aria-haspopup="dialog"
              @click="logDrawer.open(row.name, $event.currentTarget)"
            >{{ $t('worker.logs') }}</el-button>
            <el-popconfirm
              :title="restartWarning(row.runningCount)"
              :confirm-button-text="$t('common.confirm')"
              :cancel-button-text="$t('common.cancel')"
              @confirm="restartWorker(row.name)"
            >
              <template #reference>
                <el-button
                  link
                  size="small"
                  type="warning"
                  :disabled="row.status !== 'running' || restarting.has(row.name)"
                >{{ $t('worker.restart') }}</el-button>
              </template>
            </el-popconfirm>
          </template>
        </el-table-column>
        <template #empty>
          <el-empty v-if="!loading" :image-size="76" :description="$t('worker.noWorkerNodes')" />
        </template>
      </el-table>
    </el-card>

    <AppDrawer v-model="concurrencyDialogVisible" :title="$t('worker.modifyConcurrency')" size="440px" :locked="concurrencyLoading">
      <el-form :model="concurrencyForm" :label-position="compact ? 'top' : 'right'" label-width="auto">
        <el-form-item label="Worker">
          <el-input v-model="concurrencyForm.name" disabled />
        </el-form-item>
        <el-form-item :label="$t('worker.concurrency')">
          <el-input-number v-model="concurrencyForm.concurrency" :min="1" :max="100" />
          <span class="hint-text">{{ $t('worker.concurrencyRange') }}</span>
        </el-form-item>
        <el-form-item>
          <el-alert type="info" :closable="false" show-icon>
            <template #title>
              {{ $t('worker.concurrencyNote') }}
            </template>
          </el-alert>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="concurrencyLoading" @click="concurrencyDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button
          type="primary"
          @click="submitConcurrency"
          :loading="concurrencyLoading"
        >{{ $t('common.confirm') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="installDialogVisible" :title="$t('worker.installWorkerProbe')" size="860px" read-only>
      <ReadFailure v-if="installFailed" :message="$t(installError)" @retry="loadInstallCommand()" />
      <div v-else-if="!installReady" v-loading="installLoading" style="min-height: 80px" />
      <div v-else class="install-dialog">
        <el-alert type="warning" :closable="false" style="margin-bottom: 20px">
          <template #title>
            {{ $t('worker.dockerDeployNote') }}
          </template>
        </el-alert>

        <el-form label-width="100px">
          <el-form-item :label="$t('worker.installKey')">
            <div class="key-display">
              <code>{{ installInfo.installKey }}</code>
              <el-button
                size="small"
                @click="copyToClipboard(installInfo.installKey, 'installKey')"
              >{{ t(clipboard.has('installKey') ? 'feedback.copied' : 'common.copy') }}</el-button>
              <el-button
                size="small"
                type="warning"
                @click="refreshInstallKey"
              >{{ $t('common.refreshKey') }}</el-button>
            </div>
          </el-form-item>

          <el-form-item :label="$t('worker.serverAddress')">
            <code class="server-addr-code">{{ installInfo.serverAddr }}</code>
            <span
              style="margin-left: 10px; color: var(--el-text-color-secondary); font-size: 12px;"
            >（{{ $t('worker.workerConnectAddress') }}）</span>
          </el-form-item>

          <el-form-item :label="$t('worker.mongoAddress')">
            <code class="server-addr-code">{{ installInfo.mongoUri }}</code>
            <span
              style="margin-left: 10px; color: var(--el-text-color-secondary); font-size: 12px;"
            >（{{ $t('worker.mongoConnectAddress') }}）</span>
          </el-form-item>

          <el-form-item :label="$t('worker.redisAddress')">
            <code class="server-addr-code">{{ installInfo.redisAddr }}</code>
            <span
              style="margin-left: 10px; color: var(--el-text-color-secondary); font-size: 12px;"
            >（{{ $t('worker.redisConnectAddress') }}）</span>
          </el-form-item>
        </el-form>

        <el-divider content-position="left">{{ $t('worker.dockerDeployCommand') }}</el-divider>

        <el-alert
          v-if="installOsTab === 'windows' || installOsTab === 'cmd'"
          class="windows-risk"
          type="warning"
          :closable="false"
          :title="$t('worker.windowsResultWarning')"
        />
        <el-tabs v-model="installOsTab" type="border-card">
          <el-tab-pane label="Linux / macOS" name="linux">
            <div class="command-section">
              <p class="command-title">1. {{ $t('worker.downloadConfig') }}</p>
              <div class="command-box">
                <code>curl -O {{ installInfo.downloadUrl }}/static/worker-tune.sh</code>
                <el-button
                  size="small"
                  @click="copyToClipboard(linuxDownloadCmd, 'linuxDownload')"
                >{{ t(clipboard.has('linuxDownload') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>

              <p class="command-title" style="margin-top: 15px">2. {{ $t('worker.startProbe') }}</p>
              <div class="command-box">
                <code>{{ linuxStartCmd }}</code>
                <el-button
                  size="small"
                  @click="copyToClipboard(linuxStartCmd, 'linuxStart')"
                >{{ t(clipboard.has('linuxStart') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>

              <p class="command-title" style="margin-top: 15px">{{ $t('worker.oneKeyExecute') }}</p>
              <div class="command-box">
                <code>{{ linuxOneKeyCmd }}</code>
                <el-button
                  size="small"
                  @click="copyToClipboard(linuxOneKeyCmd, 'linuxSetup')"
                >{{ t(clipboard.has('linuxSetup') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </div>
          </el-tab-pane>

          <el-tab-pane label="Windows (PowerShell)" name="windows">
            <div class="command-section">
              <p class="command-title">1. {{ $t('worker.downloadConfig') }}</p>
              <div class="command-box">
                <code>{{ psDownloadCmd }}</code>
                <el-button size="small" @click="copyToClipboard(psDownloadCmd, 'psDownload')">{{ t(clipboard.has('psDownload') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>

              <p class="command-title" style="margin-top: 15px">2. {{ $t('worker.startProbe') }}</p>
              <div class="command-box">
                <code>{{ psStartCmd }}</code>
                <el-button size="small" @click="copyToClipboard(psStartCmd, 'psStart')">{{ t(clipboard.has('psStart') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>

              <p class="command-title" style="margin-top: 15px">{{ $t('worker.oneKeyExecute') }}</p>
              <div class="command-box">
                <code>{{ psOneKeyCmd }}</code>
                <el-button size="small" @click="copyToClipboard(psOneKeyCmd, 'psSetup')">{{ t(clipboard.has('psSetup') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </div>
          </el-tab-pane>

          <el-tab-pane label="Windows (CMD)" name="cmd">
            <div class="command-section">
              <p class="command-title">1. {{ $t('worker.downloadConfig') }}</p>
              <div class="command-box">
                <code>curl -O {{ installInfo.downloadUrl }}/static/worker-tune.ps1</code>
                <el-button
                  size="small"
                  @click="copyToClipboard(cmdDownloadCmd, 'cmdDownload')"
                >{{ t(clipboard.has('cmdDownload') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>

              <p class="command-title" style="margin-top: 15px">2. {{ $t('worker.setEnvAndStart') }}</p>
              <div class="command-box">
                <code>{{ cmdStartCmd }}</code>
                <el-button
                  size="small"
                  @click="copyToClipboard(cmdStartCmd, 'cmdStart')"
                >{{ t(clipboard.has('cmdStart') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </div>
          </el-tab-pane>
        </el-tabs>

        <el-divider content-position="left">{{ $t('worker.commonOperations') }}</el-divider>

        <div class="command-section">
          <el-row>
            <el-col :span="12">
              <p class="command-title">{{ $t('worker.viewLogs') }}</p>
              <div class="command-box small">
                <code>docker compose -f docker-compose-worker.yaml logs -f</code>
                <el-button
                  size="small"
                  @click="copyToClipboard('docker compose -f docker-compose-worker.yaml logs -f', 'logs')"
                >{{ t(clipboard.has('logs') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </el-col>
            <el-col :span="12">
              <p class="command-title">{{ $t('worker.stopProbe') }}</p>
              <div class="command-box small">
                <code>docker compose -f docker-compose-worker.yaml down</code>
                <el-button
                  size="small"
                  @click="copyToClipboard('docker compose -f docker-compose-worker.yaml down', 'down')"
                >{{ t(clipboard.has('down') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </el-col>
          </el-row>
          <el-row style="margin-top: 10px">
            <el-col :span="12">
              <p class="command-title">{{ $t('worker.restartProbe') }}</p>
              <div class="command-box small">
                <code>docker compose -f docker-compose-worker.yaml restart</code>
                <el-button
                  size="small"
                  @click="copyToClipboard('docker compose -f docker-compose-worker.yaml restart', 'restart')"
                >{{ t(clipboard.has('restart') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </el-col>
            <el-col :span="12">
              <p class="command-title">{{ $t('worker.updateProbe') }}</p>
              <el-alert class="update-risk" type="warning" :closable="false" :title="$t('worker.updateRisk')" />
            </el-col>
          </el-row>
        </div>

        <el-divider content-position="left">{{ $t('worker.distributedDeploy') }}</el-divider>

        <div class="command-section">
          <el-alert type="info" :closable="false" style="margin-bottom: 12px">
            <template #title>
              {{ $t('worker.distributedDeployNote') }}
            </template>
          </el-alert>
          <p class="command-title">{{ $t('worker.dockerComposeTitle') }}</p>
          <div class="command-box small">
            <code>{{ dockerComposeCmd }}</code>
            <el-button size="small" @click="copyToClipboard(dockerComposeCmd, 'compose')">{{ t(clipboard.has('compose') ? 'feedback.copied' : 'common.copy') }}</el-button>
          </div>
          <el-row style="margin-top: 15px">
            <el-col :span="12">
              <p class="command-title">{{ $t('worker.distributedDockerTitle') }}</p>
              <div class="command-box small">
                <code>{{ dockerRunCmd }}</code>
                <el-button size="small" @click="copyToClipboard(dockerRunCmd, 'dockerRun')">{{ t(clipboard.has('dockerRun') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </el-col>
            <el-col :span="12">
              <p class="command-title">{{ $t('worker.distributedEnvTitle') }}</p>
              <div class="command-box small">
                <code>CSCAN_SERVER={{
                  installInfo.serverAddr
                }}<br>CSCAN_KEY={{
                  installInfo.installKey
                }}<br><template v-if="installInfo.allowPlaintext">CSCAN_ALLOW_PLAINTEXT=1<br></template>CSCAN_MONGO_URI={{
                  installInfo.mongoUri
                }}<br>CSCAN_REDIS_ADDR={{
                  installInfo.redisAddr
                }}<br>CSCAN_REDIS_PASSWORD={{
                  installInfo.redisPassword || '(' + $t('common.none') + ')'
                }}</code>
                <el-button
                  size="small"
                  @click="copyToClipboard(distributedEnvText, 'env')"
                >{{ t(clipboard.has('env') ? 'feedback.copied' : 'common.copy') }}</el-button>
              </div>
            </el-col>
          </el-row>
        </div>

        <el-collapse style="margin-top: 20px">
          <el-collapse-item :title="$t('worker.envVarDescription')" name="params">
            <el-table :data="paramTableData" size="small" border>
              <el-table-column prop="param" :label="$t('worker.variable')" width="180" />
              <el-table-column prop="desc" :label="$t('fingerprint.description')" />
              <el-table-column prop="default" :label="$t('worker.defaultValue')" width="120" />
            </el-table>
          </el-collapse-item>
        </el-collapse>
      </div>

      <template #footer>
        <el-button @click="installDialogVisible = false">{{ $t('common.close') }}</el-button>
      </template>
    </AppDrawer>

    <WorkerLogDrawer v-if="canReadLogs" ref="logDrawer" :workers="tableData" @denied="logAccessDenied = true">
      <el-button link type="primary" @click="$router.push('/worker-logs')">
        {{ $t('worker.dockerLogs') }}<ArrowRight :size="14" aria-hidden="true" />
      </el-button>
    </WorkerLogDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import { vFitTable } from '@/directives/fitTable'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, useTableRead } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import PageHeading from '@/components/common/PageHeading.vue'
import WorkerLogDrawer from '@/components/logs/WorkerLogDrawer.vue'
import { useUserStore } from '@/stores/user'
import { ref, onMounted, onUnmounted, reactive, computed, watch } from 'vue'
import { Edit, Download } from '@element-plus/icons-vue'
import { ArrowRight } from 'lucide-vue-next'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import request from '@/api/request'
import { useI18n } from 'vue-i18n'
import { showSaveError } from '@/views/settings/saveFeedback'

const clipboard = useCopyFeedback({ legacy: true })
const { t, locale } = useI18n()
const user = useUserStore()
const logAccessDenied = ref(false)
const canReadLogs = computed(() => !logAccessDenied.value && user.canAccess('/worker-logs', true))
const logDrawer = ref(null)
const tableData = ref([])
const { loading, failed, load } = useTableRead(tableData)
const compactScreen = window.matchMedia('(max-width: 900px)')
const compact = ref(compactScreen.matches)
function updateCompact(event) {
  compact.value = event.matches
}
const autoRefresh = ref(true)
let workerRefreshTimer = null

// Worker安装相关
const installDialogVisible = ref(false)
const installOsTab = ref('linux')
const { ready: installReady, failed: installFailed, loading: installLoading,
  run: readInstall, invalidate: invalidateInstall } = useReadState()
const installError = ref('worker.getInstallCommandFailed')
const installInfo = reactive({})
let installSession = 0

function clearInstallInfo() {
  clipboard.reset()
  ++installSession
  invalidateInstall()
  for (const key of Object.keys(installInfo)) delete installInfo[key]
}

watch(installDialogVisible, visible => {
  if (!visible) clearInstallInfo()
}, { flush: 'sync' })

// 参数说明表格数据
const paramTableData = computed(() => [
  { param: 'CSCAN_SERVER', desc: t('worker.serverAddressRequired'), default: t('common.none') },
  { param: 'CSCAN_KEY', desc: t('worker.installKeyRequired'), default: t('common.none') },
  ...(installInfo.allowPlaintext ? [{ param: 'CSCAN_ALLOW_PLAINTEXT', desc: t('worker.allowPlaintextDesc'), default: '1' }] : []),
  { param: 'CSCAN_NAME', desc: t('worker.workerNameDesc'), default: t('worker.generatedName') },
  { param: 'CSCAN_MONGO_URI', desc: t('worker.mongoUriDesc'), default: t('common.none') },
  { param: 'CSCAN_REDIS_ADDR', desc: t('worker.redisAddrDesc'), default: t('common.none') },
  { param: 'CSCAN_REDIS_PASSWORD', desc: t('worker.redisPasswordDesc'), default: t('common.none') },
  { param: 'CSCAN_CONCURRENCY', desc: t('worker.concurrencyDesc'), default: t('worker.autoDerive') }
])

// Worker 默认拒绝经明文 http 传输安装密钥；API 地址非 TLS 时，每个启动命令都必须显式放行
function plaintextOptIn(shell) {
  if (!installInfo.allowPlaintext) return ''
  return {
    sh: 'CSCAN_ALLOW_PLAINTEXT=1 ',
    powershell: '$env:CSCAN_ALLOW_PLAINTEXT="1"; ',
    cmd: 'set "CSCAN_ALLOW_PLAINTEXT=1" && ',
    docker: ' -e CSCAN_ALLOW_PLAINTEXT=1',
    env: 'CSCAN_ALLOW_PLAINTEXT=1\n',
    compose: 'CSCAN_ALLOW_PLAINTEXT=1 '
  }[shell] || ''
}

// PowerShell 命令计算属性
const psDownloadCmd = computed(() => {
  return `Invoke-WebRequest -Uri "${installInfo.downloadUrl}/static/worker-tune.ps1" -OutFile "worker-tune.ps1"`
})

const psStartCmd = computed(() => {
  return `$env:CSCAN_SERVER="${installInfo.serverAddr}"; `
    + `$env:CSCAN_KEY="${installInfo.installKey}"; `
    + plaintextOptIn('powershell')
    + 'powershell -NoProfile -ExecutionPolicy Bypass -File worker-tune.ps1'
})

const psOneKeyCmd = computed(() => {
  return `${psDownloadCmd.value}; ${psStartCmd.value}`
})

// Linux / macOS 命令计算属性
const linuxDownloadCmd = computed(() => {
  return `curl -O ${installInfo.downloadUrl}/static/worker-tune.sh`
})

const linuxStartCmd = computed(() => {
  return `CSCAN_SERVER=${installInfo.serverAddr} `
    + `CSCAN_KEY=${installInfo.installKey} `
    + plaintextOptIn('sh')
    + 'bash worker-tune.sh'
})

const linuxOneKeyCmd = computed(() => {
  return `${linuxDownloadCmd.value} && ${linuxStartCmd.value}`
})

// Windows (CMD) 命令计算属性
const cmdDownloadCmd = computed(() => {
  return `curl -O ${installInfo.downloadUrl}/static/worker-tune.ps1`
})

const cmdStartCmd = computed(() => {
  return `set "CSCAN_SERVER=${installInfo.serverAddr}" && `
    + `set "CSCAN_KEY=${installInfo.installKey}" && `
    + plaintextOptIn('cmd')
    + 'powershell -NoProfile -ExecutionPolicy Bypass -File worker-tune.ps1'
})

// 分布式部署环境变量文本（复制到剪贴板用）
const distributedEnvText = computed(() => {
  const { mongoUri: mongo, redisAddr } = installInfo
  let text = `CSCAN_SERVER=${installInfo.serverAddr}\n`
    + `CSCAN_KEY=${installInfo.installKey}\n`
    + plaintextOptIn('env')
    + `CSCAN_MONGO_URI=${mongo}\n`
    + `CSCAN_REDIS_ADDR=${redisAddr}`
  if (installInfo.redisPassword) {
    text += `\nCSCAN_REDIS_PASSWORD=${installInfo.redisPassword}`
  }
  return text
})

// Docker Compose 部署命令（与 docker-compose-worker.yaml 对齐）
const dockerComposeCmd = computed(() => {
  const { mongoUri: mongo, redisAddr } = installInfo
  let cmd = `CSCAN_SERVER=${installInfo.serverAddr} `
    + `CSCAN_KEY=${installInfo.installKey} `
    + plaintextOptIn('compose')
    + `CSCAN_MONGO_URI=${mongo} `
    + `CSCAN_REDIS_ADDR=${redisAddr}`
  if (installInfo.redisPassword) {
    cmd += ` CSCAN_REDIS_PASSWORD=${installInfo.redisPassword}`
  }
  cmd += ` \\\n  docker compose -f docker-compose-worker.yaml up -d`
  return cmd
})

// 分布式 docker 部署命令
const dockerRunCmd = computed(() => {
  const server = installInfo.serverAddr
  const key = installInfo.installKey
  const { mongoUri: mongo, redisAddr } = installInfo
  // 重启、日志轮转、内存上限和数据卷与 docker-compose-worker.yaml 保持一致。
  // 固定节点名称，容器重启后仍是同一个节点，未完成的任务可以立即恢复。
  let cmd = `docker run -d --name cscan-worker --network host \
--restart unless-stopped --init --stop-timeout 90 --memory 4g \
--log-opt max-size=50m --log-opt max-file=3 \
-v cscan_worker_logs:/app/log -v cscan_worker_templates:/app/data/template-store \
-e CSCAN_NAME=cscan-$(hostname) \
-e CSCAN_SERVER=${server} -e CSCAN_KEY=${key}${plaintextOptIn('docker')} \
-e CSCAN_MONGO_URI=${mongo} \
-e CSCAN_REDIS_ADDR=${redisAddr}`
  if (installInfo.redisPassword) {
    cmd += ` -e CSCAN_REDIS_PASSWORD=${installInfo.redisPassword}`
  }
  cmd += ` \\\nregistry.cn-hangzhou.aliyuncs.com/txf7/cscan-worker:latest`
  return cmd
})

// 并发数编辑相关
const concurrencyDialogVisible = ref(false)
const concurrencyLoading = ref(false)
const concurrencyForm = reactive({
  name: '',
  concurrency: 5
})

onMounted(() => {
  compactScreen.addEventListener('change', updateCompact)
  loadData()
  startWorkerRefresh()
})

onUnmounted(() => {
  clearInstallInfo()
  compactScreen.removeEventListener('change', updateCompact)
  stopWorkerRefresh()
})

function loadData() {
  return load(() => request.post('/worker/list'))
}

function startWorkerRefresh() {
  if (workerRefreshTimer) return
  // 每10秒自动刷新Worker列表（因为每次查询需要约1.5秒等待Worker响应）
  workerRefreshTimer = setInterval(() => {
    if (autoRefresh.value && !loading.value && !document.hidden && !logDrawer.value?.visible) {
      loadData()
    }
  }, 10000)
}

function stopWorkerRefresh() {
  if (workerRefreshTimer) {
    clearInterval(workerRefreshTimer)
    workerRefreshTimer = null
  }
}

function toggleAutoRefresh(val) {
  if (val) {
    startWorkerRefresh()
  } else {
    stopWorkerRefresh()
  }
}

function validLoad(value) {
  return Number.isFinite(value) && value >= 0 && value <= 100
}

function getLoadColor(value) {
  if (value < 50) return 'var(--el-color-success)'
  if (value < 80) return 'var(--el-color-warning)'
  return 'var(--el-color-danger)'
}

function getHealthStatusType(status) {
  const types = {
    'healthy': 'success',
    'warning': 'warning',
    'overloaded': 'danger',
    'throttled': 'info'
  }
  return types[status] || 'info'
}

function getHealthStatusText(status) {
  const texts = {
    'healthy': t('worker.healthy'),
    'warning': t('worker.warning'),
    'overloaded': t('worker.overloaded'),
    'throttled': t('worker.throttled')
  }
  return texts[status] || status
}

function restartWarning(count) {
  const running = Number.isSafeInteger(count) && count >= 0
    ? t('worker.restartRunningCount', count)
    : t('worker.restartRunningUnknown')
  return t('worker.confirmRestart', { running })
}

const restarting = reactive(new Set())
const isRunning = name => tableData.value.some(row => row.name === name && row.status === 'running')

// A list refresh can revoke an action while the confirmation is still open.
watch(() => isRunning(concurrencyForm.name), available => {
  if (!available) concurrencyDialogVisible.value = false
})

async function restartWorker(workerName) {
  if (restarting.has(workerName) || !isRunning(workerName)) return
  restarting.add(workerName)
  try {
    const res = await request.post('/worker/restart', { name: workerName }, { silentError: true })
    if (res.code === 0) {
      feedback.success(t('worker.restartCommandSent'))
      // 延迟刷新，等待Worker重启
      setTimeout(() => loadData(), 3000)
    } else {
      showSaveError(t, res, { fallback: 'worker.restartFailed' })
    }
  } catch (e) {
    showSaveError(t, e, { fallback: 'worker.restartFailed' })
  } finally {
    restarting.delete(workerName)
  }
}

function openConcurrencyDialog(row) {
  if (!isRunning(row.name)) return
  concurrencyForm.name = row.name
  concurrencyForm.concurrency = row.concurrency || 5
  concurrencyDialogVisible.value = true
}

async function submitConcurrency() {
  if (!concurrencyDialogVisible.value || concurrencyLoading.value || !isRunning(concurrencyForm.name)) return
  if (concurrencyForm.concurrency < 1 || concurrencyForm.concurrency > 100) {
    feedback.warning(t('worker.concurrencyMustBe'))
    return
  }

  concurrencyLoading.value = true
  try {
    const res = await request.post('/worker/concurrency', {
      name: concurrencyForm.name,
      concurrency: concurrencyForm.concurrency
    }, { silentError: true })
    if (res.code === 0) {
      feedback.success(t('worker.concurrencyCommandSent'))
      concurrencyDialogVisible.value = false
      // 延迟刷新，等待Worker更新状态
      setTimeout(() => loadData(), 500)
    } else {
      showSaveError(t, res, { fallback: 'worker.setFailed' })
    }
  } catch (e) {
    showSaveError(t, e, { fallback: 'worker.setFailed' })
  } finally {
    concurrencyLoading.value = false
  }
}

// Worker安装相关方法
async function openInstallDialog() {
  installDialogVisible.value = true
  await loadInstallCommand()
}

const nonBlank = value => typeof value === 'string' && value.trim().length > 0

async function loadInstallCommand(rotate = false) {
  if (!installDialogVisible.value) return
  clearInstallInfo()
  const session = installSession
  installError.value = rotate ? 'worker.refreshFailed' : 'worker.getInstallCommandFailed'
  let expectedKey
  const ready = await readInstall(async () => {
    if (rotate) {
      const saved = await request.post('/worker/install/refresh', {}, { silentError: true })
      if (session !== installSession || saved?.code !== 0 || !nonBlank(saved.installKey)) return null
      expectedKey = saved.installKey
    }
    return request.post('/worker/install/command', { serverAddr: window.location.hostname }, { silentError: true })
  }, res => {
    const { serverAddr, installKey, mongoUri, redisAddr, redisPassword = '' } = res
    if (![serverAddr, installKey, mongoUri, redisAddr].every(nonBlank) || typeof redisPassword !== 'string' ||
      (rotate && expectedKey !== installKey)) throw new Error('Invalid worker configuration')
    // 旧版 API 不返回该字段；此处地址固定为 http，按明文处理
    const allowPlaintext = res.allowPlaintext ?? true
    const apiUrl = `http://${serverAddr}`
    Object.assign(installInfo, { installKey, serverAddr: apiUrl, downloadUrl: apiUrl, mongoUri, redisAddr, redisPassword, allowPlaintext })
  })
  if (ready && rotate && session === installSession) feedback.success(t('worker.installKeyRefreshed'))
}

async function refreshInstallKey() {
  if (!installReady.value) return
  const session = installSession
  const workerCount = tableData.value.length
  try {
    await ElMessageBox.confirm(
      t('worker.refreshKeyConfirmMsg', { count: workerCount }),
      t('worker.refreshKeyConfirmTitle'),
      { type: 'warning', confirmButtonText: t('common.confirm'), cancelButtonText: t('common.cancel') }
    )
  } catch (e) {
    return
  }
  if (session === installSession) await loadInstallCommand(true)
}

function copyToClipboard(text, id) {
  if (!installDialogVisible.value || !installReady.value) return
  if (!text) return feedback.warning(t('worker.contentEmpty'))
  return clipboard.copy(text, id)
}

usePageRefresh(loadData)
</script>

<style lang="scss" scoped>
.worker-page {
  .worker-summary {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 8px;
    font-size: 13px;
    overflow-wrap: anywhere;

    small { flex-basis: 100%; color: var(--ui-muted); }
  }

  .worker-table {
    margin-bottom: var(--ui-gap);
  }

  .table-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 10px;
    margin-bottom: var(--ui-gap);
  }


  .table-toolbar :deep(.el-switch__label) {
    font-weight: 400;
    color: var(--ui-muted);
  }

  .worker-name { overflow-wrap: anywhere; }

  .editable-name {
    font: inherit;
    color: inherit;
    background: none;
    border: 0;
    padding: 0;
    max-width: 100%;
    overflow-wrap: anywhere;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    
    &:hover, &:focus-visible {
      color: var(--el-color-primary);
      
      .edit-icon {
        opacity: 1;
      }
    }
    
    .edit-icon {
      opacity: .8;
      font-size: 14px;
      transition: opacity 0.2s;
    }
  }

  .concurrency-cell {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px;
  }

  .hint-text {
    margin-left: 10px;
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }

  .loading-hint {
    margin-left: auto;
    color: var(--el-text-color-secondary);
    font-size: 13px;
  }
}

// Worker安装对话框样式
.install-dialog {
  overflow-wrap: anywhere;

  .command-section .el-row {
    gap: 12px;

    .el-col-12 {
      flex: 1 1 296px;
      max-width: 100%;
    }
  }

  .key-display {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
    
    code {
      background: var(--el-fill-color-light);
      padding: 8px 12px;
      border-radius: 4px;
      font-family: 'Consolas', 'Monaco', monospace;
      font-size: 14px;
      color: var(--el-color-warning);
      font-weight: bold;
    }
  }

  // 服务地址样式
  .server-addr-code {
    background: var(--el-fill-color-light);
    color: var(--el-text-color-regular);
    padding: 8px 12px;
    border-radius: 4px;
    font-family: 'Consolas', 'Monaco', monospace;
  }

  .command-section {
    .command-title {
      margin: 0 0 8px 0;
      font-size: 13px;
      color: var(--el-text-color-secondary);
    }

    .command-box {
      display: flex;
      align-items: flex-start;
      gap: 10px;
      background: var(--code-bg);
      padding: 12px;
      border-radius: 4px;
      
      code {
        flex: 1;
        font-family: 'Consolas', 'Monaco', monospace;
        font-size: 12px;
        color: var(--el-text-color-primary);
        word-break: break-all;
        white-space: pre-wrap;
        line-height: 1.6;
      }
      
      .el-button {
        flex-shrink: 0;
      }

      &.small {
        padding: 8px 10px;
        
        code {
          font-size: 11px;
        }
      }
    }
  }
}

</style>
