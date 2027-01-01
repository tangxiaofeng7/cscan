import { expect, test } from 'vitest'
import { readIssue, recordReadIssue } from '@/utils/taskRead'

test.each([
  { code: 'ECONNABORTED' }, { code: 'ETIMEDOUT' }, { code: 408 }, { code: 504 },
  { code: '408' }, { code: '504' }, { response: { status: 408 } }, { response: { status: 504 } }
])('记录读取单独识别超时，通用读取保持原返回值 %#', error => {
  expect(recordReadIssue(error)).toBe('timeout')
  expect(readIssue(error)).toBe('failed')
})

test.each([
  [{ code: 'ETIMEDOUT', response: { status: 403 } }, 'denied'],
  [{ code: 'ECONNABORTED', response: { status: 401 } }, 'expired'],
  [{ code: 504, message: 'Unauthorized' }, 'expired'],
  [{ code: 'ETIMEDOUT', response: { status: 404 } }, 'missing'],
  [{ code: 40001 }, 'missing'], [{ code: 500 }, 'failed'], [{ code: 503 }, 'failed'],
  [{ code: 'ERR_NETWORK' }, 'failed'], [new Error('Network Error'), 'failed'], [null, 'failed']
])('其他读取错误保留原判定，权限和会话错误优先 %#', (error, issue) => {
  expect(recordReadIssue(error)).toBe(issue)
})
