import assert from 'node:assert/strict'
import { test } from 'node:test'
import { pdfFailureText } from '../src/lib/pdfAssets.ts'

test('pdfFailureText 区分接口未接入、文件无效与通用失败', () => {
  assert.match(pdfFailureText({ name: 'UnexpectedResponseException', status: 403 }), /尚未接入/)
  assert.match(pdfFailureText({ name: 'MissingPDFException', status: 404 }), /尚未接入/)
  assert.match(pdfFailureText({ name: 'InvalidPDFException' }), /有效的 PDF/)
  assert.match(pdfFailureText({ name: 'PasswordException' }), /加密/)
  assert.match(pdfFailureText({ name: 'Error' }), /连接业务服务失败/)
  assert.match(pdfFailureText(undefined), /连接业务服务失败/)
})
