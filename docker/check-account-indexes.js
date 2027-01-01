// Run with mongosh against the existing CSCAN database before upgrading.
// Keep these keys and partial filters aligned with EnsureUserIndexes, RoleModel.EnsureIndexes and UserTokenModel.ensureTokenIndexes.
// Count on the server so account identifiers and token hashes never reach stdout.
const checks = [
  { collection: 'user', label: 'user.username', key: '$username' },
  { collection: 'user', label: 'user.role (superadmin)', match: { role: 'superadmin' }, key: null },
  { collection: 'role', label: 'role.name', key: '$name' },
  { collection: 'user_tokens', label: 'user_tokens.token_hash', key: '$token_hash' },
  {
    collection: 'user_tokens',
    label: 'user_tokens.active_token_slot',
    match: { status: 'enable', quota_slot: { $exists: true } },
    key: {
      user_id: { $ifNull: ['$user_id', null] },
      session_version: { $ifNull: ['$session_version', null] },
      quota_slot: '$quota_slot',
    },
  },
]

function checkAccountIndexes() {
  const collections = new Set(db.getCollectionNames())
  if (!checks.some(check => collections.has(check.collection))) {
    print('No CSCAN account collections found. Verify the database in the connection URI.')
    return 2
  }

  let conflicts = false
  for (const { collection, label, match, key } of checks) {
    if (!collections.has(collection)) {
      print(label + ': collection absent')
      continue
    }
    const result = db.getCollection(collection).aggregate([
      ...(match ? [{ $match: match }] : []),
      { $group: { _id: key, records: { $sum: 1 } } },
      { $match: { records: { $gt: 1 } } },
      { $count: 'groups' },
    ], { allowDiskUse: true }).toArray()
    const count = result[0]?.groups ?? 0
    print(label + ': ' + count + (count === 1 ? ' duplicate group' : ' duplicate groups'))
    if (count > 0) conflicts = true
  }
  return conflicts ? 1 : 0
}

let status
try {
  status = checkAccountIndexes()
} catch (error) {
  // An aggregation error may include document values. Report only its numeric code.
  const code = Number.isInteger(error.code) ? ' (MongoDB code ' + error.code + ')' : ''
  print('Account index check failed' + code + '. Verify read access and database availability.')
  status = 2
}
quit(status)
