import assert from 'node:assert/strict'
import test from 'node:test'
import { buildFilingReviewDownload, filingReviewPublication } from '../src/lib/filingReviewExport.ts'

test('页面与导出采用相同的原子检查点收口并保留另一行及人工记录', () => {
  const ruleId = 'unit_information'
  const key = 'filing_unit_credit_code'
  const first = { attachmentId: 'a', fileName: 'a.docx', location: '第 2 段', quote: '值甲' }
  const second = { ...first, location: '第 8 段', quote: '值乙' }
  const finding = { issueId: 'confirmed', status: 'confirmed', message: '名录实填差异', source: 'deepseek',
    ruleId, checkKey: key, kind: 'defect', evidence: [first] }
  const pending = { ...finding, issueId: 'pending', status: 'pending', message: '过期首行待核' }
  const human = { ...pending, issueId: 'human', message: '', source: 'human',
    review: { decision: 'checked', remark: '已存复核', version: 1, reviewer: '审批人', reviewedAt: '2026-12-08T01:00:00Z' } }
  const receipt = { ruleId, key, scopeKey: 'first', title: '统一社会信用代码', message: '实填与名录不一致',
    status: 'issue_found', evidence: [first] }
  const coverage = { status: 'partial', subchecks: [receipt,
    { ...receipt, status: 'checked', message: '过期首行通过' },
    { ...receipt, status: 'insufficient_evidence', message: '过期首行回执' },
    { ...receipt, status: 'insufficient_evidence', scopeKey: 'second', message: '另一行待核', evidence: [second] }],
  gaps: [{ subcheckRuleId: ruleId, subcheckKey: key, subcheckScopeKey: 'first', attachmentId: 'a',
    fileName: 'a.docx', location: first.location, reason: '过期首行缺口' }] }
  const rows = [{ item: { ruleId: 'object_number', title: '定级对象编号', review: {
    status: 'pending', remark: '', reviewer: '', reviewedAt: '2026-12-08T01:00:00Z',
  } }, check: { status: 'manual', message: '' }, issues: [], citations: [] }]
  const issues = [finding, pending, human, { ...pending, issueId: 'empty', checkKey: undefined, message: '  ', source: 'summary' }]
  const model = filingReviewPublication(rows, issues, coverage)
  assert.deepEqual(model.visibleIssues.map(issue => issue.issueId), ['confirmed', 'human'])
  assert.deepEqual(model.attention.map(entry => entry.message), ['另一行待核'])
  assert.equal(model.cards.some(card => card.ruleId === 'object_number'), false)
  const result = buildFilingReviewDownload(rows, issues, { title: '测试', scope: '全部审核项', revision: 1, coverage })
  assert.doesNotMatch(result.text, /过期|"定级对象编号","规则结论"|实填与名录不一致/u)
  assert.match(result.text, /已存复核/u)
  assert.equal(result.text.match(/名录实填差异/gu)?.length, 1)
})

test('同一个整案的异行、异对象和不同检查点分别保留原件出处', () => {
  const ruleId = 'business_description'
  const key = 'filing_interconnection'
  const message = '核验报告对端是否与表二 07 一致'
  const notes = [
    { attachmentId: 'A', fileName: '甲.docx', location: '第 7 段', quote: '表二互联对象甲' },
    { attachmentId: 'A', fileName: '甲.docx', location: '第 17 段', quote: '另一行互联对象乙' },
    { attachmentId: 'B', fileName: '乙.docx', location: '第 7 段', quote: '另一对象互联方丙' },
  ]
  const original = { ruleId, key, scopeKey: 'shared-legacy-label', title: '网络互联',
    status: 'insufficient_evidence', message }
  const subchecks = notes.map(ref => ({ ...original, evidence: [ref] }))
  subchecks.push({ ...original, status: 'checked', evidence: [notes[0]], message: '首行已核完毕' })
  const independent = { issueId: 'other-checkpoint', ruleId, checkKey: 'report_network_boundary', field: key,
    status: 'pending', kind: 'pending', source: 'deepseek', message: '核验报告网络边界', evidence: [notes[0]] }
  const coverage = { status: 'partial', subchecks }
  const model = filingReviewPublication([], [independent], coverage, true)
  assert.deepEqual(model.visibleIssues, [independent])
  assert.deepEqual(model.attention.map(item => item.evidence[0]), [notes[1], notes[2]])
  const result = buildFilingReviewDownload([], [independent], { title: '测试', scope: '全部审核项', revision: 1,
    coverage, compact: true })
  assert.equal(result.text.match(/核验报告对端是否与表二 07 一致/gu)?.length, 2)
  assert.match(result.text, /核验报告网络边界/u)
})
