import assert from 'node:assert/strict'
import test from 'node:test'
import { filingWorkbenchPath } from '../public/review/review-platform.mjs'

test('静态报告审核只为具有备案页面和审核权限的用户提供同源备案入口', () => {
  const actor = { pages: ['/review', '/filings'], permissions: ['admin.grade.report.audit', 'admin.grade.filing.audit'] }
  assert.equal(filingWorkbenchPath(actor), '/filings')
  assert.equal(filingWorkbenchPath({ ...actor, pages: ['/review'] }), undefined)
  assert.equal(filingWorkbenchPath({ ...actor, permissions: ['admin.grade.report.audit'] }), undefined)
  assert.equal(filingWorkbenchPath(null), undefined)
})
