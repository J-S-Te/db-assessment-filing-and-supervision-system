import assert from 'node:assert/strict'
import test from 'node:test'
import {
  adjacentIssuePage, canCancelJob, correctionText, decisionLabels, displayedDecision,
  formatDomain, issuePages, issueTargetPage, matchesRun, readReviewRun, reviewStages, reviewState,
  reportObservation, reviewSummary, reviewVerdict, runLabels, verdictLabels,
} from '../src/lib/reportAiReview.ts'

const digest = 'a'.repeat(64)
const data = {
  run_id: 'test-run', attachment_id: 'test-original', report_sha256: digest, status: 'COMPLETED_WITH_GAPS',
  items: [
    { item_id: 'f', item_type: 'FINDING', title: '合成跨页测试', primary_page: 88, pages: [88, 12, 88, 0, '99'],
      page_quotes: [{ page_no: 12, quote: '支持引文' }, { page_no: 99, quote: '无关引文' }],
      human_decision: { decision: 'CONFIRMED', comment: '合成测试备注' } },
    { item_id: 'whole', item_type: 'FINDING', title: '整报级问题', primary_page: null, pages: [] },
    { item_id: 'g', item_type: 'GAP', title: '审核证据待核验', primary_page: 19, pages: [19] },
  ],
}

test('按实际阶段和回执时间分别展示解析、审核及校验进度', () => {
  const start = '2026-12-01T06:00:15Z'
  const observedAt = '2026-12-01T06:03:45Z'
  const parsing = { stage: 'PARSING', occurredAt: start }
  const reviewing = { stage: 'REVIEWING', occurredAt: '2026-12-01T06:00:45Z' }
  const banner = (status, events, parserBatch) => readReviewRun({
    ...data, status, progress: { observedAt, events, parserBatch },
  })
  const pending = banner('PARSING', [parsing], { done: 4, total: 10 })
  assert.deepEqual(pending.progress.parserBatch, { done: 4, total: 10 })
  assert.deepEqual(reviewStages(pending).map(item => [item.state, item.seconds]),
    [['running', 210], ['waiting', undefined], ['waiting', undefined]])
  const running = banner('REVIEWING', [parsing, reviewing], { done: 11, total: 10 })
  assert.equal(running.progress.parserBatch, undefined)
  assert.deepEqual(reviewStages(running).map(item => [item.state, item.seconds]),
    [['done', 30], ['running', 180], ['waiting', undefined]])
  const failed = banner('FAILED', [parsing, reviewing, { stage: 'FAILED', occurredAt: '2026-12-01T06:01:15Z' }])
  assert.deepEqual(reviewStages(failed).map(item => [item.state, item.seconds]),
    [['done', 30], ['stopped', 30], ['waiting', undefined]])
  assert(reviewStages(readReviewRun({ ...data, status: 'FAILED' })).every(item => item.state === 'unknown'))
  const missingBoundary = banner('COMPLETED_WITH_GAPS', [parsing, { stage: 'COMPLETED_WITH_GAPS', occurredAt: observedAt }])
  assert.equal(reviewStages(missingBoundary)[0].seconds, undefined)
  assert(reviewStages(readReviewRun(data)).every(item => item.state === 'done' && item.seconds === undefined))
})

test('附录 D 固定格式分开展示报载判定与摘录，其他记录按原样展示', () => {
  const observed = '符合情况=符合；结果记录=根据策略核查；结果记录=补充原文'
  assert.deepEqual(reportObservation({ domain: 'D', observed }), {
    reportedStatus: '符合', text: '根据策略核查；结果记录=补充原文',
  })
  assert.deepEqual(reportObservation({ domain: 'CH6', observed }), { reportedStatus: '', text: observed })
  for (const text of ['记录显示不符合', '符合情况=符合；结果记录=']) {
    assert.deepEqual(reportObservation({ domain: 'D', observed: text }), { reportedStatus: '', text })
  }
})

test('历史带缺口批次显示审核完成，缺口不进入问题和原件导航', () => {
  const run = readReviewRun(data)
  assert.equal(runLabels[run.status], '审核完成')
  assert.deepEqual(run.items.map(item => item.item_id), ['f', 'whole'])
  assert.deepEqual(issuePages(run.items, 100), [12, 88])
})

