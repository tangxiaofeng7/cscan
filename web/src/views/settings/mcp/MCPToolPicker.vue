<template>
  <div class="picker-toolbar">
    <el-input v-if="searchable" v-model="search" class="picker-search" clearable :disabled="disabled" :prefix-icon="Search" :placeholder="t('toolSearch')"
      :aria-label="t('toolSearch')" @keydown.enter.prevent />
    <div class="picker-actions">
      <el-checkbox class="select-all" :model-value="matches.all" :indeterminate="matches.some"
        :disabled="disabled || !matches.tools.length" @change="toggle(matches.tools, $event)">
        {{ t(query ? 'selectMatches' : 'selectAll') }}
      </el-checkbox>
      <el-button text size="small" :disabled="disabled || !matches.selected" @click="toggle(matches.tools, false)">
        {{ t(query ? 'clearMatches' : 'clearAll') }}
      </el-button>
      <small role="status">{{ t('toolCount', { selected: modelValue.length, total: allowed.length }) }}</small>
    </div>
  </div>
  <p v-if="!visible.length" role="status">{{ t('noMatches') }}</p>
  <div class="tool-groups">
    <div v-for="group in visible" :key="group.id" class="tool-group">
      <div class="group-heading">
        <el-checkbox v-if="group.tools.length > 1" :model-value="group.batch.all" :indeterminate="group.batch.some"
          :disabled="disabled || !group.batch.tools.length" @change="toggle(group.batch.tools, $event)">
          {{ label(group.id) }}
        </el-checkbox>
        <h4 v-else>{{ label(group.id) }}</h4>
        <small>{{ t('selectedInGroup', { selected: group.batch.selected, total: group.tools.length }) }}</small>
      </div>
      <p v-if="group.id === 'surface'" class="warning">{{ t('surfaceNotice') }}</p>
      <p v-if="group.platform" class="warning">{{ t('platformNotice') }}</p>
      <p v-if="group.personal" class="warning personal">{{ t(group.id + 'Notice') }}</p>
      <el-checkbox-group class="tool-picker" :aria-label="label(group.id)" :model-value="modelValue"
        :disabled="disabled" @update:model-value="change">
        <el-checkbox v-for="tool in group.tools" :key="tool" :value="tool" :disabled="disabled || !available(tool)">
          <span>{{ label(tool) }}</span><code>{{ tool }}</code>
        </el-checkbox>
      </el-checkbox-group>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'
import messages from './messages'
import { filterGroups } from './catalog'
import { selection } from './provider'

const props = defineProps({
  groups: { type: Array, required: true },
  modelValue: { type: Array, required: true },
  allowed: { type: Array, required: true },
  disabled: Boolean
})
const emit = defineEmits(['update:modelValue'])
const { t, te } = useI18n({ useScope: 'local', messages })
const search = ref('')
const searchable = computed(() => props.allowed.length > 9)
const query = computed(() => searchable.value ? search.value.trim() : '')
const label = key => te(key) ? t(key) : key
const visible = computed(() => filterGroups(props.groups, query.value, label)
  .map(group => ({ ...group, batch: batchState(group.tools) })))
const matches = computed(() => batchState(visible.value.flatMap(group => group.tools)))

function batchState(names) {
  // A batch may satisfy a dependency itself, but must not add a hidden prerequisite.
  const allowed = names.filter(name => props.allowed.includes(name))
  const tools = props.modelValue.includes('list_assets') ? allowed : selection(allowed)
  const selected = tools.filter(name => props.modelValue.includes(name)).length
  return { tools, selected, all: selected > 0 && selected === tools.length, some: selected > 0 && selected < tools.length }
}
function toggle(tools, checked) {
  if (!tools.length) return
  change(checked ? [...props.modelValue, ...tools] : props.modelValue.filter(name => !tools.includes(name)))
}
function available(tool) {
  return props.allowed.includes(tool) && (tool !== 'get_asset_detail' || props.modelValue.includes('list_assets'))
}
function change(values) {
  if (!props.disabled) emit('update:modelValue', selection(props.allowed.filter(name => values.includes(name))))
}
</script>

<style scoped>
.picker-toolbar { background: var(--el-bg-color); padding: 6px 0; position: sticky; top: 0; z-index: 2; }
.picker-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 2px 8px; color: var(--el-text-color-regular); }
.picker-actions small { margin-inline-start: auto; }
.tool-groups { display: grid; gap: 12px; width: 100%; }
.tool-group { min-width: 0; }
.group-heading { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 4px 10px; background: var(--el-fill-color-light); color: var(--el-text-color-regular); min-height: 32px; padding: 0 8px; border-radius: 6px; }
h4, .group-heading :deep(.el-checkbox__label) { margin: 0; font-size: 13px; font-weight: 600; line-height: 1.5; }
small, .warning { font-size: 12px; line-height: 1.6; }
.warning { margin: 6px 0 0; border-left: 3px solid var(--el-color-warning); padding: 6px 10px; color: var(--el-text-color-regular); }
.personal { border-color: var(--el-color-primary); }
.el-checkbox { margin: 0; }
.tool-picker .el-checkbox { display: flex; border-bottom: 1px solid var(--el-border-color-lighter); height: auto; padding: 10px 8px; }
.tool-picker .el-checkbox:last-child { border: none; }
.tool-picker :deep(.el-checkbox__label) { flex: 1; min-width: 0; display: flex; align-items: baseline; flex-wrap: wrap; gap: 5px 10px; justify-content: space-between; white-space: normal; font-size: 13px; }
code { font-size: 12px; overflow-wrap: anywhere; }
</style>
