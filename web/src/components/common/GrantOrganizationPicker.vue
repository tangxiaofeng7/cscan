<template>
  <section class="org-picker" :aria-label="t('grants.organizations')">
    <div class="org-head">
      <strong>{{ t('grants.organizations') }}</strong>
      <span role="status">{{ t('grants.selected', { count: selected.length, limit }) }}</span>
    </div>
    <el-skeleton v-if="loading" :rows="3" animated />
    <el-alert v-else-if="failure" :title="t(failure)" type="error" :closable="false">
      <el-button v-if="failure !== 'error.forbidden'" link type="primary" @click="load">{{ t('readState.retry') }}</el-button>
    </el-alert>
    <template v-else>
      <div class="org-filter">
        <el-input v-model="search" :disabled="disabled" clearable :prefix-icon="Search"
          :placeholder="t('grants.find')" :aria-label="t('grants.find')" @keydown.enter.prevent />
        <el-button link type="primary" :disabled="disabled || !canSelect" @click="selectResults">{{ t('grants.selectResults') }}</el-button>
        <el-button link :disabled="disabled || !selected.length" @click="selected = []">{{ t('grants.clear') }}</el-button>
      </div>
      <div v-if="selected.length" class="org-tags">
        <el-tag v-for="id in selected" :key="id" :closable="!disabled" :type="byId.has(id) ? 'primary' : 'danger'" :title="id"
          @close="selected = selected.filter(value => value !== id)">
          {{ byId.get(id)?.name || t('grants.unavailable', { id }) }}
        </el-tag>
      </div>
      <el-checkbox-group v-if="visible.length" v-model="selected" class="org-grid" :disabled="disabled" :max="limit" :aria-label="t('grants.organizations')">
        <el-checkbox v-for="org in visible" :key="org.id" :value="org.id" :title="org.id">
          <bdi>{{ org.name }}</bdi>
          <code v-if="duplicated.has(org.name)">{{ org.id }}</code>
        </el-checkbox>
      </el-checkbox-group>
      <p v-else class="org-empty">{{ t(available.length ? 'grants.noMatch' : 'grants.empty') }}</p>
      <p v-if="missing" class="org-warning">{{ t('grants.removeMissing') }}</p>
      <p v-else-if="visible.length && combined.length > limit" class="org-warning">{{ t('grants.narrow', { limit }) }}</p>
    </template>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from '@element-plus/icons-vue'
import { loadGrantOrganizations } from '@/composables/grantOrganizations'

const props = defineProps({ limit: { type: Number, default: 100 }, disabled: Boolean, options: Array })
const emit = defineEmits(['valid'])
const selected = defineModel({ type: Array, required: true })
const { t } = useI18n()
const search = ref('')
const loading = ref(!props.options)
const failure = ref('')
const all = ref([])
const available = computed(() => props.options ?? all.value)
const byId = computed(() => new Map(available.value.map(row => [row.id, row])))
const duplicated = computed(() => {
  const seen = new Set()
  const names = new Set()
  for (const row of available.value) {
    if (seen.has(row.name)) names.add(row.name)
    seen.add(row.name)
  }
  return names
})
const visible = computed(() => {
  const term = search.value.trim().toLowerCase()
  return available.value.filter(row => row.name.toLowerCase().includes(term) || row.id.toLowerCase().includes(term))
})
const combined = computed(() => [...new Set([...selected.value, ...visible.value.map(row => row.id)])])
const canSelect = computed(() => combined.value.length > selected.value.length && combined.value.length <= props.limit)
const missing = computed(() => selected.value.some(id => !byId.value.has(id)))
const valid = computed(() => !loading.value && !failure.value && !missing.value &&
  selected.value.length > 0 && selected.value.length <= props.limit && new Set(selected.value).size === selected.value.length)
watch(valid, value => emit('valid', value), { immediate: true, flush: 'sync' })

let disposed = false
onBeforeUnmount(() => { disposed = true })
onMounted(() => { if (!props.options) load() })
async function load() {
  loading.value = true
  failure.value = ''
  try {
    const rows = await loadGrantOrganizations(() => !disposed)
    if (!disposed) all.value = rows
  } catch (err) {
    if (!disposed) failure.value = Number(err?.response?.status ?? err?.code) === 403 ? 'error.forbidden' : 'grants.unavailableList'
  } finally {
    if (!disposed) loading.value = false
  }
}
function selectResults() {
  if (canSelect.value && !props.disabled) selected.value = combined.value
}
</script>

<style scoped>
.org-picker { min-width: 0; width: 100%; font-size: 13px; color: var(--ui-text); line-height: 1.5; }
.org-head, .org-filter, .org-tags { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 10px; }
.org-head { justify-content: space-between; }
.org-head span, .org-empty { color: var(--ui-muted); }
.org-filter .el-input { flex: 1 1 170px; min-width: 0; }
.org-filter .el-button { margin: 0; }
.org-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr)); padding: 5px 12px; gap: 1px 15px; border: 1px solid var(--ui-border); border-radius: var(--ui-radius); max-height: 245px; overflow: auto; }
.org-grid .el-checkbox { margin: 0; min-height: 38px; height: auto; min-width: 0; white-space: normal; }
.org-grid :deep(.el-checkbox__label) { overflow-wrap: anywhere; line-height: 1.5; font-size: 13px; }
.org-grid code { display: block; font-size: 11px; color: var(--ui-muted); }
.org-tags { max-height: 96px; overflow-y: auto; }
.org-tags .el-tag { max-width: 100%; }
.org-tags :deep(.el-tag__content) { overflow: hidden; text-overflow: ellipsis; }
.org-empty { margin: 8px 0; text-align: center; padding: 20px; background: var(--el-fill-color-lighter); }
.org-warning { color: var(--el-color-warning-dark-2); margin: 6px 0 0; }
</style>
