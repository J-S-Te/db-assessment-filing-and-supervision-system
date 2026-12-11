import assert from 'node:assert/strict'
import test from 'node:test'
import { buildAuditConclusionDownload, buildFilingReviewDownload, filingAuditConclusions } from '../src/lib/filingReviewExport.ts'
import { issueReviewCitations, scopedFilingReviewCoverage, wordEvidenceTarget } from '../src/lib/filingReviewEvidence.ts'

test('终审、附件范围及两种 CSV 共用已发布的查阅范围和风险结论', () => {
  const report = { id: 'report', kind: 'filing_document', fileName: '报告.docx' }
  const form = { id: 'form', kind: 'filing_document', fileName: '表.docx' }
  const clue = { attachmentId: report.id, fileName: report.fileName, location: '第 28 段',
    wordAnchor: { paragraph: 28 }, quote: '', previewText: '数据由运行管理部门负责', label: '核查报告 R04' }
  const coverage = {
    conclusions: [{ id: 'issue:check', domain: 'business', domainLabel: '业务与数据', title: '数据管理责任',
      conclusion: 'pending', reason: '跨文件缺少对照', evidence: [], reviewLocations: [clue],
      ruleIds: ['carried_data'], sources: ['本地规则'] }],
    gaps: [{ reason: '另一通道生成的重复占位', subcheckRuleId: 'carried_data' }],
  }
  const result = filingAuditConclusions([], [], scopedFilingReviewCoverage(coverage, report))
  assert.equal(result.conclusionList.length, 1)
  assert.equal(filingAuditConclusions([], [], scopedFilingReviewCoverage(coverage, form)).conclusionList.length, 0)
  assert.deepEqual(result.conclusionList[0].evidence, [])
  const [citation] = issueReviewCitations(result.conclusionList[0])
  assert.equal(citation.reviewRange, true)
  assert.equal(wordEvidenceTarget(citation.evidence, [form, report], citation.reviewRange).paragraph, 28)
  const context = { title: '测试系统', scope: '全部审核项', revision: 1, coverage }
  for (const csv of [buildAuditConclusionDownload(result, context), buildFilingReviewDownload([], [], context)]) {
    assert.match(csv.text, /核查报告 R04.*报告\.docx.*第 28 段.*查阅摘录：数据由运行管理部门负责/u)
    assert.equal(csv.text.split('跨文件缺少对照').length - 1, 1)
    assert.doesNotMatch(csv.text, /另一通道生成的重复占位/u)
  }
})
