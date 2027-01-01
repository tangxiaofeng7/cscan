<template>
  <div ref="root" class="metric" :class="item.kind" @pointermove="tilt" @pointerleave="reset" @pointercancel="reset">
    <button type="button" :disabled="!available" class="face" @click="$router.push(item.route)">
      <span class="metric-label">
        {{ item.label }}
        <component :is="symbols[item.kind]" class="metric-symbol" :size="18" aria-hidden="true" />
      </span>
      <CountValue class="number" :class="{ long: item.count >= 1000000 }" :to="item.count" />
      <small v-if="item.kind === 'assets'" class="archive-hint">{{ $t('dashboard.assetArchiveHint') }}</small>
      <span class="context">
        {{ item.note }}
        <CountValue v-if="item.detail != null" class="detail" :to="item.detail" :signed="item.signed" />
        <span v-else>—</span>
      </span>
    </button>
  </div>
</template>

<script setup>
import { onBeforeUnmount, ref } from 'vue'
import CountValue from './CountValue.vue'
import { Layers, ShieldAlert, ListChecks, Server } from 'lucide-vue-next'

const symbols = { assets: Layers, risk: ShieldAlert, tasks: ListChecks, nodes: Server }

defineProps({ item: { type: Object, required: true }, available: Boolean })
const root = ref()
const pointer = window.matchMedia('(hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference)')
let frame
function tilt(event) {
  if (!pointer.matches || event.pointerType === 'touch') return
  cancelAnimationFrame(frame)
  frame = requestAnimationFrame(() => {
    // 在未变形的父元素上取坐标，避免边缘抖动。
    const el = root.value
    const rect = el.getBoundingClientRect()
    const x = (event.clientX - rect.left) / rect.width
    const y = (event.clientY - rect.top) / rect.height
    el.style.setProperty('--rx', (0.5 - y) * 8 + 'deg')
    el.style.setProperty('--ry', (x - 0.5) * 8 + 'deg')
    el.style.setProperty('--light-angle', Math.atan2(y - .5, x - .5) + Math.PI / 2 + 'rad')
  })
}
function reset() {
  cancelAnimationFrame(frame)
  root.value?.removeAttribute('style')
}
pointer.addEventListener('change', reset)
onBeforeUnmount(() => {
  cancelAnimationFrame(frame)
  pointer.removeEventListener('change', reset)
})
</script>

<style scoped>
@property --sweep {
  syntax: '<angle>';
  inherits: false;
  initial-value: 0deg;
}
@keyframes edge-sweep { to { --sweep: 360deg; } }
.metric {
  --tone: var(--ui-primary);
  --light: var(--ui-muted);
  min-width: 0;
  perspective: 850px;
  container-type: inline-size;
}
.face {
  position: relative;
  isolation: isolate;
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  padding: var(--panel-padding);
  font: inherit;
  line-height: 1.4;
  overflow-wrap: anywhere;
  text-align: left;
  color: var(--ui-text);
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
  box-shadow: var(--ui-shadow);
  transition: transform .32s ease-out, box-shadow .3s;
}
.face:not(:disabled) { cursor: pointer; }
.face::after {
  content: '';
  position: absolute;
  inset: -1px;
  pointer-events: none;
  border-radius: inherit;
  padding: 1.5px;
  background: conic-gradient(from calc(var(--light-angle, 0rad) + var(--sweep)), var(--tone), transparent 25%, var(--light), transparent 72%, var(--tone));
  mask: linear-gradient(white 0 0) content-box, linear-gradient(white 0 0);
  mask-composite: exclude;
  opacity: 0;
  transition: opacity .25s;
}
.metric-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  width: 100%;
  font-size: 13px;
  color: var(--ui-muted);
}
.metric-symbol { width: 16px; height: 16px; flex: none; stroke-width: 1.7; }
.number {
  font: 650 clamp(21px, 10cqw, 26px)/1.25 var(--style-font-sans);
  letter-spacing: -.025em;
}
.number.long { font-size: clamp(15px, 9cqw, 24px); }
.archive-hint { color: var(--ui-muted); font-size: 12px; white-space: normal; }
.context {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 6px;
  align-items: baseline;
  color: var(--ui-muted);
  font-size: 12px;
  margin-top: auto;
}
.detail { color: var(--ui-text); font-weight: 600; }
@media (hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference) {
  .metric:hover .face {
    transition: transform .12s ease-out, box-shadow .3s;
    transform: translateY(-2px) rotateX(var(--rx, 0deg)) rotateY(var(--ry, 0deg));
    box-shadow: 0 9px 22px color-mix(in srgb, var(--tone), transparent 86%);
  }
  .metric:hover .face::after { opacity: 1; animation: edge-sweep 3s linear infinite; }
}
@container (max-width: 172px) {
  .face { padding: 12px; }
}
</style>
