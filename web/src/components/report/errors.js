export function reportFailure(error) {
  const code = error?.response?.status || error?.code
  if (Number(code) === 401 || ['Unauthorized', 'No authentication token'].includes(error?.message)) return 'error.sessionExpired'
  if (Number(code) === 403) return 'report.forbidden'
  if (Number(code) === 404) return 'report.notFound'
  if (Number(code) === 409) return 'report.versionMismatch'
  if (['ECONNABORTED', 'ETIMEDOUT', 408, 504].includes(code)) return 'report.timeout'
  return 'report.loadReportFailed'
}

function isErrorBody(file) {
  return file && file.size <= 65536 && /^(application\/(?:[\w.-]+\+)?json|text\/plain)\b/i.test(file.type)
}

// 下载接口按 Blob 接收，HTTP 200 的业务错误也必须按普通报告请求处理。
export async function checkDownloadResponse(file) {
  if (isErrorBody(file)) throw JSON.parse(await file.text())
}

export async function downloadError(error) {
  if (!error?.response) return error
  const { status, data } = error.response
  let msg = data?.msg
  if (isErrorBody(data)) {
    try {
      msg = JSON.parse(await data.text())?.msg
    } catch {
      // A proxy may send a plain-text response. Keep the HTTP status authoritative.
    }
  }
  return { code: status, msg }
}

export function downloadMessage(error, labels, t) {
  if (reportFailure(error) === 'report.timeout') return t('report.timeout')
  if (error?.code === 'ERR_NETWORK' || error?.message === 'Network Error') return t('error.networkError')
  const code = Number(error?.code)
  if (code === 422) {
    if (error.msg === '明细行数超出 Excel 限制，未生成文件') return labels.rowLimit
    if (error.msg === '报告中有文本超出 Excel 单元格长度限制，未生成文件') return labels.cellLimit
    return labels.workbookLimit
  }
  if (code === 429) return labels.rateLimit
  if (code >= 500) return t('error.serviceUnavailable')
  return t('report.exportFailed')
}
