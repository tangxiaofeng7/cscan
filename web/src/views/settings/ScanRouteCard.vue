<template>
  <el-card shadow="never">
    <div class="scan-route">
      <div>
        <h2>{{ text('scanRoute') }}</h2>
        <p>{{ enabled ? text('scanPolicyOn') : text('scanPolicyOff') }}</p>
      </div>
      <div class="controls">
        <el-select :model-value="enabled ? 'pool' : 'direct'" :disabled="disabled" :aria-label="text('scanRoute')"
          @change="$emit('switch', $event)">
          <el-option value="direct" :label="text('direct')" />
          <el-option value="pool" :label="text('pool')" />
        </el-select>
        <el-select class="scan-nodes" :model-value="nodeIds" multiple collapse-tags collapse-tags-tooltip
          :disabled="disabled" :placeholder="text('scanPick')" :aria-label="text('scanPick')"
          @change="$emit('pick', $event)">
          <el-option v-for="node in nodes" :key="node.id" :value="node.id" :label="node.name"
            :disabled="!selectableIds.has(node.id)" />
        </el-select>
        <!-- 先确认再更新勾选状态，取消或保存失败时维持原值。 -->
        <el-checkbox class="scan-all" :model-value="allSelected" :indeterminate="selectedCount > 0 && !allSelected"
          :disabled="disabled || !matchingIds.size" @click.capture.prevent="toggleMatches">
          {{ text('scanSelectAll', { selected: selectedCount, count: matchingIds.size }) }}
        </el-checkbox>
        <div class="scan-phases">
          <el-checkbox :model-value="allPhases" :indeterminate="phases.length > 0 && !allPhases" :disabled="disabled"
            :aria-label="text('scanPhases')" @change="$emit('phases', allPhases ? [] : SCAN_PHASES)">
            {{ text('scanPhases') }}
          </el-checkbox>
          <el-checkbox-group :model-value="phases" :disabled="disabled" :aria-label="text('scanPhases')"
            @change="$emit('phases', $event)">
            <el-checkbox v-for="key in SCAN_PHASES" :key="key" :value="key">{{ text('phase_' + key) }}</el-checkbox>
          </el-checkbox-group>
        </div>
      </div>
    </div>
  </el-card>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import messages from './proxyMessages'
import { SCAN_PHASES } from './scanPhases'

const props = defineProps({
  nodes: { type: Array, required: true },
  filteredNodes: { type: Array, required: true },
  selectableIds: { type: Set, required: true },
  enabled: { type: Boolean, default: false },
  nodeIds: { type: Array, required: true },
  phases: { type: Array, required: true },
  disabled: { type: Boolean, default: false }
})
const emit = defineEmits(['switch', 'pick', 'phases'])
const { t: text } = useI18n({ useScope: 'local', messages })

const allPhases = computed(() => props.phases.length === SCAN_PHASES.length)

const matchingIds = computed(() => new Set(props.filteredNodes
  .filter(node => props.selectableIds.has(node.id)).map(node => node.id)))
const selectedCount = computed(() => props.nodeIds.filter(id => matchingIds.value.has(id)).length)
const allSelected = computed(() => matchingIds.value.size > 0 && selectedCount.value === matchingIds.value.size)

function toggleMatches() {
  if (props.disabled || !matchingIds.value.size) return
  const ids = new Set(props.nodeIds)
  for (const id of matchingIds.value) {
    if (allSelected.value) ids.delete(id)
    else ids.add(id)
  }
  emit('pick', [...ids])
}
</script>

<style scoped>
.scan-route { display: grid; gap: var(--ui-gap); align-items: center; grid-template-columns: minmax(0, 1fr) minmax(220px, 32%); }
h2 { margin: 0; font-size: 15px; font-weight: 600; }
p { margin: 5px 0 0; font-size: 13px; color: var(--ui-muted); line-height: 1.6; overflow-wrap: anywhere; }
.controls { display: grid; gap: var(--ui-gap); min-width: 0; }
.scan-all { height: auto; white-space: normal; line-height: 1.5; }
.scan-phases { display: grid; gap: 6px; }
.scan-phases :deep(.el-checkbox-group) { display: flex; flex-wrap: wrap; gap: 2px 16px; }
@media (max-width: 760px) { .scan-route { grid-template-columns: 1fr; } }
</style>
