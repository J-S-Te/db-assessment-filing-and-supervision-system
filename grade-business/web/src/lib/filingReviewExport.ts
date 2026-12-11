import { auditCheckpointLabel, localizeAuditCheckpointText } from './filingAuditCheckpointLabels.ts'
import {
  filingAuditScopeLabels, filingIssueDecisionLabels, filingIssueSourceLabels, filingIssueStatusLabels,
  filingRuleCheckLabels, filingRuleExecutionLabels, filingRuleReviewLabels, formatTime,
} from './domain.ts'
import type {
  FilingAuditCoverage, FilingAuditIssue, FilingAuditQualityFinding, FilingAuditSubcheck, FilingRuleEvidence, FilingRuleReview,
} from './domain.ts'
import { filingReviewRuleId, hasPhysicalFilingLocation, issueReviewCitations, sameFilingCitationPosition } from './filingReviewEvidence.ts'
import type { reviewRows } from './filingReviewEvidence.ts'

type ExportRow = ReturnType<typeof reviewRows>[number]
type ExportContext = {
  title: string
  scope: string
  revision: number
  source?: 'deepseek' | 'local_rules'
  legacyReview?: FilingRuleReview
  coverage?: FilingAuditCoverage
  compact?: boolean
  conclusionReviews?: Record<string, ConclusionReviewExport>
}

const header = [
  '备案对象', '批注范围', '材料版本', '审核项', '记录类型', '状态', '来源',
  '批注内容', '原件出处', '人工结论', '人工备注', '审核人', '审核时间',
]

type ReviewAttention = {
  publicationKey?: string
  ruleId?: string
  kind: 'receipt' | 'pending' | 'gap'
  label?: string
  message: string
  status?: FilingAuditSubcheck['status']
  evidence: FilingRuleEvidence[]
}

type PassedEntry = { label: string; details: Set<string>; evidence: FilingRuleEvidence[] }

export const filingReviewRiskLabels = {
  defect: '明确缺陷', pending: '待核实', passed: '已通过', not_applicable: '不适用',
}

export const filingQualityCategoryLabels = {
  text: '文字质量', business_description: '业务描述', system_description: '系统描述', classification: '定级准确性',
} as const
export type FilingReviewRisk = keyof typeof filingReviewRiskLabels

/**
 * 用途 判断逐条问题是否仍需处理，采用最近一次人工复核结论。
 * 参数 issue 为已发布的问题及其人工复核。
 * 返回值 明确缺陷、待核实，或无待处理风险。
 */
export function filingIssueRisk(issue: FilingAuditIssue): FilingReviewRisk | undefined {
  if (issue.review) return issue.review.decision === 'confirmed' ? 'defect' : undefined
  return issue.status === 'confirmed' ? 'defect' : 'pending'
}

/**
 * 用途 根据原子回执的有效状态确定批注分组。
 * 参数 entry 为已收口的回执或覆盖缺口。
 * 返回值 四类批注分组之一。
 */
export function filingAttentionRisk(entry: ReviewAttention): FilingReviewRisk {
  if (entry.status === 'issue_found') return 'defect'
  if (entry.status === 'not_applicable') return 'not_applicable'
  return entry.status === 'checked' ? 'passed' : 'pending'
}

/**
 * 用途 从同一批结果整理供审阅卡片和 CSV 共用的通过、问题及待核记录。
 * 参数 rows、unassigned、coverage 为当前范围的规则、独立问题及原子回执。
 * compact 为整批结果的展示口径，缩小附件范围时沿用。
 * 返回值 按业务规则归属并保留同一回执原件依据的展示数据。
 */
export function filingReviewPublication<Row extends ExportRow>(rows: readonly Row[], unassigned: readonly FilingAuditIssue[],
  coverage?: FilingAuditCoverage,
  compact = Boolean(coverage?.subchecks?.some(item => item.key.startsWith('core_')) ||
    coverage?.gaps?.some(gap => gap.subcheckKey && gap.subcheckScopeKey)),
) {
  const titles = new Map(coverage?.ruleExecutions?.map(rule => [rule.ruleId, rule.title]))
  for (const { item } of rows) titles.set(item.ruleId, item.title)
  const allIssues = mergeExportIssues([...rows.flatMap(row => row.issues), ...unassigned])
  const { subchecks, gaps, issues, locationOf } = settleFilingReviewCheckpoints(
    coverage?.subchecks ?? [], coverage?.gaps ?? [], allIssues,
  )
  const passed = subchecks.filter(item => item.status === 'checked')
  const visibleIssues = issues.filter(issue => issue.review || issue.source !== 'coverage' ||
    !gaps.some(gap => locationOf(gap) === locationOf(issue) && locationOf(gap) || matchesGapIssue(gap, issue)))
  const attention: ReviewAttention[] = []
  const additionalEvidence = new Map<FilingAuditIssue, FilingRuleEvidence[]>()
  const ruleTitle = (ruleId?: string) => titles.get(ruleId ?? '') ??
    (ruleId === 'carried_data' ? '承载数据准确性' : '未归属到具体规则的事项')

  for (const item of subchecks) {
    if (compact && item.status === 'checked') continue
    const ruleId = filingReviewRuleId(item.ruleId, item.key)
    const location = locationOf(item)
    const located = visibleIssues.filter(issue => location && locationOf(issue) === location)
    const owner = item.status === 'issue_found' ? confirmedReceiptOwner(item, located, visibleIssues, location) :
      located.find(issue => item.message && equalNote(issue.message, item.message)) ?? located[0] ??
      visibleIssues.find(issue => !issueCheckpointId(issue) && issue.ruleId === ruleId && !!item.message &&
        equalNote(issue.message, item.message) && Boolean(item.evidence?.length) &&
        sameEvidenceRange(issue.evidence, item.evidence))
    if (owner) {
      const refs = additionalEvidence.get(owner) ?? [...(owner.evidence ?? [])]
      for (const ref of item.evidence ?? []) {
        if (!refs.some(existing => samePublicationEvidence(existing, ref) && existing.quote === ref.quote)) refs.push(ref)
      }
      additionalEvidence.set(owner, refs)
      continue
    }
    const label = auditCheckpointLabel(item.key, item.title)
    if (!compact || item.status === 'issue_found' || item.status === 'not_applicable') {
      attention.push({ ruleId, kind: 'receipt', label, publicationKey: item.publicationKey,
        message: localizeAuditCheckpointText(item.message ?? ''),
        status: item.status, evidence: item.evidence ?? [] })
      continue
    }
    const gap = gaps.find(entry => location && locationOf(entry) === location ||
      !location && entry.subcheckRuleId === item.ruleId && entry.subcheckKey === item.key &&
      !!entry.subcheckScopeKey && entry.subcheckScopeKey === item.scopeKey &&
      !item.evidence?.some(ref => ref.attachmentId !== entry.attachmentId))
    if (gap && visibleIssues.some(issue => matchesGapIssue(gap, issue))) continue
    attention.push({ ruleId, kind: 'pending', label, publicationKey: item.publicationKey,
      message: localizeAuditCheckpointText(gap?.reason ?? item.message ?? '未完成'), status: item.status,
      evidence: item.evidence?.length ? item.evidence : gapEvidence(gap) })
  }
  for (const gap of gaps) {
    const location = locationOf(gap)
    const represented = subchecks.some(item => location && locationOf(item) === location ||
      !location && item.ruleId === gap.subcheckRuleId && item.key === gap.subcheckKey &&
      !!gap.subcheckScopeKey && gap.subcheckScopeKey === item.scopeKey &&
      !item.evidence?.some(ref => ref.attachmentId !== gap.attachmentId))
    if (represented || visibleIssues.some(issue => location && locationOf(issue) === location ||
      matchesGapIssue(gap, issue))) continue
    attention.push({ ruleId: filingReviewRuleId(gap.subcheckRuleId, gap.subcheckKey),
      kind: compact ? 'pending' : 'gap', publicationKey: gap.publicationKey,
      label: compact && gap.subcheckKey ? auditCheckpointLabel(gap.subcheckKey) : undefined,
      message: localizeAuditCheckpointText(gap.reason), evidence: gapEvidence(gap) })
  }
  const tableSixNotes = [
    ...issues.filter(issue => (issue.checkKey || issue.field) === 'filing_table_6_count').map(issue => issue.message),
    ...subchecks.filter(item => item.key === 'filing_table_6_count').map(item => item.message ?? ''),
    ...gaps.filter(gap => gap.subcheckKey === 'filing_table_6_count').map(gap => gap.reason),
  ].map(ruleSummaryLineKey).filter(Boolean)
  const summaries = new Map<string, { message: string; show: boolean }>()
  for (const { item, check } of rows) {
    const receipts = subchecks.filter(subcheck => filingReviewRuleId(subcheck.ruleId, subcheck.key) === item.ruleId)
    const represented = receipts.filter(subcheck => subcheck.status === 'checked')
      .map(subcheck => ruleSummaryLineKey(subcheck.message ?? '')).filter(Boolean)
    if (item.ruleId === 'object_number') represented.push(...tableSixNotes)
    const message = filingRuleSummaryText(check?.message ?? '', represented, check?.status === 'manual')
    const detail = visibleIssues.some(issue => filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) === item.ruleId) ||
      attention.some(entry => entry.ruleId === item.ruleId && entry.status !== 'checked')
    const settledManual = check?.status === 'manual' && receipts.length > 0 &&
      receipts.every(receipt => receipt.status === 'checked') && !detail &&
      !check.topologyComparisons?.some(comparison => comparison.status !== 'matched')
    const savedLegacySummary = !compact && check?.status !== 'manual' && hasSavedFilingRuleReview(item.review)
    const show = Boolean(!settledManual && check && message &&
      (check.status === 'pass' ? !compact : !detail || savedLegacySummary))
    summaries.set(item.ruleId, { message, show })
  }
  const passedGroups = filingReviewPassedGroups(rows, passed, ruleTitle)
  const publishedIssues = visibleIssues.map(issue => {
    const evidence = additionalEvidence.get(issue)
    return evidence ? { ...issue, evidence } : issue
  })
  const cards = filingReviewCards(rows, publishedIssues, attention, summaries, passedGroups, ruleTitle)
  const riskCounts = { defect: 0, pending: 0, passed: 0, not_applicable: 0 }
  riskCounts.passed = passedGroups.reduce((total, group) => total + group.entries.length, 0)
  for (const card of cards) {
    for (const risk of [...card.issues.map(filingIssueRisk), ...card.attention.map(filingAttentionRisk), card.summaryRisk]) {
      if (risk) riskCounts[risk]++
    }
  }
  const quality = coverage?.quality?.findings ?? []
  return { compact, visibleIssues: publishedIssues, attention, titles, ruleTitle, summaries, passedGroups, cards, riskCounts, quality }
}

