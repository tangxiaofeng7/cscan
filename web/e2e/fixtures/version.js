import { readFileSync } from 'node:fs'

export const releaseVersion = readFileSync(new URL('../../../VERSION', import.meta.url), 'utf8').trim()
