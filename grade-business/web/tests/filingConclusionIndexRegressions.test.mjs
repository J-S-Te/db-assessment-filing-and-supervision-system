import assert from 'node:assert/strict'
import test from 'node:test'
import { findFilingCitationIndex, hasFilingEvidenceAnchor, wordEvidenceTarget } from '../src/lib/filingReviewEvidence.ts'

import { filingAuditConclusions } from '../src/lib/filingReviewExport.ts'

const report = { id: 'report', fileName: '定级报告.docx', kind: 'classification_report' }

test('历史拓扑待核出处没有 kind 时仍定位内嵌原图', () => {
  const evidence = { attachmentId: report.id, fileName: report.fileName,
    location: '第 10 段 · 内嵌图像 image1.png', quote: '' }
  assert.equal(wordEvidenceTarget(evidence, [report])?.paragraph, 10)
  assert.equal(wordEvidenceTarget(evidence, [report])?.pictureName, 'image1.png')
})

test('刷新统一结论后按原文身份恢复引用索引', () => {
  const form = { attachmentId: 'form', fileName: '备案表.docx', location: '第 13 段', quote: '备案单位', kind: 'text' }
  const sign = { attachmentId: report.id, fileName: report.fileName, location: '第 13 段', quote: '备案单位', kind: 'text' }
  assert.equal(findFilingCitationIndex([sign, form], form), 1)
  assert.equal(findFilingCitationIndex([sign], form), -1)
})

test('历史覆盖说明不会冒充原文，已知段号仍可跳转', () => {
  const reason = '请核对实际文档'
  const model = filingAuditConclusions([], [], { conclusions: [{
    id: 'gap-1', domain: 'system', domainLabel: '系统信息', conclusion: 'pending',
    title: 'report_commission_date', checkKey: 'report_commission_date', reason, sources: ['覆盖缺口'],
    evidence: [
      { attachmentId: report.id, fileName: report.fileName, location: 'R01-04', quote: reason },
      { attachmentId: report.id, fileName: report.fileName, location: '第 22 段', quote: reason },
    ],
  }] })
  const [item] = model.conclusionList
  assert.match(item.title, /投运|投入运行/u)
  assert.equal(model.conclusionCounts.pending, 1)
  assert.equal(item.evidence[0].quote, '')
  assert.equal(hasFilingEvidenceAnchor(wordEvidenceTarget(item.evidence[0], [report])), false)
  assert.equal(hasFilingEvidenceAnchor(wordEvidenceTarget(item.evidence[1], [report])), true)
})

test('历史模型缺陷沿用待复查口径，对用户不冒充人工确认', () => {
  const [item] = filingAuditConclusions([], [], { conclusions: [{
    id: 'carried', domain: 'system', domainLabel: '系统信息', conclusion: 'pending', carriedOver: true,
    title: '上次已确认缺陷待复查', reason: '上次已确认缺陷本次未复现，待复查：等级需核对',
    sources: ['语义质量', '上次已确认'],
  }] }).conclusionList
  assert.equal(item.title, '历史审核发现待复查')
  assert.equal(item.reason, '历史审核发现本次未复现，待复查：等级需核对')
  assert.deepEqual(item.sources, ['语义质量', '历史审核'])
})
