<template>
  <div class="attack-surface-inventory">
    <div class="current-section">{{ label('currentSection') }} · {{ $t('asset.attackSurface.tabs.' + currentTab) }}</div>
    <el-tabs ref="tabs" v-model="currentTab" class="inventory-tabs" @tab-click="handleTabClick">
      <!-- Each tab needs a panel for aria-controls. Only mount the selected list. -->
      <el-tab-pane :label="$t('asset.attackSurface.tabs.service')" name="service">
        <GlobalAssetView
          v-if="currentTab === 'service'"
          ref="activeView"
          :key="contentKey"
          :target-id="targetId"
          :metric-filters="metricFilters"
        />
      </el-tab-pane>

      <el-tab-pane :label="$t('asset.attackSurface.tabs.dir')" name="dir">
        <DirScanView
          v-if="currentTab === 'dir'"
          ref="activeView"
          @data-changed="emit('data-changed')"
          :key="contentKey"
          :extra-params="baseExtraParams"
          :sync-url="false"
        />
      </el-tab-pane>

      <el-tab-pane :label="$t('asset.attackSurface.tabs.js')" name="js">
        <JSFinderView
          v-if="currentTab === 'js'"
          ref="activeView"
          @data-changed="emit('data-changed')"
          :key="contentKey"
          :extra-params="baseExtraParams"
          :sync-url="false"
        />
      </el-tab-pane>

      <el-tab-pane :label="$t('asset.attackSurface.tabs.sensitive')" name="sensitive">
        <JSFinderView
          v-if="currentTab === 'sensitive'"
          ref="activeView"
          :key="contentKey"
          :extra-params="sensitiveExtraParams"
          :sync-url="false"
          mode="sensitive"
        />
      </el-tab-pane>

      <el-tab-pane :label="$t('asset.attackSurface.tabs.vuln')" name="vuln">
        <VulView
          v-if="currentTab === 'vuln'"
          ref="activeView"
          :initial-status="initialStatus"
          :applied-filters="riskFilters"
          @filters-applied="emit('filters-applied', $event)"
          @status-change="(status, panel) => emit('status-change', status, panel)"
          @data-changed="emit('data-changed')"
          :key="contentKey"
          :extra-params="baseExtraParams"
          :sync-url="false"
        />
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup>
import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useInventoryText } from '@/i18n/review-inventory'
import GlobalAssetView from './GlobalAssetView.vue'
import DirScanView from './DirScanView.vue'
import JSFinderView from './JSFinderView.vue'
import VulView from './VulView.vue'

const props = defineProps({
  modelValue: { type: String, required: true },
  targetId: { type: String, default: '' },
  initialStatus: { type: String, default: '' },
  riskFilters: Object,
  metricFilters: { type: Object, default: () => ({}) },
  resetKey: { type: Number, default: 0 },
})

const emit = defineEmits(['update:modelValue', 'manual-tab-change', 'status-change', 'filters-applied', 'data-changed'])
const activeView = ref()
defineExpose({ refresh: () => activeView.value?.refresh() })

const currentTab = computed({
  get: () => props.modelValue,
  set: value => emit('update:modelValue', value),
})

const baseExtraParams = computed(() => ({
  targetId: props.targetId || undefined,
  ...(props.metricFilters || {}),
}))

const sensitiveExtraParams = computed(() => ({
  ...baseExtraParams.value,
  sensitiveOnly: true,
}))

const filterSignature = computed(() => JSON.stringify(props.metricFilters || {}))
const contentKey = computed(() => `${props.targetId}:${props.modelValue}:${props.resetKey}:${filterSignature.value}`)

// A deep link can select the last tab before the navigation bar measures its arrows.
const tabs = ref(null)
const { locale } = useI18n()
const label = useInventoryText()
let observer, frame
function revealActiveTab() {
  cancelAnimationFrame(frame)
  frame = requestAnimationFrame(() => tabs.value?.tabNavRef?.scrollToActiveTab())
}
onMounted(() => {
  const viewport = tabs.value?.$el?.querySelector?.('.el-tabs__nav-scroll')
  if (viewport && typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(revealActiveTab)
    observer.observe(viewport)
    if (viewport.firstElementChild) observer.observe(viewport.firstElementChild)
  }
  revealActiveTab()
})
watch([currentTab, locale], revealActiveTab, { flush: 'post' })
onBeforeUnmount(() => {
  observer?.disconnect()
  cancelAnimationFrame(frame)
})

function handleTabClick(pane) {
  emit('manual-tab-change', String(pane.paneName || 'service'))
}
</script>

<style scoped lang="scss">
.attack-surface-inventory {
  min-width: 0;
  padding: 0 var(--ui-gap) var(--ui-gap);
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
}

.current-section {
  display: none;
  @media (max-width: 640px) {
    display: block;
    margin-top: 10px;
    font-size: 13px;
    color: var(--ui-muted);
  }
}

.inventory-tabs {
  :deep(> .el-tabs__header) {
    margin-bottom: var(--ui-gap);
  }

  // The tab library measures transformed coordinates during locale changes.
  // Avoid measuring a previous, wider nav while it is still moving.
  @media (max-width: 640px) {
    :deep(> .el-tabs__header .el-tabs__nav) {
      transition: none;
    }
  }

  :deep(.el-tabs__item) {
    height: 50px;
    font-weight: 500;
  }

  :deep(.pro-table-wrapper.el-card) {
    border: 0;
    box-shadow: none !important;
    border-radius: 0 !important;
    transform: none !important;
  }

  :deep(.pro-table-wrapper > .el-card__body) {
    padding: 0;
  }

  :deep(.pro-table-batch-toolbar .stat-tag) {
    margin-left: 0 !important;
  }
}
</style>
