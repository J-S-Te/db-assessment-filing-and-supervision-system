import type { FilingAuditSubcheck, FilingWindowObligation, Precheck } from './domain'

export type PrecheckCoverageGap = NonNullable<NonNullable<Precheck['coverage']>['gaps']>[number]

const approvedTopologyLocation = / · assets 图像区域 \(\d+,\d+ [1-9]\d*×[1-9]\d*\)$/
const approvedTopologyGapReason = '该处批准的图像区域缺少可复核的结论'

const checkingMessages = {
  materials: '正在读取材料',
  deepseek: 'AI 正在独立审核材料',
  deepseek_compare: 'AI 正在续审和核对主材料',
  deepseek_vision: 'AI 正在核验已批准的图像区域',
  deepseek_summary: 'AI 正在汇总审核结论',
  local_rules: '正在执行本地规则检查',
  fallback: '正在执行本地规则检查',
}

const checkingDetails = {
  materials: '正在读取附件和提取可核对的原文，识别备案表、定级报告和可用证据。',
  deepseek: '独立核对备案表填报要求和定级报告正文，保留各自的原文依据。',
  deepseek_compare: '用双方原文对照同一定级对象的字段、业务和服务含义。',
  deepseek_vision: '正在读取已批准的局部图像或将观察结果补入材料审核。',
  deepseek_summary: '汇集单件审核和跨材料证据，生成并核验全部适用规则的结论。',
  local_rules: '使用本地规则核对必传材料、可读字段及对应原文。',
  fallback: '模型阶段未完整完成，正在使用可读原文执行本地规则。',
}

const flowStages = [
  ['queued', '首次排队'],
  ['materials', '读取材料'],
  ['deepseek', '独立审核'],
  ['deepseek_vision', '图像核验'],
  ['deepseek_compare', '跨材料核对'],
  ['deepseek_summary', '汇总终审'],
  ['local_rules', '本地规则'],
  ['fallback', '本地兜底'],
] as const satisfies ReadonlyArray<readonly [keyof NonNullable<Precheck['stageDurationsMs']>, string]>

const defaultFlow = new Set(['queued', 'materials', 'deepseek', 'deepseek_compare', 'deepseek_summary'])
const visualFlow = new Set(['queued', 'materials', 'deepseek_vision'])

type FlowStage = typeof flowStages[number][0] | 'resume_wait'
type FlowNode = {
  stage: FlowStage
  label: string
  status: 'complete' | 'current' | 'pending' | 'skipped'
  duration?: number
  reason?: string
  imageCount?: number
}

const secondsFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })

/**
 * 用途 识别当前已完成的 AI 预审中可以单独复核的定级报告拓扑缺口。
 * 参数 job 为当前批次状态，gap 为该批次已发布的待核验记录。
 * 返回值 请求所需的原件身份和原始裁切位置，无合格缺口时为空。
 */
export function visualRecheckTarget(
  job: Pick<Precheck, 'status' | 'stale' | 'checkSource'> | undefined, gap: PrecheckCoverageGap,
) {
  if (!job || job.stale || job.status !== 'succeeded' || job.checkSource !== 'deepseek') return

  const { attachmentId, fileName, scopeId, location, reason, visualRecheck } = gap
  if (!attachmentId?.trim() || !location || scopeId === 'filing_form' || visualRecheck === 'unsupported' ||
      reason !== approvedTopologyGapReason || !approvedTopologyLocation.test(location)) return

  return { attachmentId, location, ...(fileName && { fileName }), ...(scopeId && { scopeId }) }
}

/**
 * 用途 按规则、字段和材料范围统计可独立核验的字段进度。
 * 参数 subchecks 为已发布的子项，无范围标识的明细作为独立项统计。
 * 返回值 计划字段数、已核对数和待核对数，无计划字段时为空。
 */
