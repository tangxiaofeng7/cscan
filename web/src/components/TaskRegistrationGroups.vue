<template>
  <template v-if="advice || unavailable">
    <ul v-if="advice && rows.length" class="registration-groups" :aria-label="label('scopeRecords')" tabindex="0">
      <li v-for="row in rows" :key="row.label">
        <div class="group-info">
          <strong>{{ row.label }}</strong>
          <RegistrationNotice v-if="row.registration" embedded :registration="row.registration" />
          <span v-else-if="rows.length > 1" class="missing">{{ label('needsRegistration') }}</span>
        </div>
        <el-button v-if="canEdit && row.id" type="primary" :plain="!!row.registration"
          :loading="loading && selected === row.id" :disabled="loading || open"
          :aria-label="action(row) + ' · ' + row.label" @click="edit(row)">
          {{ action(row) }}
        </el-button>
      </li>
    </ul>
    <p v-if="!canEdit" class="help">{{ label('registrationReadOnly') }}</p>
    <p v-else-if="failed || issue || unavailable || advice.incomplete || !groups.length" class="help" :role="failed || issue ? 'alert' : 'status'">
      {{ label(failed ? 'registrationLoadFailed' : issue || 'registrationManual') }}
      <router-link :to="inventory">{{ label('openInventory') }}</router-link>
    </p>
  </template>
  <!-- A focus refresh replaces the public summary, never the open draft. -->
  <TargetSettingsDrawer v-if="canEdit && meta" v-model="open" :meta="meta" registration-only @saved="saved" />
</template>

<script setup>
import { computed, ref, shallowRef, watch } from 'vue'
import { getAssetStat } from '@/api/asset'
import { useReadState } from '@/composables/useReadState'
import { useInventoryText } from '@/i18n/review-inventory'
import { useUserStore } from '@/stores/user'
import { isValidIPv4 } from '@/utils/target'
import RegistrationNotice from './asset/RegistrationNotice.vue'
import { registrationFields } from './asset/registrationReview'
import TargetSettingsDrawer from './asset/TargetSettingsDrawer.vue'

const props = defineProps({ advice: Object, targets: String, unavailable: Boolean })
const emit = defineEmits(['saved'])
const user = useUserStore()
const label = useInventoryText()
const inventory = '/asset-management/space-search'
const canEdit = computed(() => user.isAdmin && user.canAccess?.(inventory, true))
const groups = computed(() => {
  const advice = props.advice
  if (!advice) return []
  let entries = advice.groups
  // Older servers return only a count. A literal IPv4 address is unambiguous.
  // Never infer a registrable domain or pick a fuzzy inventory match.
  const target = props.targets.trim()
  if (entries === undefined && !advice.incomplete && isValidIPv4(target)) {
    entries = [{ id: 'ip:' + target, label: target }]
  }
  if (!Array.isArray(entries) || advice.missing === null || entries.length !== advice.missing + advice.registrations.length ||
      entries.some(item => !item || typeof item.label !== 'string' || !item.label.trim() ||
        !['ip:', 'domain:'].some(prefix => item.id === prefix + item.label.replaceAll(':', '_')))) return []
  const names = new Set(entries.map(item => item.label))
  if (names.size !== entries.length || advice.registrations.some(record => !names.has(record.label))) return []
  return entries
})
const rows = computed(() => {
  if (!groups.value.length) return props.advice.registrations.map(({ label, registration }) => ({ label, registration }))
  const records = new Map(props.advice.registrations.map(entry => [entry.label, entry.registration]))
  return groups.value.map(({ id, label }) => ({ id, label, registration: records.get(label) }))
    .sort((a, b) => Number(!!a.registration) - Number(!!b.registration))
})
const action = row => label(row.registration ? 'editRegistration' : 'addRegistration')

const { run, loading, failed, invalidate } = useReadState()
const selected = ref('')
const issue = ref('')
const meta = shallowRef(null)
const open = ref(false)
watch([canEdit, () => user.loginRevision], () => {
  invalidate()
  open.value = false
  meta.value = null
  issue.value = ''
}, { flush: 'sync' })

function edit(row) {
  if (!canEdit.value || loading.value || open.value || !row.id) return
  selected.value = row.id
  issue.value = ''
  // Load the current revision from inventory before editing a shared record.
  return run(() => getAssetStat({ targetId: row.id }), response => {
    const target = response.data?.target
    if (!target || target.missing || target.archived) {
      issue.value = target?.archived ? 'registrationArchived' : 'targetMissing'
      return
    }
    const { registration, registrationRevision } = target
    if (target.id !== row.id || target.targetValue !== row.label || target.archived !== false ||
        !Number.isSafeInteger(registrationRevision) || registrationRevision < 0 ||
        (registrationRevision > 0 && !registration) ||
        (registration != null && (registration.registered === true || typeof registration !== 'object' ||
          Array.isArray(registration) || registrationFields.some(key => key in registration && typeof registration[key] !== 'string')))) {
      throw new Error('Invalid target record')
    }
    meta.value = target
    open.value = true
  })
}

function saved() {
  open.value = false
  emit('saved')
}
</script>

<style scoped>
.registration-groups {
  list-style: none;
  max-height: min(40vh, 320px);
  overflow: auto;
  padding: 0;
  margin: 10px 0 0;
}
.registration-groups li {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 10px 2px;
  border-top: 1px solid var(--el-border-color);
}
.registration-groups li:last-child { padding-bottom: 2px; }
.group-info { flex: 1 1 180px; min-width: 0; }
.group-info strong { color: var(--el-text-color-primary); overflow-wrap: anywhere; }
.missing { margin-inline-start: 10px; color: var(--el-text-color-regular); }
.help { margin: 8px 0 0; }
.help a { color: var(--el-color-primary); text-decoration: underline; }
</style>
