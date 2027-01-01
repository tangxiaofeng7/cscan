<template>
  <aside class="registration-review" :data-review="review" :aria-label="title">
    <div class="headline">
      <strong>{{ title }}</strong>
      <span role="status" aria-live="polite" aria-atomic="true" :class="{ attention: review === 'unavailable' }">
        {{ summary }}
      </span>
    </div>
    <template v-if="advice">
      <span v-if="advice.incomplete && advice.missing">{{ en ? 'Some groups could not be matched.' : '部分目标未匹配到分组。' }}</span>
      <ul v-if="!taskDetail && advice.registrations.length" class="advice-list" tabindex="0" :aria-label="en ? 'Asset records' : '分组登记明细'">
        <li v-for="(entry, index) in advice.registrations" :key="index">
          <b>{{ entry.label }}</b>
          <RegistrationNotice embedded :registration="entry.registration" />
        </li>
      </ul>
    </template>
    <template v-if="taskDetail && !sessionChanged && user.token !== ''">
      <el-button v-if="review === 'unavailable'" link type="primary" @click="refreshAdvice">{{ en ? 'Retry' : '重试' }}</el-button>
      <TaskRegistrationGroups :key="targets" :advice="advice" :targets="targets"
        :unavailable="review === 'unavailable'" @saved="refreshAdvice" />
    </template>
  </aside>
</template>
<script setup>
import { computed, ref, shallowRef, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import RegistrationNotice from './asset/RegistrationNotice.vue'
import TaskRegistrationGroups from './TaskRegistrationGroups.vue'
import { readRegistrationAdvice } from './asset/registrationReview'

const props = defineProps({
  targets: { type: String, default: '' },
  assetIds: { type: Array, default: () => [] },
  taskDetail: Boolean,
})
const emit = defineEmits(['review-change'])
const user = useUserStore()
const { locale } = useI18n()
const en = computed(() => locale.value.startsWith('en'))
const title = computed(() => en.value ? 'Asset registration' : '资产登记')
const advice = shallowRef(null)
const phase = ref('idle')
const review = computed(() => {
  if (!advice.value) return phase.value
  return advice.value.missing || advice.value.incomplete ? 'attention' : 'reviewed'
})
const summary = computed(() => {
  const count = advice.value?.missing
  if (count) {
    if (!en.value) return count + ' 个目标组未登记'
    return count === 1 ? '1 group without a record' : count + ' groups without a record'
  }
  switch (review.value) {
    case 'idle': return en.value ? 'No targets selected.' : '尚未选择目标。'
    case 'checking': return en.value ? 'Loading asset records…' : '正在读取资产登记…'
    case 'unavailable': return en.value ? 'Asset records are unavailable.' : '暂时无法读取资产登记。'
    case 'reviewed': return en.value ? 'All groups registered' : '目标组均已登记'
    default: return en.value ? 'Some groups could not be matched.' : '部分目标未匹配到分组。'
  }
})
const refresh = ref(0)
const sessionChanged = ref(false)
// 旧表单里的内容不能在新身份下自动重新发送。
watch([() => user.token, () => user.userId, () => user.role], () => {
  sessionChanged.value = true
}, { flush: 'sync' })
function refreshAdvice() { refresh.value++ }
onMounted(() => window.addEventListener('focus', refreshAdvice))
onUnmounted(() => window.removeEventListener('focus', refreshAdvice))

// 父表单重绘可能产生内容相同的新数组，按值比较，避免状态回传触发重复读取。
watch([() => (props.targets ?? '').trim(), () => JSON.stringify(props.assetIds ?? []), refresh, sessionChanged], ([targets], _, cleanup) => {
  const assetIds = [...(props.assetIds ?? [])]
  advice.value = null
  if (sessionChanged.value || user.token === '') {
    phase.value = 'unavailable'
    return
  }
  if (!targets && !assetIds.length) {
    phase.value = 'idle'
    return
  }
  phase.value = 'checking'
  let stale = false
  const timer = setTimeout(async () => {
    try {
      const payload = { targets, assetIds }
      if (props.taskDetail && !assetIds.length) payload.includeGroups = true
      const result = await request.post('/asset/target/registrationAdvice', payload)
      if (stale) return
      const records = readRegistrationAdvice(result)
      if (!records) {
        phase.value = 'unavailable'
        return
      }
      if (payload.includeGroups) records.groups = result.groups
      advice.value = records
    } catch {
      if (!stale) phase.value = 'unavailable'
    }
  }, 400)
  cleanup(() => { stale = true; clearTimeout(timer) })
}, { immediate: true, flush: 'sync' })
watch(review, state => emit('review-change', state), { immediate: true })
</script>
<style scoped>
.registration-review {
  min-width: 0;
  border-inline-start: 3px solid var(--el-border-color);
  padding: 10px 14px;
  margin-bottom: 14px;
  background: var(--el-fill-color-light);
  font-size: 13px;
  line-height: 1.6;
  color: var(--el-text-color-regular);
  overflow-wrap: anywhere;
}
.registration-review[data-review="unavailable"] {
  border-inline-start-color: var(--el-color-warning);
}
.headline { display: flex; flex-wrap: wrap; gap: 2px 12px; color: var(--el-text-color-primary); }
.headline span:not(.attention) { color: var(--el-text-color-regular); }
.attention { display: block; color: color-mix(in srgb, var(--el-color-danger), var(--el-text-color-primary) 45%); }
.advice-list { max-height: min(36vh, 256px); overflow: auto; list-style: none; margin: 8px 0 0; padding: 0; }
.advice-list:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
.advice-list li {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 235px), 1fr));
  gap: 4px 12px;
  border-top: 1px solid var(--el-border-color);
  padding: 8px 4px;
}
.advice-list b { min-width: 0; color: var(--el-text-color-primary); }
</style>