/**
 * 用途 用已发布的逐条问题和待核回执补全大类卡片，并识别已收入通过汇总的空卡。
 * 参数 rows、issues、attention 为当前范围的规则与已发布事项，summaries、passedGroups、title 为规则摘要、通过汇总及标题查询。
 * 返回值 带分组、处理优先级和原件引用的卡片。历史事项可以独立显示。
 */
function filingReviewCards<Row extends ExportRow>(rows: readonly Row[], issues: readonly FilingAuditIssue[],
  attention: readonly ReviewAttention[], summaries: ReadonlyMap<string, { show: boolean; message: string }>,
  passedGroups: readonly { ruleId: string }[], title: (ruleId?: string) => string,
) {
  const rowsByRule = new Map(rows.map(row => [row.item.ruleId, row]))
  const pending = attention.filter(entry => entry.status !== 'checked')
  const issueRuleIds = issues.map(issue => filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field))
  const passed = new Set(passedGroups.map(group => group.ruleId))
  const ruleIds = new Set([...rowsByRule.keys(), ...issueRuleIds, ...pending.map(entry => entry.ruleId)])
  return [...ruleIds].flatMap(ruleId => {
    const row = ruleId === undefined ? undefined : rowsByRule.get(ruleId)
    const ruleIssues = issues.filter((_, index) => issueRuleIds[index] === ruleId)
    const ruleAttention = pending.filter(entry => entry.ruleId === ruleId)
    const summary = ruleId === undefined ? undefined : summaries.get(ruleId)
    const check = row?.check
    const substantiveReview = hasSavedFilingRuleReview(row?.item.review)
    const hasPassed = passed.has(ruleId ?? '')
    const topologyWork = check?.topologyComparisons?.some(comparison => comparison.status !== 'matched')
    const actionableReceipt = ruleAttention.some(entry => entry.status !== 'not_applicable')
    const hasNoWork = !substantiveReview && !ruleIssues.length && !actionableReceipt && !topologyWork
    const notApplicableOnly = hasNoWork && !hasPassed &&
      (check?.status === 'not_applicable' || !check && ruleAttention.length > 0)
    const emptySummary = check && !summary?.message
    if (emptySummary && !notApplicableOnly && !substantiveReview && !ruleIssues.length &&
      !ruleAttention.length && !hasPassed && !check.topologyComparisons?.length) return []
    const passedOnly = Boolean(row && (hasPassed || emptySummary) && hasNoWork && !notApplicableOnly && !summary?.show)
    const priority = filingReviewCardPriority(row, ruleIssues, ruleAttention, Boolean(summary?.show))
    const summaryRisk = filingReviewSummaryRisk(row, Boolean(summary?.show), ruleIssues, ruleAttention)
    return [{ ruleId, title: title(ruleId), row, issues: ruleIssues, attention: ruleAttention,
      passedOnly, notApplicableOnly, priority, summaryRisk }]
  })
}

/**
 * 用途 为无独立回执的历史规则保留实际审核结论。
 * 参数 row、showSummary 为规则及其摘要是否发布，issues、attention 为规则的独立结论。
 * 返回值 尚未由独立事项表示的规则级风险。
 */
function filingReviewSummaryRisk(row: ExportRow | undefined, showSummary: boolean,
  issues: readonly FilingAuditIssue[], attention: readonly ReviewAttention[],
): FilingReviewRisk | undefined {
  const check = row?.check
  const comparisons = check?.topologyComparisons ?? []
  const defect = row?.item.review?.status === 'fail' || showSummary && check?.status === 'fail' ||
    comparisons.some(entry => entry.status === 'different')
  const pending = showSummary && check?.status === 'manual' || comparisons.some(entry => entry.status === 'pending')
  const risk = defect ? 'defect' : pending ? 'pending' : check?.status === 'not_applicable' ? 'not_applicable' : undefined
  if (issues.some(issue => filingIssueRisk(issue) === risk) || attention.some(entry => filingAttentionRisk(entry) === risk)) return
  return risk
}

/**
 * 用途 决定工作台优先处理明确缺陷、待核事项或其他人工记录的次序。
 * 参数 row 为原规则及已保存意见，issues、attention 为公开事项，hasSummary 表示规则结论可见。
 * 返回值 从 0 开始的展示优先级，数值越小越优先。
 */
