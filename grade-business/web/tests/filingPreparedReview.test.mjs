import assert from 'node:assert/strict'
import test from 'node:test'
import * as navigation from '../src/lib/filingReviewEvidence.ts'

const { wordEvidenceTarget, wordLayoutParagraphIndex } = navigation

const pdf = { id: 'report', fileName: '定级报告.pdf', kind: 'classification_report' }
const word = { id: 'form', fileName: '备案表.docx', kind: 'filing_form' }

test('PDF 点击已核验引文时打开真实物理页并携带矩形', () => {
  const evidence = {
    attachmentId: 'report', fileName: pdf.fileName, location: '第 2 页', quote: '定级对象名称',
    pdfAnchor: { page: 2, bbox: [10, 20, 110, 40] },
  }
  assert.equal(wordEvidenceTarget(evidence, [pdf])?.page, 2)
  assert.deepEqual(wordEvidenceTarget(evidence, [pdf])?.pdfBBox, [10, 20, 110, 40])
  const invalid = { ...evidence, pdfAnchor: { page: 2, bbox: [10, 40, 110, 20] } }
  assert.equal(wordEvidenceTarget(invalid, [pdf])?.page, 2)
  assert.equal(wordEvidenceTarget(invalid, [pdf])?.pdfBBox, undefined)
  assert.equal(wordEvidenceTarget(evidence, [word]), undefined)
})

test('Word 引文继续使用实际段落和原句', () => {
  const evidence = {
    attachmentId: 'form', fileName: word.fileName, location: '表二', quote: '定级对象名称',
    wordAnchor: { paragraph: 12, table: 2, row: 1, column: 1 },
  }
  const target = wordEvidenceTarget(evidence, [word])
  assert.equal(target?.paragraph, 12)
  assert.equal(target?.quote, '定级对象名称')
  assert.equal(target?.pdfBBox, undefined)
})

test('归档 PDF 使用完整成员路径及物理页坐标', () => {
  const attachment = { id: 'package', fileName: '备案包.zip', kind: 'filing_package' }
  const target = wordEvidenceTarget({
    attachmentId: 'package', fileName: '备案包.zip / 甲/报告.pdf', location: '第 3 页',
    quote: '最终等级', pdfAnchor: { page: 3, bbox: [12, 24, 120, 48] },
  }, [attachment])
  assert.equal(target?.member, '甲/报告.pdf')
  assert.equal(target?.page, 3)
  assert.deepEqual(target?.pdfBBox, [12, 24, 120, 48])
})

test('跨附件引用等到目标附件挂载后才交付定位，并拒绝迟到的旧点击', async () => {
  assert.equal(typeof navigation.activateFilingEvidence, 'function')
  const target = { attachment: pdf, page: 2 }
  let active = word.id
  let valid = true
  const events = []
  let settle
  const wait = () => new Promise(resolve => { settle = resolve })
  const result = navigation.activateFilingEvidence(target, () => active, id => {
    events.push('切换:' + id)
    active = id
  }, wait, () => valid)
  assert.deepEqual(events, ['切换:report'])
  settle()
  assert.equal(await result, target)

  active = word.id
  const stale = navigation.activateFilingEvidence(target, () => active, id => { active = id }, wait, () => valid)
  valid = false
  settle()
  assert.equal(await stale, undefined)
})

test('Word 目标段号偏移时按归一化的唯一引文定位', () => {
  const source = { fileName: word.fileName, sections: [{ title: '正文', paragraphs: ['原预计位置', '目标段落'],
    paragraphNumbers: [12, 13] }] }
  const found = wordLayoutParagraphIndex(source, 12, ['原预计位置', '本系统部署在　Ａ区，\n由本单位管理。'], {
    quote: '本系统部署在A区,由本单位管理', anchorIndexes: [0], recoverOffset: true,
  })
  assert.equal(found, 1)
  assert.equal(wordLayoutParagraphIndex(source, 137,
    ['本系统部署在A区，由本单位管理', '本系统部署在A区，由本单位管理'],
    { quote: '本系统部署在A区,由本单位管理', recoverOffset: true }), undefined)
})

test('OCR 虚拟段号优先跟随同一文件内唯一的内嵌图片关系', () => {
  const source = wordEvidenceTarget({
    attachmentId: 'form', fileName: word.fileName, kind: 'image_location',
    location: '第 137 段 · 内嵌图像 image1.png', quote: '本机 OCR 标签：数据库服务器',
  }, [word])
  const pictures = [{ paragraph: 12, name: 'image1.png' }, { paragraph: 30, name: 'image2.png' }]
  assert.equal(navigation.wordCitationPictureIndex(pictures, source?.paragraph, source?.pictureName), 0)
  assert.equal(navigation.wordCitationPictureIndex([...pictures, { paragraph: 61, name: 'image1.png' }],
    source?.paragraph, source?.pictureName), undefined)
})

test('PDF 兼容原坐标并单独读取已归一化的页号和 BBox', () => {
  const target = wordEvidenceTarget({
    attachmentId: 'report', fileName: pdf.fileName, location: '第 2 页', quote: '定级对象名称',
    pdfAnchor: { page: 2, bbox: [10, 20, 110, 40], normalized: { page_num: 2, bbox: [.1, .2, .3, .4] } },
  }, [pdf])
  assert.equal(target?.page, 2)
  assert.deepEqual(target?.pdfBBox, [10, 20, 110, 40])
  assert.deepEqual(target?.pdfNormalizedBBox, [.1, .2, .3, .4])
  const pageOnly = wordEvidenceTarget({
    attachmentId: 'report', fileName: pdf.fileName, location: '定级对象', quote: '',
    pdfAnchor: { page: 3, bbox: [0, 0, 0, 0] },
  }, [pdf])
  assert.equal(pageOnly?.page, 3)
  assert.equal(pageOnly?.pdfBBox, undefined)
})
