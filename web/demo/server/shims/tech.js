// Demo shim for src/utils/tech.js: keeps name normalization but never points <img> at the
// backend icon endpoint, so tech tags render as text without a network request.
export { getTechName } from '../../../src/utils/tech.js'

export function techIconUrl() {
  return ''
}
