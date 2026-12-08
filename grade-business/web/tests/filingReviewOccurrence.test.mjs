import assert from 'node:assert/strict'
import test from 'node:test'
import { reviewRows, scopedFilingReviewCoverage } from '../src/lib/filingReviewEvidence.ts'
import { buildFilingReviewDownload, filingReviewPublication } from '../src/lib/filingReviewExport.ts'

const context = { title: '合成备案', scope: '全部审核项', revision: 1 }
const form = { id: 'form', kind: 'filing_form', fileName: '备案表.docx' }
const report = { id: 'report', kind: 'classification_report', fileName: '定级报告.docx' }
const formRef = { attachmentId: form.id, fileName: form.fileName,
  location: '第 21 段', wordAnchor: { table: 3, row: 9, column: 3, paragraph: 21 }, quote: '否' }
const reportRef = { attachmentId: report.id, fileName: report.fileName,
  location: '第 14 段', wordAnchor: { paragraph: 14 }, quote: '经专线与外部系统互联' }
const mismatch = '报告记载与外部系统互联，备案表实填未互联'
const ruleId = 'business_description'
const key = 'filing_interconnection_consistency'
const issue = { issueId: 'main', ruleId, field: key, status: 'confirmed', kind: 'cross_defect',
  source: 'local_rules', message: mismatch, publicationKey: 'issue-row', evidence: [reportRef, formRef] }
const receipt = { ruleId, key, title: '网络互联情况一致性', status: 'issue_found',
  message: mismatch, publicationKey: 'legacy-receipt-row', evidence: [formRef, reportRef] }

test('历史回执和逐条问题使用不同位置键时，同一双边原件事实只出现一次', () => {
  const coverage = { status: 'complete', subchecks: [receipt] }
  const model = filingReviewPublication([], [issue], coverage)
  assert.deepEqual(model.cards[0].issues.map(entry => entry.issueId), ['main'])
  assert.deepEqual(model.attention, [])
  const { text } = buildFilingReviewDownload([], [issue], { ...context, coverage })
  assert.equal(text.match(new RegExp(mismatch, 'gu'))?.length, 1)
  assert.doesNotMatch(text, /子项回执/u)
  assert.match(text, /定级报告\.docx · 第 14 段[\s\S]*备案表\.docx · 第 21 段/u)
})

test('同一 Word 格位的段落标签变化不产生第二条问题回执', () => {
  const shifted = { ...formRef, location: '第 23 段', wordAnchor: { ...formRef.wordAnchor, paragraph: 23 } }
  const coverage = { status: 'complete', subchecks: [{ ...receipt, evidence: [shifted, reportRef] }] }
  const model = filingReviewPublication([], [issue], coverage)
  assert.deepEqual(model.attention, [])
  assert.deepEqual(model.cards[0].issues[0].evidence, [reportRef, formRef])
})

test('同一检查点同一位置的独立事实及其他位置的同文回执继续保留', () => {
  const secondRef = { ...formRef, location: '第 22 段', wordAnchor: { ...formRef.wordAnchor, row: 10, paragraph: 22 } }
  const independent = '互联系统的名称填写不完整'
  const coverage = { status: 'complete', subchecks: [
    { ...receipt, publicationKey: issue.publicationKey },
    { ...receipt, publicationKey: issue.publicationKey, message: independent },
    { ...receipt, publicationKey: 'second-row', evidence: [secondRef, reportRef] },
    { ...receipt, key: 'report_network_boundary', publicationKey: 'other-checkpoint' },
  ] }
  const model = filingReviewPublication([], [issue], coverage)
  assert.deepEqual(model.attention.map(entry => entry.message), [independent, mismatch, mismatch])
  assert.equal(model.attention[1].evidence[0].wordAnchor.row, 10)
  const { text } = buildFilingReviewDownload([], [issue], { ...context, coverage })
  assert.equal(text.match(/子项回执/gu)?.length, 3)
  assert.equal(text.match(new RegExp(mismatch, 'gu'))?.length, 3)
})

test('已发布的明确问题收起过期待核摘要并保留保存的规则级人工意见', () => {
  const manual = '本项待人工核实备案表和报告中的互联情况'
  const rows = [{ item: { ruleId, title: '业务描述准确性', review: { status: 'pass', remark: '已存规则级意见',
    reviewer: '验收人员', reviewedAt: '2026-12-08T01:00:00Z' } }, check: { status: 'manual', message: manual },
  issues: [issue], citations: [] }]
  const model = filingReviewPublication(rows, [])
  assert.equal(model.summaries.get(ruleId).show, false)
  const { text } = buildFilingReviewDownload(rows, [], context)
  assert.match(text, /已存规则级意见/u)
  assert.doesNotMatch(text, /待人工核实备案表和报告/u)
})

test('报告 R02 标题缺号与独立部署冲突在全部范围和定级报告各发布一次', () => {
  const assets = 'assets'
  const headingRef = { ...reportRef, location: '第 6 段', wordAnchor: { paragraph: 6 }, quote: '（ ）定级对象构成' }
  const heading = { ...issue, issueId: 'heading', ruleId: assets, field: 'report_r02_heading_number',
    kind: 'defect', code: 'R02', message: '定级对象构成的标题括号内缺少章节序号',
    publicationKey: 'heading-row', evidence: [headingRef] }
  const deployment = { ...issue, issueId: 'deployment', ruleId: assets, field: 'form_report_cloud_deployment',
    publicationKey: 'pair-row', message: '同一对象的两处云部署模式不一致' }
  const rules = [{ ruleId: assets, title: '被测对象资产' }]
  const coverage = { status: 'complete', subchecks: [{ ...receipt, ruleId: assets, key: heading.field,
    title: '定级报告 R02 章节编号', publicationKey: 'heading-legacy-row', message: heading.message, evidence: [headingRef] }] }
  for (const [attachment, want] of [[undefined, ['heading', 'deployment']], [report, ['heading', 'deployment']],
    [form, ['deployment']]]) {
    const scopedCoverage = scopedFilingReviewCoverage(coverage, attachment)
    const rows = reviewRows(rules, new Map(), attachment, undefined, [heading, deployment], scopedCoverage)
    const model = filingReviewPublication(rows, [], scopedCoverage)
    assert.deepEqual(model.cards[0].issues.map(entry => entry.issueId), want)
    const { text } = buildFilingReviewDownload(rows, [], { ...context, coverage: scopedCoverage })
    assert.equal(text.match(/标题括号内缺少章节序号/gu)?.length ?? 0, attachment === form ? 0 : 1)
    assert.equal(text.match(/两处云部署模式不一致/gu)?.length, 1)
    assert.doesNotMatch(text, /子项回执/u)
  }
})
