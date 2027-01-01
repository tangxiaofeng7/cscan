<template>
  <div class="scope-matrix">
    <el-input v-model="keyword" clearable :prefix-icon="Search" :placeholder="t('apiTokens.filterGroups')"
      :aria-label="t('apiTokens.filterGroups')" @keydown.enter.prevent />
    <div v-if="!readOnly" class="scope-matrix-toolbar">
      <el-checkbox :model-value="allSelected" :indeterminate="partSelected" :disabled="!visibleScopes.length"
        @change="toggle(visibleScopes, $event)">
        {{ t(query ? 'apiTokens.selectVisible' : 'user.tokenScopeSelectAll') }}
      </el-checkbox>
      <el-button text size="small" :disabled="!selection.length" @click="selection = []">
        {{ t('user.tokenScopeSelectNone') }}
      </el-button>
      <span class="scope-summary" aria-live="polite">
        <span v-if="hasCatalog">{{ t('apiTokens.coverage', { count: grantedCount }) }}</span>
        {{ selection.length }} / {{ total }}
      </span>
    </div>
    <p v-if="hasCatalog">{{ t('apiTokens.routeHint') }}</p>
    <div v-if="!visibleGroups.length" class="no-matches" role="status">{{ t('apiTokens.noGroups') }}</div>
    <div v-for="group in visibleGroups" :key="group.value" class="scope-row" :class="{ compact: group.orgBound && group.actions.length === 1 }">
      <div class="scope-row-label">
        <strong v-if="readOnly && group.actions.length === 1">{{ permissionLabel(group, group.actions[0]) }}</strong>
        <strong v-else-if="readOnly || (!group.orgBound && group.actions.length < 2)">{{ scopeText(group, 'label') }}</strong>
        <el-checkbox v-else-if="group.actions.length > 1" :model-value="all(groupScopes(group))" :indeterminate="some(groupScopes(group))"
          @change="toggle(groupScopes(group), $event)">{{ scopeText(group, 'label') }}</el-checkbox>
        <span class="scope-row-desc">{{ scopeText(group, 'description') }}</span>
      </div>
      <el-checkbox-group v-if="!readOnly" v-model="selection" class="scope-row-actions" :aria-label="scopeText(group, 'label')">
        <el-checkbox v-for="action in group.actions" :key="action" :value="group.value + ':' + action">
          {{ permissionLabel(group, action) }}
        </el-checkbox>
      </el-checkbox-group>
      <details v-if="group.routes?.length" :open="group.pathMatch">
        <summary>{{ t('apiTokens.routes', { count: group.routes.length }) }}</summary>
        <div v-for="route in group.routes" :key="route.method + route.path" class="scope-route">
          <code>{{ route.method }} {{ route.path }}</code>
          <span>{{ route.actions.map(action => permissionLabel(group, action)).join(' + ') }}</span>
        </div>
      </details>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from '@element-plus/icons-vue'
import { groupScopes, routeGranted, useScopeLabels } from './tokenAccess'

const props = defineProps({ groups: { type: Array, required: true }, readOnly: Boolean })
const selection = defineModel({ type: Array, default: () => [] })
const { t } = useI18n()
const { permissionLabel, scopeText } = useScopeLabels()
const keyword = ref('')
const query = computed(() => keyword.value.trim().toLowerCase())
const hasCatalog = computed(() => props.groups.some(group => group.routes?.length))
const grantedCount = computed(() => props.groups.reduce((count, group) =>
  count + (group.routes?.filter(route => routeGranted(group, route, selection.value)).length || 0), 0))
const visibleGroups = computed(() => {
  // Some legacy groups contain only a name. They have no selectable permissions.
  const groups = props.groups.map(group => group.actions ? group : { ...group, actions: [] })
  if (!query.value) return groups
  const matches = text => text.toLowerCase().includes(query.value)
  return groups.flatMap(group => {
    if ([group.value, scopeText(group, 'label')].some(matches)) return [group]
    const matching = group.actions.filter(action => matches(permissionLabel(group, action)))
    if (matching.length) {
      // A matching permission may share routes with another permission.
      // Keep the other requirement visible without selecting it implicitly.
      const routes = group.routes?.filter(route => route.actions.some(action => matching.includes(action)))
      return [{ ...group, actions: matching, routes, pathMatch: true }]
    }
    if (matches(scopeText(group, 'description'))) return [group]
    const routes = group.routes?.filter(route => matches(route.method + ' ' + route.path))
    if (!routes?.length) return []
    // A path search must not select unrelated writes when selecting matches.
    const actions = group.actions.filter(action => routes.some(route => route.actions.includes(action)))
    return [{ ...group, routes, actions, pathMatch: true }]
  })
})
const visibleScopes = computed(() => visibleGroups.value.flatMap(groupScopes))
const total = computed(() => props.groups.flatMap(groupScopes).length)
const all = scopes => scopes.length > 0 && scopes.every(scope => selection.value.includes(scope))
const some = scopes => !all(scopes) && scopes.some(scope => selection.value.includes(scope))
const allSelected = computed(() => all(visibleScopes.value))
const partSelected = computed(() => some(visibleScopes.value))

function toggle(scopes, checked) {
  selection.value = checked ? [...new Set([...selection.value, ...scopes])] :
    selection.value.filter(scope => !scopes.includes(scope))
}
</script>

<style scoped>
.scope-matrix { width: 100%; font-size: 13px; line-height: 1.6; }
.scope-matrix-toolbar { display: flex; gap: 8px 12px; align-items: center; flex-wrap: wrap; margin-top: 8px; }
.scope-row-actions { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 235px), 1fr)); gap: 4px 12px; }
.scope-summary { margin-inline-start: auto; display: flex; gap: 12px; font-variant-numeric: tabular-nums; color: var(--ui-muted); }
.scope-row { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; padding: 12px 0; border-top: 1px solid var(--ui-border); }
.scope-row-label { display: grid; gap: 2px; overflow-wrap: anywhere; }
.scope-row.compact { gap: 3px; padding: 10px 0; }
.scope-row.compact .scope-row-actions { order: -1; }
.scope-row.compact .scope-row-actions :deep(.el-checkbox__label) { font-weight: 600; }
.scope-row.compact:has(.scope-row-actions) :is(.scope-row-desc, details) { margin-inline-start: 22px; }
.scope-row-desc, p { margin: 5px 0 10px; color: var(--ui-muted); font-size: 12px; }
.scope-row-desc { margin: 0; }
.scope-matrix .el-checkbox { margin: 0; min-width: 0; min-height: 28px; height: auto; white-space: normal; }
.scope-matrix :deep(.el-checkbox__label) { font-size: 13px; overflow-wrap: anywhere; line-height: 1.5; }
details { grid-column: 1 / -1; }
summary { cursor: pointer; color: var(--el-text-color-regular); font-size: 12px; }
.scope-route { display: flex; justify-content: space-between; flex-wrap: wrap; padding: 5px 8px; gap: 4px 10px; background: var(--el-fill-color-light); font-size: 12px; }
.scope-route code, .scope-route span { overflow-wrap: anywhere; }
.scope-route span { color: var(--ui-muted); }
.no-matches { text-align: center; padding: 24px; color: var(--ui-muted); }
</style>
