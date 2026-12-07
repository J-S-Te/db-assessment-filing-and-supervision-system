import assert from 'node:assert/strict'
import { test } from 'node:test'
import { buildFilingReviewDownload } from '../src/lib/filingReviewExport.ts'

test('reports translate internal checkpoint keys including older stored titles', () => {
  const coverage = { status: 'partial', subchecks: [{
    ruleId: 'protection_level', key: 'business_report_grade', scopeKey: 'scope',
    status: 'checked', title: 'R09-01 business_report_grade',
  }], gaps: [{
    subcheckRuleId: 'assets', subcheckKey: 'report_physical_environment', subcheckScopeKey: 'scope',
    reason: '缺少有效证据', location: 'R02-02',
  }] }
  const items = [{ item: { ruleId: 'protection_level', title: '保护等级' }, citations: [], issues: [] }]
  const file = buildFilingReviewDownload(items, [], { title: '案例', scope: '全部审核项', revision: 1, coverage })
  assert.match(file.text, /R09-01.*业务信息安全保护等级/u)
  assert.match(file.text, /部署物理环境/u)
  assert.doesNotMatch(file.text, /business_report_grade|report_physical_environment/u)
})

test('date issue and a matching subcheck on the same material are exported once', () => {
  const evidence = [{ attachmentId: 'form', fileName: '备案表.doc', location: '第285段' }]
  const issue = { issueId: 'date', ruleId: 'classification_date', field: 'form_report_classification_date',
    kind: 'pending', status: 'pending', source: 'local_rules', message: '同对象定级时间尚待核对', evidence }
  const rows = [{ item: { ruleId: 'classification_date', title: '定级时间' }, citations: [], issues: [issue] }]
  const file = buildFilingReviewDownload(rows, [], { title: '案例', scope: '全部审核项', revision: 1,
    coverage: { status: 'partial', subchecks: [{
      ruleId: 'classification_date', key: 'core_classification_date', scopeKey: 'form-A',
      status: 'insufficient_evidence', title: '定级日期', message: '报告缺少实填定级日期', evidence,
    }] } })
  assert.equal(file.text.split('\r\n').filter(Boolean).length, 2)
  assert.match(file.text, /报告缺少实填定级日期/u)
  assert.doesNotMatch(file.text, /同对象定级时间尚待核对/u)
})
