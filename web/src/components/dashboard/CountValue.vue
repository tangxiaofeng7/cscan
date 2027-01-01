<template>
  <span v-if="target == null" class="count-value" :aria-label="t('dashboard.unavailable')"
    :title="t('dashboard.unavailable')">—</span>
  <span v-else class="count-value" :aria-label="format(target)">{{ format(value) }}</span>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  to: { type: Number, default: null },
  precision: { type: Number, default: 0 },
  signed: Boolean
})
const { locale, t } = useI18n()
const target = computed(() => Number.isFinite(props.to) ? props.to : null)
const value = ref(0)
const formatter = computed(() => new Intl.NumberFormat(locale.value, {
  maximumFractionDigits: props.precision, signDisplay: props.signed ? 'exceptZero' : 'auto'
}))
const format = number => formatter.value.format(number)
const reduced = window.matchMedia('(prefers-reduced-motion: reduce)')
let frame
function finish() {
  cancelAnimationFrame(frame)
  value.value = target.value
}
watch(target, end => {
  cancelAnimationFrame(frame)
  const from = value.value
  if (from == null || end == null || from === end || reduced.matches) return finish()
  const start = performance.now()
  const scale = 10 ** props.precision
  function tick(time) {
    const progress = Math.max(0, (time - start) / 780)
    if (progress >= 1) return finish()
    // 重定向时从上次显示值继续，负数过零时避免显示 -0。
    const next = end + (from - end) * (1 - progress) ** 3
    value.value = Math.round(next * scale) / scale || 0
    frame = requestAnimationFrame(tick)
  }
  frame = requestAnimationFrame(tick)
}, { immediate: true })
reduced.addEventListener('change', finish)
onBeforeUnmount(() => {
  cancelAnimationFrame(frame)
  reduced.removeEventListener('change', finish)
})
</script>

<style scoped>
.count-value { font-variant-numeric: tabular-nums; }
</style>
