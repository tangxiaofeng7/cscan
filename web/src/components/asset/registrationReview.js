export const registrationFields = ['assetAffiliation', 'responsiblePerson']

// Only current user-editable fields may be copied into the form or written back.
export function registrationValues(record) {
  return Object.fromEntries(registrationFields.map(key =>
    [key, typeof record?.[key] === 'string' ? record[key].trim() : '']))
}

export function hasRegistration(record) {
  return record?.registered === true || Object.values(registrationValues(record)).some(Boolean)
}

export function readRegistrationAdvice(result) {
  if (result?.code !== 0 || !Array.isArray(result.registrations)) return null
  const registrations = result.registrations.filter(entry =>
    typeof entry?.label === 'string' && entry.label.trim() && hasRegistration(entry.registration))
  const missing = Number.isSafeInteger(result.missing) && result.missing >= 0 ? result.missing : null
  const incomplete = result.incomplete !== false || missing === null ||
    registrations.length !== result.registrations.length || (!registrations.length && !missing)
  return { registrations, missing, incomplete }
}
