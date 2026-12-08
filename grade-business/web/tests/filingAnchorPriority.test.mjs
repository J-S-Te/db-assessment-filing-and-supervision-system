import test from 'node:test'
import assert from 'node:assert/strict'
import { issueReviewCitations, wordEvidenceTarget } from '../src/lib/filingReviewEvidence.ts'

test('先展示具体段落，再展示只有章节编号的人工查阅入口', () => {
  const attachment = {id:'report',kind:'classification_report',fileName:'定级报告.docx'}
  const chapter = {attachmentId:attachment.id,fileName:attachment.fileName,location:'R14',quote:''}
  const signature = {...chapter,location:'第 134 段',quote:'合成责任单位（盖章）',wordAnchor:{paragraph:134}}
  const citations = issueReviewCitations({evidence:[chapter], reviewLocations:[{...signature,label:'查验印章'}]})
  assert.equal(citations[0].evidence.location, signature.location)
  assert.equal(citations[0].reviewRange, true)
  assert.equal(wordEvidenceTarget(citations[0].evidence, [attachment])?.paragraph, 134)
  assert.equal(citations[1].evidence.location, chapter.location)
})