export function precheckFieldProgress(subchecks?: readonly FilingAuditSubcheck[]) {
  const fields = new Map<string, 'done' | 'evidence' | 'execution'>()
  for (const [index, { ruleId, key, scopeKey, status }] of (subchecks ?? []).entries()) {
    const identity = JSON.stringify([ruleId, key, scopeKey || index])
    const previous = fields.get(identity)
    if (status === 'execution_failed' || previous === 'execution') fields.set(identity, 'execution')
    else if (status === 'insufficient_evidence' || previous === 'evidence') fields.set(identity, 'evidence')
    else fields.set(identity, 'done')
  }
  if (!fields.size) return
  const statuses = Array.from(fields.values())
  const checked = statuses.filter(status => status === 'done').length
  const evidencePending = statuses.filter(status => status === 'evidence').length
  const executionPending = statuses.filter(status => status === 'execution').length
  return { total: fields.size, checked, remaining: fields.size - checked, evidencePending, executionPending }
}

/**
 * 用途 汇总长文窗口中可观测的执行步骤和业务待核状态。
 * 参数 obligations 为当前窗口或批次的实际义务回执。
 * 返回值 计划和各阶段累计数量，以及执行缺项和已验证的证据待核数。
 */
export function precheckWindowProgress(obligations: readonly FilingWindowObligation[]) {
  const result = { planned: 0, sent: 0, parsed: 0, verified: 0, evidencePending: 0, executionPending: 0, restored: 0 }
  for (const item of obligations) {
    if (!item.planned) continue
    result.planned++
    if (item.legacyCheckpoint && item.verified) {
      result.restored++
      continue
    }
    if (item.contextSent) result.sent++
    if (item.contextSent && item.parsed) result.parsed++
    if (!item.contextSent || !item.parsed || !item.verified) {
      result.executionPending++
      continue
    }
    result.verified++
    if (item.outcome === 'business_pending') result.evidencePending++
  }
  return result
}

/**
 * 用途 把窗口回执的最远可证明执行步骤显示在对应义务上。
 * 参数 obligation 为该窗口已经登记的一项审核回执。
 * 返回值 区分历史恢复、模型执行缺项、证据不足和确定结论的标签。
 */
export function precheckWindowObligationLabel(obligation: FilingWindowObligation) {
  if (obligation.legacyCheckpoint && obligation.verified) return '历史检查点已核'
  if (!obligation.contextSent) return '未完整送审'
  if (!obligation.parsed) return '未取得完整回执'
  if (!obligation.verified) return '回执未通过证据校验'
  if (obligation.outcome === 'business_pending') return '证据不足'
  if (obligation.outcome === 'issue_found') return '发现问题'
  if (obligation.outcome === 'not_applicable') return '不适用'
  return '已验证'
}

/**
 * 用途 将阶段和预审总耗时显示为秒或分钟加秒。
 * 参数 ms 为任务已经计量的时长，单位毫秒。
 * 返回值 秒数或整分钟加剩余秒数的文字。
 */
export function formatPrecheckDuration(ms: number) {
  if (ms < 60_000) return `${secondsFormat.format(Math.min(ms / 1000, 59.9))}秒`
  const seconds = Math.floor(ms / 1000)
  return `${Math.floor(seconds / 60)}分钟${seconds % 60}秒`
}

/**
 * 用途 以已显示的服务端时点衔接同一在途批次的下一次观测。
 * 参数 previous、next、elapsed 为前后批次观测和浏览器的单调经过时间。
 * 返回值 新观测需要沿用的非负经过时间，终态或新批次从零开始。
 */
export function precheckObservationOffset(previous: Precheck | undefined, next: Precheck, elapsed: number) {
  if (!previous || previous.id !== next.id || previous.stale || next.stale ||
      (previous.status !== 'queued' && previous.status !== 'running') ||
      (next.status !== 'queued' && next.status !== 'running')) return 0
  return precheckTimeBetween(next.observedAt, previous.observedAt, elapsed) ?? 0
}

/**
 * 用途 计算批次从提交到当前观测或终止的实际经过时间。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 总用时毫秒数，过期或旧终态缺失结束时间时为空。
 */
