import assert from 'node:assert/strict'
import test from 'node:test'
import * as review from '../src/lib/filingReviewEvidence.ts'
import * as output from '../src/lib/filingReviewExport.ts'

const form = { id: 'form', kind: 'filing_form', fileName: '备案表.doc' }
const report = { id: 'report', kind: 'classification_report', fileName: '定级报告.docx' }
const seal = { attachmentId: form.id, fileName: form.fileName, location: '第 13 段',
  quote: '备 案 单 位：台州市统计局（盖章）', wordAnchor: { paragraph: 13 } }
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
  assert.match(csv, /"报告用章","待核事项"[\s\S]*?第 13 段 · 备 案 单 位：台州市统计局（盖章）/u)
  assert.match(csv, /"安全保护等级","已通过汇总"/u)
})

test('手动使用文字定位时，旧 DOC 按第 13 段和第 258 段的引文恢复物理段号', () => {
  const doc = { fileName: form.fileName, category: '备案表', sections: [{
    title: '正文', paragraphs: [caption.quote, '备案单位: 台州市统计局(盖章)', level.quote],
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
      { str: '台州市统计局（盖章）', transform: [10, 0, 0, 10, 84, 125], width: 95, height: 10 }],
  ]
  const read = async page => pages[page - 1]
  assert.deepEqual(await review.findFilingPdfQuote(2, seal.quote, read), { page: 2, bbox: [30, 125, 179, 135] })
  assert.equal(await review.findFilingPdfQuote(2, '正文不存在', read), undefined)
  assert.equal(await review.findFilingPdfQuote(2, seal.quote, async () => pages[1]), undefined)
})
test('已通过规则保留服务端通过原因', () => {
  const pass = { ruleId: 'unit_information', status: 'pass', message: '已从本对象的实际原文核对字段\n单位名称与备案表一致，已核对原件。', evidence: [level] }
  const rows = review.reviewRows([{ ruleId: 'unit_information', title: '单位信息' }],
    new Map([['unit_information', pass]]))
  const model = output.filingReviewPublication(rows, [], { subchecks: [] })
  const entry = model.passedGroups.find(group => group.ruleId === 'unit_information')?.entries[0]
  assert.ok(entry?.details.has('单位名称与备案表一致，已核对原件。'))
  assert.ok(![...(entry?.details ?? [])].some(line => line.includes('已从本对象的实际原文核对字段')))
})

test('语义质量意见进入审核批注 CSV', () => {
  const rows = review.reviewRows([{ ruleId: 'business_description', title: '业务描述准确性' }], new Map())
  const coverage = { subchecks: [], quality: { status: 'complete', findings: [{
    category: 'system_description', type: 'inconsistent', severity: 'advisory',
    message: '定级报告互联情况与备案表不一致。', location: '报告第 14 段', evidence: [level],
  }] } }
  const csv = output.buildFilingReviewDownload(rows, [], { title: '馆室', scope: '全部审核项', revision: 2, coverage }).text
  assert.match(csv, /语义质量/u)
  assert.match(csv, /定级报告互联情况与备案表不一致/u)
})
test('语义质量与审核问题证据和结论重复时不再重复展示', () => {
  const finding = { category: 'system_description', type: 'inconsistent', severity: 'advisory',
    message: '定级报告互联情况与备案表不一致。', evidence: [level] }
  const issue = { ruleId: 'business_description', checkKey: 'business_description', status: 'pending', source: 'deepseek',
    message: '定级报告互联情况与备案表不一致。', evidence: [level] }
  assert.equal(output.qualityFindingRepeatsAudit(finding, [issue]), true)
  assert.equal(output.qualityFindingRepeatsAudit({ ...finding, message: '定级报告建设时间与投运时间不一致。' }, [issue]), false)
  const csv = output.buildFilingReviewDownload(
    review.reviewRows([{ ruleId: 'business_description', title: '业务描述准确性' }], new Map()),
    [issue], { title: '馆室', scope: '全部审核项', revision: 2, coverage: { subchecks: [],
      quality: { status: 'complete', findings: [finding] } } }).text
  assert.ok(!csv.includes('语义质量'))
})
test('统一审核结论按域合并质量意见与审核问题', () => {
  const rows = review.reviewRows([{ ruleId: 'business_description', title: '业务描述准确性' }], new Map())
  const issue = { issueId: 'issue-1', ruleId: 'business_description', checkKey: 'business_description',
    status: 'pending', source: 'deepseek', message: '定级报告互联情况与备案表不一致。', evidence: [level] }
  const quality = { category: 'system_description', type: 'inconsistent', severity: 'advisory',
    message: '定级报告互联情况与备案表不一致。', evidence: [level] }
  const result = output.filingAuditConclusions(rows, [issue], {
    subchecks: [], quality: { status: 'complete', findings: [quality] },
  })
  assert.equal(result.conclusionList.length, 1)
  assert.equal(result.conclusionList[0].conclusion, 'pending')
  assert.deepEqual(result.conclusionList[0].sources, ['AI', '语义质量'])
  assert.equal(result.conclusionGroups[0].domainLabel, '业务与数据')
})
test('统一结论 CSV 一行一个事项并保留来源', () => {
  const rows = review.reviewRows([{ ruleId: 'business_description', title: '业务描述准确性' }], new Map())
  const issue = { issueId: 'issue-2', ruleId: 'business_description', checkKey: 'business_description',
    status: 'confirmed', source: 'deepseek', message: '业务类型与描述不一致。', evidence: [level] }
  const result = output.filingAuditConclusions(rows, [issue], { subchecks: [] })
  const csv = output.buildAuditConclusionDownload(result, { title: '馆室', scope: '全部审核项', revision: 2 }).text
  assert.match(csv, /"审核域","审核项","结论","原因","来源"/u)
  assert.match(csv, /"业务与数据","业务描述准确性","明确缺陷","业务类型与描述不一致。","AI"/u)
  assert.match(csv, /"已通过项","已通过"/u)
})
test('存在服务端统一结论时直接消费服务端结果', () => {
  const rows = review.reviewRows([{ ruleId: 'unit_information', title: '单位信息' }], new Map())
  const result = output.filingAuditConclusions(rows, [], { subchecks: [], conclusions: [{
    id: 'server-1', domain: 'unit', domainLabel: '单位信息', title: '服务端结论',
    conclusion: 'defect', reason: '服务端已完成归并。', sources: ['AI', '语义质量'], ruleIds: ['unit_information'],
    quality: true, evidence: [level],
  }] })
  assert.equal(result.conclusionList.length, 1)
  assert.equal(result.conclusionList[0].title, '服务端结论')
  assert.deepEqual(result.conclusionCounts, { defect: 1, pending: 0, attention: 0, conflict: 0 })
})

test('质量建议关注按需核对、文字修改和提示分级', () => {
  const base = { id: 'q', domain: 'other', domainLabel: '质量', title: '文字质量', conclusion: 'attention',
    quality: true, reason: '', evidence: [] }
  assert.equal(output.auditAttentionGrade({ ...base, reason: '“系统”重复出现' }), 'text')
  assert.equal(output.auditAttentionGrade({ ...base, reason: '定级对象名称不一致' }), 'check')
  assert.equal(output.auditAttentionGrade({ ...base, reason: '建议进一步说明' }), 'hint')
  assert.equal(output.auditAttentionGrade({ ...base, conclusion: 'defect', reason: '名称不一致' }), '')
})

test('人工确认结论可导出为绝对召回基准标注', () => {
  const finding = { id: 'q1', domain: 'unit', domainLabel: '单位信息', title: '单位名称', conclusion: 'defect',
    reason: '名称不一致', evidence: [], sources: [], ruleIds: [], quality: false, checkKey: 'unit_name' }
  const file = output.buildAuditBenchmarkLabels([finding], { q1: { decision: 'confirmed', remark: '人工确认', reviewer: '审核员', reviewedAt: '2026-12-09T08:00:00Z' } })
  const labels = JSON.parse(file.text)
  assert.equal(labels.length, 1)
  assert.equal(labels[0].checkKey, 'unit_name')
  assert.equal(labels[0].humanDecision, 'confirmed')
  assert.equal(labels[0].humanRemark, '人工确认')
  assert.equal(labels[0].reviewer, '审核员')
  assert.equal(labels[0].reviewedAt, '2026-12-09T08:00:00Z')
  assert.equal(output.buildAuditBenchmarkLabels([finding], { q1: { decision: 'dismissed' } }).text.trim(), '[]')
})

test('只有完整质量和未过期结果才允许条件复用', () => {
  assert.equal(output.canReuseCompletedAudit(false, { status: 'complete', quality: { status: 'complete' } }), true)
  assert.equal(output.canReuseCompletedAudit(true, { status: 'complete', quality: { status: 'complete' } }), false)
  assert.equal(output.canReuseCompletedAudit(false, { status: 'partial', quality: { status: 'complete' } }), true)
  assert.equal(output.canReuseCompletedAudit(false, { status: 'complete', quality: { status: 'partial' } }), true)
})
