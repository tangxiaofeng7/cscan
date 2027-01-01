<template>
  <section class="registration-history">
    <button type="button" class="history-toggle" :aria-expanded="expanded" @click="toggle">
      {{ label('registrationHistory') }}
      <span aria-hidden="true">{{ expanded ? '−' : '+' }}</span>
    </button>
    <div v-if="expanded" :aria-busy="loading">
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <ReadFailure v-else-if="failed" @retry="read(pagination.page)" />
      <p v-else-if="!entries.length" role="status">{{ label('historyEmpty') }}</p>
      <article v-for="entry in entries" v-else :key="entry.revision">
        <header>
          <strong>{{ label('historyRevision') }} {{ entry.revision }}</strong>
          <time :datetime="entry.at">{{ formatResultTime(entry.at) }} (UTC+08:00)</time>
        </header>
        <p>{{ label('historyActor') }} · {{ entry.actorName || label('unspecified') }}</p>
        <details>
          <summary>{{ label('historyCompare') }}</summary>
          <table :aria-label="label('historyCompare')">
            <thead><tr>
              <th scope="col">{{ label('historyField') }}</th>
              <th scope="col">{{ label('historyBefore') }}</th>
              <th scope="col">{{ label('historyAfter') }}</th>
            </tr></thead>
            <tbody>
              <tr v-for="field in fields" :key="field" :class="{ changed: entry.before?.[field] !== entry.after[field] }">
                <th scope="row">{{ label(field) }}</th>
                <td>{{ display(entry.before?.[field]) }}</td>
                <td>{{ display(entry.after[field]) }}</td>
              </tr>
            </tbody>
          </table>
        </details>
      </article>
      <el-pagination v-if="pagination.total > pageSize" size="small" :page-size="pageSize"
        :current-page="pagination.page" :total="pagination.total" :pager-count="5"
        :disabled="loading" layout="prev, pager, next" @current-change="read" />
    </div>
  </section>
</template>

<script setup>
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useInventoryText } from '@/i18n/review-inventory'
import { getRegistrationHistory } from '@/api/asset'
import { registrationFields as fields } from './registrationReview'
import { useTableRead, readConfig } from '@/composables/useReadState'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { formatResultTime } from './targetViewUtils'

const props = defineProps({ targetId: { type: String, required: true }, revision: Number })
const { t } = useI18n()
const label = useInventoryText()
const pageSize = 10
const expanded = ref(false)
const entries = ref([])
const pagination = reactive({ page: 1, total: 0 })
const { loading, failed, load, invalidate } = useTableRead(entries, pagination)

function display(value) {
  return typeof value === 'string' && value.trim() ? value : '—'
}

function read(page) {
  if (!expanded.value) return
  pagination.page = page
  load(() => getRegistrationHistory({ id: props.targetId, page, pageSize }), ({ list }) => {
    for (const entry of list) {
      readConfig(entry.after)
      if (entry.before != null) readConfig(entry.before)
    }
  })
}

function toggle() {
  expanded.value = !expanded.value
  if (expanded.value) return read(1)
  invalidate()
  entries.value = []
  pagination.total = 0
}

watch(() => props.revision, () => read(1))
</script>

<style scoped>
.registration-history {
  margin-top: 16px;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.history-toggle, header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px;
}
.history-toggle {
  width: 100%;
  padding: 10px;
  background: var(--ui-soft);
  color: var(--ui-text);
  border: 1px solid var(--ui-border);
  border-radius: 6px;
  font-weight: 600;
  cursor: pointer;
}
article { padding-block: 12px; border-bottom: 1px solid var(--ui-border); }
time { font-size: 12px; color: var(--ui-muted); }
p { margin-block: 6px; }
td { white-space: pre-wrap; }
summary { color: var(--ui-ink); cursor: pointer; }
table { table-layout: fixed; width: 100%; margin-top: 8px; border-collapse: collapse; }
th, td { text-align: start; vertical-align: top; padding: 6px 4px; border-bottom: 1px solid var(--ui-border); }
.changed { background: var(--ui-soft); }
.el-pagination { padding-top: 12px; justify-content: center; }
</style>
