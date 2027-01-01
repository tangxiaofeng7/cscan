<template>
  <small v-if="message" class="assessment-note">{{ message }}</small>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { receipts } from '@/utils/taskEvidence'
const props = defineProps({ task: { type: Object, required: true } })
const { locale } = useI18n()
const message = computed(() => {
  const { status, scanSummary: summary } = props.task
  const en = locale.value.startsWith('en')
  if (!['SUCCESS', 'COMPLETED', 'PARTIAL'].includes(status)) {
    return en ? 'No final assessment' : '暂无最终结论'
  }
  const conclusion = summary?.vulnerabilityConclusion
  if (conclusion === 'FINDINGS' && Number.isSafeInteger(summary.vulnerabilities) && summary.vulnerabilities > 0) {
    return en ? 'Findings recorded' : '有风险记录'
  }
  const applicable = receipts(summary).some(p =>
    ['poc', 'pocscan'].includes(p?.phase) && ['COMPLETE', 'PARTIAL'].includes(p.status) &&
    p.vulnerabilityConclusion !== 'NOT_EVALUATED' &&
    [p.coverage?.succeeded, p.vulnerabilities].some(value => Number.isSafeInteger(value) && value > 0))
  // Go 的 omitempty 会省略零计数，仍需有明确结论和完整的适用证据。
  if (applicable && status === 'SUCCESS' && summary?.complete === true &&
    (summary.vulnerabilities === undefined || summary.vulnerabilities === 0) && conclusion === 'NO_FINDINGS') {
    return en ? 'No findings in assessed scope' : '评估范围内未发现风险'
  }
  if (applicable && !(conclusion === 'NO_FINDINGS' && summary.vulnerabilities > 0) &&
    (status === 'PARTIAL' || conclusion === 'PARTIALLY_EVALUATED')) {
    return en ? 'Partially assessed' : '部分评估'
  }
  return en ? 'Insufficient assessment evidence' : '评估证据不足'
})
</script>
<style scoped>
.assessment-note { display: block; margin-top: 4px; color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.45; white-space: normal; }
</style>
