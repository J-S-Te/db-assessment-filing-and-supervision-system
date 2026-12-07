import {
  filingAuditScopeLabels, filingIssueDecisionLabels, filingIssueSourceLabels, filingIssueStatusLabels,
  filingRuleCheckLabels, filingRuleExecutionLabels, filingRuleReviewLabels, formatTime,
} from './domain.ts'
import type {
  FilingAuditCoverage, FilingAuditIssue, FilingRuleEvidence, FilingRuleReview,
} from './domain.ts'
import { issueReviewCitations } from './filingReviewEvidence.ts'
import type { reviewRows } from './filingReviewEvidence.ts'

type ExportRow = ReturnType<typeof reviewRows>[number]
type ExportContext = {
  title: string
  scope: string
  revision: number
  source?: 'deepseek' | 'local_rules'
  legacyReview?: FilingRuleReview
  coverage?: FilingAuditCoverage
}

const header = [
  '备案对象', '批注范围', '材料版本', '审核项', '记录类型', '状态', '来源',
  '批注内容', '原件出处', '人工结论', '人工备注', '审核人', '审核时间',
]

/**
 * 用途 将当前可见的审核结论和已保存意见整理为可下载的 CSV。
 * 参数 rows、unassigned 为页面已筛选的规则和未归属事项，context 为备案及批注范围。
 * 返回值 CSV 内容和文件名；没有审核记录时返回空。
 */
export function buildFilingReviewDownload(rows: readonly ExportRow[], unassigned: readonly FilingAuditIssue[],
  context: ExportContext,
) {
  const records: string[][] = []
  const ruleSource = context.source === 'deepseek' ? 'AI 规则级预审' : '规则预审'
  for (const { item, check, citations, issues } of rows) {
    if (check || item.review) {
      records.push([
        item.title, '规则结论', check ? filingRuleCheckLabels[check.status] : '',
        check ? ruleSource : '', check?.message ?? '',
        citations.map(formatCitation).join('\n'), ...savedRuleReview(item.review),
      ])
    }
    for (const issue of issues) records.push(issueCells(item.title, issue))
  }
  const titles = new Map(rows.map(({ item }) => [item.ruleId, item.title]))
  for (const subcheck of context.coverage?.subchecks ?? []) {
    records.push([
      titles.get(subcheck.ruleId) ?? subcheck.title, '子项回执',
      filingRuleExecutionLabels[subcheck.status] ?? subcheck.status, '本地核验',
      [subcheck.title, subcheck.message].filter(Boolean).join(' · '),
      (subcheck.evidence ?? []).map(evidence => formatCitation({ evidence })).join('\n'),
      '', '', '', '',
    ])
  }
  for (const issue of unassigned) records.push(issueCells('未归属到具体规则的事项', issue))
  for (const gap of context.coverage?.gaps ?? []) {
    records.push([
      titles.get(gap.subcheckRuleId ?? '') ?? '未归属到具体规则的事项', '覆盖缺口', '未完成', '覆盖缺口',
      gap.reason,
      [gap.fileName, gap.scopeId && filingAuditScopeLabels[gap.scopeId], gap.location].filter(Boolean).join(' · '),
      '', '', '', '',
    ])
  }
  if (context.legacyReview) {
    records.push(['系统信息和单位信息', '历史人工审核', '', '', '', '', ...savedRuleReview(context.legacyReview)])
  }
  if (!records.length) return

  const common = [context.title, context.scope, String(context.revision)]
  const lines = [csvRow(header), ...records.map(record => csvRow([...common, ...record]))]
  const base = [context.title, context.scope].filter(Boolean).join('-').replace(/[<>:"/\\|?*\u0000-\u001f]/gu, '-')
  return { text: '\ufeff' + lines.join('\r\n') + '\r\n', fileName: [...base].slice(0, 58).join('') + '-审核批注.csv' }
}

/**
 * 用途 输出单条问题及页面可见的完整证据和最近一次人工复核。
 * 参数 title 为问题所在的审核项，issue 为服务器返回的已发布问题。
 * 返回值 可写入 CSV 的问题字段。
 */
function issueCells(title: string, issue: FilingAuditIssue) {
  const { code, place, review } = issue
  const position = [...new Set([code, place].filter(Boolean))].join(' · ')
  const references = issueReviewCitations(issue).map(formatCitation)
  return [
    title, '逐条问题', filingIssueStatusLabels[issue.status], filingIssueSourceLabels[issue.source], issue.message,
    [position, ...references].filter(Boolean).join('\n'),
    review ? filingIssueDecisionLabels[review.decision] : '', review?.remark ?? '',
    review?.reviewer ?? '', review?.reviewedAt ? formatTime(review.reviewedAt) : '',
  ]
}

/**
 * 用途 输出审核人已经保存的规则级意见。
 * 参数 review 为服务器返回的最新规则意见，可为空。
 * 返回值 结论、备注、审核人和时间四列。
 */
function savedRuleReview(review?: FilingRuleReview) {
  return review ? [filingRuleReviewLabels[review.status], review.remark, review.reviewer, formatTime(review.reviewedAt)]
    : ['', '', '', '']
}

/**
 * 用途 将证据或人工查阅范围表示为可离线查找的原件位置。
 * 参数 citation 为页面可见的引文及可选查阅提示。
 * 返回值 文件、范围、位置和引文组成的文本。
 */
function formatCitation({ evidence, label }: { evidence: FilingRuleEvidence; label?: string }) {
  return [label, evidence.fileName, evidence.scopeId && filingAuditScopeLabels[evidence.scopeId],
    evidence.location, evidence.quote].filter(Boolean).join(' · ')
}

/**
 * 用途 为 Excel 兼容的 CSV 处理引号、逗号、换行和可能被当成公式的文本。
 * 参数 cells 为同一行的文本单元格。
 * 返回值 已引用且公式起始字符已转为文本的 CSV 行。
 */
function csvRow(cells: readonly string[]) {
  return cells.map(value => {
    const safe = /^(?:[\t\r\n]|\s*[=+@-])/u.test(value) ? "'" + value : value
    return '"' + safe.replaceAll('"', '""') + '"'
  }).join(',')
}
