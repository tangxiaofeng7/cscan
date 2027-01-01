import { onMounted, onUnmounted, ref } from 'vue'

const formatter = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai' })
let offset = 0
export const validServerTime = value => Number.isSafeInteger(value) && value > 0 && Number.isFinite(new Date(value).getTime())
export function syncShanghaiClock(serverTime) {
  if (!validServerTime(serverTime)) return
  offset = serverTime - Date.now()
  if (subscribers) refreshDay()
  else currentDay.value = shanghaiDate()
}
export const serverNow = () => Date.now() + offset
export const shanghaiDate = () => formatter.format(serverNow())
export const futureEvidence = date => date.toLocaleDateString('sv-SE') > shanghaiDate()

// Share one timer across all group notices, including the task editor.
const currentDay = ref(shanghaiDate())
let subscribers = 0
let timer
function refreshDay() {
  currentDay.value = shanghaiDate()
  clearTimeout(timer)
  timer = setTimeout(refreshDay, 86400000 - (serverNow() + 8 * 3600000) % 86400000)
}
export function useShanghaiDay() {
  onMounted(() => {
    if (++subscribers > 1) return
    refreshDay()
    document.addEventListener('visibilitychange', refreshDay)
    window.addEventListener('focus', refreshDay)
  })
  onUnmounted(() => {
    if (--subscribers > 0) return
    clearTimeout(timer)
    document.removeEventListener('visibilitychange', refreshDay)
    window.removeEventListener('focus', refreshDay)
  })
  return currentDay
}
