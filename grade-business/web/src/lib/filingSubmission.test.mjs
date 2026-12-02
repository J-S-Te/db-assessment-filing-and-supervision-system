import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  filingSubmissionBody, prepareFilingSubmission, selectFilingSubmissionFile,
} from './filingSubmission.ts'

const filingForm = new File(['form'], '备案表.DOC')
const classificationReport = new File(['report'], '定级报告.pdf')
const fields = { systemName: ' 示例系统 ', level: '2' }

test('两类材料分别选择，同类重新选择只替换该类', () => {
  const initial = selectFilingSubmissionFile({}, 'filingForm', filingForm).files
  assert.equal(prepareFilingSubmission(fields, initial), undefined)
  const pair = selectFilingSubmissionFile(initial, 'classificationReport', classificationReport).files
  const replacement = new File(['latest form'], '备案表.docx')
  const updated = selectFilingSubmissionFile(pair, 'filingForm', replacement).files
  assert.deepEqual(prepareFilingSubmission(fields, updated), {
    systemName: '示例系统', level: '2', organizationName: undefined,
    filingForm: replacement, classificationReport,
  })
  assert.equal(pair.filingForm, filingForm)
})

test('取消或选择无效文件时保留当前原件', () => {
  const pair = { filingForm, classificationReport }
  assert.deepEqual(selectFilingSubmissionFile(pair, 'filingForm'), { files: pair })
  for (const invalid of [new File([], '空白.pdf'), new File(['image'], '图片.png'),
    new File([new Uint8Array(20 * 1024 * 1024 + 1)], '超限.docx')]) {
    const selection = selectFilingSubmissionFile(pair, 'filingForm', invalid)
    assert.equal(selection.files, pair)
    assert.match(selection.error, /备案表/)
  }
})

test('双端提交载荷只包含所需字段及两份原件', () => {
  const pair = { filingForm, classificationReport }
  assert.equal(prepareFilingSubmission({ ...fields, organizationName: '   ' }, pair), undefined)
  assert.equal(prepareFilingSubmission({ ...fields, level: '6' }, pair), undefined)
  assert.equal(prepareFilingSubmission({ ...fields, systemName: '   ' }, pair), undefined)
  const operator = prepareFilingSubmission(fields, pair)
  const institution = prepareFilingSubmission({ ...fields, organizationName: ' 示例单位 ' }, pair)
  const requestId = '00000000-0000-4000-8000-000000000001'
  const operatorBody = filingSubmissionBody(operator, requestId)
  assert.deepEqual([...operatorBody.keys()].sort(),
    ['classificationReport', 'filingForm', 'level', 'requestId', 'systemName'])
  assert.equal(operatorBody.get('requestId'), requestId)
  assert.equal(operatorBody.get('systemName'), '示例系统')
  assert.equal(operatorBody.get('level'), '2')
  assert.equal(operatorBody.get('filingForm').name, filingForm.name)
  assert.equal(operatorBody.get('classificationReport').name, classificationReport.name)
  const institutionBody = filingSubmissionBody(institution, requestId)
  assert.deepEqual([...institutionBody.keys()].sort(),
    ['classificationReport', 'filingForm', 'level', 'organizationName', 'requestId', 'systemName'])
  assert.equal(institutionBody.get('organizationName'), '示例单位')
})

test('运营者补件草稿沿用本单位 JSON 接口，仅保存基本信息', async (t) => {
  const { saveOperatorFilingDraft } = await import('./filingSubmission.ts')
  const draft = { id: 'created-draft', version: 1, status: 'draft' }
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(draft, { status: 201 }))
  const submission = prepareFilingSubmission(fields, { filingForm, classificationReport })
  assert.deepEqual(await saveOperatorFilingDraft('甲 & 乙', submission), draft)
  assert.equal(fetch.mock.calls.length, 1)
  const [url, request] = fetch.mock.calls[0].arguments
  assert.equal(url, '/api/v1/operator/filings?organization=%E7%94%B2+%26+%E4%B9%99')
  assert.equal(request.method, 'POST')
  assert.equal(request.headers.get('Content-Type'), 'application/json')
  assert.deepEqual(JSON.parse(request.body), { systemName: '示例系统', level: '2' })
})
