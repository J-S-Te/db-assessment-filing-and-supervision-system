import assert from 'node:assert/strict'
import { test } from 'node:test'
import { buildFilingReviewDownload } from '../src/lib/filingReviewExport.ts'

test('legacy pending summaries and machine positions display Chinese checkpoint names', () => {
  const file = buildFilingReviewDownload([], [{
    ruleId: 'assets', status: 'pending', source: 'local_rules', kind: 'pending',
    message: String.raw`尚待核对\nreport_topology_scope · report_business_scale、future_machine_key`,
    checkKey: 'report_topology_scope', place: 'cloud_certificate_content',
    evidence: [{ fileName: '报告.docx', location: '第 10 段', quote: '原文保留 Web 和 sample_ID' }],
  }], { title: '案例', scope: '全部审核项', revision: 1 })
  assert.doesNotMatch(file.text, /report_topology_scope|report_business_scale|future_machine_key|cloud_certificate_content|\\n/u)
  assert.match(file.text, /拓扑图定级范围.*业务规模描述/u)
  assert.match(file.text, /云平台备案证明内容/u)
  assert.match(file.text, /原文保留 Web 和 sample_ID/u)
})
