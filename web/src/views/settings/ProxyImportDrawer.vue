<template>
  <AppDrawer :model-value="true" :title="text('batchImport')" size="600px" :locked="sending || leavePending"
    :has-discard-guard="dirty" :before-close="close" class="proxy-import">
    <p class="guide">{{ text('importGuide') }}</p>
    <p class="hint">{{ text('credentials') }}</p>
    <el-input :key="editorVersion" ref="editor" :model-value="content" type="textarea" :rows="11" :aria-label="text('lines')"
      :disabled="sending || leavePending" autocomplete="off" autocapitalize="off" spellcheck="false"
      :placeholder="example" @update:model-value="edit" />
    <p class="hint">{{ text('count', { count }) }}</p>
    <el-alert v-if="tooLarge" type="error" :title="text('tooLarge')" :closable="false" />
    <section v-if="receipt" aria-live="polite">
      <el-alert type="warning" :title="text('summary', receipt)" :closable="false" />
      <p class="hint">{{ text('highlight') }}</p>
      <button v-for="item in receipt.invalidLines" :key="item.line" class="issue" type="button"
        @click="focusLine(item.line)">
        <strong>{{ text('line', { line: item.line }) }}</strong>
        <span>{{ text(item.reason) }}</span>
      </button>
      <p v-if="receipt.invalid > receipt.invalidLines.length" class="hint">{{ text('limited') }}</p>
    </section>
    <template #footer>
      <el-button :disabled="sending || leavePending" @click="close">{{ t('common.cancel') }}</el-button>
      <el-button type="primary" :loading="sending" :disabled="!count || tooLarge || !!receipt || leavePending" @click="submit">
        {{ text('importNow') }}
      </el-button>
    </template>
  </AppDrawer>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { computed, onBeforeUnmount, ref, unref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { feedback } from '@/utils/feedback'
import { importProxies } from '@/api/proxy'
import { useUnsavedForm } from '@/composables/useUnsavedForm'
import { successfulResponse } from '@/composables/useReadState'
import { responseCode, showSaveError } from './saveFeedback'
import messages from './proxyMessages'

const props = defineProps({
  config: { type: Object, required: true },
  access: { type: Object, required: true },
  accept: { type: Function, required: true }
})
const emit = defineEmits(['close', 'conflict'])
const { t } = useI18n()
const { t: text } = useI18n({ useScope: 'local', messages })
const editor = ref()
const editorVersion = ref(0)
const sending = ref(false)
const content = ref('')
const receipt = ref(null)
const example = '192.0.2.1:8080\nhttps://user:password@proxy.example:443\nsocks5://[2001:db8::1]:1080'
const isEntry = line => !!line.trim() && !line.trim().startsWith('#')
const count = computed(() => content.value.split('\n').filter(isEntry).length)
const tooLarge = computed(() => new TextEncoder().encode(JSON.stringify({
  revision: props.config.revision, content: content.value
})).length > 1024 * 1024)
const { dirty, confirmLeave, leavePending, markClean } = useUnsavedForm({
  snapshot: () => content.value,
  blocked: () => sending.value,
  askDiscard: props.access.confirm
})
markClean()
let disposed = false

function edit(value) {
  if (disposed || sending.value || leavePending.value || !props.access.active()) return
  content.value = value
  receipt.value = null
}

// 移除旧输入控件及其撤销记录，已处理的行不能通过撤销重新进入下一次提交。
function clearDraft() {
  if (editor.value?.textarea) editor.value.textarea.value = ''
  ++editorVersion.value
  content.value = ''
  receipt.value = null
  markClean()
}

watch(() => unref(props.access.denied), denied => {
  if (denied) clearDraft()
}, { flush: 'sync' })
onBeforeUnmount(() => {
  disposed = true
  clearDraft()
})

function focusLine(number) {
  const input = editor.value?.textarea
  if (!input || !receipt.value?.invalidLines.some(row => row.line === number)) return
  const lines = content.value.split('\n')
  const start = lines.slice(0, number - 1).reduce((sum, row) => sum + row.length + 1, 0)
  input.focus()
  input.setSelectionRange(start, start + lines[number - 1].length)
}

async function close() {
  if (leavePending.value || !(await confirmLeave()) || disposed || !props.access.active()) return
  clearDraft()
  emit('close')
}

const reasons = ['unsupportedScheme', 'invalidAddress', 'invalidPort', 'invalidCredentials', 'ambiguous', 'keyMismatch']
function readReceipt(data) {
  const { imported, existed, updated, invalid, invalidLines } = data
  if (![imported, existed, updated, invalid].every(n => Number.isSafeInteger(n) && n >= 0) ||
      imported + existed + invalid !== count.value || updated > existed ||
      !Array.isArray(invalidLines) || invalidLines.length !== Math.min(100, invalid)) throw new Error('Invalid import result')
  const lines = content.value.split('\n')
  const rejected = new Set()
  const issues = invalidLines.map(({ line, reason }) => {
    if (!Number.isSafeInteger(line) || line < 1 || line > lines.length || rejected.has(line) ||
        !isEntry(lines[line - 1]) || !reasons.includes(reason)) throw new Error('Invalid import issue')
    rejected.add(line)
    return { line, reason }
  })
  return {
    summary: { imported, existed, updated, invalid, invalidLines: issues },
    remaining: invalid ? lines.map((value, i) => rejected.has(i + 1) ? value : '').join('\n') : ''
  }
}

async function submit() {
  if (!count.value || tooLarge.value || receipt.value || sending.value || leavePending.value || !props.access.active()) return
  const current = props.access.capture()
  sending.value = true
  try {
    const res = await importProxies(props.config.revision, content.value)
    if (disposed || !current()) return
    if (!successfulResponse(res)) throw res
    let result
    try {
      result = readReceipt(res.data)
      props.accept({ ...result.summary, config: res.data.config })
    } catch {
      clearDraft()
      feedback.warning(text('invalidReceipt'))
      return
    }
    if (disposed || !current()) return
    clearDraft()
    if (result.summary.invalid) {
      content.value = result.remaining
      receipt.value = result.summary
    } else {
      feedback.success(text('summary', result.summary))
      emit('close')
    }
  } catch (error) {
    if (disposed || !current()) return
    const code = responseCode(error)
    if (code === 401 || code === 403) {
      clearDraft()
      props.access.revoke()
    } else if (code === 409) {
      clearDraft()
      feedback.warning(text('conflict'))
      emit('conflict')
    } else if (code === 413) feedback.error(text('poolTooLarge'))
    else if (code === 400) feedback.error(text('invalid'))
    else showSaveError(t, error, { reloading: true })
  } finally {
    sending.value = false
  }
}
</script>

<style scoped>
.guide, .hint { font-size: 14px; line-height: 1.65; margin: 0 0 12px; overflow-wrap: anywhere; }
.hint { margin-block: 8px 14px; color: var(--ui-muted); font-size: 13px; }
.el-textarea :deep(textarea) { font-family: var(--el-font-family-monospace, monospace); line-height: 1.7; }
.issue {
  display: flex;
  width: 100%;
  padding: 10px 4px;
  color: var(--ui-text);
  fill: currentColor;
  background: none;
  cursor: pointer;
  gap: 16px;
  text-align: start;
  border: none;
  border-bottom: 1px solid var(--ui-border);
}
.issue strong { color: var(--el-color-danger); flex-shrink: 0; }
.issue:hover { background: var(--el-fill-color-light); }
</style>
