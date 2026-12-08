import assert from 'node:assert/strict'
import test from 'node:test'
import * as review from '../src/lib/filingReviewEvidence.ts'
import * as output from '../src/lib/filingReviewExport.ts'

const form = { id: 'form', kind: 'filing_form', fileName: '备案表.doc' }
const report = { id: 'report', kind: 'classification_report', fileName: '定级报告.docx' }
const seal = { attachmentId: form.id, fileName: form.fileName, location: '第 13 段',
  quote: '备 案 单 位：示例统计单位（盖章）', wordAnchor: { paragraph: 13 } }
const level = { attachmentId: form.id, fileName: form.fileName, location: '第 258 段',
  quote: '√第二级', wordAnchor: { paragraph: 258 } }
const caption = { attachmentId: form.id, fileName: form.fileName, location: '第 410 段',
  quote: '表六（ / ）数据摸底调查表', wordAnchor: { paragraph: 410 } }
const rules = [{ ruleId: 'unit_information', title: '单位信息' }, { ruleId: 'protection_level', title: '安全保护等级' },
  { ruleId: 'seals', title: '报告用章' }, { ruleId: 'carried_data', title: '承载数据准确性' }]

test('卡片拒绝规则 ID 不一致的摘要，表六回执进入承载数据', () => {
  const crossed = { ruleId: 'protection_level', status: 'manual', message: '侵害客体', evidence: [level] }
  const tableSix = { issueId: 'table6', ruleId: 'object_number', checkKey: 'filing_table_6_count',
    status: 'confirmed', source: 'local_rules', message: '表六应有一张', evidence: [caption] }
  const rows = review.reviewRows(rules, new Map([['unit_information', crossed], ['protection_level', crossed]]),
    undefined, undefined, [tableSix])
  assert.equal(rows.find(row => row.item.ruleId === 'unit_information').check, undefined)
  assert.equal(rows.find(row => row.item.ruleId === 'protection_level').check, crossed)
  assert.deepEqual(rows.find(row => row.item.ruleId === 'carried_data').issues, [tableSix])
})

test('页面和 CSV 共享子项原文，报告用章保留第 13 段的实际文字', () => {
  const rows = review.reviewRows(rules, new Map())
  const coverage = { status: 'partial', subchecks: [
    { ruleId: 'protection_level', key: 'core_final_level', title: '最终保护等级', status: 'checked', evidence: [level] },
    { ruleId: 'seals', key: 'filing_cover_seal', title: '备案表封面用章',
      status: 'insufficient_evidence', message: '需人工查验原件印章图像', evidence: [seal] },
    { ruleId: 'object_number', key: 'filing_table_6_count', title: '表六适用性和张数',
      status: 'issue_found', message: '张数有误', evidence: [caption] },
  ] }
  const model = output.filingReviewPublication(rows, [], coverage)
  assert.deepEqual(model.passedGroups[0].entries[0].evidence, [level])
  assert.deepEqual(model.attention.find(entry => entry.ruleId === 'seals').evidence, [seal])
  assert.deepEqual(model.attention.find(entry => entry.ruleId === 'carried_data').evidence, [caption])
  const csv = output.buildFilingReviewDownload(rows, [], { title: 'CATI', scope: '全部审核项', revision: 6, coverage }).text
  assert.match(csv, /"报告用章","待核事项"[\s\S]*?第 13 段 · 备 案 单 位：示例统计单位（盖章）/u)
  assert.match(csv, /"安全保护等级","已通过汇总"/u)
})

test('手动使用文字定位时，旧 DOC 按第 13 段和第 258 段的引文恢复物理段号', () => {
  const doc = { fileName: form.fileName, category: '备案表', sections: [{
    title: '正文', paragraphs: [caption.quote, '备案单位: 示例统计单位(盖章)', level.quote],
    paragraphNumbers: [13, 39, 258],
  }] }
  for (const [evidence, paragraph] of [[seal, 39], [level, 258]]) {
    const target = review.wordEvidenceTarget(evidence, [form, report])
    assert.equal(review.wordTextCitationParagraph(doc, target.paragraph, target.quote, true), paragraph)
  }
})

test('当前附件过滤保留双边引用和同一批次的汇总口径', () => {
  const outside = { ...seal, attachmentId: report.id, fileName: report.fileName }
  const coverage = { subchecks: [
    { ruleId: 'protection_level', key: 'core_final_level', status: 'checked', evidence: [outside] },
    { ruleId: 'seals', key: 'filing_cover_seal', status: 'checked', evidence: [seal] },
    { ruleId: 'carried_data', key: 'data_scope', status: 'issue_found', evidence: [seal, outside] },
  ] }
  const scoped = review.scopedFilingReviewCoverage(coverage, form)
  const rows = review.reviewRows(rules, new Map(), form, undefined, [], scoped)
  const published = output.filingReviewPublication(rows, [], scoped, true)
  assert.deepEqual(published.passedGroups.map(group => group.ruleId), ['seals'])
  assert.deepEqual(published.attention.map(entry => entry.evidence), [[seal, outside]])
})

test('PDF 文本层按连续引文定位实际页和对应文字矩形', async () => {
  const pages = [
    [{ str: '表六数据摸底调查表', transform: [10, 0, 0, 10, 20, 200], width: 100, height: 10 }],
    [{ str: '备 案 单 位：', transform: [10, 0, 0, 10, 30, 125], width: 54, height: 10 },
      { str: '示例统计单位（盖章）', transform: [10, 0, 0, 10, 84, 125], width: 95, height: 10 }],
  ]
  const read = async page => pages[page - 1]
  assert.deepEqual(await review.findFilingPdfQuote(2, seal.quote, read), { page: 2, bbox: [30, 125, 179, 135] })
  assert.equal(await review.findFilingPdfQuote(2, '正文不存在', read), undefined)
  assert.equal(await review.findFilingPdfQuote(2, seal.quote, async () => pages[1]), undefined)
})
