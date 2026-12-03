import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  formatPrecheckDuration, precheckFieldProgress, precheckObservationOffset, precheckProgress,
  precheckResumeWaitDuration, precheckTotalDuration, visualRecheckTarget,
} from './precheckProgress.ts'

const material = { attachmentId: 'one', fileName: '材料.docx', status: 'reviewed' }

const completedAI = { status: 'succeeded', stale: false, checkSource: 'deepseek' }
const visualGap = {
  attachmentId: 'attachment', fileName: '材料.zip / 确认版/定级报告.docx', scopeId: 'classification_report',
  location: '第 11 段 · 内嵌图像 image1.png · assets 图像区域 (0,0 1620×1080)',
  reason: '该处批准的图像区域缺少可复核的结论',
}

test('复核请求只携带当前已批准拓扑缺口的精确原件和裁切位置', () => {
  const target = visualRecheckTarget(completedAI, visualGap)
  assert.deepEqual(target, { attachmentId: visualGap.attachmentId,
    fileName: visualGap.fileName, scopeId: visualGap.scopeId, location: visualGap.location })
  const historical = { ...visualGap, fileName: undefined, scopeId: undefined }
  assert.deepEqual(visualRecheckTarget(completedAI, historical),
    { attachmentId: visualGap.attachmentId, location: visualGap.location })
})

test('正在处理、过期、非 AI 和其他待核原因没有单处图像复核入口', () => {
  for (const job of [{ ...completedAI, stale: true }, { ...completedAI, status: 'running' },
    { ...completedAI, status: 'failed' }, { ...completedAI, status: 'cancelled' },
    { ...completedAI, status: 'queued' }, { ...completedAI, checkSource: 'local_rules' }]) {
    assert.equal(visualRecheckTarget(job, visualGap), undefined)
  }
  for (const gap of [{ ...visualGap, attachmentId: undefined }, { ...visualGap, location: '' },
    { ...visualGap, reason: '当前原件缺少已批准的视觉核验区域' },
    { ...visualGap, scopeId: 'filing_form' }, { ...visualGap, visualRecheck: 'unsupported' },
    { ...visualGap, location: visualGap.location.replace('assets', 'carried_data') },
    { ...visualGap, location: '第 11 段 · assets 图像区域' }]) {
    assert.equal(visualRecheckTarget(completedAI, gap), undefined)
  }
})

test('字段进度区分同范围的多个字段并计算待核数', () => {
  const identity = { ruleId: 'unit_information', key: 'unit_name', scopeKey: 'filing_form:1', status: 'checked' }
  const fields = [
    identity,
    { ...identity, key: 'unit_code', status: 'issue_found' },
    { ...identity, key: 'district_code', status: 'execution_failed' },
    { ...identity, scopeKey: 'classification_report:1', status: 'not_applicable' },
    { ...identity, ruleId: 'system_information', key: 'system_name', status: 'insufficient_evidence' },
    { ...identity, scopeKey: undefined, status: 'checked' },
  ]
  assert.deepEqual(precheckFieldProgress(fields), { total: 5, checked: 3, remaining: 2 })
})

test('相同字段和范围只计一次，冲突状态仍需核实，历史数据不生成进度', () => {
  const identity = { ruleId: 'carried_data', key: 'data_scale', scopeKey: 'filing_form:1', status: 'checked' }
  const review = { ...identity, status: 'insufficient_evidence' }
  assert.deepEqual(precheckFieldProgress([review, identity, identity]),
    { total: 1, checked: 0, remaining: 1 })
  assert.equal(precheckFieldProgress([{ ...identity, scopeKey: undefined }]), undefined)
  assert.equal(precheckFieldProgress(undefined), undefined)
})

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

test('全部规则已有记录但覆盖不完整时，顶部仍提示未覆盖范围', () => {
  const result = precheckProgress({ status: 'succeeded', checkSource: 'deepseek',
    materialReviewTotal: 1, materialReviews: [material],
    coverage: { status: 'partial', gaps: [{ reason: '扫描页不可读' }] },
    recommendation: { action: 'correct', incomplete: true,
      ruleCounts: { verified: 9, pending: 3, notApplicable: 0, withoutResult: 0 } } })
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
    stageStartedAt: '2026-11-30T10:00:00Z', observedAt: '2026-11-30T10:00:23Z', materialReviews: [
      material, { attachmentId: 'two', fileName: '定级报告.docx', status: 'reviewing' },
      { attachmentId: 'three', fileName: '第二份报告.pdf', status: 'pending' },
    ] }
  const progress = precheckProgress(job, 2_000)
  assert.equal(progress?.value, 1)
  assert.deepEqual(progress?.count, { processed: 1, total: 3 })
  assert.equal(progress?.elapsedSeconds, 25)
  assert.match(progress?.detail, /独立核对/)
})

