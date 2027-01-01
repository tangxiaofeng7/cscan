<template>
  <div class="registration-notice" :data-state="registered ? 'registered' : 'unregistered'">
    <strong v-if="!embedded">{{ label('registry') }}</strong>
    <span class="record-state">{{ label(registered ? 'registered' : 'unspecified') }}</span>
    <span v-for="field in filled" :key="field" class="record-value">
      <span>{{ label(field) }}</span> {{ values[field] }}
    </span>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useInventoryText } from '@/i18n/review-inventory'
import { hasRegistration, registrationFields, registrationValues } from './registrationReview'

const props = defineProps({ registration: Object, embedded: Boolean })
const label = useInventoryText()
const values = computed(() => registrationValues(props.registration))
const registered = computed(() => hasRegistration(props.registration))
const filled = computed(() => registrationFields.filter(field => values.value[field]))
</script>

<style scoped>
.registration-notice {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 3px 16px;
  font-size: 13px;
  line-height: 1.6;
  overflow-wrap: anywhere;
  min-width: 0;
  color: var(--el-text-color-primary);
}
.record-state, .record-value span { color: var(--el-text-color-regular); font-size: 12px; }
.record-value span { margin-right: 4px; }
[data-state="registered"] .record-state { color: var(--el-color-primary); }
</style>
