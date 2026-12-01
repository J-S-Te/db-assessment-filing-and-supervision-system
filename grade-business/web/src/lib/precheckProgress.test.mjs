import assert from 'node:assert/strict'
import { test } from 'node:test'
import { formatPrecheckDuration, precheckProgress, precheckTotalDuration } from './precheckProgress.ts'

const material = { attachmentId: 'one', fileName: '材料.docx', status: 'reviewed' }

test('排队从零开始，读取和汇总阶段没有估算进度', () => {
  assert.equal(precheckProgress({ status: 'queued' })?.value, 0)
  assert.equal(precheckProgress({ status: 'running', progressStage: 'materials' })?.value, undefined)
  const summary = precheckProgress({ status: 'running', progressStage: 'deepseek_summary',
    materialReviewTotal: 1, materialReviews: [material] })
  assert.equal(summary?.message, 'AI 正在汇总审核结论')
  assert.equal(summary?.value, undefined)
  assert.deepEqual(summary?.count, { processed: 1, total: 1 })
})

test('逐份审核进度取自已处理条数和材料总数', () => {
  const job = { status: 'running', progressStage: 'deepseek', materialReviewTotal: 2 }
  assert.equal(precheckProgress(job)?.value, 0)
  const progress = precheckProgress({ ...job, materialReviews: [material] })
  assert.equal(progress?.value, 1)
  assert.equal(progress?.max, 2)
  assert.deepEqual(progress?.count, { processed: 1, total: 2 })
})

test('预审成功填满进度条，失败和过期结论不显示完成条', () => {
  assert.equal(precheckProgress({ status: 'succeeded' })?.value, 1)
  assert.equal(precheckProgress({ status: 'failed' }), undefined)
  assert.equal(precheckProgress({ status: 'succeeded', stale: true }), undefined)
})

test('图像核验与材料对照展示各自的状态，部分材料不可读时标注复核', () => {
  const vision = precheckProgress({ status: 'running', progressStage: 'deepseek_vision' })
  const compare = precheckProgress({ status: 'running', progressStage: 'deepseek_compare' })
  assert.match(vision?.message, /图像区域/)
  assert.match(compare?.message, /核对主材料/)
  assert.equal(vision?.value, undefined)
  assert.equal(compare?.value, undefined)
  const partial = precheckProgress({ status: 'succeeded', checkSource: 'deepseek',
    materialReviewTotal: 2, materialReviews: [material, { ...material, status: 'unreadable' }] })
  assert.match(partial?.message, /部分材料需人工复核/)
})

test('已有 11 条记录但覆盖不完整时，顶部明确提示仍有未覆盖范围', () => {
  const result = precheckProgress({ status: 'succeeded', checkSource: 'deepseek',
    materialReviewTotal: 1, materialReviews: [material],
    coverage: { status: 'partial', gaps: [{ reason: '扫描页不可读' }] },
    recommendation: { action: 'correct', incomplete: true,
      ruleCounts: { verified: 8, pending: 3, notApplicable: 0, withoutResult: 0 } } })
  assert.match(result?.message, /覆盖不完整/)
  assert.equal(result?.complete, false)
})

test('材料覆盖完整但存在待复核事项时，汇总状态保留复核提示', () => {
  const result = precheckProgress({ status: 'succeeded', checkSource: 'deepseek',
    materialReviewTotal: 1, materialReviews: [material], coverage: { status: 'complete' },
    recommendation: { action: 'correct', pendingIssueCount: 1 } })
  assert.match(result?.message, /待人工复核/)
  assert.equal(result?.complete, true)
})

test('独立审核时只累计真正完成的材料，并显示当前步骤的实时耗时', () => {
  const job = { status: 'running', progressStage: 'deepseek', materialReviewTotal: 3,
    stageStartedAt: '2026-11-30T10:00:00Z', materialReviews: [
      material, { attachmentId: 'two', fileName: '定级报告.docx', status: 'reviewing' },
      { attachmentId: 'three', fileName: '第二份报告.pdf', status: 'pending' },
    ] }
  const progress = precheckProgress(job, Date.parse('2026-11-30T10:00:25Z'))
  assert.equal(progress?.value, 1)
  assert.deepEqual(progress?.count, { processed: 1, total: 3 })
  assert.equal(progress?.elapsedSeconds, 25)
  assert.match(progress?.detail, /独立核对/)
})

test('材料对照和终审显示各自正在执行的工作', () => {
  assert.match(precheckProgress({ status: 'running', progressStage: 'deepseek_compare' })?.detail, /双方原文/)
  assert.match(precheckProgress({ status: 'running', progressStage: 'deepseek_summary' })?.detail, /11 项/)
})

test('耗时未满一分钟显示秒，达到一分钟后显示分钟和秒', () => {
  assert.equal(formatPrecheckDuration(200), '0.2秒')
  assert.equal(formatPrecheckDuration(59_940), '59.9秒')
  assert.equal(formatPrecheckDuration(60_000), '1分钟0秒')
  assert.equal(formatPrecheckDuration(80_500), '1分钟20秒')
  assert.equal(formatPrecheckDuration(489_000), '8分钟9秒')
})

test('总用时累计排队、已记录阶段及当前执行时间，任务结束后固定', () => {
  const started = '2026-11-30T10:00:00Z'
  const now = Date.parse(started) + 20_000
  const running = { status: 'running', progressStage: 'deepseek_summary', stageStartedAt: started,
    stageDurationsMs: { queued: 150, deepseek: 60_000, deepseek_compare: 500 } }
  assert.equal(precheckTotalDuration({ status: 'queued', stageStartedAt: started }, now), 20_000)
  assert.equal(precheckTotalDuration(running, now), 80_650)
  assert.equal(precheckTotalDuration({ ...running, status: 'succeeded',
    stageDurationsMs: { ...running.stageDurationsMs, deepseek_summary: 22_000 } }, now + 60_000), 82_650)
  assert.equal(precheckTotalDuration({ ...running, stale: true }, now), undefined)
  assert.equal(precheckTotalDuration({ status: 'succeeded' }, now), undefined)
})