export function precheckTotalDuration(job?: Precheck, elapsedSinceObservation = 0) {
  if (!job || job.stale) return
  if (job.status === 'queued' || job.status === 'running') {
    return precheckTimeBetween(job.createdAt, job.observedAt, elapsedSinceObservation)
  }
  return precheckTimeBetween(job.createdAt, job.finishedAt)
}

/**
 * 用途 单独统计已经结算和当前正在经历的自动续审等待。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 续审等待毫秒数，未观测到等待时为空。
 */
export function precheckResumeWaitDuration(job?: Precheck, elapsedSinceObservation = 0) {
  if (!job || job.stale) return
  const current = job.status === 'running'
    ? precheckTimeBetween(job.resumeWaitStartedAt, job.observedAt, elapsedSinceObservation)
    : undefined
  if (job.resumeWaitDurationMs != null || current !== undefined) {
    return (job.resumeWaitDurationMs ?? 0) + (current ?? 0)
  }
}

/**
 * 用途 使用服务端时刻计算耗时，并补上浏览器收到观测后经过的时间。
 * 参数 start、end 为服务器给出的起止时刻，elapsed 为本地单调计时的毫秒数。
 * 返回值 已知的非负毫秒数，缺少起止点时为空。
 */
function precheckTimeBetween(start?: string, end?: string, elapsed = 0) {
  const startTime = Date.parse(start ?? '')
  const endTime = Date.parse(end ?? '')
  if (Number.isFinite(startTime) && Number.isFinite(endTime)) {
    return Math.max(0, endTime - startTime + elapsed)
  }
}

/**
 * 用途 判断在途批次是否在等待后台续审。
 * 参数 job 为当前预审批次。
 * 返回值 仍在等待可用执行时为真，已结束的批次为假。
 */
function waitingForPrecheckResume(job: Precheck) {
  return job.status === 'running' && Boolean(job.resumeWaitStartedAt || !job.stageStartedAt && job.fallbackReason)
}

/**
 * 用途 为首次排队节点生成当前等待原因，兼容旧批次的材料准备状态。
 * 参数 job 为当前预审批次，排队数量来自服务端观测。
 * 返回值 等待提示，非排队状态或未取得原因时为空。
 */
function precheckQueueHint(job: Precheck) {
  if (job.status !== 'queued') return
  if (job.queueReason === 'preprocessing' || (!job.queueReason && job.preparingMaterials)) {
    return '正在等待同版特征预处理就绪'
  }
  if (job.queueReason === 'capacity') {
    return job.queueAhead === undefined ? '等待并发槽位' : `等待并发槽位，前方还有 ${job.queueAhead} 个任务`
  }
}

/**
 * 用途 按已结算的阶段、当前阶段和在途可执行阶段展示流转节点。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 按业务流程排列的节点及各自的已知毫秒数，过期无节点。
 */
export function precheckFlowNodes(job?: Precheck, elapsedSinceObservation = 0): FlowNode[] {
  if (!job || job.stale) return []
  const queueHint = precheckQueueHint(job)
  if (job.reviewStages) return job.reviewStages.map(({ stage, label, status, durationMs, reason, imageCount }) => ({
    stage, label, status: status === 'completed' ? 'complete' : status, imageCount,
    reason: stage === 'queued' && status === 'current' ? queueHint ?? reason : reason,
    duration: status === 'skipped' ? 0 : status === 'current' && durationMs !== undefined
      ? durationMs + Math.max(0, elapsedSinceObservation) : durationMs,
  }))
  const queued = job.status === 'queued'
  const running = job.status === 'running'
  const waiting = waitingForPrecheckResume(job)
  const active = queued ? 'queued' : running && !waiting ? job.progressStage : undefined
  const elapsed = active && precheckTimeBetween(queued ? job.createdAt : job.stageStartedAt,
    job.observedAt, elapsedSinceObservation)
  const local = active === 'local_rules' || active === 'fallback'
  // 在途已有审核来源的是单处图像复核，普通批次在发布结论时才记录来源。
  const anticipated = job.checkSource === 'deepseek' ? visualFlow : defaultFlow
  const durations = job.stageDurationsMs ?? {}
  const reached = flowStages.reduce((last, [stage], index) =>
    stage === active || durations[stage] !== undefined ? index : last, -1)
  const nodes = flowStages.flatMap(([stage, label], index): FlowNode[] => {
    const settled = durations[stage]
    if (stage === active) return [{ stage, label, status: 'current',
      ...(stage === 'queued' && queueHint ? { reason: queueHint } : {}),
      duration: elapsed === undefined ? settled : (settled ?? 0) + elapsed }]
    if (settled !== undefined) return [{ stage, label, status: 'complete', duration: settled }]
    if ((queued || running) && !local && index > reached && anticipated.has(stage)) {
      return [{ stage, label, status: 'pending' }]
    }
    return []
  })
  const wait = precheckResumeWaitDuration(job, elapsedSinceObservation)
  if (waiting || wait) {
    nodes.push({ stage: 'resume_wait', label: '累计续审等待', status: waiting ? 'current' : 'complete', duration: wait })
  }
  return nodes
}

