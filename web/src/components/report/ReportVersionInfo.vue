<template>
  <details class="version-info">
    <summary>
      <span class="version-link">{{ t('report.versionDetails') }}</span>
      <span v-if="source" class="version-source">{{ source }}</span>
      <time v-if="data.generatedAt">{{ t('report.generatedAt') }} {{ data.generatedAt }}</time>
    </summary>
    <div class="version-notes">
      <span>{{ t('report.taskId') }} <code>{{ data.taskId }}</code></span>
      <span v-if="data.versionId">{{ t('report.version') }} <code>{{ data.versionId }}</code></span>
      <span v-if="ended">{{ labels.ended }} {{ ended }}</span>
      <span v-if="data.versionId" class="body-check">{{ t(contentCheck) }}</span>
      <span v-if="hint">{{ hint }}</span>
    </div>
  </details>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { reportLabels } from './labels'

const props = defineProps({
  data: { type: Object, required: true },
  source: String,
  hint: String,
  ended: String
})
const { t, locale } = useI18n()
const labels = computed(() => reportLabels(locale.value))
const contentCheck = computed(() => {
  switch (props.data.contentCheck) {
    case 'matched': return 'report.contentMatched'
    case 'recorded': return 'report.contentRecorded'
    case 'legacy': return 'report.contentLegacy'
    default: return 'report.contentUnknown'
  }
})
</script>

<style scoped>
.version-info {
  margin-top: var(--ui-gap);
  color: var(--ui-muted);
  font-size: 13px;
  line-height: 1.8;
  overflow-wrap: anywhere;
}
summary { cursor: pointer; }
summary > * { margin-inline-end: 14px; }
.version-link { color: var(--ui-text); font-weight: 500; }
summary:hover .version-link { text-decoration: underline; }
.version-notes {
  margin-top: 8px;
  padding: 10px 14px;
  display: grid;
  gap: 2px;
  background: var(--el-fill-color-lighter);
  border-radius: var(--ui-radius);
}
code { color: var(--ui-text); user-select: all; }
</style>
