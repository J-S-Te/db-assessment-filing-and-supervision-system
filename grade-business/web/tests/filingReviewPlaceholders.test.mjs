import assert from 'node:assert/strict'
import test from 'node:test'
import { buildFilingReviewDownload, filingReviewPublication } from '../src/lib/filingReviewExport.ts'

test('历史批次过滤无定位的空预审摘要，保留有检查点或原件坐标的待核', () => {
  const placeholder = '请核对原件是否明确记载本检查项所需内容。'
  const base = { source: 'summary', ruleId: 'carried_data', status: 'pending' }
  const items = [
    { ...base, issueId: 'part-a', message: '请核对原件中本项的实填内容' },
    { ...base, issueId: 'part-b', message: '目前无法确认引用位置或字段对应关系。' },
    { ...base, issueId: 'part-c', message: '请核对原件中承担本系统数据安全管理职责的部门及分工。' },
    { ...base, issueId: 'whole', message: placeholder },
    { ...base, issueId: 'checkpoint', message: placeholder, checkKey: 'report_data_classification' },
    { ...base, issueId: 'located', message: placeholder, reviewLocations: [{
      attachmentId: 'report', fileName: '定级报告.docx', location: '第 29 段', quote: '', label: '复核范围',
    }] },
  ]
  const model = filingReviewPublication([], items)
  assert.deepEqual(model.visibleIssues.map(issue => issue.issueId), ['checkpoint', 'located'])
  assert.equal(model.cards[0].issues.length, 2)
})

test('定级对象编号只剩不适用回执和空的人工草稿时不显示待核摘要', () => {
  const rows = [{
    item: { ruleId: 'object_number', title: '定级对象编号', review: { status: 'pending', remark: '', reviewer: '验收人员', reviewedAt: '2026-12-08T01:00:00Z' } },
    check: { status: 'manual', message: '请核对原件中本项的实填内容；目前无法确认引用位置或字段对应关系。' },
    issues: [], citations: [],
  }]
  const coverage = { subchecks: [{ ruleId: 'object_number', key: 'filing_table_5_count',
    title: '表五适用性和张数', status: 'not_applicable', message: '表五不适用' }] }
  const model = filingReviewPublication(rows, [], coverage, true)
  assert.equal(model.summaries.get('object_number').show, false)
  assert.equal(model.cards[0].passedOnly, true)
  const { text } = buildFilingReviewDownload(rows, [], { title: '合成备案', scope: '全部审核项',
    revision: 1, coverage, compact: true })
  assert.doesNotMatch(text, /待人工核实|请核对原件/u)
  assert.match(text, /表五不适用/u)
})
