// Only parse data. Historical workflows, Dockerfiles and Vite configurations
// must never be loaded as modules or executed by these checks.
export const actions = (job, action) => (job.steps ?? []).filter(s => s.uses?.startsWith(action + '@'))
export const imageJobs = release => Object.values(release.jobs).filter(job => actions(job, 'docker/build-push-action').length)
export const imageBuilds = job => actions(job, 'docker/build-push-action').map(step => step.with)
export const isNative = config => !config.platforms || config.platforms === 'linux/amd64'
export const webBuild = jobs => jobs.flatMap(imageBuilds).find(config => config.file === 'web/Dockerfile')
export const buildId = /^BUILD_TIME=\$\{\{\s*github\.run_id\s*\}\}$/m
export const nginxVersion = /^FROM nginx:\d+\.\d+(?:\.\d+)?-alpine\d+\.\d+\s*$/m

export function compatibleGo(module, dockerfile) {
  const required = module.match(/^go (\d+\.\d+(?:\.\d+)?)$/m)?.[1]
  const version = dockerfile.match(/^FROM golang:(\d+\.\d+(?:\.\d+)?)(?=[-\s@])/m)?.[1]
  if (!required || !version) throw new Error('Missing Go module or builder version')
  const minimum = required.split('.').slice(0, version.split('.').length).join('.')
  return version.localeCompare(minimum, 'en', { numeric: true }) >= 0
}

export function unbufferedAPI(nginx) {
  const config = nginx.replace(/#.*$/gm, '').replace(/\s+/g, ' ')
  const api = config.match(/location \/api\/ \{([^}]+)\}/)?.[1]
  if (!api) throw new Error('Missing nginx API location')
  return api.includes('proxy_buffering off;') && api.includes('proxy_request_buffering off;')
}

export function missingMinifier(config, manifest) {
  return /^\s*minify:\s*['"]terser['"]/m.test(config) &&
    !manifest.devDependencies?.terser && !manifest.dependencies?.terser
}

// Compose has both scalar and soft/hard forms for nofile. Evaluate
// the shipped defaults, without consulting a developer's local .env.
export function mongoLimits(service) {
  const { nofile } = service.ulimits ?? {}
  const soft = nofile?.soft ?? nofile
  const hard = nofile?.hard ?? nofile
  const memory = service.deploy?.resources?.limits?.memory ?? service.mem_limit
  return {
    files: Number.isSafeInteger(soft) && Number.isSafeInteger(hard) && soft >= 64000 && hard >= soft,
    memory: /^\$\{CSCAN_MONGO_MEM_LIMIT:-[1-9]\d*[mMgG][bB]?\}$/.test(memory)
  }
}
