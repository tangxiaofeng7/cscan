<template>
  <div class="form-actions">
    <div v-if="approvalRequired" class="overwrite-review">
      <p :id="noticeId">{{ notice }}</p>
      <label>
        <input type="checkbox" :checked="approved" :disabled="busy" :aria-describedby="noticeId"
          @change="emit('update:approved', $event.target.checked)" />
        {{ t(scopeChange ? 'task.reviewAcceptScope' : 'task.reviewAcceptOverwrite') }}
      </label>
    </div>
    <span v-else-if="notice" class="action-notice">{{ notice }}</span>
    <el-button type="primary" :disabled="disabled || (approvalRequired && !approved)" :loading="busy"
      @click="emit('save')">{{ label }}</el-button>
    <el-button :disabled="busy" @click="emit('cancel')">{{ t(returnToList ? 'task.reviewBack' : 'common.cancel') }}</el-button>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { useId } from 'vue'

defineProps({
  label: { type: String, required: true }, busy: Boolean, disabled: Boolean, notice: String,
  returnToList: Boolean, approvalRequired: Boolean, scopeChange: Boolean, approved: Boolean
})
const emit = defineEmits(['save', 'cancel', 'update:approved'])
const noticeId = useId()
const { t } = useI18n()
</script>

<style scoped>
.form-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 10px;
  margin-top: var(--ui-gap);
  padding-top: var(--ui-gap);
  border-top: 1px solid var(--ui-border);
}
.action-notice {
  flex: 1 1 230px;
  color: var(--ui-muted);
  font-size: 13px;
  line-height: 1.6;
}
.overwrite-review {
  flex: 1 0 100%;
  min-width: 0;
  padding: 12px 14px;
  box-sizing: border-box;
  border-inline-start: 3px solid var(--el-color-warning);
  background: color-mix(in srgb, var(--el-color-warning) 9%, var(--ui-surface));
  color: var(--ui-text);
  font-size: 14px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}
.overwrite-review p { margin: 0 0 4px; }
.overwrite-review label { display: flex; align-items: flex-start; gap: 8px; padding-block: 6px; cursor: pointer; }
.overwrite-review input { flex: none; width: 16px; height: 16px; margin: 3px 0 0; accent-color: var(--ui-primary); }
.overwrite-review input:focus-visible { outline: 2px solid var(--ui-primary); outline-offset: 2px; }
.form-actions .el-button { margin-left: 0; min-width: 100px; }
/* 短表单双栏并排时，核对栏已经显示同一条说明。窄屏折叠后仍需在按钮旁显示。 */
@container task-editor (min-width: 1010px) {
  .notice-in-review .action-notice { display: none; }
}
@container editor-card (max-width: 640px) {
  .action-notice { flex-basis: 100%; }
  .form-actions .el-button { flex: 1 1 auto; }
}
</style>
