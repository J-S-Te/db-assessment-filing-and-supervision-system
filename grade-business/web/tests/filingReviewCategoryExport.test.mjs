import test from 'node:test'
import assert from 'node:assert/strict'
import { buildFilingReviewDownload } from '../src/lib/filingReviewExport.ts'

test('按审核项汇总独立子项与原件出处，表六按承载数据展示', () => {
  const evidence = (id) => ({attachmentId: id, fileName: id + '.docx', location: '第 2 段', quote: '实填'})
  const subcheck = (ruleId, key, title, id, status = 'checked') => ({ruleId, key, title, status, evidence: [evidence(id)]})
  const rows = [
    ['object_number', '定级对象编号'], ['system_information', '系统信息'],
    ['assets', '被测对象资产'], ['carried_data', '承载数据准确性'],
  ].map(([ruleId,title]) => ({item: {ruleId,title}, citations: [], issues: []}))
  const exportResult = buildFilingReviewDownload(rows, [], {title:'备案',scope:'全部审核项',revision:1,
    coverage:{status:'partial',subchecks:[
      subcheck('system_information','core_object_name','定级对象名称','basic'),
      subcheck('assets','report_technology_usage','R02-08','deployment'),
      subcheck('assets','form_report_technology_usage','R02-08','comparison'),
      subcheck('object_number','filing_table_6_count','表六适用性和张数','data','insufficient_evidence'),
    ]}})
  const text = exportResult.text
  assert.match(text, /"系统信息","已通过汇总"[^\r]+basic\.docx/u)
  assert.match(text, /"被测对象资产","已通过汇总"[^\r]+deployment\.docx[^\r]+comparison\.docx/u)
  assert.equal(text.match(/R02-08 新技术新应用采用情况/g)?.length, 1)
  assert.match(text, /"承载数据准确性","待核事项"[^\r]+表六适用性和张数[^\r]+data\.docx/u)
  assert.doesNotMatch(text, /"定级对象编号","待核事项"/u)
})
