import assert from 'node:assert/strict'
import test from 'node:test'
import { buildFilingCorrectionNotice, filingCorrectionNoticeEntries } from '../src/lib/filingCorrectionNotice.ts'
import { stageFilingCorrectionDraft, takeFilingCorrectionDraft } from '../src/lib/filingCorrectionDraft.ts'
import { filingReviewPublication } from '../src/lib/filingReviewExport.ts'

test('补正告知单包含全部明确缺陷和勾选的待核项，排除未采纳与未选项', () => {
  const base = { ruleId: 'unit_information', status: 'confirmed', kind: 'defect', source: 'local_rules' }
  const model = filingReviewPublication([], [
    { ...base, issueId: 'fixed', message: '单位地址与原件不一致', evidence: [
      { attachmentId: 'form', fileName: '备案表.docx', location: '第 3 页', quote: '单位原件地址' },
    ] },
    { ...base, issueId: 'ignored', message: '已不采纳问题', review: { decision: 'dismissed' } },
    { ...base, issueId: 'pending', status: 'pending', message: '核查单位联系人' },
    { ...base, issueId: 'optional', status: 'pending', message: '核查单位简介' },
  ], { status: 'partial', gaps: [{ reason: '扫描页文字未识别' }] }, true)
  const entries = filingCorrectionNoticeEntries(model)
  const notice = buildFilingCorrectionNotice({ title: '审阅[备案]/对象', revision: 8 }, entries, new Set(['issue:pending']))
  assert.match(notice.text, /^# 备案材料补正告知单/mu)
  assert.match(notice.text, /审阅\\\[备案\\\]\/对象/u)
  assert.match(notice.text, /单位地址与原件不一致.*备案表\.docx.*第 3 页/u)
  assert.match(notice.text, /待补充核实[\s\S]*核查单位联系人/u)
  assert.doesNotMatch(notice.text, /已不采纳问题|核查单位简介|扫描页文字未识别|单位原件地址/u)
  assert.match(notice.fileName, /-补正告知单\.md$/u)
  assert.match(notice.comment, /核查单位联系人/u)
})

test('补正原因草稿只在对应备案的详情提取一次', () => {
  const staged = { filingId: 'A', version: 7, comment: '来自最近一版' }
  stageFilingCorrectionDraft(staged)
  assert.equal(takeFilingCorrectionDraft('B'), undefined)
  assert.deepEqual(takeFilingCorrectionDraft('A'), staged)
  assert.equal(takeFilingCorrectionDraft('A'), undefined)

  const cancel = stageFilingCorrectionDraft(staged)
  cancel()
  assert.equal(takeFilingCorrectionDraft('A'), undefined)
})
