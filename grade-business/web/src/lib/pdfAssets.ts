// PDF.js 资源由 vite.config.ts 按锁定版本随应用同源打包，升级依赖时同步更新此处版本号。
export const pdfAssetRoot = (import.meta.env?.BASE_URL || '/') + 'assets/review-pdf-6.5.438/'

/**
 * 用途 按需加载同源打包的 PDF.js 阅读器主模块。
 * 参数 无。
 * 返回值 PDF.js 模块命名空间；同时把工作线程指向同版本同源脚本。
 */
export async function loadPdfModule() {
  const pdf = await import(/* @vite-ignore */ pdfAssetRoot + 'pdf.mjs')
  pdf.GlobalWorkerOptions.workerSrc = pdfAssetRoot + 'pdf.worker.mjs'
  return pdf
}

/**
 * 用途 把 PDF.js 打开原件时的异常翻译成监管员能理解的提示。
 * 参数 error 为阅读器捕获的异常，读取其异常名与 HTTP 状态。
 * 返回值 接口未接入、文件无效、需要密码或通用失败对应的中文提示。
 */
export function pdfFailureText(error: unknown): string {
  const source = (error !== null && typeof error === 'object' ? error : {}) as { name?: unknown; status?: unknown }
  const name = typeof source.name === 'string' ? source.name : ''
  const status = typeof source.status === 'number' ? source.status : 0
  if (status === 403 || status === 404 || name === 'UnexpectedResponseException'
    || name === 'MissingPDFException') {
    return '原件预览接口尚未接入本环境，暂时无法查看报告原件。'
  }
  if (name === 'InvalidPDFException') return '报告原件不是有效的 PDF 文件，请在报告详情重新上传。'
  if (name === 'PasswordException') return '报告原件已加密，请先在上传前解除密码保护。'
  return '连接业务服务失败，请稍后重试。'
}
