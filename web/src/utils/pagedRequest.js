import request from '@/api/request'
import { successfulResponse, readList } from '@/composables/useReadState'

const DEFAULT_EXPORT_PAGE_SIZE = 100

/**
 * Fetches a complete filtered result set through bounded server-side pages.
 * The first response fixes the expected total so concurrent inserts cannot
 * keep an export loop running indefinitely.
 */
export async function fetchAllPages(api, buildPayload, pageSize = DEFAULT_EXPORT_PAGE_SIZE) {
  if (!Number.isSafeInteger(pageSize) || pageSize <= 0) throw new TypeError('Invalid page size')
  const rows = []
  let page = 1
  let expectedTotal = null

  while (true) {
    const response = await request.post(api, buildPayload(page, pageSize))
    if (!successfulResponse(response)) throw new Error('Failed to fetch export page')
    const payload = response.data ?? response
    const pageRows = readList(response)
    if (expectedTotal === null) expectedTotal = payload.total
    if (!Number.isSafeInteger(expectedTotal) || expectedTotal < 0 || payload.total !== expectedTotal ||
        (payload.page != null && payload.page !== page) ||
        (payload.pageSize != null && payload.pageSize !== pageSize) ||
        pageRows.length !== Math.min(pageSize, expectedTotal - rows.length)) {
      throw new Error('Incomplete or changed export page')
    }
    rows.push(...pageRows)

    if (pageRows.length < pageSize || rows.length >= expectedTotal) break
    page += 1
  }

  return rows
}
