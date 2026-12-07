import { auditCheckpointLabel, localizeAuditCheckpointText } from './filingAuditCheckpointLabels.ts'
import {
  filingAuditScopeLabels, filingIssueDecisionLabels, filingIssueSourceLabels, filingIssueStatusLabels,
  filingRuleCheckLabels, filingRuleExecutionLabels, filingRuleReviewLabels, formatTime,
} from './domain.ts'
import type {
  FilingAuditCoverage, FilingAuditIssue, FilingRuleEvidence, FilingRuleReview,
} from './domain.ts'
import { issueReviewCitations, sameFilingCitationPosition } from './filingReviewEvidence.ts'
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
  const titles = new Map(rows.map(({ item }) => [item.ruleId, item.title]))
  const subchecks = context.coverage?.subchecks ?? []
  const gaps = context.coverage?.gaps ?? []
  const compact = subchecks.some(item => item.key.startsWith('core_')) ||
    gaps.some(gap => gap.subcheckKey && gap.subcheckScopeKey)
  const passed = subchecks.filter(item => item.status === 'checked')
  const issues = mergeExportIssues([...rows.flatMap(row => row.issues), ...unassigned]).filter(issue =>
    issue.review || !matchesDateSubcheck(issue, subchecks) &&
      (issue.source !== 'summary' || !passed.some(item =>
        item.ruleId === issue.ruleId && item.message && equalNote(item.message, issue.message))))
  const visibleIssues = issues.filter(issue => issue.review || issue.source !== 'coverage' ||
    !gaps.some(gap => matchesGapIssue(gap, issue)))
  const ruleTitle = (ruleId?: string) => titles.get(ruleId ?? '') ??
    (ruleId === 'carried_data' ? '承载数据准确性' : '未归属到具体规则的事项')
  const pending = new Map<string, { title: string; notes: Map<string, Set<string>>; anchors: Set<string> }>()
  const needReview = (ruleId: string | undefined, message: string, anchor: string, label?: string) => {
    const title = ruleTitle(ruleId)
    message = localizeAuditCheckpointText(message)
    const key = ruleId ?? ''
    const entry = pending.get(key) ?? { title, notes: new Map(), anchors: new Set() }
    const labels = entry.notes.get(message) ?? new Set<string>()
    if (label) labels.add(label)
    entry.notes.set(message, labels)
    if (anchor) entry.anchors.add(anchor)
    pending.set(key, entry)
  }

  for (const { item, check, citations } of rows) {
    const detail = visibleIssues.some(issue => exportRuleId(issue.ruleId, issue.checkKey || issue.field) === item.ruleId) ||
      subchecks.some(subcheck => exportRuleId(subcheck.ruleId, subcheck.key) === item.ruleId && subcheck.status !== 'checked') ||
      gaps.some(gap => exportRuleId(gap.subcheckRuleId, gap.subcheckKey) === item.ruleId)
    if (item.review || check && (check.status === 'pass' ? !compact : !detail)) {
      records.push([
        item.title, '规则结论', check ? filingRuleCheckLabels[check.status] : '',
        check ? ruleSource : '',
        detail && compact ? '' : localizeAuditCheckpointText(check?.message ?? ''),
        citations.map(formatCitation).join('\n'), ...savedRuleReview(item.review),
      ])
    }
  }
  if (compact) records.push(...passedCategoryRecords(rows, passed, ruleTitle))
  for (const issue of visibleIssues) records.push(issueCells(ruleTitle(exportRuleId(issue.ruleId, issue.checkKey || issue.field)), issue))

  for (const subcheck of subchecks) {
    if (compact && subcheck.status === 'checked') continue
    const sameIssue = visibleIssues.some(issue => issue.ruleId === subcheck.ruleId &&
      (!issue.checkKey || issue.checkKey === subcheck.key) && !!subcheck.message &&
      equalNote(issue.message, subcheck.message) && sameEvidenceRange(issue.evidence, subcheck.evidence))
    if (sameIssue) continue
    if (!compact || subcheck.status === 'issue_found' || subcheck.status === 'not_applicable') {
      const category = exportRuleId(subcheck.ruleId, subcheck.key)
      const title = titles.get(category ?? '') ?? (category === 'carried_data'
        ? '承载数据准确性' : auditCheckpointLabel(subcheck.key, subcheck.title))
      records.push([title, '子项回执', filingRuleExecutionLabels[subcheck.status], '本地核验',
        [auditCheckpointLabel(subcheck.key, subcheck.title), subcheck.message && localizeAuditCheckpointText(subcheck.message)].filter(Boolean).join(' · '),
        (subcheck.evidence ?? []).map(evidence => formatCitation({ evidence })).join('\n'), '', '', '', ''])
      continue
    }
    const gap = gaps.find(item => item.subcheckRuleId === subcheck.ruleId && item.subcheckKey === subcheck.key &&
      (item.subcheckScopeKey ?? '') === (subcheck.scopeKey ?? ''))
    const message = gap?.reason ?? subcheck.message ?? '未完成'
    const anchor = (subcheck.evidence ?? []).map(evidence => formatCitation({ evidence })).join('\n')
    if (!gap || !visibleIssues.some(issue => matchesGapIssue(gap, issue))) {
      needReview(exportRuleId(subcheck.ruleId, subcheck.key), message, anchor || (gap ? gapAnchor(gap) : ''), auditCheckpointLabel(subcheck.key, subcheck.title))
    }
  }
  for (const gap of gaps) {
    const represented = subchecks.some(item => item.ruleId === gap.subcheckRuleId && item.key === gap.subcheckKey &&
      (gap.subcheckScopeKey ?? '') === (item.scopeKey ?? ''))
    if (represented || visibleIssues.some(issue => matchesGapIssue(gap, issue))) continue
    if (compact) {
      needReview(exportRuleId(gap.subcheckRuleId, gap.subcheckKey), gap.reason, gapAnchor(gap), gap.subcheckKey && auditCheckpointLabel(gap.subcheckKey))
    } else {
      records.push([ruleTitle(exportRuleId(gap.subcheckRuleId, gap.subcheckKey)), '覆盖缺口', '未完成', '覆盖缺口',
        localizeAuditCheckpointText(gap.reason), gapAnchor(gap), '', '', '', ''])
    }
  }
  for (const entry of pending.values()) {
    const notes = [...entry.notes].map(([message, labels]) =>
      labels.size ? [...labels].join('、') + ' · ' + message : message)
    records.push([entry.title, '待核事项', '待核实', '覆盖回执',
      notes.join('\n'), [...entry.anchors].join('\n'), '', '', '', ''])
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
 * 用途 在导出时确定检查点的审核大类，兼容表六旧批次的内部规则归属。
 * 参数 ruleId、key 为来源规则及检查点。
 * 返回值 按业务职责展示的审核规则标识。
 */
function exportRuleId(ruleId?: string, key?: string) {
  return key === 'filing_table_6_count' ? 'carried_data' : ruleId
}

/**
 * 用途 将已通过的规则和子项按审核大类汇总并合并同职责的复述。
 * 参数 rows、passed 为可见规则及已核验的子项，title 为规则业务名称查询。
 * 返回值 每个有通过项的审核大类一条 CSV 记录，原件出处只进入所属大类。
 */
function passedCategoryRecords(rows: readonly ExportRow[],
  passed: NonNullable<FilingAuditCoverage['subchecks']>,
  title: (ruleId?: string) => string,
) {
  const groups = new Map<string, { notes: Map<string, Set<string>>; anchors: Set<string> }>()
  for (const { item, check, citations } of rows) {
    if (check?.status === 'pass') {
      addPassedCategoryItem(groups, item.ruleId, item.title, '', citations.map(formatCitation))
    }
  }
  for (const check of passed) {
    const key = exportRuleId(check.ruleId, check.key) ?? ''
    const label = passedCheckpointLabel(check.key, check.title)
    addPassedCategoryItem(groups, key, label, localizeAuditCheckpointText(check.message ?? ''),
      (check.evidence ?? []).map(evidence => formatCitation({ evidence })))
  }
  return [...groups].map(([ruleId, group]) => {
    const notes = [...group.notes].map(([label, details]) =>
      [label, ...details].filter(Boolean).join(' · '))
    return [title(ruleId), '已通过汇总', '已通过', '原件核验',
      notes.join('\n'), [...group.anchors].join('\n'), '', '', '', '']
  })
}

/**
 * 用途 将同大类同业务子项的结论和依据合并入汇总。
 * 参数 groups、rule、label、note、anchors 分别为汇总、归属、子项名、说明和该子项原件出处。
 * 返回值 无，重复名称与出处只展示一次。
 */
function addPassedCategoryItem(
  groups: Map<string, { notes: Map<string, Set<string>>; anchors: Set<string> }>,
  rule: string, label: string, note: string, anchors: readonly string[],
) {
  const group = groups.get(rule) ?? { notes: new Map<string, Set<string>>(), anchors: new Set<string>() }
  const details = group.notes.get(label) ?? new Set<string>()
  if (note && note !== label) details.add(note)
  group.notes.set(label, details)
  for (const anchor of anchors) {
    if (anchor) group.anchors.add(anchor)
  }
  groups.set(rule, group)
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
function matchesDateSubcheck(issue: FilingAuditIssue, subchecks: NonNullable<FilingAuditCoverage['subchecks']>) {
  const key = issue.checkKey ?? issue.field
  if (issue.ruleId !== 'classification_date' || issue.status !== 'pending' ||
    (key !== 'form_report_classification_date' && key !== 'form_report_commission_date')) return false
  const coreKey = key.replace('form_report_', 'core_')
  return subchecks.some(item => item.key === coreKey && item.ruleId === issue.ruleId &&
    sameEvidenceRange(issue.evidence, item.evidence))
}

type ExportGap = NonNullable<FilingAuditCoverage['gaps']>[number]

/**
 * 用途 判定旧批次拆分的同一句结论是否和覆盖记录重合。
 * 参数 left、right 为已发布的结论或缺口原因。
 * 返回值 仅有排版标点或首尾空白差异时为真。
 */
function equalNote(left: string, right: string) {
  const key = (value: string) => value.normalize('NFKC').replace(/\\s+/gu, '').replace(/[。.]$/u, '')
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
 * 用途 生成无可直接引用的原文时使用的缺口定位。
 * 参数 gap 为服务器给出的材料范围和坐标。
 * 返回值 CSV 原件出处列的文本。
 */
function gapAnchor(gap: ExportGap) {
  return [gap.fileName, gap.scopeId && filingAuditScopeLabels[gap.scopeId], gap.location && localizeAuditCheckpointText(gap.location)].filter(Boolean).join(' · ')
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
