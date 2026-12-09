/**
 * 用途 把文本内容作为文件交给浏览器下载。
 * 参数 filename 为建议文件名，content 为文件正文，mimeType 为内容类型。
 * 返回值 无；浏览器不支持对象 URL 时静默返回。
 */
export function downloadText(filename: string, content: string, mimeType = 'application/json;charset=utf-8') {
  if (typeof document === 'undefined' || typeof URL.createObjectURL !== 'function') return
  const blob = new Blob([content], { type: mimeType })
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  anchor.style.display = 'none'
  document.body.append(anchor)
  anchor.click()
  anchor.remove()
  setTimeout(() => URL.revokeObjectURL(url), 0)
}

/**
 * 用途 把批次或调用编号转换成可安全下载的文件名片段。
 * 参数 value 为服务端编号。
 * 返回值 只保留字母、数字、横线和下划线。
 */
export function safeDownloadPart(value: string) {
  return value.replace(/[^A-Za-z0-9_-]+/g, '_').slice(0, 80) || 'unknown'
}
