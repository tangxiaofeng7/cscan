import { ref, reactive, computed } from 'vue'
import logo from '../../public/logo.svg'

// Offline equivalents of the small store APIs used by the shared components.
export const DEFAULT_LOGO = logo
export const DEFAULT_TITLE = 'CSCAN'
export const theme = reactive({ isDark: true })
export const useThemeStore = () => theme
export const lastUpdate = ref(Date.now())
const GB = 2 ** 30
const readings = ([cpu, memory, disk], i, online = true) => ({
  resources: {
    cpuCores: 8,
    memoryUsed: (Math.round((memory.at(-1) * 16) / 10) * GB) / 10,
    memoryTotal: 16 * GB,
    diskTotal: 200 * GB,
    diskFree: (100 - disk) * 2 * GB,
    uptimeSeconds: 21 * 86400 + 10 * 3600 - i * 3600
  },
  readings: [cpu, memory, [disk - 2, disk - 2, disk - 1, disk - 1, disk - 1, disk, disk, disk, disk]].map(
    (history, j) => {
      if (!online) return { key: ['cpu', 'memory', 'disk'][j], value: null, history: [], label: '—', tone: 'unknown' }
      const value = history.at(-1)
      return {
        key: ['cpu', 'memory', 'disk'][j],
        value,
        history,
        label: value + '%',
        tone: value >= 90 ? 'danger' : value >= 75 ? 'warning' : 'normal'
      }
    }
  )
})
// The table and dashboard share a session, including samples and paused workers.
function series(value, offset) {
  return Array.from({ length: 13 }, (_, i) =>
    i === 12 ? value : value + Math.round(6 * Math.sin((i + offset) * 1.3) + 4 * Math.cos(i * 3 + offset))
  )
}
const seed = [
  // CPU, RAM, disk, completed tasks, active tasks, concurrency
  [36, 52, 44, 126, 3, 8],
  [18, 41, 37, 97, 2, 6],
  [64, 72, 58, 211, 5, 8],
  [48, 64, 36, 164, 4, 8],
  [26, 29, 52, 106, 2, 6],
  [55, 46, 31, 193, 5, 8],
  [31, 42, 45, 113, 3, 8],
  [24, 38, 40, 98, 2, 6]
]
export const workers = ref(
  seed.map(([cpu, ram, disk, done, active, limit], i) => {
    const at = lastUpdate.value - i * 1000
    return {
      id: i + 1,
      name: 'worker-0' + (i + 1),
      ip: '192.0.2.' + (i + 11),
      at,
      done,
      active,
      limit,
      online: true,
      baseline: { cpu, ram },
      disk,
      cpu: series(cpu, i),
      ram: series(ram, i + 5),
      events: [
        { at, zh: '已更新资源用量', en: 'Resource sample recorded' },
        { at: at - 60000, zh: '队列状态正常', en: 'Queue healthy' },
        { at: at - 120000, zh: '节点在线', en: 'Worker online' }
      ]
    }
  })
)
const hostCpu = ref([12, 23, 27, 18, 22, 24, 21, 26, 20, 33, 25, 28])
const hostRam = ref([35, 34, 35, 38, 32, 39, 37, 37, 40, 38, 42, 42])
export const nodes = computed(() =>
  workers.value.map(({ name, cpu, ram, disk, online, at, active, id }) => ({
    name,
    online,
    sampledAt: at,
    active: online ? active : 0,
    ...readings([cpu, ram, disk], id, online)
  }))
)
export function refresh() {
  lastUpdate.value = Date.now()
  const series = (values, base) => [...values.slice(1), Math.round(base + Math.random() * 12)]
  hostCpu.value = series(hostCpu.value, 22)
  hostRam.value = series(hostRam.value, 36)
}
const data = computed(() => ({
  host: { name: 'cscan-main', sampledAt: lastUpdate.value, ...readings([hostCpu.value, hostRam.value, 34], 0) },
  workers: nodes.value
}))
export function useSystemResources() {
  return { data, failed: false, refresh }
}
