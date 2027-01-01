<template>
  <aside class="save-review" :aria-labelledby="headingId">
    <div class="review-header">
      <h2 :id="headingId" ref="heading" tabindex="-1">{{ t('task.reviewTitle') }}</h2>
      <button type="button" class="toggle-review" :aria-controls="bodyId" :aria-expanded="expanded"
        @click="expanded = !expanded" @blur="keepReviewFocus">
        {{ t(expanded ? 'task.reviewLess' : 'task.reviewMore') }}
        <el-icon><ArrowDown /></el-icon>
      </button>
    </div>
    <div class="review-state" :class="{ attention }" role="status">
      <el-icon><Warning v-if="attention" /><InfoFilled v-else /></el-icon>
      <span>{{ t(reviewKey) }}</span>
    </div>
    <p v-if="saveIssue" class="warning" role="alert">{{ t(saveIssue) }}</p>
    <div :id="bodyId" class="review-body" :class="{ expanded }">
      <dl>
        <div v-if="showRename">
          <dt>{{ t('task.reviewOriginalName') }}</dt>
          <dd class="review-original">{{ originalName || t('task.reviewEmpty') }}</dd>
        </div>
        <div>
          <dt>{{ t(showRename ? 'task.reviewNewName' : plan ? 'cronTask.cronTaskName' : 'task.taskName') }}</dt>
          <dd class="review-name">{{ name?.trim() || t('task.reviewEmpty') }}</dd>
        </div>
        <slot v-if="plan" name="plan-selection" />
        <template v-else>
          <div>
            <dt>{{ t('task.organization') }}</dt>
            <dd>{{ orgLabel }}</dd>
          </div>
          <div>
            <dt>{{ t('task.tags') }}</dt>
            <dd class="review-tags">
              <span v-if="!tags?.length">—</span>
              <span v-for="(tag, index) in tags?.slice(0, 3)" :key="index" class="review-tag">{{ tag?.trim() ? tag : t('task.reviewBlankTag') }}</span>
              <span v-if="tags?.length > 3">{{ t('task.reviewTagCount', { count: tags.length }) }}</span>
            </dd>
          </div>
        </template>
        <div v-if="editing">
          <dt>{{ t('task.reviewChanges') }}</dt>
          <dd class="review-changes">
            <span v-if="!changes.length">{{ t('task.reviewNoChanges') }}</span>
            <span v-for="key in changes" :key="key" class="change-label">{{ t(labels[key] || 'task.reviewOther') }}</span>
          </dd>
        </div>
      </dl>
      <p v-if="conflict" class="review-result warning">{{ t('task.reviewConflict') }}</p>
      <p v-else-if="!saveIssue" class="review-result">{{ t(noticeKey || saveHint) }}</p>
      <p v-if="editing && !plan && changes.includes('target')" class="warning">{{ t('task.reviewScopeChange') }}</p>
    </div>
  </aside>
</template>

<script setup>
import { computed, ref, useId } from 'vue'
import { ArrowDown, InfoFilled, Warning } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  name: String, originalName: String, orgId: String, orgName: String, tags: Array,
  plan: Boolean, editing: Boolean, conflict: Boolean, saveIssue: String, noticeKey: String, metadataOnly: Boolean,
  changes: { type: Array, default: () => [] },
  review: { type: String, default: 'idle' }
})
const { t } = useI18n()
const headingId = useId()
const bodyId = useId()
const expanded = ref(false)
const heading = ref(null)
// 宽屏布局会隐藏折叠按钮，仅在焦点随它消失时移交给仍可见的标题。
function keepReviewFocus(event) {
  if (!event.relatedTarget && !event.currentTarget.getClientRects().length && heading.value?.getClientRects().length) {
    heading.value.focus()
  }
}
const showRename = computed(() => props.editing && props.changes.includes('name') && typeof props.originalName === 'string')
const labels = {
  name: props.plan ? 'cronTask.cronTaskName' : 'task.taskName',
  tags: 'task.tags', orgId: 'task.organization', target: 'task.reviewScope', other: 'task.reviewOther'
}
const states = new Map([
  ['idle', 'task.reviewIdle'], ['checking', 'task.reviewChecking'],
  ['attention', 'task.reviewAttention'], ['reviewed', 'task.reviewRead']
])
const reviewKey = computed(() => {
  if (props.metadataOnly) return props.plan ? 'task.reviewPlanMetadata' : 'task.reviewDraftMetadata'
  return states.get(props.review) || 'task.reviewUnavailable'
})
const attention = computed(() => props.metadataOnly || !states.has(props.review))
const orgLabel = computed(() => props.orgId ? props.orgName || t('task.reviewOrgUnknown') : t('task.reviewNoOrg'))
const saveHint = computed(() => props.plan
  ? (props.editing ? 'task.reviewPlanEdit' : 'task.reviewPlanNew')
  : (props.editing ? 'task.reviewDraftEdit' : 'task.reviewDraftNew'))
</script>

<style scoped>
.save-review {
  grid-area: review;
  min-width: 0;
  align-self: start;
  color: var(--ui-text);
  background: var(--ui-surface);
  border: 1px solid var(--ui-border);
  border-radius: var(--ui-radius);
  padding: var(--ui-gap);
  font-size: 14px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}
.review-header, .toggle-review, .review-state { display: flex; align-items: center; gap: 8px; }
.review-header { justify-content: space-between; flex-wrap: wrap; }
h2 { margin: 0; font-size: 16px; font-weight: 550; }
h2:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
.toggle-review {
  padding: 3px 0;
  background: none;
  border: none;
  font: inherit;
  font-size: 13px;
  color: var(--el-color-primary);
  cursor: pointer;
}
.toggle-review[aria-expanded=true] .el-icon { transform: rotate(180deg); }
.review-state { align-items: baseline; font-size: 13px; margin-top: 8px; color: var(--ui-muted); }
.review-state .el-icon { flex: none; transform: translateY(2px); }
.attention, .warning { color: color-mix(in srgb, var(--el-color-warning) 40%, var(--ui-text)); }
.review-body:not(.expanded) { display: none; }
dl { margin: 14px 0; border-top: 1px solid var(--ui-border); }
dl > div { margin-top: 12px; }
dt { color: var(--ui-muted); font-size: 13px; }
dd { margin: 3px 0 0; }
.review-name { font-weight: 550; }
.review-original { color: var(--ui-muted); white-space: break-spaces; }
.review-tags, .review-changes { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; font-size: 13px; }
.review-tag, .change-label { background: var(--el-fill-color); border-radius: 4px; padding: 2px 6px; max-width: 100%; }
.change-label { background: var(--el-color-primary-light-9); }
p { margin: 10px 0 0; font-size: 13px; }
.review-result { border-top: 1px solid var(--ui-border); padding-top: 12px; }
@container task-editor (min-width: 1010px) {
  .save-review { position: sticky; top: var(--ui-gap); max-height: calc(100dvh - 152px); overflow: auto; }
  .review-body:not(.expanded) { display: block; }
  .toggle-review { display: none; }
}
</style>