/**
 * 用途 根据预审状态和真实材料件数生成面板说明。
 * 参数 job 为当前预审批次。
 * 返回值 适用的状态、说明和材料件数。
 */
export function precheckProgress(job?: Precheck) {
  if (!job || job.stale || job.status === 'failed' || job.status === 'cancelled') return
  if (job.status === 'queued') {
    if (job.queueReason === 'preprocessing') return { message: '正在准备审核材料' }
    if (job.queueReason === 'capacity') return { message: '等待后台检查' }
    if (job.preparingMaterials) {
      return { message: '正在准备审核材料', detail: '后台正在生成本版材料的审核特征，就绪后会自动开始预审。' }
    }
    return { message: '等待后台检查', detail: '预审请求已受理，正在等待后台领取。' }
  }

  const waitingToResume = waitingForPrecheckResume(job)
  const total = job.materialReviewTotal ?? 0
  const processed = job.materialReviews?.filter(material =>
    material.status === 'reviewed' || material.status === 'unreadable' ||
    (!waitingToResume && material.status === 'failed')).length ?? 0
  const count = total > 0 ? { total, processed: Math.min(processed, total) } : undefined
  if (job.status === 'succeeded') return { ...completedPrecheck(job), count }
  if (waitingToResume) {
    return { message: '等待自动续审', detail: '后台将继续审核尚未完成的项目。', count }
  }
  const stage = job.progressStage
  return { message: stage ? checkingMessages[stage] : '正在检查',
    detail: stage ? checkingDetails[stage] : undefined, count }
}

/**
 * 用途 区分后台执行结束、材料覆盖和人工待核状态。
 * 参数 job 为当前已返回结论的预审批次。
 * 返回值 完成阶段的提示与覆盖是否完整。
 */
function completedPrecheck(job: Precheck) {
  const ai = job.checkSource === 'deepseek'
  const label = ai ? 'AI 审核' : '规则检查'
  if (ai && job.fallbackReason) {
    return { message: 'AI 已保留部分审核结果，仍有待核验范围', complete: false }
  }
  if (ai && job.materialReviews?.some(material => material.status === 'unreadable' || material.status === 'failed')) {
    return { message: 'AI 已汇总可读材料，部分材料需人工复核', complete: false }
  }
  if (job.coverage?.status === 'unknown') {
    return { message: `${label}已返回结论，覆盖范围待确认`, complete: false }
  }
  if (job.coverage?.status === 'partial' || job.coverage?.gaps?.length) {
    return { message: `${label}已返回结论，覆盖不完整`, complete: false }
  }
  if (job.recommendation?.ruleCounts?.withoutResult) {
    return { message: `${label}已返回部分结论，仍有规则未出结论`, complete: false }
  }
  if (job.recommendation?.incomplete) {
    return { message: `${label}已返回结论，覆盖不完整`, complete: false }
  }
  if (job.recommendation?.action === 'manual_review' || job.recommendation?.ruleCounts?.pending ||
    job.recommendation?.pendingIssueCount) {
    return { message: `${label}已汇总，部分事项待人工复核`, complete: true }
  }
  return { message: `${label}已完成`, complete: true }
}
