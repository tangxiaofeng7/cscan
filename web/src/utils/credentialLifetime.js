export const durations = [7, 30, 90]

export function credentialExpired(row, now) {
  return row.status === 'expired' || (row.expiresAt > 0 && row.expiresAt * 1000 <= now)
}

// Both issuers accept seconds. Only an explicit permanent choice may send zero.
export function expirySeconds(choice, date) {
  const now = Math.floor(Date.now() / 1000)
  if (choice === 'permanent') return 0
  if (durations.includes(choice)) return now + choice * 86400
  if (choice !== 'custom' || !date) return null
  const value = Math.floor(new Date(date).getTime() / 1000)
  return Number.isSafeInteger(value) && value > now && value <= 253402300799 ? value : null
}