test('人工复核区分待判定、不通过与通过三态，并保留原件定位', () => {
  const item = { ...readReviewRun(data).items[0], human_decision: null }
  assert.equal(reviewVerdict(item), 'PENDING')
  assert.equal(verdictLabels[reviewVerdict(item)], '待判定')
  const passed = readReviewRun({ ...data, items: [{ ...item,
    human_decision: { decision: 'DISMISSED', comment: '', decided_by: 'reviewer', decided_at: '2026-12-02T02:00:00Z' },
  }] }).items[0]
  assert.equal(reviewVerdict(passed), 'DISMISSED')
  assert.equal(decisionLabels[passed.human_decision.decision], '通过')
  assert.deepEqual(passed.pages, item.pages)
  const confirmed = { ...passed, human_decision: { ...passed.human_decision, decision: 'CONFIRMED' } }
  assert.equal(reviewVerdict(confirmed), 'CONFIRMED')
  assert.equal(verdictLabels[reviewVerdict(confirmed)], '不通过')
  assert.deepEqual(reviewSummary([item, passed, confirmed]), {
    total: 3, pending: 1, confirmed: 1, dismissed: 1, reviewed: 2,
  })
})

test('取消任务仅对发起人或系统管理员的活动批次开放', () => {
  const active = { status: 'REVIEWING', requestedBy: 'u1', cancelRequested: false }
  assert.equal(canCancelJob(active, { id: 'u1', roleCode: 'ROLE_REGULATOR' }), true)
  assert.equal(canCancelJob(active, { id: 'u2', roleCode: 'ROLE_REGULATOR' }), false)
  assert.equal(canCancelJob(active, { id: 'u2', roleCode: 'ROLE_SYS_ADMIN' }), true)
  assert.equal(canCancelJob({ ...active, cancelRequested: true }, { id: 'u1', roleCode: 'ROLE_SYS_ADMIN' }), false)
  assert.equal(canCancelJob({ ...active, status: 'COMPLETED' }, { id: 'u1', roleCode: 'ROLE_SYS_ADMIN' }), false)
})

test('主跳页只能取已验物理页，跨页去重，整报级条目保留空页', () => {
  const run = readReviewRun(data)
  assert.deepEqual(run.items[0].pages, [12, 88])
  assert.equal(run.items[0].primary_page, 88)
  assert.deepEqual(run.items[0].page_quotes, [{ page_no: 12, quote: '支持引文' }])
  assert.equal(run.items[1].primary_page, null)
  assert.deepEqual(run.items[1].pages, [])
  assert.deepEqual(issuePages(run.items, 70), [12])
  assert.throws(() => readReviewRun({ ...data, items: undefined }), /缺少问题清单/)
  assert.throws(() => readReviewRun({ ...data, items: [data.items[0], data.items[0]] }), /有效身份/)
})

test('同附件 ID 换字节、同字节不同附件或摘要缺失均不能跳页', () => {
  const run = readReviewRun(data)
  assert.equal(matchesRun(run, 'test-original', digest.toUpperCase()), true)
  assert.equal(matchesRun(run, 'test-original', 'b'.repeat(64)), false)
  assert.equal(matchesRun(run, 'another-original', digest), false)
  assert.equal(matchesRun(run, 'test-original', ''), false)
})

test('问题标题优先跳主证据页，仅有关联页时跳到有源关联页', () => {
  const [finding, whole] = readReviewRun(data).items
  assert.equal(issueTargetPage(finding, 100), 88)
  assert.equal(issueTargetPage({ ...finding, primary_page: null }, 99), 12)
  assert.equal(issueTargetPage(finding, 50), 12)
  assert.equal(issueTargetPage(finding, 11), undefined)
  assert.equal(issueTargetPage(whole, 100), undefined)
})

test('问题页跳转可以跨越无问题区间，并且草稿只收录勾选且确认的问题', () => {
  assert.equal(adjacentIssuePage([12, 88, 1024], 12, 1), 88)
  assert.equal(adjacentIssuePage([12, 88, 1024], 88, -1), 12)
  assert.equal(adjacentIssuePage([12, 88, 1024], 1000, 1), 1024)
  assert.equal(adjacentIssuePage([12, 88, 1024], 12, -1), undefined)
  const draft = correctionText(readReviewRun(data).items, new Set(['f', 'g']))
  assert.match(draft, /第 12、88 页.*合成跨页测试/)
  assert.match(draft, /合成测试备注/)
  assert.doesNotMatch(draft, /审核证据待核验/)
  assert.equal(correctionText(readReviewRun(data).items, new Set()), '')
})

