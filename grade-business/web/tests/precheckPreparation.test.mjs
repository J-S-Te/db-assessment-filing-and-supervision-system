import assert from 'node:assert/strict'
import test from 'node:test'
import { precheckProgress } from '../src/lib/precheckProgress.ts'

test('冷任务显示材料准备，热任务沿用正常的排队提示', () => {
  const queued = { id: 'audit', status: 'queued', stale: false }
  const preparing = precheckProgress({ ...queued, preparingMaterials: true })
  assert.equal(preparing?.message, '正在准备审核材料')
  assert.match(preparing?.detail ?? '', /自动开始预审/u)
  assert.equal(precheckProgress(queued)?.message, '等待后台检查')
})
