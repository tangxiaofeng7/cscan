import { onBeforeUnmount, shallowRef } from 'vue'
import request from '@/api/request'
import { useReadState } from '@/composables/useReadState'
import { useDashboardPolling } from './useDashboardPolling'

const metrics = ['cpu', 'memory', 'disk']

function nodeReadings(node, previous) {
  const { name, online, resources, sampledAt } = node
  if (typeof name !== 'string' || typeof online !== 'boolean' || !resources) throw new Error('Invalid resource node')
  const sameNode = previous?.name === name && previous.online && online
  const readings = metrics.map((key, index) => {
    const raw = resources[key + 'Percent']
    const value = online && Number.isFinite(raw) && raw >= 0 && raw <= 100 ? raw : null
    const tone = value == null ? 'unknown' : value >= 90 ? 'danger' : value >= 75 ? 'warning' : 'normal'
    // Worker 的心跳间隔长于轮询间隔，同一次心跳只记一个点。
    const prior = sameNode ? previous.readings[index].history : []
    let history = []
    if (value != null && sampledAt) {
      history = previous?.sampledAt === sampledAt ? prior.slice(0, -1) : prior.slice(-29)
      history.push(value)
    }
    return { key, value, tone, history, label: value == null ? '—' : Math.round(value) + '%' }
  })
  return { name, online, resources, sampledAt, readings }
}

export function useSystemResources() {
  const data = shallowRef(null)
  const state = useReadState()
  let pending, controller

  function refresh() {
    if (state.loading.value) return pending
    controller = new AbortController()
    pending = state.run(
      () => request.post('/dashboard/resources', {}, { silentError: true, timeout: 8000, signal: controller.signal }),
      ({ data: result }) => {
        const previous = new Map(data.value?.workers.map(node => [node.name, node]))
        data.value = {
          host: nodeReadings(result.host, data.value?.host),
          workers: result.workers.map(node => nodeReadings(node, previous.get(node.name))),
          workersUnavailable: result.workersUnavailable
        }
      },
      () => { data.value = null }
    )
    return pending
  }

  useDashboardPolling(refresh)
  onBeforeUnmount(() => controller?.abort())
  return { data, refresh, failed: state.failed }
}
