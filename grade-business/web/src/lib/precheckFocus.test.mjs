import assert from 'node:assert/strict'
import { test } from 'node:test'
import { precheckGapReview } from './precheckFocus.ts'

test('字段缺口按规则和范围打开正确段落，即使候选文字相同', () => {
  const material = { attachmentId: 'file', fileName: '备案表.docx', scopeId: 'filing_form' }
  const item = { ruleId: 'unit_information', key: 'unit_type', title: '单位类型',
    status: 'insufficient_evidence', message: '缺少登记依据' }
  const evidence = (paragraph) => ({ ...material, location: `第 ${paragraph} 段`, wordAnchor: { paragraph } })
  const first = { ...item, scopeKey: 'first', evidence: [evidence(10)] }
  const second = { ...item, scopeKey: 'second', evidence: [evidence(30)] }
  const gap = { ...material, reason: '缺少登记依据', subcheckRuleId: item.ruleId,
    subcheckKey: item.key, subcheckScopeKey: second.scopeKey }
  const job = { id: 'job', coverage: { gaps: [gap], subchecks: [first, second] } }
  assert.equal(precheckGapReview(job, 0)?.evidence.wordAnchor.paragraph, 30)
  gap.subcheckScopeKey = 'missing'
  job.coverage.subchecks = [first]
  assert.equal(precheckGapReview(job, 0), undefined)
  delete gap.subcheckScopeKey
  delete gap.subcheckRuleId
  delete gap.subcheckKey
  assert.equal(precheckGapReview(job, 0)?.evidence.wordAnchor.paragraph, 10)
})
