import assert from 'node:assert/strict'
import test from 'node:test'
import { precheckFocusEvidence, precheckGapReview } from '../src/lib/precheckFocus.ts'

const ref = (paragraph, table) => ({
  attachmentId: 'form', fileName: '备案表.docx', location: `第 ${paragraph} 段`,
  wordAnchor: { paragraph, ...(table ? { table } : {}) },
})
const source = ref(221, 3)
const range = { ...ref(84), label: '核查报告 R10' }
const table = ref(427, 7)
const issue = { issueId: 'issue1', evidence: [source], reviewLocations: [range] }
const job = {
  id: 'job1', status: 'succeeded', stale: false,
  recommendation: { pendingIssues: [issue] },
  coverage: {
    gaps: [
      { ...ref(220), reason: '网络互联情况一致性待人工核验' },
      { ...ref(29), reason: '表六已定位1张，完整张数待核' },
    ],
    subchecks: [
      { key: 'filing_interconnection_consistency', title: '网络互联情况一致性', status: 'insufficient_evidence',
        evidence: [source], message: '已读取互联两侧，对端同一性待核。' },
      { key: 'filing_table_6_count', title: '表六适用性和张数', status: 'insufficient_evidence',
        evidence: [ref(29), ref(284, 4), table], message: '表六已定位1张，完整张数待核' },
    ],
  },
}

test('按同一待核字段跳实际原文，整表缺证跳现有表格', () => {
  const interconnection = precheckGapReview(job, 0)
  assert.equal(interconnection.focus, 'job1:0:0')
  assert.equal(precheckFocusEvidence(job, interconnection.focus).evidence, source)
  assert.equal(precheckGapReview(job, 1).evidence, table)
  const duplicate = structuredClone(job)
  duplicate.coverage.subchecks.push(duplicate.coverage.subchecks[0])
  assert.equal(precheckGapReview(duplicate, 0), undefined)
})

test('问题卡的原文和人工查阅线索可分别定位', () => {
  assert.equal(precheckFocusEvidence(job, 'job1:issue:issue1:0').evidence, source)
  const review = precheckFocusEvidence(job, 'job1:issue:issue1:1')
  assert.equal(review.evidence, range)
  assert.equal(review.reviewRange, true)
  assert.equal(precheckFocusEvidence(job, 'job1:issue:issue1:2'), undefined)
  assert.equal(precheckFocusEvidence(job, 'older:issue:issue1:0'), undefined)
  assert.equal(precheckFocusEvidence({ ...job, stale: true }, 'job1:issue:issue1:0'), undefined)
})
