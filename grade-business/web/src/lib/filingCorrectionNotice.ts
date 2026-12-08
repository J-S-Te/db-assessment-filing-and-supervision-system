import { localizeAuditCheckpointText } from './filingAuditCheckpointLabels.ts'
import { issueReviewCitations } from './filingReviewEvidence.ts'
import { filingAttentionRisk, filingIssueRisk, type filingReviewPublication } from './filingReviewExport.ts'
import type { FilingRuleEvidence } from './domain.ts'

type CorrectionEntry = { id: string; title: string; message: string; references: string[] }
type CorrectionEntries = { defects: CorrectionEntry[]; pending: CorrectionEntry[] }

/**
 * 用途 从整案的已发布结论中整理补正内容及可勾选的待核事项。
 * 参数 model 为同批覆盖、逐条复核和审核规则收口后的批注。
 * 返回值 明确缺陷和待核事项，各自保留原件位置。
 */
export function filingCorrectionNoticeEntries(model: ReturnType<typeof filingReviewPublication>): CorrectionEntries {
  const entries: CorrectionEntries = { defects: [], pending: [] }
  for (const card of model.cards) {
    for (const issue of card.issues) {
      const risk = filingIssueRisk(issue)
      if (!risk || !issue.message.trim()) continue
      const message = [localizeAuditCheckpointText(issue.message), issue.review?.remark].filter(Boolean).join(' · ')
      const entry = {
        id: 'issue:' + issue.issueId, title: card.title, message,
        references: evidenceReferences(issueReviewCitations(issue).map(item => item.evidence)),
      }
      entries[risk === 'defect' ? 'defects' : 'pending'].push(entry)
    }
    for (const attention of card.attention) {
      const risk = filingAttentionRisk(attention)
      const message = [attention.label, attention.message].filter(Boolean).join(' · ')
      if (!message || (risk !== 'defect' && risk !== 'pending')) continue
      const references = evidenceReferences(attention.evidence)
      const key = attention.publicationKey || JSON.stringify([card.ruleId, message, references])
      entries[risk === 'defect' ? 'defects' : 'pending'].push({
        id: 'attention:' + key, title: card.title, message, references,
      })
    }
    const summary = card.ruleId ? model.summaries.get(card.ruleId) : undefined
    if (card.summaryRisk === 'defect' && summary?.show && card.row?.check?.status === 'fail') {
      entries.defects.push({ id: 'rule:' + card.ruleId, title: card.title, message: summary.message,
        references: evidenceReferences(card.row.citations.map(citation => citation.evidence)) })
    }
  }
  return entries
}

/**
 * 用途 为离线补正通知保留可由申请人找到的材料和位置。
 * 参数 evidence 为当前事项的原件依据与查阅位置。
 * 返回值 去重后的原件位置，不重复抄录引用段落。
 */
function evidenceReferences(evidence: readonly FilingRuleEvidence[]) {
  return [...new Set(evidence.map(item => [item.fileName, item.location].filter(Boolean).join(' · ')).filter(Boolean))]
}

/**
 * 用途 防止材料名称和批注中的字符生成额外的 Markdown 结构。
 * 参数 value 为应当按文本输出的内容。
 * 返回值 已转义的单行文字。
 */
function markdownText(value: string) {
  return value.replace(/\s+/gu, ' ').trim().replace(/[\\`*_\[\]<>#|]/gu, '\\$&')
}

/**
 * 用途 生成可下载、复制的补正通知及退回补正窗口所需的纯文本草稿。
 * 参数 filing 为备案对象和材料版本，entries 为发布事项，selected 为勾选的待核事项标识。
 * 返回值 Markdown 内容、文件名和草稿；没有可用事项时为空。
 */
export function buildFilingCorrectionNotice(filing: { title: string; revision: number },
  entries: CorrectionEntries, selected: ReadonlySet<string>,
) {
  const sections = [
    { title: '明确缺陷', items: entries.defects },
    { title: '待补充核实', items: entries.pending.filter(item => selected.has(item.id)) },
  ].filter(section => section.items.length)
  if (!sections.length) return
  const heading = ['备案对象 ' + filing.title, '材料版本 ' + filing.revision]
  const markdown = ['# 备案材料补正告知单', '', ...heading.map(markdownText)]
  const comment: string[] = []
  for (const section of sections) {
    markdown.push('', '## ' + section.title)
    comment.push(section.title)
    for (const entry of section.items) {
      const note = [entry.title, entry.message, ...entry.references].join(' · ')
      markdown.push('- ' + markdownText(note))
      comment.push('• ' + note.replace(/\s+/gu, ' ').trim())
    }
  }
  const filename = filing.title.replace(/[<>:"/\\|?*\u0000-\u001f]/gu, '-')
  return { text: markdown.join('\n') + '\n', comment: comment.join('\n'),
    fileName: [...filename].slice(0, 55).join('') + '-补正告知单.md' }
}
