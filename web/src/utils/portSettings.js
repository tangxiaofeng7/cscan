// Only a user selection applies a preset. Hydration must preserve saved limits.
const presets = {
  '80,443,8080,8443': { targetTimeout: 60, probeTimeoutMs: 1000, workers: 50, retries: 2, rate: 3000 },
  top100: { targetTimeout: 120, probeTimeoutMs: 1000, workers: 50, retries: 2, rate: 3000 },
  top1000: { targetTimeout: 240, probeTimeoutMs: 1000, workers: 80, retries: 2, rate: 5000 },
  '1-65535': { targetTimeout: 900, probeTimeoutMs: 1000, workers: 120, retries: 2, rate: 10000 }
}

export function applyPortPreset(form, value) {
  if (!Object.hasOwn(presets, value)) return
  const preset = presets[value]
  form.portscanTargetTimeout = preset.targetTimeout
  form.portscanProbeTimeoutMs = preset.probeTimeoutMs
  form.portscanWorkers = preset.workers
  form.portscanRetries = preset.retries
  form.portscanRate = preset.rate
}

export function readPortSettings(saved, fallbackRate) {
  const settings = saved ?? {}
  return {
    portscanEnable: settings.enable ?? true,
    portscanTool: settings.tool ?? 'naabu',
    portscanRate: settings.rate ?? fallbackRate,
    ports: settings.ports ?? 'top100',
    portThreshold: settings.portThreshold ?? 100,
    scanType: settings.scanType ?? 'c',
    portscanTargetTimeout: settings.targetTimeout ?? settings.timeout ?? 60,
    portscanProbeTimeoutMs: settings.probeTimeoutMs ?? 1000,
    skipHostDiscovery: settings.skipHostDiscovery ?? false,
    excludeCDN: settings.excludeCDN ?? false,
    excludeHosts: settings.excludeHosts ?? '',
    portscanWorkers: settings.workers ?? 50,
    portscanRetries: settings.retries ?? 2,
    portscanWarmUpTime: settings.warmUpTime ?? 1,
    portscanVerify: settings.verify ?? false
  }
}

export function writePortSettings(form) {
  return {
    enable: form.portscanEnable,
    tool: form.portscanTool,
    rate: form.portscanRate,
    ports: form.ports,
    portThreshold: form.portThreshold,
    scanType: form.scanType,
    targetTimeout: form.portscanTargetTimeout,
    probeTimeoutMs: form.portscanProbeTimeoutMs,
    skipHostDiscovery: form.skipHostDiscovery,
    excludeCDN: form.excludeCDN,
    excludeHosts: form.excludeHosts,
    workers: form.portscanWorkers,
    retries: form.portscanRetries,
    warmUpTime: form.portscanWarmUpTime,
    verify: form.portscanVerify
  }
}
