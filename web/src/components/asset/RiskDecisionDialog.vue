<template>
  <AppDrawer v-model="visible" :title="t('vul.' + decision.status)" size="480px" append-to-body :locked="saving">
    <el-form label-position="top" :disabled="saving" @submit.prevent="submit">
      <p class="record">{{ selected?.vulName }} · {{ selected?.authority }}</p>
      <el-form-item v-if="timed" required :label="t('vul.decisionOwner')">
        <el-input v-model.trim="decision.owner" maxlength="200" />
      </el-form-item>
      <el-form-item required :label="t('vul.decisionReason')">
        <el-input v-model.trim="decision.remark" type="textarea" :rows="3" maxlength="1000" show-word-limit />
      </el-form-item>
      <el-form-item v-if="decision.status === 'accepted'" required :label="t('vul.approvalRef')">
        <el-input v-model.trim="decision.approvalRef" maxlength="200" />
        <small>{{ t('vul.approvalNote') }}</small>
      </el-form-item>
      <el-form-item v-if="timed" required :label="t('vul.reviewDate')">
        <el-date-picker v-model="decision.reviewDate" type="date" value-format="YYYY-MM-DD" :disabled-date="pastDate" />
        <small>{{ t('vul.decisionNote') }}</small>
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="visible = false">{{ t('common.cancel') }}</el-button>
      <el-button type="primary" :loading="saving" @click="submit">{{ t('common.confirm') }}</el-button>
    </template>
  </AppDrawer>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { feedback } from '@/utils/feedback'
import { useRiskDisposition } from './riskDisposition'
import { decisionStatuses } from './riskFilters'
import { shanghaiDate } from './shanghaiDate'
const { t } = useI18n()
const emit = defineEmits(['changed'])
const saveDisposition = useRiskDisposition()
const selected = ref(null)
const active = shallowRef(null)
const decision = ref({ status: 'deferred' })
const visible = ref(false)
const saving = ref(false)
const timed = computed(() => decision.value.status !== 'false_positive')
const pastDate = date => date.toLocaleDateString('sv-SE') <= shanghaiDate()
watch(visible, open => {
  if (open) return
  selected.value = null
  active.value = null
  saving.value = false
  decision.value = { status: 'deferred' }
}, { flush: 'sync' })
watch(() => active.value?.current(), valid => {
  if (valid === false) visible.value = false
}, { flush: 'sync' })

function open(row, status, record) {
  if (visible.value || !decisionStatuses.includes(status) || !record?.current() || row.id !== record.id) return
  const current = () => active.value === action && record.current() && row.id === record.id
  const action = { id: record.id, current }
  selected.value = row
  decision.value = { status, owner: '', remark: '', reviewDate: '', approvalRef: '' }
  active.value = action
  visible.value = true
}
async function submit() {
  if (!visible.value || saving.value) return
  const action = active.value
  if (!action?.current()) {
    visible.value = false
    return
  }
  const d = decision.value
  if (!d.remark.trim() || (d.status === 'accepted' && !d.approvalRef.trim()) ||
    (timed.value && (!d.owner.trim() || !d.reviewDate || d.reviewDate <= shanghaiDate()))) {
    feedback.warning(t('vul.decisionInvalid'))
    return
  }
  saving.value = true
  try {
    const refresh = await saveDisposition(action, { ...d })
    if (!refresh || !action.current()) return
    visible.value = false
    emit('changed')
  } finally {
    if (active.value === action) saving.value = false
  }
}
defineExpose({ open, visible })
</script>
<style scoped>
.record { margin: 0 0 12px; overflow-wrap: anywhere; }
small { width: 100%; color: var(--el-text-color-secondary); line-height: 1.5; margin-top: 4px; }
</style>
