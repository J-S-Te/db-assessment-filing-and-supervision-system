import type { FilingAuditSubcheck, Precheck } from './domain'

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
  deepseek_summary: '汇集单件审核和跨材料证据，生成并核验全部 11 项结论。',
  local_rules: '使用本地规则核对必传材料、可读字段及对应原文。',
  fallback: '模型阶段未完整完成，正在使用可读原文执行本地规则。',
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
 * 参数 subchecks 为已发布的子项，历史子项可能没有范围标识。
 * 返回值 计划字段数、已核对数和待核对数，无计划字段时为空。
 */
export function precheckFieldProgress(subchecks?: readonly FilingAuditSubcheck[]) {
  const fields = new Map<string, boolean>()
  for (const { ruleId, key, scopeKey, status } of subchecks ?? []) {
    if (!scopeKey) continue
    const identity = JSON.stringify([ruleId, key, scopeKey])
    const checked = status === 'checked' || status === 'issue_found' || status === 'not_applicable'
    fields.set(identity, checked && fields.get(identity) !== false)
  }
  if (!fields.size) return
  const checked = Array.from(fields.values()).filter(Boolean).length
  return { total: fields.size, checked, remaining: fields.size - checked }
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
 * 用途 根据预审状态和真实材料件数生成可展示的进度。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 可见的状态、计数和进度值。未计量的阶段只提供当前状态。
 */
export function precheckProgress(job?: Precheck, elapsedSinceObservation = 0) {
  if (!job || job.stale || job.status === 'failed' || job.status === 'cancelled') return
  const elapsed = job.status === 'succeeded' ? undefined : precheckTimeBetween(
    job.resumeWaitStartedAt ?? job.stageStartedAt, job.observedAt, elapsedSinceObservation)
  const elapsedSeconds = elapsed === undefined ? undefined : Math.floor(elapsed / 1000)
  if (job.status === 'queued') {
    return { message: '等待后台检查', detail: '预审请求已受理，正在等待后台领取。',
      elapsedSeconds, max: 1, value: 0 }
  }

  const waitingToResume = job.status === 'running' &&
    Boolean(job.resumeWaitStartedAt || !job.stageStartedAt && job.fallbackReason)
  const total = job.materialReviewTotal ?? 0
  const processed = job.materialReviews?.filter(material =>
    material.status === 'reviewed' || material.status === 'unreadable' ||
    (!waitingToResume && material.status === 'failed')).length ?? 0
  const count = total > 0 ? { total, processed: Math.min(processed, total) } : undefined
  if (job.status === 'succeeded') {
    return { ...completedPrecheck(job), count, max: 1, value: 1 }
  }
  if (waitingToResume) {
    return { message: '等待自动续审', detail: '后台将继续审核尚未完成的项目。',
      elapsedSeconds, count, max: 1 }
  }

  const stage = job.progressStage
  const message = stage ? checkingMessages[stage] : '正在检查'
  const detail = stage ? checkingDetails[stage] : undefined
  if (job.progressStage === 'deepseek' && count) {
    return { message, detail, elapsedSeconds, count, max: count.total, value: count.processed }
  }
  return { message, detail, elapsedSeconds, count, max: 1 }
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
