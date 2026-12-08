import assert from 'node:assert/strict'
import test from 'node:test'
import { buildFilingReviewDownload, filingReviewPublication } from '../src/lib/filingReviewExport.ts'

const context = { title: '合成备案', scope: '全部审核项', revision: 1 }

test('历史规则清单之外的待核与缺陷按 CSV 使用的业务大类生成卡片', () => {
  const rows = [{
    item: { ruleId: 'responsible_person', title: '直接负责人' },
    check: { status: 'manual', message: '' },
    issues: [], citations: [],
  }]
  const issues = [{
    issueId: 'unit', ruleId: 'unit_information', status: 'confirmed',
    source: 'local_rules', message: '主管部门不同',
  }]
  const coverage = {
    ruleExecutions: [
      { ruleId: 'assets', title: '被测对象资产' },
      { ruleId: 'unit_information', title: '单位信息' },
      { ruleId: 'business_description', title: '业务描述' },
    ],
    subchecks: [
      { ruleId: 'responsible_person', key: 'core_person', status: 'checked' },
      { ruleId: 'assets', key: 'asset_position', status: 'insufficient_evidence', message: '部署位置待确认' },
      { ruleId: 'object_number', key: 'filing_table_6_count', status: 'issue_found', message: '表六张数有误' },
    ],
    gaps: [{ subcheckRuleId: 'business_description', reason: '业务功能待确认' }],
  }
  const { text } = buildFilingReviewDownload(rows, issues, { ...context, coverage })
  assert.match(text, /"被测对象资产","待核事项"[^\r]+部署位置待确认/u)
  assert.match(text, /"单位信息","逐条问题"[^\r]+主管部门不同/u)
  assert.match(text, /"承载数据准确性","子项回执"[^\r]+表六张数有误/u)
  assert.match(text, /"业务描述","待核事项"[^\r]+业务功能待确认/u)

  const publication = filingReviewPublication(rows, issues, coverage)
  const cards = publication.cards ?? []
  assert.deepEqual(cards.filter(card => !card.passedOnly).map(card => [
    card.ruleId, card.title, [...card.issues, ...card.attention].map(entry => entry.message),
  ]), [
    ['unit_information', '单位信息', ['主管部门不同']],
    ['assets', '被测对象资产', ['部署位置待确认']],
    ['carried_data', '承载数据准确性', ['表六张数有误']],
    ['business_description', '业务描述', ['业务功能待确认']],
  ])
  assert.equal(cards.find(card => card.ruleId === 'responsible_person')?.passedOnly, true)
  assert.ok(publication.passedGroups.some(group => group.ruleId === 'responsible_person'))
})

test('有已保存人工意见或子项缺口的通过规则仍显示在审核卡片中', () => {
  const rows = [
    {
      item: { ruleId: 'system_information', title: '系统信息', review: { status: 'pass', remark: '保留人工意见' } },
      check: { status: 'pass', message: '已核对本检查点的原件依据' },
      issues: [], citations: [],
    },
    {
      item: { ruleId: 'assets', title: '被测对象资产' },
      check: { status: 'pass', message: '' },
      issues: [], citations: [],
    },
  ]
  const coverage = { subchecks: [
    { ruleId: 'assets', key: 'core_asset_position', status: 'insufficient_evidence', message: '部署位置待确认' },
  ] }
  const publication = filingReviewPublication(rows, [], coverage)
  assert.deepEqual(publication.cards?.map(({ ruleId, passedOnly }) => [ruleId, passedOnly]), [
    ['system_information', false],
    ['assets', false],
  ])
})
