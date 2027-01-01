// 扫描阶段目录：顺序与 Worker 执行一致，key 与后端 model.ProxyScanPhases 对应。
export const SCAN_PHASES = Object.freeze([
  'domainscan', 'portscan', 'portidentify', 'fingerprint', 'brutescan', 'dirscan', 'jsfinder', 'poc'
])
