import assert from 'node:assert/strict'
import { test } from 'node:test'
import { filingReviewCSV, filingReviewCSVName } from './filingReviewExport.ts'

test('导出全部审核项的已保存意见与预审定位，排除草稿', () => {
  const csv = filingReviewCSV({
    number: '测试备案号', systemName: '合成系统', organizationName: '合成单位', materialRevision: 7, source: 'deepseek',
    items: [
      { ruleId: 'protection_level', title: '安全保护等级', method: '按正文及矩阵核对',
        review: { status: 'fail', remark: '请改为第二级', reviewer: '监管测试员', reviewedAt: '2026-11-30T01:00:00Z' },
        draft: { remark: '不应导出的未保存草稿' } },
      { ruleId: 'object_number', title: '对象编号', method: '检查表二' },
    ],
    checks: new Map([['protection_level', { status: 'fail', message: '灰底标为第一级',
      evidence: [{ fileName: '定级报告.docx', location: '第 14 段', quote: '第一级' }] }]]),
  })
  assert.ok(csv.startsWith('\uFEFF"备案编号"'))
  assert.match(csv, /"7","安全保护等级".*"AI 预审","不通过","灰底标为第一级"/)
  assert.match(csv, /定级报告\.docx · 第 14 段\n第一级/)
  assert.match(csv, /"请改为第二级","监管测试员","2026-11-30T01:00:00Z"/)
  assert.match(csv, /"对象编号".*"未审核"/)
  assert.doesNotMatch(csv, /未保存草稿/)
})

test('审核记录 CSV 保护表格公式并保留引号、逗号和多行备注', () => {
  const csv = filingReviewCSV({
    number: '测试', systemName: '\u200b=2+2', organizationName: '测试,单位', materialRevision: 1,
    items: [{ ruleId: 'seals', title: '签章', method: '核对原件',
      review: { status: 'pending', remark: '核对"用章"\n第二行', reviewer: '\t@user', reviewedAt: '' } }],
    checks: new Map(),
  })
  assert.ok(csv.includes('"\'\u200b=2+2"'))
  assert.ok(csv.includes('"测试,单位"'))
  assert.ok(csv.includes('"核对""用章""\n第二行"'))
  assert.ok(csv.includes('"\'\t@user"'))
  assert.equal(filingReviewCSVName('../备案:01'), '_备案_01-材料审核记录.csv')
})
