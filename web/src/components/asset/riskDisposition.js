import { useI18n } from 'vue-i18n'
import { updateVulStatus } from '@/api/asset'
import request from '@/api/request'
import { feedback } from '@/utils/feedback'

// 返回值仅表示是否需要刷新列表。无回执或写入中断时，不能把刷新当作提交成功。
export function useRiskDisposition() {
  const { t } = useI18n()

  return async function saveDisposition({ id, current }, decision) {
    if (!current()) return false
    const { status, ...fields } = decision
    let result
    try {
      const response = await updateVulStatus({ ids: [id], ...decision })
      result = response?.code === 0 && response.data !== undefined ? response.data : response
    } catch (error) {
      if (error?.sessionExpiredHandled) return false
      result = { code: error?.response?.status }
    }
    if (!current()) return false
    if (Number.isInteger(result?.code) && result.code >= 400 && result.code < 500 && result.code !== 408) {
      feedback.error(t(result.code === 403 ? 'error.forbidden' : 'vul.statusUpdateFailed'))
      return false
    }
    if (result?.code === 0 && result.updated === 1) {
      feedback.success(t('vul.statusUpdated', { count: 1 }))
      return true
    }

    // 仅明确的零条更新需要回读。正式处置的依据也必须与本次提交一致。
    if (result?.code === 0 && result.updated === 0) {
      const response = await request.post('/vul/detail', { id }, { silentError: true }).catch(() => null)
      if (!current()) return false
      const row = response?.data
      if (response?.code === 0 && row?.id === id && row.status === status &&
          Object.entries(fields).every(([key, value]) => (row.disposition?.[key] ?? '') === value)) {
        const label = status === 'fixed' ? 'statusFixed' : status === 'open' ? 'statusOpen' : status
        feedback.info(t('vul.statusAlready', { status: t('vul.' + label) }))
        return true
      }
    }
    feedback.warning(t('vul.statusUnconfirmed'))
    return true
  }
}
