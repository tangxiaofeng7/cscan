import request from './request'

export function getBrandingConfig(signal) {
  return request.post('/branding/config/get', undefined, { signal, timeout: 4000, silentError: true })
}

export function saveBrandingConfig(data) {
  return request.post('/branding/config/save', data, { silentError: true })
}
