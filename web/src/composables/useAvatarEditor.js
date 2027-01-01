import { onScopeDispose, ref } from 'vue'
import { feedback } from '@/utils/feedback'
import { useI18n } from 'vue-i18n'
import { successfulResponse } from './useReadState'
import { showSaveError } from '@/views/settings/saveFeedback'
import { uploadUserAvatar } from '@/api/auth'

// 每次上传只归属发起它的表单实例。删除、切换用户或关闭表单会使旧回执失效。
export function useAvatarEditor(currentForm) {
  const { t } = useI18n()
  const avatarUploading = ref(false)
  let generation = 0
  function invalidateUpload() {
    generation++
    avatarUploading.value = false
  }
  onScopeDispose(invalidateUpload)
  function clearAvatar() {
    invalidateUpload()
    const form = currentForm()
    if (form) form.avatar = ''
  }
  function handleAvatarBeforeUpload(file) {
    if (!['image/jpeg', 'image/png', 'image/gif', 'image/webp'].includes(file.type)) {
      feedback.error(t('user.avatarFormatError'))
      return false
    }
    if (file.size > 2 * 1024 * 1024) {
      feedback.error(t('user.avatarTooLarge'))
      return false
    }
    return !!currentForm()
  }
  async function handleAvatarUpload({ file }) {
    const form = currentForm()
    if (!form || !file) return
    const id = form.id
    const seq = ++generation
    const current = () => seq === generation && form === currentForm() && id === form.id
    avatarUploading.value = true
    try {
      const res = await uploadUserAvatar(file)
      if (!current()) return
      if (!successfulResponse(res) || typeof res.avatar !== 'string' || !res.avatar.trim()) {
        showSaveError(t, res, { fallback: 'user.avatarUploadFailed' })
        return
      }
      form.avatar = res.avatar
      feedback.success(t('user.avatarUploadSuccess'))
    } catch (error) {
      if (current()) showSaveError(t, error, { fallback: 'user.avatarUploadFailed' })
    } finally {
      if (seq === generation) avatarUploading.value = false
    }
  }
  return { avatarUploading, invalidateUpload, clearAvatar, handleAvatarBeforeUpload, handleAvatarUpload }
}
