import type { Precheck } from './domain'
import { issueReviewCitations } from './filingReviewEvidence.ts'

/**
 * 用途 为待核范围复用同一字段的原文链接和缺证原因。
 * 参数 job 为预审核验结果，gapIndex 为本批待核范围下标。
 * 返回值 唯一对应的字段回执和可定位引用。同名多范围时保留材料入口。
 */
export function precheckGapReview(job: Precheck, gapIndex: number) {
  const gap = job.coverage?.gaps?.[gapIndex]
  if (!gap?.attachmentId) return
  const hasFieldReference = Boolean(gap.subcheckRuleId || gap.subcheckKey || gap.subcheckScopeKey)
  const matching = (job.coverage?.subchecks ?? []).flatMap((item, index) => {
    const relevant = hasFieldReference
      ? item.ruleId === gap.subcheckRuleId && item.key === gap.subcheckKey &&
        Boolean(gap.subcheckScopeKey) && item.scopeKey === gap.subcheckScopeKey
      : gap.reason === item.message || gap.reason.startsWith(item.title + '待人工核验')
    if (!relevant || item.status !== 'insufficient_evidence') return []
    const citations = (item.evidence ?? []).flatMap((evidence, evidenceIndex) =>
      evidence.attachmentId === gap.attachmentId && evidence.fileName === gap.fileName &&
      evidence.scopeId === gap.scopeId && (evidence.wordAnchor?.paragraph || evidence.pdfAnchor?.page) ? [{ evidence, evidenceIndex }] : [])
    if (!citations.length) return []
    const best = item.key.startsWith('filing_table_') && citations.filter(ref => ref.evidence.wordAnchor?.table).at(-1) ||
      citations.find(ref => ref.evidence.location === gap.location) || citations[0]
    if (!best) return []
    return [{ focus: [job.id, index, best.evidenceIndex].join(':'), message: item.message, evidence: best.evidence }]
  })
  if (matching.length === 1) return matching[0]
}

/**
 * 用途 从当前授权的预审批次解析逐项原文和问题卡核查链接。
 * 参数 job 为当前页面加载的预审结果，query 为来自内网页面的跳转参数。
 * 返回值 已验证的原文或待核位置，旧批次、错误索引或未知问题返回空。
 */
export function precheckFocusEvidence(job: Precheck | undefined, query: unknown) {
  if (!job || job.stale || (job.status !== 'succeeded' && job.status !== 'failed') ||
    typeof query !== 'string') return
  const parts = query.split(':')
  const [jobId, kind = '', key = '', index = ''] = parts
  if (jobId !== job.id) return
  if (parts.length === 3 && /^[0-9]+$/.test(kind) && /^[0-9]+$/.test(key)) {
    const evidence = job.coverage?.subchecks?.[Number(kind)]?.evidence?.[Number(key)]
    return evidence ? { evidence, reviewRange: false } : undefined
  }
  if (parts.length !== 4 || kind !== 'issue' || !key || !/^[0-9]+$/.test(index)) return
  const lists = [job.recommendation?.confirmedIssues, job.recommendation?.pendingIssues]
  const issue = lists.flatMap(list => list ?? []).find(item => item.issueId === key)
  return issue ? issueReviewCitations(issue)[Number(index)] : undefined
}
