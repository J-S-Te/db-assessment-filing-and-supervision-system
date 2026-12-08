import assert from 'node:assert/strict'
import test from 'node:test'
import { precheckFlowNodes } from './precheckProgress.ts'

const queued = { id: 'current', status: 'queued', stale: false }
const stages = [
  { stage: 'queued', label: '首次排队', status: 'current', durationMs: 45 },
  { stage: 'materials', label: '读取材料', status: 'pending' },
]

test('首次排队节点显示同版特征准备原因，继续累计实际排队时长', () => {
  const [first, next] = precheckFlowNodes({
    ...queued, reviewStages: stages, queueReason: 'preprocessing',
  }, 25)
  assert.equal(first.reason, '正在等待同版特征预处理就绪')
  assert.equal(first.duration, 70)
  assert.equal(next.reason, undefined)
})

test('兼容阶段模型的首次排队节点显示可用的槽位排队数', () => {
  const first = (queueAhead) => precheckFlowNodes({ ...queued, queueReason: 'capacity', queueAhead })[0]
  assert.equal(first(2).reason, '等待并发槽位，前方还有 2 个任务')
  assert.equal(first(0).reason, '等待并发槽位，前方还有 0 个任务')
  assert.equal(first(undefined).reason, '等待并发槽位')
})

test('兼容旧预提取状态，历史排队节点不保留等待提示', () => {
  assert.equal(precheckFlowNodes({ ...queued, preparingMaterials: true })[0].reason,
    '正在等待同版特征预处理就绪')
  assert.equal(precheckFlowNodes(queued)[0].reason, undefined)
  const [first] = precheckFlowNodes({
    ...queued, status: 'running', queueReason: 'capacity', queueAhead: 2,
    reviewStages: [{ ...stages[0], status: 'completed' }],
  })
  assert.equal(first.reason, undefined)
})
