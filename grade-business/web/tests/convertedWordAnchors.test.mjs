import assert from 'node:assert/strict'
import test from 'node:test'
import { wordLayoutParagraphIndex, wordTextCitationParagraph } from '../src/lib/filingReviewEvidence.ts'

test('转换后版式只依据真实引文定位旧段号，歧义时退回文字', () => {
  const source = {
    fileName: '原件.doc',
    sections: [{ title: '正文', paragraphs: ['无关内容', '目标原文'], paragraphNumbers: [4, 5] }],
  }
  const options = { convertedLegacy: true, quote: '目标原文', anchorIndexes: [0] }
  assert.equal(wordLayoutParagraphIndex(source, 4, ['无关内容', '目标原文'], options), 1)
  assert.equal(wordLayoutParagraphIndex(source, 4, ['无关内容', '目标原文', '目标原文'], options), undefined)
  assert.equal(wordLayoutParagraphIndex(source, 4, ['无关内容'], options), undefined)
  assert.equal(wordLayoutParagraphIndex(source, 5, ['目标原文', '目标原文'], {
    ...options, anchorIndexes: [1],
  }), undefined)
})

test('旧 DOC 文字回退根据引文重定位，重复和缺失引文保持未定位', () => {
  const source = {
    fileName: '原件.doc',
    sections: [{ title: '正文', paragraphs: ['无关内容', '目标原文'], paragraphNumbers: [4, 5] }],
  }
  assert.equal(wordTextCitationParagraph(source, 4, '目标原文'), 5)
  assert.equal(wordTextCitationParagraph(source, 4, ''), undefined)
  assert.equal(wordTextCitationParagraph(source, 4, '不在文档'), undefined)
  source.sections[0].paragraphs[0] = '目标原文'
  assert.equal(wordTextCitationParagraph(source, 4, '目标原文'), undefined)
  assert.equal(wordTextCitationParagraph({ ...source, fileName: '原件.docx' }, 4, '不在文档'), 4)
})
