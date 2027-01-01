const builtInNames = new Set(['superadmin', 'admin', 'user'])

// Translate only the original defaults. Administrators can rename built-in roles too.
export function roleText(t, role, field = 'displayName') {
  const value = role[field] || ''
  if (role.isBuiltIn === false || !builtInNames.has(role.name)) return value
  const key = `roleManagement.defaults.${role.name}.${field}`
  if (!value && field === 'displayName') return t(key)
  return value === t(key, {}, { locale: 'zh-CN' }) ? t(key) : value
}
