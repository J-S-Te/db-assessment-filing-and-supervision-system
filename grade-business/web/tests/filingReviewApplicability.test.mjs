import assert from 'node:assert/strict'
import test from 'node:test'
import { buildFilingReviewDownload, filingReviewPublication } from '../src/lib/filingReviewExport.ts'

/**
 * 用途 创建用于核对公开卡片和下载内容的规则样本。
 * 参数 ruleId 为规则标识，status 为机器状态，review 为已保存的人工意见。
 * 返回值 页面和 CSV 共用的单条规则输入。
 */
function rule(ruleId, status = 'not_applicable', review) {
  return { item: { ruleId, title: ruleId, review },
    check: { ruleId, status, message: '已按本项条件判定适用性' }, issues: [], citations: [] }
}

test('只有纯不适用规则可折叠，人工记录、明确缺陷和独立待核继续可见', () => {
  const rows = [
    rule('rule_not_applicable'),
    rule('saved_human', 'not_applicable', {
      ruleId: 'saved_human', status: 'pending', remark: '保留人工说明', version: 1,
      reviewer: '审批人', reviewedAt: '2026-12-08T01:00:00Z',
    }),
    rule('mixed_gap'),
    rule('mixed_issue'),
    rule('mixed_pass', 'pass'),
    rule('rule_failure', 'fail'),
    rule('rule_pending', 'manual'),
  ]
  const coverage = {
    status: 'partial',
    subchecks: [
      { ruleId: 'receipt_only', key: 'receipt_only', status: 'not_applicable', message: '仅有不适用回执' },
      { ruleId: 'mixed_gap', key: 'core_pending', status: 'insufficient_evidence', message: '此处仍需核对' },
      { ruleId: 'mixed_pass', key: 'other_asset', status: 'not_applicable', message: '独立子项不适用' },
    ],
  }
  const issues = [
    { issueId: 'mixed', ruleId: 'mixed_issue', source: 'deepseek', kind: 'defect',
      status: 'confirmed', message: '另一检查点发现明确缺陷' },
  ]
  const model = filingReviewPublication(rows, issues, coverage)
  assert.deepEqual(model.cards.filter(card => card.notApplicableOnly).map(card => card.ruleId), [
    'rule_not_applicable', 'receipt_only',
  ])
  const { text } = buildFilingReviewDownload(rows, issues, {
    title: '合成备案', scope: '全部审核项', revision: 1, coverage,
  })
  assert.match(text, /"rule_not_applicable","规则结论","不适用"[^\r]+已按本项条件判定适用性/u)
  assert.match(text, /"子项回执","不适用"[^\r]+仅有不适用回执/u)
  assert.match(text, /保留人工说明/u)
  assert.match(text, /此处仍需核对/u)
  assert.match(text, /另一检查点发现明确缺陷/u)
})

test('历史批次同一检查点的通过回执消除过时待核，保留独立原件及人工复核', () => {
  const ruleId = 'filing_certificate'
  const key = 'core_certificate'
  const publicationKey = 'book-certificate-a'
  const evidence = { attachmentId: 'A', fileName: '甲备案表.docx', location: '第 2 段', quote: '有证明' }
  const old = { subcheckRuleId: ruleId, subcheckKey: key, subcheckScopeKey: 'same-legacy-scope',
    attachmentId: evidence.attachmentId, fileName: evidence.fileName, location: evidence.location,
    reason: '历史覆盖缺口已核完' }
  const coverage = { status: 'partial', subchecks: [
    { ruleId, key, scopeKey: 'same-legacy-scope', publicationKey, status: 'checked',
      title: '证明核验', message: '本原件已经核对', evidence: [evidence] },
  ], gaps: [
    old,
    { ...old, attachmentId: 'B', fileName: '乙备案表.docx', reason: '另一原件仍待核' },
  ] }
  const machine = { issueId: 'old', ruleId, checkKey: key, publicationKey, source: 'coverage',
    status: 'pending', kind: 'coverage', message: old.reason, evidence: [evidence] }
  const reviewed = { ...machine, issueId: 'reviewed', message: '保留已复核事项',
    review: { decision: 'checked', remark: '审批人核过', version: 1,
      reviewer: '审批人', reviewedAt: '2026-12-08T01:00:00Z' } }
  const issues = [machine, reviewed]
  const model = filingReviewPublication([], issues, coverage)
  assert.deepEqual(model.visibleIssues.map(issue => issue.issueId), ['reviewed'])
  assert.deepEqual(model.attention.map(entry => entry.message), ['另一原件仍待核'])
  const { text } = buildFilingReviewDownload([], issues, {
    title: '合成备案', scope: '全部审核项', revision: 1, coverage,
  })
  assert.doesNotMatch(text, /历史覆盖缺口已核完/u)
  assert.match(text, /"已通过汇总","已通过"[^\r]+本原件已经核对[^\r]+甲备案表.docx/u)
  assert.match(text, /"待核事项","待核实"[^\r]+另一原件仍待核[^\r]+乙备案表.docx/u)
  assert.match(text, /保留已复核事项[^\r]+审批人核过/u)
})
