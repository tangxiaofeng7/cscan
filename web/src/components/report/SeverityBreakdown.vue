<template>
  <div class="vul-stats">
    <div v-if="bands.some(item => item.value > 0)" class="severity-bar" aria-hidden="true">
      <span v-for="band in bands" :key="band.level" :class="band.level" :style="{ flexGrow: band.value }" />
    </div>
    <dl>
      <div v-for="band in bands" :key="band.level" class="vul-item" :class="band.level">
        <dt>
          <button v-if="interactive && band.value > 0" type="button"
            :aria-label="t('report.showFindings', { level: band.label, count: band.text })"
            @click="emit('select', band.level)">{{ band.label }}</button>
          <span v-else>{{ band.label }}</span>
        </dt>
        <dd class="count">{{ band.text }}</dd>
      </div>
    </dl>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { grades } from './labels'

const props = defineProps({
  stats: Object,
  interactive: Boolean,
  hideZeros: Boolean
})
const emit = defineEmits(['select'])
const { t, locale } = useI18n()
const bands = computed(() => grades.map(level => {
  const n = props.stats?.[level] ?? 0
  const available = Number.isSafeInteger(n) && n >= 0 && (!props.hideZeros || n > 0)
  return { level, label: t('dashboard.' + level), value: available ? n : 0, text: available ? n.toLocaleString(locale.value) : '—' }
}))
</script>

<style lang="scss" scoped>
.critical { --level: #d14343; }
.high { --level: #ed842c; }
.medium { --level: #d5a02a; }
.low { --level: #38a078; }
.info { --level: #648dcc; }
.unknown { --level: var(--el-text-color-placeholder); }
.severity-bar {
  display: flex;
  height: 6px;
  border-radius: 4px;
  overflow: hidden;
  margin-bottom: 8px;
  span { background: var(--level); }
}
dl, dd { margin: 0; }
.vul-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  padding-block: 7px;
  color: var(--el-text-color-regular);
  & + * { border-top: 1px solid var(--ui-border); }
  &::before { content: ''; width: 8px; height: 8px; flex: none; border-radius: 50%; background: var(--level); }
}
.count { margin-inline-start: auto; font-size: 14px; font-weight: 550; color: var(--ui-text); }
button {
  background: none;
  font: inherit;
  border: none;
  color: var(--ui-ink);
  cursor: pointer;
  padding: 0;
  &:hover { text-decoration: underline; }
  &::after { content: ''; position: absolute; inset: 0; }
}
</style>
