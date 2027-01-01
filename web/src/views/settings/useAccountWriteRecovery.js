import { computed, ref } from 'vue'
import { responseCode } from './saveFeedback'

// Account writes return BaseResp directly or inside a second business envelope.
export function accountWriteSucceeded(response) {
  return response?.code === 0 && (response.data === undefined || response.data?.code === 0)
}

// Only explicit refusals can be corrected without checking for a completed write.
export async function accountWrite(send) {
  let response
  try {
    response = await send()
    if (accountWriteSucceeded(response)) return { response, ok: true }
  } catch (error) {
    response = error
  }
  const code = responseCode(response)
  const refused = Number.isInteger(code) && code >= 400 && code < 500 && code !== 408
  return { response, conflict: code === 404 || code === 409, uncertain: !refused }
}

export function accountNameState(rows, key, name, total = rows.length) {
  const valid = rows.every(row => typeof row?.[key] === 'string' && row[key].trim() &&
    typeof row.id === 'string' && row.id.trim())
  if (!valid || new Set(rows.map(row => row.id)).size !== rows.length) return 'failed'
  if (rows.some(row => row[key].trim() === name)) return 'found'
  return total === rows.length ? 'absent' : 'failed'
}

// Keep only the affected names across drawer closes. Never retain the submitted
// payload. Rechecking an edit cannot give its stale fields a new version.
export function useAccountWriteRecovery({ access, form, key, locale, reload, lookup }) {
  const names = ref(new Map())
  const edit = ref('')
  const checking = ref(false)
  const released = ref('')
  const name = computed(() => form.value[key]?.trim() ?? '')
  const issue = computed(() => form.value.id ? edit.value : names.value.get(name.value))
  const blocked = computed(() => !!issue.value || checking.value)
  const message = computed(() => {
    const zh = locale.value === 'zh-CN'
    if (checking.value) return zh ? '正在核对最新记录…' : 'Checking the latest records…'
    if (!issue.value) {
      if (!form.value.id && released.value && name.value === released.value) {
        return zh ? '未查到同名记录。请核对草稿后手动提交。' : 'No matching name was found. Review your draft before submitting.'
      }
      return ''
    }
    if (issue.value === 'failed') return zh
      ? '未能核实最新记录。草稿已保留，请重新核对。'
      : 'Could not verify the latest records. Your draft is kept. Check again.'
    if (form.value.id) return zh
      ? '此草稿已停止提交。请核对输入，关闭后从最新列表重新打开记录。'
      : 'This draft cannot be resubmitted. Review your changes, close it and reopen the record from the refreshed list.'
    if (issue.value === 'found') return zh
      ? '已有同名记录。请关闭后核对列表，或改用其他名称。'
      : 'A record with this name exists. Close and review the list, or choose another name.'
    return zh
      ? '创建结果未确认。请再次核对，确认没有同名记录后再提交。'
      : 'Creation is unconfirmed. Check again for a matching name before resubmitting.'
  })

  function open() {
    edit.value = ''
    released.value = ''
  }
  function clear() {
    open()
    checking.value = false
    names.value.clear()
  }

  // A later refresh may reveal a write that was still pending during the check.
  function observe(rows) {
    for (const row of rows) {
      const value = row[key]
      if (value && (names.value.has(value) || value === released.value)) names.value.set(value, 'found')
    }
  }

  async function checkAgain(manual = true) {
    const current = access.capture()
    if (!current() || !issue.value || checking.value) return
    const editing = !!form.value.id
    const submitted = name.value
    checking.value = true
    let state = 'failed'
    try {
      const reads = await reload()
      if (!current() || !reads || !reads.every(Boolean)) return
      state = editing ? 'review' : await lookup(submitted, current)
    } catch (error) {
      if (current() && [401, 403].includes(responseCode(error))) access.revoke()
    } finally {
      if (current()) {
        if (editing) edit.value = state
        else if (manual && state === 'absent') {
          names.value.delete(submitted)
          released.value = submitted
        } else names.value.set(submitted, state)
        checking.value = false
      }
    }
  }

  function recover(submitted) {
    released.value = ''
    if (form.value.id) edit.value = 'review'
    else names.value.set(submitted, 'unconfirmed')
    return checkAgain(false)
  }

  return { blocked, checking, message, open, clear, observe, recover, checkAgain }
}
