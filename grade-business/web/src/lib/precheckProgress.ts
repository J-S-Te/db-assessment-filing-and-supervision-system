import type { Precheck } from './domain'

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
  deepseek: '分别核对备案表填报要求和定级报告正文，并保留各自的原文依据。',
  deepseek_compare: '用双方原文对照同一定级对象的字段、业务和服务含义。',
  deepseek_vision: '正在读取已批准的局部图像或将观察结果补入材料审核。',
  deepseek_summary: '汇集单件审核和跨材料证据，生成并核验全部 11 项结论。',
  local_rules: '使用本地规则核对必传材料、可读字段及对应原文。',
  fallback: '模型阶段未完整完成，正在使用可读原文执行本地规则。',
}

const secondsFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })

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
 * 用途 累计排队、完成阶段和执行中阶段的真实耗时。
 * 参数 job 为当前批次，now 为当前浏览器时间戳。
 * 返回值 已知累计毫秒数，旧批次无计时或过期时为空。
 */
export function precheckTotalDuration(job?: Precheck, now = Date.now()) {
  if (!job || job.stale) return
  const completed = Object.values(job.stageDurationsMs ?? {}).filter(ms => Number.isFinite(ms) && ms >= 0)
  const active = activePrecheckDuration(job, now)
  if (!completed.length && active === undefined) return
  return completed.reduce((total, ms) => total + ms, active ?? 0)
}

/**
 * 用途 读取排队或正在执行的当前阶段用时。
 * 参数 job 为批次状态与开始时间，now 为当前浏览器时间戳。
 * 返回值 当前阶段的毫秒数，非活动或缺时间时为空。
 */
function activePrecheckDuration(job: Precheck, now: number) {
  if (job.status !== 'queued' && job.status !== 'running') return
  const started = Date.parse(job.stageStartedAt ?? '')
  if (Number.isFinite(started)) return Math.max(0, now - started)
}

/**
 * 用途 根据预审状态和真实材料件数生成可展示的进度。
 * 参数 job 为服务端返回的当前预审任务，now 为当前浏览器时间戳。
 * 返回值 可见的状态、计数和进度值。未计量的阶段只提供当前状态。
 */
export function precheckProgress(job?: Precheck, now = Date.now()) {
  if (!job || job.stale || job.status === 'failed' || job.status === 'cancelled') return
  const elapsed = activePrecheckDuration(job, now)
  const elapsedSeconds = elapsed === undefined ? undefined : Math.floor(elapsed / 1000)
  if (job.status === 'queued') {
    return { message: '等待后台检查', detail: '预审请求已受理，正在等待后台领取。',
      elapsedSeconds, max: 1, value: 0 }
  }

  const waitingToResume = job.status === 'running' && !job.stageStartedAt && Boolean(job.fallbackReason)
  const total = job.materialReviewTotal ?? 0
  const processed = job.materialReviews?.filter(material =>
    material.status === 'reviewed' || material.status === 'unreadable' ||
    (!waitingToResume && material.status === 'failed')).length ?? 0
  const count = total > 0 ? { total, processed: Math.min(processed, total) } : undefined
  if (job.status === 'succeeded') {
    return { ...completedPrecheck(job), count, max: 1, value: 1 }
  }
  if (waitingToResume) {
    return { message: '等待自动续审', detail: '后台将继续审核尚未完成的项目。', count, max: 1 }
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
  if (job.coverage?.status === 'partial' || job.coverage?.gaps?.length || job.recommendation?.incomplete) {
    return { message: `${label}已返回结论，覆盖不完整`, complete: false }
  }
  if (job.recommendation?.action === 'manual_review' || job.recommendation?.ruleCounts?.pending ||
    job.recommendation?.pendingIssueCount) {
    return { message: `${label}已汇总，部分事项待人工复核`, complete: true }
  }
  return { message: `${label}已完成`, complete: true }
}
