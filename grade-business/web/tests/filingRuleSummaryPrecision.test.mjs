import test from 'node:test'
import assert from 'node:assert/strict'
import { buildFilingReviewDownload } from '../src/lib/filingReviewExport.ts'

test('表六张数只保留承载数据的逐条结果，规则摘要保留独立业务事实', () => {
  const note = '表六已定位1张，已确认至少应有1张，完整张数待核。'
  const placeholder = '已核对本检查点的原件依据。'
  const anchor = { attachmentId: 'form', fileName: '备案表.docx', location: '第 410 段', quote: '数据摸底调查表' }
  const rows = [
    { item: { title: '定级对象编号', ruleId: 'object_number' }, citations: [], issues: [],
      check: { status: 'manual', message: [note, placeholder, placeholder, '备案表对象编号编码正确。'].join('\n') } },
    { item: { title: '承载数据准确性', ruleId: 'carried_data' }, citations: [], issues: [
      { issueId: 'table-six', ruleId: 'object_number', checkKey: 'filing_table_6_count', status: 'pending',
        source: 'local_rules', kind: 'pending', message: note, evidence: [anchor] },
    ] },
  ]
  const {text} = buildFilingReviewDownload(rows, [], { title: '合成对象', scope: '全部审核项', revision: 1 })
  assert.equal(text.split(note).length - 1, 1, text)
  assert.match(text, /承载数据准确性.*逐条问题/u)
  assert.match(text, /备案表对象编号编码正确/u)
  assert.doesNotMatch(text, /已核对本检查点的原件依据/u)
})
