import { getAssetTargetDetail } from '@/api/asset'
import { successfulResponse } from '@/composables/useReadState'

// 列表可能经过筛选或分页，核对单项目标时必须从详情读取同一编号。
export async function readInventoryTarget(targetId) {
  const response = await getAssetTargetDetail({ targetId })
  if (!successfulResponse(response)) {
    const code = response?.code === 0 ? response.data?.code : response?.code
    throw Object.assign(new Error('Target read failed'), { code })
  }
  // 基础资产重建的临时资料仅供展示，默认空值和归档状态不能用于确认写入。
  const { meta, missing } = response.data ?? {}
  if (missing !== undefined && missing !== false) throw new Error('Target persistence unconfirmed')
  if (!targetId || meta?.id !== targetId) throw new Error('Target mismatch')
  return meta
}
