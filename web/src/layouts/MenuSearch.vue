<template>
  <el-dialog v-model="visible" :title="t('navigation.pickPage')" width="520px" class="menu-search-dialog"
    append-to-body @open="reset" @opened="input?.focus()">
    <el-input ref="input" v-model="term" size="large" :prefix-icon="Search" clearable
      :placeholder="t('common.menuSearch')" :aria-label="t('common.menuSearch')"
      @keydown="onSearchKey" />
    <div ref="list" class="search-results">
      <button v-for="(entry, i) in results" :key="entry.index" type="button"
        :class="{ selected: i === selected }" @focus="selected = i" @click="open(entry)">
        <el-icon><component :is="entry.icon" /></el-icon>
        <span>{{ entry.label }}</span>
        <el-icon v-if="entry.starred" class="saved-star" role="img" :aria-label="t('navigation.starred')"><StarFilled /></el-icon>
        <small>{{ entry.parent }}</small>
        <el-icon><ArrowRight /></el-icon>
      </button>
      <p v-if="!results.length">{{ t('common.noData') }}</p>
    </div>
    <template #footer>
      <div class="key-hints"><kbd>↑ ↓</kbd>{{ t('navigation.select') }} <kbd>Enter</kbd>{{ t('navigation.open') }} <kbd>Esc</kbd>{{ t('navigation.close') }}</div>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowRight, Search, StarFilled } from '@element-plus/icons-vue'

const props = defineProps({ entries: { type: Array, required: true } })
const visible = defineModel({ type: Boolean })
const { t } = useI18n()
const router = useRouter()
const term = ref('')
const input = ref()
const list = ref()
const selected = ref(0)
const results = computed(() => {
  const query = term.value.trim().toLowerCase()
  return props.entries.filter(item => [item.label, item.parent, item.index]
    .some(value => value?.toLowerCase().includes(query)))
    .sort((a, b) => Number(b.starred) - Number(a.starred))
})
function reset() {
  term.value = ''
  selected.value = 0
  nextTick(() => list.value?.scrollTo(0, 0))
}
watch(results, () => {
  selected.value = 0
  list.value?.scrollTo(0, 0)
})
function onSearchKey(event) {
  // 输入法选词和确认也使用方向键与回车，必须在阻止默认行为前判断。
  if (event.isComposing || event.keyCode === 229 || event.defaultPrevented) return
  if (!['ArrowDown', 'ArrowUp', 'Enter'].includes(event.key)) return
  event.preventDefault()
  if (event.key === 'Enter') return open(results.value[selected.value])
  const offset = event.key === 'ArrowDown' ? 1 : -1
  const count = results.value.length
  if (!count) return
  selected.value = (selected.value + offset + count) % count
  list.value?.children[selected.value]?.scrollIntoView({ block: 'nearest' })
}
function open(item) {
  if (!item) return
  visible.value = false
  router.push(item.index)
}
</script>

<style scoped>
.search-results { margin-top: 12px; overflow: auto; max-height: min(45dvh, 380px); }
.search-results button {
  cursor: pointer;
  background: transparent;
  color: var(--ui-text);
  border: 0;
  border-radius: 7px;
  padding: 12px;
  font: inherit;
  text-align: left;
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
}
.search-results button:is(.selected, :hover, :focus-visible) { background: var(--ui-soft); color: var(--ui-primary); }
.search-results button:focus-visible { outline-offset: -3px; }
.search-results button small { margin-left: auto; color: var(--ui-muted); }
.saved-star { color: #de9415; }
.search-results p { text-align: center; padding: 24px; }
.key-hints { display: flex; gap: 8px; align-items: center; color: var(--ui-muted); font-size: 12px; }
.key-hints kbd { padding: 2px 5px; border-radius: 4px; background: var(--ui-bg); }
</style>