test('材料对照和终审显示各自正在执行的工作', () => {
  assert.match(precheckProgress({ status: 'running', progressStage: 'deepseek_compare' })?.detail, /双方原文/)
  assert.match(precheckProgress({ status: 'running', progressStage: 'deepseek_summary' })?.detail, /适用规则/)
})

test('耗时未满一分钟显示秒，达到一分钟后显示分钟和秒', () => {
  assert.equal(formatPrecheckDuration(200), '0.2秒')
  assert.equal(formatPrecheckDuration(59_940), '59.9秒')
  assert.equal(formatPrecheckDuration(60_000), '1分钟0秒')
  assert.equal(formatPrecheckDuration(80_500), '1分钟20秒')
  assert.equal(formatPrecheckDuration(489_000), '8分钟9秒')
})

test('总用时包括退避和调度等待，并随服务端观测和本地经过时间更新', () => {
  const createdAt = '2026-11-30T09:58:00Z'
  const observedAt = '2026-11-30T10:00:05Z'
  const queued = { status: 'queued', createdAt, observedAt }
  assert.equal(precheckTotalDuration(queued, 1_000), 126_000)
  const waiting = { ...queued, status: 'running', resumeWaitStartedAt: '2026-11-30T09:59:50Z',
    resumeWaitDurationMs: 10_000, stageDurationsMs: { queued: 150, deepseek: 60_000 } }
  assert.equal(precheckTotalDuration(waiting, 1_000), 126_000)
  assert.equal(precheckResumeWaitDuration(waiting, 1_000), 26_000)
  assert.equal(precheckProgress(waiting, 1_000)?.message, '等待自动续审')
  assert.equal(precheckProgress(waiting, 1_000)?.elapsedSeconds, 16)
  const resumed = { ...waiting, resumeWaitStartedAt: undefined, resumeWaitDurationMs: 28_000 }
  assert.equal(precheckResumeWaitDuration(resumed, 5_000), 28_000)
})

test('终态在结束时间冻结，旧终态缺时间时不使用阶段用时猜测', () => {
  const observed = { createdAt: '2026-11-30T09:58:00Z', observedAt: '2026-11-30T10:00:34Z',
    finishedAt: '2026-11-30T10:00:12Z', resumeWaitDurationMs: 15_000,
    stageDurationsMs: { queued: 150, deepseek: 60_000, deepseek_summary: 22_000 } }
  for (const status of ['succeeded', 'failed', 'cancelled']) {
    assert.equal(precheckTotalDuration({ ...observed, status }, 60_000), 132_000)
    assert.equal(precheckResumeWaitDuration({ ...observed, status }, 60_000), 15_000)
  }
  assert.equal(precheckTotalDuration({ ...observed, status: 'succeeded', stale: true }), undefined)
  assert.equal(precheckTotalDuration({ ...observed, status: 'succeeded', finishedAt: undefined }), undefined)
})

test('规则覆盖完整但有模型技术缺项时，明确提示规则未出结论', () => {
  const result = precheckProgress({ status: 'succeeded', checkSource: 'deepseek',
    coverage: { status: 'complete' }, recommendation: { action: 'manual_review',
      ruleCounts: { verified: 8, pending: 2, notApplicable: 0, withoutResult: 1 } } })
  assert.match(result?.message, /未出结论/)
  assert.equal(result?.complete, false)
})

test('同一在途任务收到略滞后的观测时总用时保持单调，终态使用真实时刻', () => {
  const oldJob = { id: 'batch', status: 'running', createdAt: '2026-12-02T00:00:00Z',
    observedAt: '2026-12-02T00:00:05.000Z', resumeWaitStartedAt: '2026-12-02T00:00:04Z' }
  const next = { ...oldJob, observedAt: '2026-12-02T00:00:06.000Z' }
  const offset = precheckObservationOffset(oldJob, next, 1200)
  assert.equal(precheckTotalDuration(next, offset), 6200)
  assert.equal(precheckResumeWaitDuration(next, offset), 2200)
  const terminal = { ...next, status: 'succeeded', finishedAt: '2026-12-02T00:00:06.100Z' }
  assert.equal(precheckObservationOffset(oldJob, terminal, 1200), 0)
  assert.equal(precheckTotalDuration(terminal), 6100)
  assert.equal(precheckObservationOffset(oldJob, { ...next, id: 'new-batch' }, 1200), 0)
})
