import assert from 'node:assert/strict'
import test from 'node:test'
import { buildFilingReviewDownload, filingReviewPublication } from '../src/lib/filingReviewExport.ts'

test('表六各张沿用后端题签，已通过的等级复算摘要不生成待核卡或 CSV 行', () => {
  const recap = '已复算最终等级等于业务信息和系统服务分项的较高值'
  const issue = { issueId: 'legacy-recap', ruleId: 'protection_level', status: 'pending',
    kind: 'pending', source: 'summary', message: recap }
  const subchecks = [1, 2].map(number => ({
    ruleId: 'carried_data', key: 'filing_data_monthly_growth', scopeKey: 'row-' + number,
    status: 'insufficient_evidence', title: '[表六 ' + number + '/2] 表六 08 月增长量',
    message: '请核对月增长量及单位', evidence: [{
      attachmentId: 'form', fileName: '备案表.doc', location: '第 ' + (100 + number * 50) + ' 段',
    }],
  }))
  const rows = [{ item: { ruleId: 'protection_level', title: '安全保护等级' },
    check: { status: 'manual', message: recap }, issues: [issue], citations: [] }]
  const coverage = { status: 'partial', subchecks }
  const publication = filingReviewPublication(rows, [], coverage, true)
  assert.equal(publication.visibleIssues.length, 0)
  assert.deepEqual(publication.attention.map(item => item.label), subchecks.map(item => item.title))
  const csv = buildFilingReviewDownload(rows, [], { title: '测试', scope: '全部审核项', revision: 1,
    coverage, compact: true })
  assert.match(csv.text, /\[表六 1\/2\] 表六 08 月增长量/u)
  assert.match(csv.text, /\[表六 2\/2\] 表六 08 月增长量/u)
  assert.doesNotMatch(csv.text, /已复算最终等级/u)
})
