import { ref } from 'vue'
import { checkProxyNodes, getProxyStatus } from '@/api/proxy'
import { responseCode } from './saveFeedback'
import { validLinks } from './proxyLinks'

const count = value => Number.isSafeInteger(value) && value >= 0

// readStatuses 只接受与当前节点对应的合法结果，无法识别的内容不能被当成可用。
function readStatuses(list, ids) {
  if (!Array.isArray(list)) throw new TypeError('Invalid proxy statuses')
  const statuses = {}
  for (const status of list) {
    if (!status || !ids.includes(status.nodeId) || typeof status.ok !== 'boolean' ||
        typeof status.checkedAt !== 'string' || Number.isNaN(Date.parse(status.checkedAt)) ||
        (status.ok ? !count(status.latencyMs) : typeof status.error !== 'string' || !status.error) || !validLinks(status)) {
      throw new TypeError('Invalid proxy status')
    }
    statuses[status.nodeId] = status
  }
  return statuses
}

function pick(source, ids) {
  return Object.fromEntries(Object.entries(source).filter(([id]) => ids.includes(id)))
}

// alive 返回 false 时丢弃在途结果，避免权限变更后旧结果重新出现。
export function useProxyStatus() {
  const statuses = ref({})
  const failed = ref(0)
  const checking = ref(false)
  let generation = 0

  async function load(ids, alive = () => true) {
    const current = ++generation
    statuses.value = pick(statuses.value, ids)
    failed.value = 0
    if (!ids.length || !alive()) return true
    try {
      const res = await getProxyStatus()
      if (current !== generation || !alive()) return false
      statuses.value = readStatuses(res?.data?.list, ids)
      return true
    } catch (error) {
      if (current === generation && alive()) failed.value = responseCode(error) || 500
      return false
    }
  }

  // check 检测节点并并入结果；失败时返回状态码，由页面提示。同一时间只接受一次检测。
  async function check(ids, alive = () => true) {
    if (checking.value) return 0
    checking.value = true
    try {
      const res = await checkProxyNodes(ids)
      if (!alive()) return 0
      const checked = readStatuses(res?.data?.list, ids)
      // 切换页签时发出的旧状态请求可能晚于刚完成的检测返回。
      ++generation
      statuses.value = { ...statuses.value, ...checked }
      failed.value = 0
      return 0
    } catch (error) {
      return alive() ? responseCode(error) || 500 : 0
    } finally {
      checking.value = false
    }
  }

  // keep 丢弃已不在代理池中的节点的记录。
  function keep(ids) {
    ++generation
    statuses.value = pick(statuses.value, ids)
  }

  function clear() {
    ++generation
    statuses.value = {}
    failed.value = 0
  }

  return { statuses, failed, checking, load, check, keep, clear }
}
