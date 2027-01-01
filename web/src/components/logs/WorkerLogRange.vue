<template>
  <button type="button" class="range-toggle" :aria-expanded="show" :aria-pressed="!!range"
    @click="toggle">
    <CalendarRange :size="15" aria-hidden="true" />
    {{ range ? summary : $t('worker.logPeriod') }}
    <ChevronDown :size="13" aria-hidden="true" />
  </button>
  <form v-if="show" class="range-form" @submit.prevent="apply">
    <label>{{ $t('worker.logFrom') }}
      <input v-model="start" type="datetime-local" step="1" />
    </label>
    <label>{{ $t('worker.logUntil') }}
      <input v-model="end" type="datetime-local" step="1" />
    </label>
    <el-button type="primary" native-type="submit" :disabled="invalid || (!start && !end)">
      {{ $t('worker.applyRange') }}
    </el-button>
    <el-button @click="commit(null)">{{ $t('worker.logAllTime') }}</el-button>
    <small :role="invalid ? 'alert' : 'note'">
      {{ $t(invalid ? 'worker.logInvalidRange' : 'worker.logLocalTime') }}
    </small>
  </form>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { CalendarRange, ChevronDown } from 'lucide-vue-next'

const { t } = useI18n()
const range = defineModel()
const show = ref(false)
const start = ref('')
const end = ref('')
const invalid = computed(() => !!start.value && !!end.value && new Date(start.value) >= new Date(end.value))
const summary = computed(() => {
  const { from, until } = range.value
  return [from?.replace('T', ' ') || t('worker.logFirst'), until?.replace('T', ' ') || t('worker.logLatest')].join(' – ')
})

function toggle() {
  start.value = range.value?.from || ''
  end.value = range.value?.until || ''
  show.value = !show.value
}

function apply() {
  if (invalid.value || (!start.value && !end.value)) return
  commit({ from: start.value, until: end.value })
}

function commit(value) {
  show.value = false
  range.value = value
}
</script>

<style scoped lang="scss">
.range-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--ui-text);
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  min-height: 32px;
  padding: 5px 10px;
  cursor: pointer;
  font: inherit;
  max-width: 100%;
  overflow-wrap: anywhere;
  &:hover, &[aria-pressed="true"], &[aria-expanded="true"] {
    color: var(--ui-ink);
    border-color: var(--el-color-primary);
    background: var(--el-color-primary-light-9);
  }
  @container (max-width: 610px) { font-size: 12px; padding-inline: 6px; }
  svg { flex-shrink: 0; }
}
.range-form {
  display: flex;
  align-items: end;
  flex-wrap: wrap;
  gap: 8px;
  flex-basis: 100%;
  order: 1;
  padding: 10px 12px;
  border-radius: var(--el-border-radius-base);
  background: var(--ui-soft);
  label { flex: 1 1 188px; display: grid; gap: 4px; min-width: 0; }
  input {
    width: 100%;
    min-width: 0;
    height: 32px;
    border: 1px solid var(--el-border-color);
    border-radius: var(--el-border-radius-base);
    color: var(--ui-text);
    background: var(--el-bg-color);
    padding: 0 5px;
    font: inherit;
  }
  small { flex-basis: 100%; font-size: 12px; }
  [role=alert] { color: var(--el-color-danger); }
  .el-button { margin: 0; }
  @container (max-width: 540px) {
    label { flex-basis: 100%; }
  }
}
</style>