test('开始审核固定所选附件、版本、执行配置和幂等键', async () => {
  const { reviewModeLabels, reviewStartInput } = await import('../src/lib/reportAiReview.ts')
  const profile = { enabled: true, profile: 'release-31', modes: ['DETERMINISTIC', 'SEMANTIC', 'AI'] }
  assert.deepEqual(Object.values(reviewModeLabels), ['确定性审核', '语义审核', '全阶段审核'])
  assert.deepEqual(reviewStartInput('attachment-1', 0, profile, '', 'AI', 'same-request'), {
    attachmentId: 'attachment-1', expectedRevision: 0, expectedProfile: 'release-31',
    pages: 'all', mode: 'AI', idempotencyKey: 'same-request', authorizeExternalProcessing: true,
  })
  assert.equal(reviewStartInput('attachment-1', 1, profile, ' 1-3,9 ', 'AI', 'new-request').pages, '1-3,9')
  assert.equal(reviewStartInput('attachment-1', 1, profile, ' 1-3,9 ', 'SEMANTIC', 'semantic-request').mode, 'SEMANTIC')
  assert.throws(() => reviewStartInput('attachment-1', 0, { ...profile, modes: ['DETERMINISTIC'] }, '', 'AI', 'same-request'),
    /核对当前原件和审核配置/)
})

test('v2 页面保留正式问题的核对字段和判定，过滤待核实项与缺口', () => {
  const v2Run = readReviewRun({
    run_id: 'v2-run', attachment_id: 'att-1', report_sha256: digest, status: 'COMPLETED',
    markdown_available: true,
    progress: { observedAt: '2026-12-10T04:00:00Z', events: [{ stage: 'PARSING', occurredAt: '2026-12-10T03:59:00Z' }], detail: '本地去水印完成，正在远端 GPU 执行 PaddleOCR-VL 整报识别' },
    items: [
      {
        item_id: 'issue:ISS-1', item_type: 'FINDING', category: 'ISSUE', source: 'DETERMINISTIC', domain: 'CH6',
        title: '表6-1合计偏差', priority: 'P0', primary_page: 42, pages: [42, 88],
        numeric_summary: { printed_total: '100', computed: '98', formula: 'sum(categories)' },
        page_quotes: [{ page_no: 42, quote: '合计 100 项' }],
      },
      {
        item_id: 'issue:ISS-2', item_type: 'FINDING', category: 'ISSUE', domain: 'APPENDIX_D',
        title: '已判定的正式问题', priority: 'P1', primary_page: 88, pages: [88], page_quotes: [],
        human_decision: { decision: 'DISMISSED', comment: '已确认无误', decided_by: 'u1', decided_at: '2026-12-10T04:01:00Z' },
      },
      {
        item_id: 'review:RQ-1', item_type: 'FINDING', category: 'REVIEW_QUEUE',
        title: '待人工核实项', primary_page: 90, pages: [90], page_quotes: [],
      },
      {
        item_id: 'gap:GAP-1', item_type: 'GAP',
        title: '审核缺口', primary_page: 91, pages: [91], page_quotes: [],
      },
    ],
  })
  assert.equal(v2Run.markdown_available, true)
  assert.equal(v2Run.progress?.detail, '本地去水印完成，正在远端 GPU 执行 PaddleOCR-VL 整报识别')
  assert.equal(v2Run.items[0].category, 'ISSUE')
  assert.equal(v2Run.items[0].numeric_summary?.computed, '98')
  assert.equal(formatDomain(v2Run.items[0].domain), '第6章')
  assert.equal(formatDomain(v2Run.items[1].domain), '附录D')
  assert.equal(reviewState(v2Run.items[0]), 'UNREVIEWED')
  assert.equal(reviewState(v2Run.items[1]), 'DISMISSED')
  assert.deepEqual(v2Run.items.map(item => item.item_id), ['issue:ISS-1', 'issue:ISS-2'])
  assert.deepEqual(issuePages(v2Run.items, 100), [42, 88])
})
