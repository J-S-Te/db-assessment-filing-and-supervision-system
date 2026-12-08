import assert from 'node:assert/strict'
import test from 'node:test'
import { filingReviewPublication } from '../src/lib/filingReviewExport.ts'

test('批注统计使用收口后的事项及最新人审状态', () => {
  const ruleId = 'unit_information'
  const evidence = [{ attachmentId: 'form', fileName: '备案表.docx', location: '第 2 段', quote: '单位甲' }]
  const issue = { ruleId, checkKey: 'filing_unit_name', publicationKey: 'same-check',
    issueId: 'mismatch', status: 'confirmed', kind: 'defect', source: 'local_rules', message: '单位名称不一致', evidence }
  const dismissed = { ...issue, issueId: 'dismissed', publicationKey: 'dismissed-check', review: {
    decision: 'dismissed', remark: '原件核对一致', version: 1, reviewer: '审核人', reviewedAt: '2026-12-08T01:00:00Z',
  } }
  const confirmed = { ...issue, issueId: 'confirmed', status: 'pending', publicationKey: 'confirmed-check',
    review: { ...dismissed.review, decision: 'confirmed' } }
  const original = { ...issue, issueId: 'seal', ruleId: 'seals', checkKey: 'seal', publicationKey: 'seal-check',
    status: 'pending', kind: 'pending', message: '核看公章' }
  const model = filingReviewPublication([], [issue, dismissed, confirmed, original], {
    status: 'partial', subchecks: [
      { ruleId, key: 'filing_unit_name', publicationKey: 'same-check', status: 'insufficient_evidence',
        title: '单位名称', message: '过期的待核提示', evidence },
      { ruleId, key: 'filing_unit_credit_code', publicationKey: 'pending-check', status: 'insufficient_evidence',
        title: '统一社会信用代码', message: '请核对名录引用', evidence },
    ],
    gaps: [{ publicationKey: 'gap-check', reason: '报告没有可读文本层' }],
  }, true)

  assert.deepEqual(model.riskCounts, { defect: 2, pending: 3, passed: 0, not_applicable: 0 })
  assert.ok(model.visibleIssues.some(entry => entry.issueId === dismissed.issueId))
  assert.equal(model.attention.some(entry => entry.message === '过期的待核提示'), false)
})

test('旧批次的全部子项已经核清时不再展示原先的待核摘要', () => {
  const ruleId = 'assets'
  const rows = [{ item: { ruleId, title: '被测对象资产' },
    check: { ruleId, status: 'manual', message: '请核对附件表内资产设备数量。' },
    issues: [], citations: [] }]
  const model = filingReviewPublication(rows, [], { status: 'complete', subchecks: [
    { ruleId, key: 'topology_device_count', title: '设备数量', status: 'checked', message: '设备均已核对' },
  ] })
  assert.equal(model.summaries.get(ruleId).show, false)
  assert.deepEqual(model.riskCounts, { defect: 0, pending: 0, passed: 1, not_applicable: 0 })
})
