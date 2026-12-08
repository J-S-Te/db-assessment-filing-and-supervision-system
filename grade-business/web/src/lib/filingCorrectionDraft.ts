type FilingCorrectionDraft = { filingId: string; version: number; comment: string }
let draft: FilingCorrectionDraft | undefined

/**
 * 用途 在材料审阅导航到备案详情期间，把补正草稿暂存于当前页面内存。
 * 参数 next 为期待接收的备案、业务版本及补正原因。
 * 返回值 导航失败时可清理当前草稿的函数。
 */
export function stageFilingCorrectionDraft(next: FilingCorrectionDraft) {
  draft = next
  return () => { if (draft === next) draft = undefined }
}

/**
 * 用途 让所属备案详情一次性取得从材料审阅转入的补正草稿。
 * 参数 filingId 为详情当前加载的备案标识。
 * 返回值 属于该备案的草稿，未暂存时为空。
 */
export function takeFilingCorrectionDraft(filingId: string) {
  if (draft?.filingId !== filingId) return
  const current = draft
  draft = undefined
  return current
}
