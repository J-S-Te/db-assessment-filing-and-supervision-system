import assert from 'node:assert/strict'
import test from 'node:test'
import { precheckFlowNodes } from '../src/lib/precheckProgress.ts'

test('采用服务端固定阶段顺序，保留没有图像的跳过原因及零耗时', () => {
  const job = {
    status: 'succeeded',
    progressStage: 'deepseek_compare',
    stageDurationsMs: { deepseek_compare: 100 },
    reviewStages: [
      { stage: 'queued', label: '首次排队', status: 'completed', durationMs: 10 },
      { stage: 'materials', label: '读取材料', status: 'completed', durationMs: 50 },
      { stage: 'deepseek', label: '独立审核', status: 'completed', durationMs: 90 },
      { stage: 'deepseek_vision', label: '图像核验', status: 'skipped', reason: '无图像（已跳过）' },
      { stage: 'deepseek_summary', label: '汇总终审', status: 'completed', durationMs: 75 },
    ],
  }
  const stages = precheckFlowNodes(job)
  assert.deepEqual(stages.map(item => item.stage), ['queued', 'materials', 'deepseek', 'deepseek_vision', 'deepseek_summary'])
  assert.equal(stages[0].status, 'complete')
  assert.equal(stages[3].status, 'skipped')
  assert.equal(stages[3].reason, '无图像（已跳过）')
  assert.equal(stages[3].duration, 0)

  job.reviewStages[3] = { ...job.reviewStages[3], status: 'completed', durationMs: 82, imageCount: 3, reason: undefined }
  assert.equal(precheckFlowNodes(job)[3].imageCount, 3)
})