function filingReviewCardPriority(row: ExportRow | undefined, issues: readonly FilingAuditIssue[],
  attention: readonly ReviewAttention[], hasSummary: boolean,
) {
  const check = row?.check
  if (row?.item.review?.status === 'fail' || hasSummary && check?.status === 'fail' ||
    issues.some(issue => filingIssueRisk(issue) === 'defect') ||
    attention.some(entry => entry.status === 'issue_found') ||
    check?.topologyComparisons?.some(comparison => comparison.status === 'different')) return 0
  if (hasSummary && check?.status === 'manual' || issues.some(issue => filingIssueRisk(issue) === 'pending') ||
    attention.some(entry => entry.status !== 'not_applicable') ||
    check?.topologyComparisons?.some(comparison => comparison.status === 'pending')) return 1
  return 2
}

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
  const model = filingReviewPublication(rows, unassigned, context.coverage, context.compact)
  const { compact, visibleIssues, titles, ruleTitle } = model
  const unified = Array.isArray(context.coverage?.conclusions)
  for (const { item, check, citations } of rows) {
    const summary = model.summaries.get(item.ruleId)
    const saved = hasSavedFilingRuleReview(item.review) ? item.review : undefined
    const showSummary = Boolean(check && summary?.show && (!unified || check.status === "not_applicable"))
    if (showSummary || saved) {
      records.push([
        item.title, '规则结论', showSummary && check ? filingRuleCheckLabels[check.status] : '',
        showSummary ? ruleSource : '', showSummary ? (summary?.message ?? '') : '',
        showSummary ? citations.map(formatCitation).join('\n') : '', ...savedRuleReview(saved),
      ])
    }
  }
  if (compact || unified) {
    for (const group of model.passedGroups) {
      const notes = group.entries.map(entry => [entry.label, ...entry.details].join(' · '))
      const anchors = new Set(group.entries.flatMap(entry => entry.evidence.map(evidence => formatCitation({ evidence }))))
      records.push([group.title, '已通过汇总', '已通过', '原件核验',
        notes.join('\n'), [...anchors].filter(Boolean).join('\n'), '', '', '', ''])
    }
  }
  if (unified) {
    const findings = filingAuditConclusions(rows, unassigned, context.coverage, compact).conclusionList
    for (const finding of findings) {
      const review = context.conclusionReviews?.[finding.id]
      const status = finding.conclusion === 'defect' ? '发现明确缺陷' : auditConclusionLabels[finding.conclusion]
      records.push([
        ruleTitle(filingReviewRuleId(finding.ruleIds[0], finding.checkKey)),
        finding.quality ? '语义质量' : finding.conclusion === 'pending' ? '待核事项' : '逐条问题',
        status, finding.sources.join(' / '), [finding.title, finding.reason, finding.conflict].filter(Boolean).join(' · '),
        issueReviewCitations(finding).map(formatCitation).join('\n'),
        review ? conclusionReviewExportLabels[review.decision] : '', review?.remark ?? '',
        review?.reviewer ?? '', review?.reviewedAt ? formatTime(review.reviewedAt) : '',
      ])
    }
  } else {
    for (const issue of visibleIssues) records.push(issueCells(ruleTitle(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field)), issue))
  }

  for (const entry of model.attention) {
    if (unified && entry.status !== 'not_applicable') continue
    const anchor = entry.evidence.map(evidence => formatCitation({ evidence })).join('\n')
    const note = [entry.label, entry.message].filter(Boolean).join(' · ')
    if (entry.kind === 'receipt') {
      records.push([titles.get(entry.ruleId ?? '') ?? (entry.ruleId === 'carried_data' ? ruleTitle(entry.ruleId) : entry.label ?? ''),
        '子项回执', entry.status ? filingRuleExecutionLabels[entry.status] : '', '本地核验',
        note, anchor, '', '', '', ''])
    } else if (entry.kind === 'gap') {
      records.push([ruleTitle(entry.ruleId), '覆盖缺口', '未完成', '覆盖缺口', entry.message, anchor, '', '', '', ''])
    } else {
      records.push([ruleTitle(entry.ruleId), '待核事项', '待核实', '覆盖回执', note, anchor, '', '', '', ''])
    }
  }
  const qualitySources = [...model.visibleIssues, ...model.attention]
  for (const finding of unified ? [] : model.quality) {
    if (qualityFindingRepeatsAudit(finding, qualitySources)) continue
    const anchor = (finding.evidence ?? []).map(evidence => formatCitation({ evidence })).join('\n')
    records.push([
      filingQualityCategoryLabels[finding.category], '语义质量',
      finding.severity === 'defect' ? '发现明确缺陷' : '建议关注', 'AI 语义质量',
      finding.message, anchor, '', '', '', '',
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
 * 用途 归一摘要行的排版标记，便于识别已发布的同一句结论。
 * 参数 line 为原有规则说明或已归属的子项结论。
 * 返回值 忽略分行序号、状态标记及末尾标点的比较键。
 */
function ruleSummaryLineKey(line: string) {
  return line.normalize('NFKC').replace(/^\s*(?:\d+[.、)]\s*)?(?:【[^】]+】\s*)?/u, '')
    .replace(/\s+/gu, '').replace(/[。.!！]+$/u, '')
}

// 历史接口仍会返回已入库的旧摘要，使用相同的模板判定清理页面和下载。
const summaryPlaceholders = new Set([
  '原件内有独立事项需继续核实',
  '已复算最终等级等于业务信息和系统服务分项的较高值',
  '请核对原件中本项的实填内容',
  '目前无法确认引用位置或字段对应关系',
  '请核对原件中本项的实填内容;目前无法确认引用位置或字段对应关系',
  '请核对原件是否明确记载本检查项所需内容',
  '请核对原件中承担本系统数据安全管理职责的部门及分工',
  '已从本对象的实际原文核对字段',
])

/**
 * 用途 滤除历史批次中没有检查点及可定位原件的预审摘要占位。
 * 参数 issue 为存量的自动审核问题。
 * 返回值 无可核对内容的预审摘要待核为真。
 */
function isUnlocatedSummaryPlaceholder(issue: FilingAuditIssue) {
  return issue.source === 'summary' && issue.status === 'pending' && !issue.terminalFinding &&
    !issue.checkKey && !issue.field && !issue.code &&
    (!ruleSummaryLineKey(issue.message) || summaryPlaceholders.has(ruleSummaryLineKey(issue.message))) &&
    !issueReviewCitations(issue).some(({ evidence }) => evidence.attachmentId && hasPhysicalFilingLocation(evidence))
}

/**
 * 用途 清理正式摘要中的占位说明和已有独立归属的同一句结论。
 * 参数 message 为原有说明，represented 为已有结论比较键，removePlaceholders 表示待核摘要。
 * 返回值 保持顺序的实际业务结论。
 */
// checkpointLabelOnly 用途 过滤只有检查点编号和名称、没有实际结论的摘要行。
// 参数 line 为规则摘要的一行。
// 返回值 仅标签且不含结论词时为真。
function checkpointLabelOnly(line: string) {
  const text = line.trim()
  return /^R\d{2}(?:-\d{2})?\s+/u.test(text) &&
    !/一致|符合|不符合|已|核对|填写|缺失|不一致|待|应|为|是|否|通过|不通过|需|请|建议|等级|日期|得分/u.test(text)
}

function filingRuleSummaryText(message: string, represented: readonly string[], removePlaceholders = false) {
  const seen = new Set(represented)
  const lines = message.split(/\r?\n/u).flatMap(line => {
    const key = ruleSummaryLineKey(line)
    if (!key || key === '已核对本检查点的原件依据' || seen.has(key) ||
      removePlaceholders && summaryPlaceholders.has(key) || checkpointLabelOnly(line)) return []
    seen.add(key)
    return [line.trim()]
  })
  return localizeAuditCheckpointText(lines.join('\n'))
}

/**
 * 用途 将已通过的规则和子项按审核大类汇总并合并同职责的复述。
 * 参数 rows、passed、title 为规则、通过回执及大类名称查询。
 * 返回值 页面及 CSV 共用的大类、子项和实际引文。
 */
function filingReviewPassedGroups(rows: readonly ExportRow[], passed: readonly FilingAuditSubcheck[],
  title: (ruleId?: string) => string,
) {
  const groups = new Map<string, Map<string, PassedEntry>>()
  for (const { item, check, citations } of rows) {
    if (check?.status === 'pass') {
      addPassedEntry(groups, item.ruleId, item.title,
        filingRuleSummaryText(check.message ?? '', []), citations.map(citation => citation.evidence))
    }
  }
  for (const item of passed) {
    const ruleId = filingReviewRuleId(item.ruleId, item.key) ?? ''
    const label = /^(设备名称|设备数量|设备部署位置) · /u.test(item.title)
      ? item.title : passedCheckpointLabel(item.key, item.title)
    addPassedEntry(groups, ruleId, label, filingRuleSummaryText(item.message ?? '', []), item.evidence ?? [])
  }
  return [...groups].map(([ruleId, entries]) => ({ ruleId, title: title(ruleId), entries: [...entries.values()] }))
}

/**
 * 用途 合并同大类同业务子项的结论与原件出处。
 * 参数 groups、ruleId、label、note、evidence 分别为大类汇总、规则、子项名、结论和引文。
 * 返回值 无。相同出处及引文只记录一次。
 */
function addPassedEntry(groups: Map<string, Map<string, PassedEntry>>, ruleId: string,
  label: string, note: string, evidence: readonly FilingRuleEvidence[],
) {
  const group = groups.get(ruleId) ?? new Map<string, PassedEntry>()
  const entry = group.get(label) ?? { label, details: new Set<string>(), evidence: [] }
  for (const line of note.split(/\r?\n/u)) {
    const detail = line.trim()
    if (detail && detail !== label && !summaryPlaceholders.has(detail)) entry.details.add(detail)
  }
  for (const ref of evidence) {
    if (!entry.evidence.some(prior => sameFilingCitationPosition(prior, ref) && prior.quote === ref.quote)) entry.evidence.push(ref)
  }
  group.set(label, entry)
  groups.set(ruleId, group)
}

/**
 * 用途 合并已核通过的同职责子项名称，同时保留各份原件引用。
 * 参数 key、fallback 为检查点标识和原回执标签。
 * 返回值 导出使用的业务子项名称。
 */
function passedCheckpointLabel(key: string, fallback: string) {
  if (key === 'report_technology_usage' || key === 'form_report_technology_usage') {
    return 'R02-08 新技术新应用采用情况'
  }
  if (key === 'report_system_data_call') return 'R03-06 系统和数据调用'
  return auditCheckpointLabel(key, fallback)
}

/**
 * 用途 在同一原件中用当前日期回执代表旧链路的待核事项。
 * 参数 issue、subchecks 为带原件出处的问题和当前批次子项。
 * 返回值 同对象、同一日期检查点的重复待核时为真。
 */
function matchesDateSubcheck(issue: FilingAuditIssue, subchecks: readonly FilingAuditSubcheck[]) {
  const key = issue.checkKey ?? issue.field
  if (issue.ruleId !== 'classification_date' || issue.status !== 'pending' ||
    (key !== 'form_report_classification_date' && key !== 'form_report_commission_date')) return false
  const coreKey = key.replace('form_report_', 'core_')
  return subchecks.some(item => item.key === coreKey && item.ruleId === issue.ruleId &&
    sameEvidenceRange(issue.evidence, item.evidence))
}

type ExportGap = NonNullable<FilingAuditCoverage['gaps']>[number]
type ReviewRecord = FilingAuditSubcheck | FilingAuditIssue | ExportGap
type ReviewCheckpoint = {
  rule?: string
  field?: string
  scope?: string
  evidence: readonly FilingRuleEvidence[]
  publicationKey?: string
}
type ReviewCheckpointGroup = {
  checkpoint: ReviewCheckpoint
  rank: number
  subchecks: FilingAuditSubcheck[]
}
const conflictingOriginalNote = '同一原件中本项实填内容不一致，请核对所列原文'

/**
 * 用途 检查规则意见是否含已保存的人工结论或说明。
 * 参数 review 为当前审核记录中的规则级意见。
 * 返回值 有可展示的人工意见时为真。
 */
export function hasSavedFilingRuleReview(review?: FilingRuleReview) {
  return Boolean(review && (review.status !== 'pending' || review.remark?.trim()))
}

/**
 * 用途 对账当前批次和历史批次的同一对象检查点位置。
 * 参数 left、right 为两条候选记录的检查职责及原件依据。
 * 返回值 可证明同一登记范围或物理位置时为真。
 */
function sameReviewCheckpoint(left: ReviewCheckpoint, right: ReviewCheckpoint) {
  if (left.publicationKey && right.publicationKey) return left.publicationKey === right.publicationKey
  if (!left.rule || !left.field || left.rule !== right.rule || left.field !== right.field) return false
  if (!left.evidence.length || !right.evidence.length) return false
  if (left.scope && right.scope && left.scope !== right.scope) return false
  if (left.evidence.every(hasPhysicalFilingLocation) && right.evidence.every(hasPhysicalFilingLocation)) {
    return samePublicationEvidenceSet(left.evidence, right.evidence)
  }
  return Boolean(left.scope && left.scope === right.scope &&
    left.evidence.some(ref => right.evidence.some(other => ref.attachmentId && ref.attachmentId === other.attachmentId &&
      ref.fileName === other.fileName && (ref.scopeId ?? '') === (other.scopeId ?? ''))))
}

/**
 * 用途 确认候选引文位于同版本原件的同一位置及图像区域。
 * 参数 left、right 为可能指向同一检查点实填位置的引用。
 * 返回值 原件、物理锚点和全部已知区域一致时为真。
 */
function samePublicationEvidence(left: FilingRuleEvidence, right: FilingRuleEvidence) {
  if (!left.attachmentId || (left.kind ?? '') !== (right.kind ?? '') ||
    (left.visualRegionId ?? '') !== (right.visualRegionId ?? '')) return false
  const a = left.wordAnchor
  const b = right.wordAnchor
  // 同一单元格可以有多个段落。两边格位齐全时由格位判定，而非段落标签。
  const cellCoordinates = a?.table && a.row && a.column && b?.table && b.row && b.column
  return sameFilingCitationPosition(cellCoordinates ? { ...left, location: right.location } : left, right)
}

/**
 * 用途 比较同一事项的原件位置集合，允许双边引用顺序不同。
 * 参数 left、right 为两条记录各自的原件引用。
 * 返回值 两组引用都能对齐到相同的物理位置时为真。
 */
function samePublicationEvidenceSet(left: readonly FilingRuleEvidence[], right: readonly FilingRuleEvidence[]) {
  return left.every(ref => right.some(other => samePublicationEvidence(ref, other))) &&
    right.every(ref => left.some(other => samePublicationEvidence(ref, other)))
}

/**
 * 用途 找到已发布的同一事实，使问题回执仅提供原件出处。
 * 参数 item 为失败回执，located 为同位置问题，issues 为可见问题，group 为登记位置和回执。
 * 返回值 可以代表当前失败回执的唯一明确问题，独立事实不合并。
 */
function confirmedReceiptOwner(item: FilingAuditSubcheck, located: readonly FilingAuditIssue[],
  issues: readonly FilingAuditIssue[], group?: ReviewCheckpointGroup,
) {
  const note = item.message
  const evidence = item.evidence ?? []
  const confirmed = located.filter(issue => issue.status === 'confirmed')
  const sameFact = note ? confirmed.filter(issue => equalNote(issue.message, note)) : []
  if (sameFact.length === 1) return sameFact[0]
  if (note && evidence.length && evidence.every(hasPhysicalFilingLocation)) {
    const anchored = issues.filter(issue => issue.status === 'confirmed' && issue.ruleId === item.ruleId &&
      (!issueCheckpointId(issue) || issueCheckpointId(issue) === item.key) && equalNote(issue.message, note) &&
      issue.evidence?.every(hasPhysicalFilingLocation) && samePublicationEvidenceSet(issue.evidence, evidence))
    if (anchored.length === 1) return anchored[0]
  }
  // 旧批次以不同文字描述同一无键缺陷，只有唯一对账候选时沿用历史口径。
  if (!item.publicationKey && confirmed.length === 1 && !confirmed[0]?.publicationKey && !confirmed[0]?.occurrenceKey &&
    group?.subchecks.filter(entry => entry.status === 'issue_found').length === 1) return confirmed[0]
}

/**
 * 用途 从问题识别实际核验的检查点，兼容旧版请求键中的范围后缀。
 * 参数 issue 为当前批次或历史问题。
 * 返回值 可与相同职责的子项对账的检查点标识。
 */
function issueCheckpointId(issue: FilingAuditIssue) {
  const field = issue.checkKey || issue.field
  return issue.field && field?.startsWith(issue.ruleId + '.' + issue.field + '@') ? issue.field : field
}

/**
 * 用途 将后端状态映射到缺陷、通过、不适用、待核的优先级。
 * 参数 status 为逐条问题或覆盖回执的原始状态。
 * 返回值 越高表示越确定的业务结论。
 */
function checkpointRank(status?: FilingAuditSubcheck['status'] | FilingAuditIssue['status']) {
  if (status === 'issue_found' || status === 'confirmed') return 3
  if (status === 'checked') return 2
  if (status === 'not_applicable') return 1
  return 0
}

/**
 * 用途 在页面和 CSV 输出前只发布同一检查点位置的有效结论。
 * 参数 receipts、coverageGaps、allIssues 为同一范围的子项、缺口及机器或人工问题。
 * 返回值 收口后的回执、缺口、问题及位置查询。无法定位的独立结果沿用历史显示。
 */
function settleFilingReviewCheckpoints(receipts: readonly FilingAuditSubcheck[],
  coverageGaps: readonly ExportGap[], allIssues: readonly FilingAuditIssue[],
) {
  const locations = new Map<ReviewRecord, ReviewCheckpointGroup>()
  const groups = new Map<string, ReviewCheckpointGroup>()
  /**
   * 用途 把结果放入已证明的同一对象及原件位置。
   * 参数 record、checkpoint、rank 为结果、键证据及结论优先级。
   * 返回值 无。
   */
  const register = (record: ReviewRecord, checkpoint: ReviewCheckpoint, rank: number) => {
    let group = checkpoint.publicationKey ? groups.get(checkpoint.publicationKey) : undefined
    if (!group) {
      const matches = [...new Set(groups.values())].filter(entry => sameReviewCheckpoint(entry.checkpoint, checkpoint))
      group = (matches.length === 1 ? matches[0] : undefined) ?? {
        checkpoint, rank: 0, subchecks: [],
      }
      groups.set(checkpoint.publicationKey || String(groups.size), group)
    }
    group.rank = Math.max(group.rank, rank)
    locations.set(record, group)
    return group
  }

  for (const entry of receipts) {
    register(entry, { rule: entry.ruleId, field: entry.key, scope: entry.scopeKey,
      evidence: entry.evidence ?? [], publicationKey: entry.publicationKey }, checkpointRank(entry.status)).subchecks.push(entry)
  }
  const issues = allIssues.filter(issue => issue.review || issue.source === 'human' ||
    ruleSummaryLineKey(issue.message) && !isUnlocatedSummaryPlaceholder(issue) &&
      !matchesDateSubcheck(issue, receipts))
  for (const issue of issues) {
    if (issue.findingType === 'conflicting_original_values' || ruleSummaryLineKey(issue.message) === conflictingOriginalNote) continue
    register(issue, { rule: issue.ruleId, field: issueCheckpointId(issue),
      evidence: issue.evidence ?? [], publicationKey: issue.publicationKey },
      issue.review || issue.source === 'human' ? 0 : checkpointRank(issue.status))
  }
  for (const gap of coverageGaps) {
    if (ruleSummaryLineKey(gap.reason) === conflictingOriginalNote) continue
    const group = register(gap, { rule: gap.subcheckRuleId, field: gap.subcheckKey, scope: gap.subcheckScopeKey,
      evidence: gapEvidence(gap), publicationKey: gap.publicationKey }, 0)
    if (!gap.publicationKey && gap.subcheckScopeKey && !group.subchecks.length) {
      const prior = legacyGapSubcheck(gap, coverageGaps, receipts)
      const candidate = prior && locations.get(prior)
      if (candidate) locations.set(gap, candidate)
    }
  }
  /**
   * 用途 读取一条已登记记录所属的原子检查点。
   * 参数 record 为已参与对账的原始记录。
   * 返回值 同一物理检查点的分组，未登记时为空。
   */
  const locationOf = (record: ReviewRecord) => locations.get(record)
  const subchecks = receipts.filter(item => {
    const group = locationOf(item)
    if (!group || checkpointRank(item.status) < group.rank) return false
    if (!item.message?.trim() && item.status !== 'checked' &&
      !item.evidence?.some(hasPhysicalFilingLocation)) return false
    // 同一地点可以发现多个独立缺陷。相同事实的复述只采用首条回执。
    return group.subchecks.find(prior => prior.status === item.status &&
      (item.status !== 'issue_found' || equalNote(prior.message ?? '', item.message ?? ''))) === item
  })
  const keepIssues = issues.filter(issue => {
    if (issue.review || issue.source === 'human' || issue.status === 'confirmed') return true
    if (locationOf(issue)?.rank) return false
    if (issue.source !== 'summary') return true
    // 一些历史通过回执缺少原件字段，只有同一职责的无歧义原句可代表旧摘要。
    const same = subchecks.filter(item => item.ruleId === issue.ruleId && item.key === issueCheckpointId(issue))
    const receipt = same.length === 1 ? same[0] : undefined
    return receipt?.status !== 'checked' || !!receipt.evidence?.length ||
      !receipt.message || !equalNote(receipt.message, issue.message)
  })
  const gaps = coverageGaps.filter(gap => ruleSummaryLineKey(gap.reason) && !locationOf(gap)?.rank)
  return { subchecks, gaps, issues: keepIssues, locationOf }
}

/**
 * 用途 使用旧批次唯一登记范围为无原文子项补充可定位的缺口。
 * 参数 gap、gaps、receipts 为候选缺口和当前全部缺口与回执。
 * 返回值 无其他对象或行候选时可对账的唯一旧回执。
 */
function legacyGapSubcheck(gap: ExportGap, gaps: readonly ExportGap[], receipts: readonly FilingAuditSubcheck[]) {
  if (gaps.filter(entry => entry.subcheckRuleId === gap.subcheckRuleId && entry.subcheckKey === gap.subcheckKey &&
    entry.subcheckScopeKey === gap.subcheckScopeKey).length !== 1) return
  const candidates = receipts.filter(item => item.ruleId === gap.subcheckRuleId && item.key === gap.subcheckKey &&
    item.scopeKey === gap.subcheckScopeKey)
  return candidates.length === 1 && !candidates[0]?.publicationKey && !candidates[0]?.evidence?.length
    ? candidates[0] : undefined
}

/**
 * 用途 判定旧批次拆分的同一句结论是否和覆盖记录重合。
 * 参数 left、right 为已发布的结论或缺口原因。
 * 返回值 仅有排版标点或首尾空白差异时为真。
 */
function equalNote(left: string, right: string) {
  const key = (value: string) => value.normalize('NFKC').replace(/\s+/gu, '').replace(/[。.]$/u, '')
  return key(left) === key(right)
}

/**
 * 用途 对账重复的逐条问题和缺口，原件位置不同的独立事项继续保留。
 * 参数 gap 为覆盖缺口，issue 为已有逐条问题。
 * 返回值 同一检查点和原件范围时为真。
 */
function matchesGapIssue(gap: ExportGap, issue: FilingAuditIssue) {
  if ((gap.subcheckRuleId && issue.ruleId && gap.subcheckRuleId !== issue.ruleId) ||
    (gap.subcheckKey && issue.checkKey && gap.subcheckKey !== issue.checkKey) ||
    !equalNote(gap.reason, issue.message)) return false
  if (!gap.attachmentId) return !(issue.evidence?.length || issue.reviewLocations?.length)
  return issueReviewCitations(issue).some(({ evidence }) => evidence.attachmentId === gap.attachmentId &&
    (evidence.scopeId ?? '') === (gap.scopeId ?? '') &&
    (!gap.fileName || evidence.fileName === gap.fileName) &&
    (!gap.location || evidence.location === gap.location))
}

/**
 * 用途 匹配有同一物理出处的重复问题和子项回执。
 * 参数 left、right 为同一规则下待核对的两组证据。
 * 返回值 可以由同一原件位置代表时为真。
 */
function sameEvidenceRange(left: readonly FilingRuleEvidence[] = [], right: readonly FilingRuleEvidence[] = []) {
  return !left.length && !right.length || left.length > 0 && right.length > 0 &&
    left.every(a => right.some(b => sameFilingCitationPosition(a, b))) &&
    right.every(b => left.some(a => sameFilingCitationPosition(a, b)))
}

/**
 * 用途 合并同一事实的重复机器批注并保留各处引文。
 * 参数 issues 为规则和未归属区域中可见的问题。
 * 返回值 按原顺序输出的问题。已有人工意见的记录独立保留。
 */
function mergeExportIssues(issues: readonly FilingAuditIssue[]) {
  const positions = new Map<string, number>()
  const merged: FilingAuditIssue[] = []
  for (const issue of issues) {
    const key = issue.review || issue.source === 'human' ? undefined : issue.occurrenceKey
    const position = key ? positions.get(key) : undefined
    const prior = position === undefined ? undefined : merged[position]
    if (prior && position !== undefined) {
      const main = issue.status === 'confirmed' && prior.status !== 'confirmed' ? issue : prior
      merged[position] = {
        ...main,
        evidence: [...(prior.evidence ?? []), ...(issue.evidence ?? [])],
        reviewLocations: [...(prior.reviewLocations ?? []), ...(issue.reviewLocations ?? [])],
      }
    } else {
      if (key) positions.set(key, merged.length)
      merged.push(issue)
    }
  }
  return merged
}

/**
 * 用途 保留缺口自己的原件范围，供页面打开附件及 CSV 展示。
 * 参数 gap 为服务端记录的材料或字段缺口。
 * 返回值 原件范围引用，缺少任何位置线索时为空。
 */
function gapEvidence(gap?: ExportGap): FilingRuleEvidence[] {
  if (!gap || !gap.attachmentId && !gap.fileName && !gap.location) return []
  return [{ attachmentId: gap.attachmentId ?? '', fileName: gap.fileName ?? '', scopeId: gap.scopeId,
    location: localizeAuditCheckpointText(gap.location ?? ''), quote: '' }]
}

/**
 * 用途 输出单条问题及页面可见的完整证据和最近一次人工复核。
 * 参数 title 为问题所在的审核项，issue 为服务器返回的已发布问题。
 * 返回值 可写入 CSV 的问题字段。
 */
function issueCells(title: string, issue: FilingAuditIssue) {
  const { code, place, review } = issue
  const position = [...new Set([code && localizeAuditCheckpointText(code), place && localizeAuditCheckpointText(place)].filter(Boolean))].join(' · ')
  const references = issueReviewCitations(issue).map(formatCitation)
  return [
    title, '逐条问题', filingIssueStatusLabels[issue.status], filingIssueSourceLabels[issue.source], localizeAuditCheckpointText(issue.message),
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
    evidence.location, evidence.quote || (evidence.previewText ? "查阅摘录：" + evidence.previewText : "")].filter(Boolean).join(' · ')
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
export type QualityAuditSource = { message: string; evidence?: readonly FilingRuleEvidence[] }

/**
 * 用途 判断质量意见是否已由同一批次的审核问题覆盖，避免页面和 CSV 重复展示。
 * 参数 finding 为质量意见，sources 为当前批次的已发布问题和待核回执。
 * 返回值 原件引用重叠且结论文字相近时为真。
 */
export function qualityFindingRepeatsAudit(
  finding: FilingAuditQualityFinding,
  sources: readonly QualityAuditSource[],
) {
  const refs = finding.evidence ?? []
  if (!refs.length) return false
  return sources.some(source => {
    if (!qualityTextsOverlap(finding.message, source.message)) return false
    return refs.some(ref => (source.evidence ?? []).some(other => qualityEvidenceOverlap(ref, other)))
  })
}

/** 用途 归一质量意见与审核结论的文字，忽略排版和标点。 */
function qualityTextKey(text: string) {
  return text.normalize('NFKC').replace(/[\s\p{P}\p{S}]+/gu, '')
}

/** 用途 用包含关系或二元组重合度判断两条结论是否在说同一件事。 */
function qualityTextsOverlap(first: string, second: string) {
  const a = qualityTextKey(first), b = qualityTextKey(second)
  if (!a || !b) return false
  if (a === b || a.includes(b) || b.includes(a)) return true
  if (a.length < 8 || b.length < 8) return false
  const grams = (text: string) => {
    const set = new Set<string>()
    for (let index = 0; index < text.length - 1; index++) set.add(text.slice(index, index + 2))
    return set
  }
  const left = grams(a), right = grams(b)
  let common = 0
  for (const gram of left) if (right.has(gram)) common++
  return common * 2 / (left.size + right.size) >= 0.55
}

/** 用途 判断两条证据是否指向同一原件片段，允许段落写法有空格差异。 */
function qualityEvidenceOverlap(first: FilingRuleEvidence, second: FilingRuleEvidence) {
  if (first.attachmentId !== second.attachmentId) return false
  if (sameFilingCitationPosition(first, second)) return true
  const a = qualityTextKey(first.quote ?? ''), b = qualityTextKey(second.quote ?? '')
  return Boolean(a && b && (a.includes(b) || b.includes(a)))
}

export type AuditConclusionKind = 'defect' | 'pending' | 'attention' | 'conflict'
export type DesignationChange = 'new' | 'changed' | 'existing' | 'fixed'
export interface AuditConclusion {
  id: string
  domain: string
  domainLabel: string
  title: string
  conclusion: AuditConclusionKind
  reason: string
  conflict?: string
  blocker?: string
  carriedOver?: boolean
  relatedCount?: number
  blockedChecks?: string[]
  checkKey?: string
  scopeKey?: string
  change?: DesignationChange
  previousConclusion?: string
  evidence: FilingRuleEvidence[]
  reviewLocations?: FilingAuditIssue["reviewLocations"]
  sources: string[]
  ruleIds: string[]
  quality: boolean
}

export const auditConclusionLabels: Record<AuditConclusionKind, string> = {
  defect: '明确缺陷', pending: '待核实', attention: '建议关注', conflict: '结论冲突',
}

export const auditBlockerLabels: Record<string, string> = {
  object: '对象未确认', material: '材料未配对', evidence: '缺证据/位置', manual: '需人工核对', execution: '执行未完成', other: '其他待核',
}

/** 用途 为历史批次前端回退结论补上待核阻塞类型。 */
export type AttentionGrade = 'check' | 'text' | 'hint'

export const attentionGradeLabels: Record<AttentionGrade, string> = {
  check: '需核对',
  text: '文字修改',
  hint: '提示',
}

/** 用途 将建议关注分为需核对、文字修改和一般提示，避免文字类质量意见淹没业务问题。 */
export function auditAttentionGrade(finding: AuditConclusion): AttentionGrade | '' {
  if (finding.conclusion !== 'attention' || !finding.quality) return ''
  const text = finding.reason.replace(/\s/gu, '')
  if (/错别字|重复|语病|用词|标点|空格|语句|表述|缩写|大小写|连写|格式/u.test(text)) return 'text'
  if (/不一致|矛盾|冲突|不符|缺少|未说明|未填写|依据不足|无法确认|待核对/u.test(text)) return 'check'
  return 'hint'
}

export function auditFindingBlocker(finding: AuditConclusion) {
  if (finding.blocker && finding.blocker !== 'material') return finding.blocker
  const text = finding.reason.replace(/\s/gu, '')
  if (/超时|执行失败|模型未完成|未完成|中断|失败/u.test(text)) return 'execution'
  if (/同一定级对象|对象归属|对象名称|名称不同|实填名称不同/u.test(text)) return 'object'
  if (finding.blocker) return finding.blocker
  if (/暂未确认|双边材料|未提供|未上传|缺少材料|未取得|材料缺失/u.test(text)) return 'material'
  if (/引用位置|坐标|定位|不可读|无法确认|空白|未填写/u.test(text)) return 'evidence'
  if (/待人工|请核对|需人工|人工核验|人工复核|待确认/u.test(text)) return 'manual'
  return 'other'
}

const auditDomainRules: ReadonlyArray<readonly [string, readonly string[]]> = [
  ['unit', ['unit_information']],
  ['system', ['system_information', 'protection_level', 'classification_date', 'assets']],
  ['business', ['business_description', 'carried_data']],
  ['responsibility', ['responsible_person', 'responsible_entity', 'seals']],
  ['material', ['filing_certificate']],
]

/**
 * 用途 把规则问题、子项回执、语义质量和覆盖缺口归并成按审核域组织的统一结论。
 * 参数 rows、unassigned、coverage 与发布口径一致；compact 为是否使用整批范围。
 * 返回值 不含已通过明细的只读结论列表和按审核域分组。
 */
export function filingAuditConclusions<Row extends ExportRow>(rows: readonly Row[], unassigned: readonly FilingAuditIssue[],
  coverage?: FilingAuditCoverage, compact = false,
) {
  const model = filingReviewPublication(rows, unassigned, coverage, compact)
  if (Array.isArray(coverage?.conclusions)) {
    const issues = new Map([...unassigned, ...rows.flatMap(row => row.issues)]
      .map(issue => ["issue:" + issue.issueId, issue]))
    return summarizeAuditConclusions(coverage.conclusions.map(item => ({
      id: item.id, domain: item.domain, domainLabel: item.domainLabel,
      title: item.carriedOver && item.title === '上次已确认缺陷待复查' ? '历史审核发现待复查' :
        item.checkKey === 'topology_asset_count' && item.reason.startsWith('拓扑图与报告 R02 的图文表述需核对')
          ? auditCheckpointLabel('topology_visual_wording') : auditCheckpointLabel(item.checkKey, item.title),
      conclusion: item.conclusion as AuditConclusionKind,
      reason: item.carriedOver ? item.reason.replace(/^上次已确认(?:的)?缺陷/u, '历史审核发现') : item.reason,
      conflict: item.conflict,
      blocker: item.blocker, carriedOver: item.carriedOver, relatedCount: item.relatedCount,
      blockedChecks: item.blockedChecks, checkKey: item.checkKey, scopeKey: item.scopeKey, change: item.change,
      previousConclusion: item.previousConclusion,
      evidence: (item.evidence ?? []).map(ref => item.sources?.includes('覆盖缺口') &&
        ref.quote?.trim() === item.reason.trim() ? { ...ref, quote: '' } : ref),
      reviewLocations: item.reviewLocations ?? issues.get(item.id)?.reviewLocations,
      sources: item.sources?.map(source => item.carriedOver && source === '上次已确认' ? '历史审核' : source) ?? [],
      ruleIds: item.ruleIds ?? [], quality: Boolean(item.quality),
    })), model.riskCounts.passed, coverage.conclusionDiff)
  }
  const conclusions: AuditConclusion[] = []
  const seen = new Set<string>()
  const add = (finding: AuditConclusion) => {
    const key = finding.domain + '\x00' + finding.reason + '\x00' + finding.evidence.map(item => item.quote).join('|')
    if (seen.has(key)) return
    seen.add(key)
    conclusions.push(finding)
  }
  for (const issue of model.visibleIssues) {
    const risk = filingIssueRisk(issue)
    if (!risk) continue
    const ruleId = filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) ?? ''
    add({
      id: issue.issueId,
      ...conclusionDomain(ruleId),
      title: model.ruleTitle(ruleId),
      conclusion: risk === 'defect' ? 'defect' : 'pending',
      reason: localizeAuditCheckpointText(issue.message),
      evidence: issueReviewCitations(issue).map(citation => citation.evidence),
      sources: [filingIssueSourceLabels[issue.source]],
      ruleIds: [ruleId],
      quality: false,
    })
  }
  for (const entry of model.attention) {
    const risk = filingAttentionRisk(entry)
    if (risk === 'passed' || risk === 'not_applicable') continue
    const ruleId = entry.ruleId ?? ''
    add({
      id: 'attention:' + (entry.publicationKey ?? ruleId + ':' + entry.message),
      ...conclusionDomain(ruleId),
      title: model.ruleTitle(ruleId),
      conclusion: risk === 'defect' ? 'defect' : 'pending',
      reason: localizeAuditCheckpointText(entry.message || entry.label || '待核事项'),
      evidence: entry.evidence,
      sources: [entry.kind === 'gap' ? '覆盖缺口' : '覆盖回执'],
      ruleIds: [ruleId],
      quality: false,
    })
  }
  for (const finding of model.quality) {
    const duplicate = conclusions.find(item => qualityFindingRepeatsAudit(finding,
      [{ message: item.reason, evidence: item.evidence }]))
    if (duplicate) {
      duplicate.quality = true
      if (!duplicate.sources.includes('语义质量')) duplicate.sources.push('语义质量')
      continue
    }
    const domain = finding.category === 'business_description' ? conclusionDomain('business_description')
      : finding.category === 'system_description' ? conclusionDomain('system_information')
        : finding.category === 'classification' ? conclusionDomain('protection_level') : conclusionDomain('')
    add({
      id: 'quality:' + finding.category + ':' + finding.message,
      ...domain,
      title: filingQualityCategoryLabels[finding.category],
      conclusion: finding.severity === 'defect' ? 'defect' : 'attention',
      reason: finding.message,
      evidence: finding.evidence ?? [],
      sources: ['语义质量'],
      ruleIds: [],
      quality: true,
    })
  }
  const merged: AuditConclusion[] = []
  for (const finding of conclusions) {
    const prior = merged.find(item => item.domain === finding.domain &&
      qualityTextsOverlap(item.reason, finding.reason) &&
      (item.evidence.length === 0 && finding.evidence.length === 0 ||
        item.evidence.some(ref => finding.evidence.some(other => qualityEvidenceOverlap(ref, other)))))
    if (!prior) {
      merged.push(finding)
      continue
    }
    prior.quality = prior.quality || finding.quality
    for (const source of finding.sources) if (!prior.sources.includes(source)) prior.sources.push(source)
    for (const ref of finding.evidence) {
      if (!prior.evidence.some(other => qualityEvidenceOverlap(ref, other))) prior.evidence.push(ref)
    }
    if (conclusionRank[finding.conclusion] < conclusionRank[prior.conclusion]) prior.conclusion = finding.conclusion
  }
  const order = new Map(auditDomainRules.map(([domain], index) => [domain, index]))
  merged.sort((left, right) => (order.get(left.domain) ?? 99) - (order.get(right.domain) ?? 99) ||
    conclusionRank[left.conclusion] - conclusionRank[right.conclusion])
  return summarizeAuditConclusions(merged, model.riskCounts.passed, coverage?.conclusionDiff)
}

const conclusionRank: Record<AuditConclusionKind, number> = { conflict: 0, defect: 1, pending: 2, attention: 3 }

function conclusionDomain(ruleId: string) {
  const domain = auditDomainRules.find(([, rules]) => rules.includes(ruleId))?.[0] ?? 'other'
  return { domain, domainLabel: ({ unit: '单位信息', system: '系统信息与定级', business: '业务与数据', responsibility: '责任与签章', material: '备案材料', other: '其他事项' } as Record<string, string>)[domain] ?? '其他事项' }
}

type ConclusionReviewExport = {
  decision: 'confirmed' | 'dismissed' | 'checked'
  remark: string
  reviewer: string
  reviewedAt: string
}
const conclusionReviewExportLabels = { confirmed: '确认缺陷', dismissed: '不采纳', checked: '已核对' }

/**
 * 用途 把统一审核结论导出为一行一个结论的 CSV，供业务复核使用。
 * 参数 result 为统一结论结果，context 提供备案对象、范围和版本。
 * 返回值 带 BOM 的 CSV 文本和建议文件名。
 */
export function buildAuditConclusionDownload(
  result: ReturnType<typeof filingAuditConclusions>,
  context: { title: string; scope: string; revision: number },
  reviews: Record<string, ConclusionReviewExport> = {},
) {
  const columns = ['备案对象', '批注范围', '材料版本', '审核域', '审核项', '结论', '原因', '来源', '原件出处',
    '人工结论', '人工备注', '审核人', '审核时间']
  const rows = result.conclusionList.map(finding => {
    const review = reviews[finding.id]
    const rawLabel = auditConclusionLabels[finding.conclusion]
    const effectiveLabel = review?.decision === 'confirmed'
      ? (finding.conclusion === 'defect' ? rawLabel : '明确缺陷（人工确认）')
      : review?.decision === 'dismissed' ? '人工不采纳' : review?.decision === 'checked' ? '人工已核对' : rawLabel
    return [
      context.title, context.scope, String(context.revision), finding.domainLabel, finding.title,
      effectiveLabel, [finding.reason, finding.conflict].filter(Boolean).join('；'), [...new Set(finding.sources)].join(' / '),
      issueReviewCitations(finding).map(formatCitation).join('\n'),
      review ? conclusionReviewExportLabels[review.decision] : '',
      review?.remark ?? '', review?.reviewer ?? '', review?.reviewedAt ? formatTime(review.reviewedAt) : '',
    ]
  })
  rows.push([context.title, context.scope, String(context.revision), '全部', '已通过项',
    '已通过', String(result.passedCount), '原件核验', '', '', '', '', ''])
  const base = [context.title, context.scope].filter(Boolean).join('-').replace(/[<>:"/\\|?*\u0000-\u001f]/gu, '-')
  return { text: '\ufeff' + [csvRow(columns), ...rows.map(csvRow)].join('\r\n') + '\r\n',
    fileName: [...base].slice(0, 58).join('') + '-审核结论.csv' }
}

function summarizeAuditConclusions(list: AuditConclusion[], passedCount: number,
  diff?: {
    new: number; changed: number; existing: number; fixed: number
    previousTotal?: number; currentTotal?: number; matched?: number; consistencyRate?: number
    previousCounts?: Record<string, number>; currentCounts?: Record<string, number>
    recalls?: Record<string, { expected: number; matched: number; rate: number }>
    recallExpected?: number; recallMatched?: number; recallRate?: number
  }) {
  return {
    conclusionList: list,
    conclusionGroups: [...new Map(list.map(item => [item.domain, item.domainLabel]))]
      .map(([domain, domainLabel]) => ({ domain, domainLabel, items: list.filter(item => item.domain === domain) })),
    conclusionCounts: list.reduce((counts, item) => {
      counts[item.conclusion]++
      return counts
    }, { defect: 0, pending: 0, attention: 0, conflict: 0 }),
    passedCount,
    diff,
  }
}

export interface BenchmarkReviewDecision {
  decision: 'confirmed' | 'dismissed' | 'checked'
  remark?: string
  reviewer?: string
  reviewedAt?: string
}

/** 用途 将人工确认的结论导出为绝对召回基准标注，供 filing-audit-benchmark 使用。 */
export function buildAuditBenchmarkLabels(list: AuditConclusion[], reviews: Record<string, BenchmarkReviewDecision>) {
  const labels = list.filter(finding => reviews[finding.id]?.decision === 'confirmed').map(finding => {
    const review = reviews[finding.id]
    return {
      id: finding.id,
      domain: finding.domain,
      domainLabel: finding.domainLabel,
      title: finding.title,
      sourceConclusion: finding.conclusion,
      effectiveConclusion: 'defect',
      conclusion: 'defect',
      reason: finding.reason,
      evidence: finding.evidence,
      checkKey: finding.checkKey,
      scopeKey: finding.scopeKey,
      humanDecision: review?.decision ?? '',
      humanRemark: review?.remark ?? '',
      reviewer: review?.reviewer ?? '',
      reviewedAt: review?.reviewedAt ?? '',
    }
  })
  return {
    text: JSON.stringify(labels, null, 2) + '\n',
    fileName: '审核结论-绝对召回基准标注.json',
  }
}

/** 用途 判断当前完整审核结果能否作为未变化材料的条件缓存直接复用。 */
export function canReuseCompletedAudit(stale: boolean | undefined, coverage: { status?: string; quality?: { status?: string } } | undefined) {
  // 覆盖或质量 partial 也可复用，页面必须保留提示；材料过期则不得复用。
  return !stale && (coverage?.status === 'complete' || coverage?.status === 'partial') &&
    (coverage.quality?.status === 'complete' || coverage.quality?.status === 'partial')
}
