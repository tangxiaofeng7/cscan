<template>
  <div class="scan-workflow">
    <div class="workflow-title">
      <el-icon><Operation /></el-icon>
      <span>{{ $t('task.scanWorkflow') }}</span>
    </div>
    <div class="workflow-container">
      <!-- 工作流节点 -->
      <div class="workflow-nodes">
        <template v-for="(phase, index) in enabledPhases" :key="phase.key">
          <!-- 节点 -->
          <div 
            class="workflow-node" 
            :class="'is-' + phase.status"
          >
            <div v-if="phase.status !== 'unknown'" class="node-icon">
              <el-icon v-if="phase.status === 'success'"><CircleCheck /></el-icon>
              <el-icon v-else-if="phase.status === 'running'" class="is-loading"><Loading /></el-icon>
              <el-icon v-else-if="phase.status === 'failed'"><CircleClose /></el-icon>
              <el-icon v-else-if="phase.status === 'skipped'"><Remove /></el-icon>
              <el-icon v-else><Clock /></el-icon>
            </div>
            <div class="node-content">
              <span class="node-name">{{ t('task.' + phaseLabels[phase.key]) }}</span>
              <span class="node-duration">{{ copy[phase.status] }}</span>
            </div>
          </div>
          <!-- 连接线 -->
          <div v-if="index < enabledPhases.length - 1" class="workflow-connector">
            <div class="connector-line" :class="{ active: phase.status === 'success' }"></div>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { CircleCheck, Loading, CircleClose, Remove, Clock, Operation } from '@element-plus/icons-vue'
import { phaseLabels, phaseRows, taskPresentation } from '@/utils/taskPresentation'

const { t, locale } = useI18n()
const props = defineProps({
  config: Object,
  currentPhase: String,
  status: String,
  summary: Object
})
const copy = computed(() => taskPresentation(locale.value))
const enabledPhases = computed(() => phaseRows(props.config, props.status, props.currentPhase, props.summary))
</script>

<style scoped>
.scan-workflow {
  margin-bottom: 20px;
}

.workflow-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 500;
  color: var(--el-text-color-primary);
  margin-bottom: 16px;
}

.workflow-container {
  background: var(--el-bg-color-page);
  border-radius: 8px;
  padding: 20px;
  overflow-x: auto;
}

.workflow-nodes {
  display: flex;
  align-items: center;
  justify-content: center;
  min-width: fit-content;
  gap: 0;
}

.workflow-node {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 16px;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
  min-width: 100px;
}

.workflow-node.is-success {
  border-color: var(--el-color-success);
  background: var(--el-fill-color-light);
}

html.dark .workflow-node.is-success {
  background: rgba(103, 194, 58, 0.15);
}

.workflow-node.is-success .node-icon {
  color: var(--el-color-success);
}

.workflow-node.is-running {
  border-color: var(--el-color-primary);
  background: var(--el-fill-color-light);
}

html.dark .workflow-node.is-running {
  background: rgba(64, 158, 255, 0.15);
}

.workflow-node.is-running .node-icon {
  color: var(--el-color-primary);
}

.workflow-node.is-failed {
  border-color: var(--el-color-danger);
  background: var(--el-fill-color-light);
}

html.dark .workflow-node.is-failed {
  background: rgba(245, 108, 108, 0.15);
}

.workflow-node.is-failed .node-icon {
  color: var(--el-color-danger);
}

.workflow-node.is-pending {
  opacity: 0.6;
}

.workflow-node.is-pending .node-icon {
  color: var(--el-text-color-secondary);
}

.node-icon {
  font-size: 18px;
  display: flex;
  align-items: center;
}

.node-icon .is-loading {
  animation: rotating 1.5s linear infinite;
}

@keyframes rotating {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

.node-content {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.node-name {
  font-size: 13px;
  font-weight: 500;
  color: var(--el-text-color-primary);
  white-space: nowrap;
}

.node-duration {
  font-size: 11px;
  color: var(--el-text-color-secondary);
}

.workflow-connector {
  width: 40px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.connector-line {
  width: 100%;
  height: 2px;
  background: var(--el-border-color);
  position: relative;
}

.connector-line.active {
  background: var(--el-color-success);
}

.connector-line::after {
  content: '';
  position: absolute;
  right: -4px;
  top: 50%;
  transform: translateY(-50%);
  border: 4px solid transparent;
  border-left-color: var(--el-border-color);
}

.connector-line.active::after {
  border-left-color: var(--el-color-success);
}
</style>
