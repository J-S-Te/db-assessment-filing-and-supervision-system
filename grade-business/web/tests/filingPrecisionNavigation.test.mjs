import assert from 'node:assert/strict'
import test from 'node:test'
import { activateFilingEvidence, sameFilingCitationPosition, wordEvidenceTarget, wordLayoutParagraphIndex } from '../src/lib/filingReviewEvidence.ts'
import { wordLayoutGridCell } from '../src/lib/filingWordLayout.ts'

test('跨附件等待挂载，旧定位不能覆盖后来的点击', async () => {
  const report = { id: 'report', kind: 'classification_report', fileName: '报告.docx' }
  const form = { id: 'form', kind: 'filing_form', fileName: '备案表.docx' }
  let active = form.id
  let generation = 1
  let mounted
  const pending = activateFilingEvidence({ attachment: report, paragraph: 5 }, () => active,
    id => { active = id }, () => new Promise(resolve => { mounted = resolve }), () => generation === 1)
  assert.equal(active, report.id)
  generation = 2
  const current = await activateFilingEvidence({ attachment: form, paragraph: 2 }, () => active,
    id => { active = id }, () => Promise.resolve(), () => generation === 2)
  mounted()
  assert.equal(await pending, undefined)
  assert.equal(current?.attachment.id, form.id)
})

test('Word 网格按合并单元格坐标定位，错段再按归一原句定位', () => {
  const merged = { colSpan: 2, rowSpan: 2 }
  const first = { colSpan: 1, rowSpan: 1 }
  const second = { colSpan: 1, rowSpan: 1 }
  const rows = [{ cells: [merged, first] }, { cells: [second] }]
  assert.equal(wordLayoutGridCell(rows, 2, 2), merged)
  assert.equal(wordLayoutGridCell(rows, 2, 3), second)
  assert.equal(wordLayoutGridCell(rows, 2, 4), undefined)
  assert.equal(wordLayoutParagraphIndex({ fileName: '报告.docx', sections: [] }, 10,
    ['相邻段落', '民意 CATI　系统，已上线'], { quote: '民意CATI系统, 已上线', anchorIndexes: [0], recoverOffset: true }), 1)
})

test('内嵌拓扑图接受连续及空白分隔的原件段号，PDF 同页不同 BBox 不互换', () => {
  const report = { id: 'report', kind: 'classification_report', fileName: '报告.docx' }
  const image = { attachmentId: report.id, fileName: report.fileName, quote: '数据库服务器',
    kind: 'image_location', location: '第137段・内嵌图像 image1.png' }
  assert.equal(wordEvidenceTarget(image, [report])?.pictureName, 'image1.png')
  const pdf = { attachmentId: 'pdf', fileName: '报告.pdf', quote: '第三行', location: '第 2 页',
    pdfAnchor: { page: 2, bbox: [10, 10, 20, 20], normalized: { page_num: 2, bbox: [0.1, 0.1, 0.2, 0.2] } } }
  const other = { ...pdf, pdfAnchor: { ...pdf.pdfAnchor, normalized: { page_num: 2, bbox: [0.3, 0.1, 0.4, 0.2] } } }
  assert.equal(sameFilingCitationPosition(pdf, other), false)
  const adjacent = { ...image, wordAnchor: { paragraph: 137, table: 3, row: 3, column: 2 } }
  assert.equal(sameFilingCitationPosition({ ...adjacent, wordAnchor: { ...adjacent.wordAnchor, row: 2 } }, adjacent), false)
})
