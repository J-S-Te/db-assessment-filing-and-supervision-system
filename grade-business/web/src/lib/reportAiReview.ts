export type ReviewPriority = 'P0' | 'P1' | 'P2'
export type Decision = 'CONFIRMED' | 'DISMISSED' | 'NEEDS_CHECK'
export type ReviewState = 'UNREVIEWED' | 'CONFIRMED' | 'DISMISSED'
export type ReviewVerdict = 'PENDING' | 'CONFIRMED' | 'DISMISSED'
export type IssueCategory = 'ISSUE' | 'REVIEW_QUEUE'
export interface HumanDecision {
  decision: Decision
  comment: string
  decided_by: string
  decided_at: string
}
export interface NumericSummary {
  printed_total?: string
  computed?: string
  difference?: string
  formula?: string
}
export interface Issue {
  item_id: string
  item_type: 'FINDING'
  category?: IssueCategory
  source?: string
  domain?: string
  code?: string
  title: string
  priority?: ReviewPriority
  reason?: string
  observed?: string
  expected?: string
  suggested_action?: string
  verification_status?: string
  verification_note?: string
  primary_page: number | null
  pages: number[]
  page_quotes: { page_no: number; quote: string }[]
  numeric_summary?: NumericSummary
  human_decision: HumanDecision | null
}
export interface ReviewRun {
  run_id: string
  attachment_id: string
  report_sha256: string
  status: string
  failure_code?: string
  items: Issue[]
  limitations: string[]
  markdown_available?: boolean
  progress?: ReviewProgress
}

interface ReviewProgress {
  observedAt: number
  events: { stage: string; at: number }[]
  parserBatch?: { done: number; total: number }
  detail?: string
}

export const decisionLabels: Record<Decision, string> = {
  CONFIRMED: '不通过',
  DISMISSED: '通过',
  NEEDS_CHECK: '待核实',
}

export const reviewStateLabels: Record<ReviewState, string> = {
  UNREVIEWED: '待确认',
  CONFIRMED: '已确认不通过',
  DISMISSED: '已核实通过',
}

export const verdictLabels: Record<ReviewVerdict, string> = {
  PENDING: '待复核',
  CONFIRMED: '不通过',
  DISMISSED: '通过',
}

export const priorityLabels: Record<ReviewPriority, string> = {
  P0: 'P0 实质性错误',
  P1: 'P1 编制缺陷',
  P2: 'P2 优化建议',
}

export const sourceLabels: Record<string, string> = {
  DETERMINISTIC: '确定性核查',
  SEMANTIC_CONFIRMED: '语义审核',
}

const domainLabels: Record<string, string> = {
  FRONT: '前置与签章',
  CH1: '第1章',
  CH2: '第2章',
  CH3: '第3章',
  CH4: '第4章',
  CH5: '第5章',
  CH6: '第6章',
  CH7: '第7章',
  CH8: '第8章',
  APPENDIX_A: '附录A',
  APPENDIX_B: '附录B',
  APPENDIX_C: '附录C',
  APPENDIX_D: '附录D',
  D: '附录D',
  APPENDIX_E: '附录E',
  APPENDIX_F: '附录F',
  APPENDIX_G: '附录G',
  APPENDIX_H: '附录H',
  APPENDIX_I: '附录I',
  APPENDIX_J: '附录J',
  APPENDIX_K: '附录K',
  CROSS: '跨章一致性',
  IDENTITY: '身份与时序',
  GRADING: '定级与适用性',
  ASSETS: '资产与选样',
  CONCLUSION: '测评结论',
}

export function formatDomain(domain?: string): string {
  if (!domain) return ''
  return domainLabels[domain.toUpperCase()] ?? domain
}

/** 拆分 v2 附录 D 的固定展示格式，其他记录保留完整原文。 */
export function reportObservation(item: Pick<Issue, 'domain' | 'observed'>) {
  const text = item.observed?.trim() ?? ''
  const prefix = '符合情况='
  const separator = '；结果记录='
  if (item.domain === 'D' && text.startsWith(prefix)) {
    const end = text.indexOf(separator, prefix.length)
    if (end >= 0) {
      const reportedStatus = text.slice(prefix.length, end).trim()
      const excerpt = text.slice(end + separator.length).trim()
      if (reportedStatus && excerpt) return { reportedStatus, text: excerpt }
    }
  }
  return { reportedStatus: '', text }
}

/** 区分未人工复核、已确认不通过、已核实通过三种界面状态。 */
export function reviewState(issue: Pick<Issue, 'human_decision'>): ReviewState {
  if (!issue.human_decision) return 'UNREVIEWED'
  return issue.human_decision.decision === 'DISMISSED' ? 'DISMISSED' : 'CONFIRMED'
}

/** 区分人工尚未复核与已明确判定（不通过 / 通过），避免待复核项与已确认项混淆。 */
export function reviewVerdict(issue: Pick<Issue, 'human_decision'>): ReviewVerdict {
  if (issue.human_decision?.decision === 'CONFIRMED') return 'CONFIRMED'
  if (issue.human_decision?.decision === 'DISMISSED') return 'DISMISSED'
  return 'PENDING'
}

/** 统计当前批次复核三态数量与已复核总数。 */
export function reviewSummary(items: readonly Pick<Issue, 'human_decision'>[]) {
  let pending = 0
  let confirmed = 0
  let dismissed = 0
  for (const item of items) {
    const verdict = reviewVerdict(item)
    if (verdict === 'CONFIRMED') confirmed += 1
    else if (verdict === 'DISMISSED') dismissed += 1
    else pending += 1
  }
  return { total: items.length, pending, confirmed, dismissed, reviewed: confirmed + dismissed }
}

/** 将未复核的问题默认显示为不通过，通过需要已有人工判定。 */
export function displayedDecision(issue: Pick<Issue, 'human_decision'>): Exclude<Decision, 'NEEDS_CHECK'> {
  return issue.human_decision?.decision === 'DISMISSED' ? 'DISMISSED' : 'CONFIRMED'
}
export const runLabels: Record<string, string> = {
  QUEUED: '排队中', PARSING: '解析中', REVIEWING: '审核中', VALIDATING: '结果校验中',
  COMPLETED: '审核完成', COMPLETED_WITH_GAPS: '审核完成',
  FAILED: '审核失败', CANCELLED: '已取消', INTERRUPTED: '已中断',
}
const digestPattern = /^[a-f0-9]{64}$/i
const pageNumber = (value: unknown): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 1

/** 校验批次身份，仅让审核发现及其有效物理页进入页面和跳转。 */
export function readReviewRun(value: unknown): ReviewRun {
  if (!value || typeof value !== 'object') throw new Error('审核结果格式不正确。')
  const run = value as Omit<ReviewRun, 'items'> & {
    items?: (Omit<Issue, 'item_type'> & { item_type: 'FINDING' | 'GAP' })[]
  }
  if (typeof run.run_id !== 'string' || !run.run_id ||
      typeof run.attachment_id !== 'string' || !run.attachment_id ||
      typeof run.report_sha256 !== 'string' || !digestPattern.test(run.report_sha256) ||
      typeof run.status !== 'string' || !Object.hasOwn(runLabels, run.status)) {
    throw new Error('审核批次缺少有效身份或状态。')
  }
  if (!Array.isArray(run.items) &&
      (run.status === 'COMPLETED' || run.status === 'COMPLETED_WITH_GAPS')) {
    throw new Error('已完成的审核批次缺少问题清单。')
  }
  const ids = new Set<string>()
  const items = (Array.isArray(run.items) ? run.items : []).flatMap<Issue>(item => {
    if (item?.item_type === 'GAP') return []
    if (!item || typeof item.item_id !== 'string' || !item.item_id || ids.has(item.item_id) ||
        typeof item.title !== 'string' || !item.title ||
        item.item_type !== 'FINDING') {
      throw new Error('审核问题缺少有效身份。')
    }
    ids.add(item.item_id)
    const pages = [...new Set(Array.isArray(item.pages) ? item.pages.filter(pageNumber) : [])].sort((a, b) => a - b)
    const primary = pageNumber(item.primary_page) && pages.includes(item.primary_page) ? item.primary_page : null
    const quotes = Array.isArray(item.page_quotes) ? item.page_quotes.filter(quote =>
      quote && pages.includes(quote.page_no) && typeof quote.quote === 'string' && quote.quote.trim(),
    ) : []
    const decision = item.human_decision
    const num = item.numeric_summary && typeof item.numeric_summary === 'object' ? {
      printed_total: typeof item.numeric_summary.printed_total === 'string' ? item.numeric_summary.printed_total : undefined,
      computed: typeof item.numeric_summary.computed === 'string' ? item.numeric_summary.computed : undefined,
      difference: typeof item.numeric_summary.difference === 'string' ? item.numeric_summary.difference : undefined,
      formula: typeof item.numeric_summary.formula === 'string' ? item.numeric_summary.formula : undefined,
    } : undefined
    const hasNum = Boolean(num && (num.printed_total || num.computed || num.difference))
    return {
      ...item, item_type: 'FINDING', pages, primary_page: primary, page_quotes: quotes,
      category: item.category === 'REVIEW_QUEUE' ? 'REVIEW_QUEUE' : item.category === 'ISSUE' ? 'ISSUE' : undefined,
      source: typeof item.source === 'string' && item.source ? item.source : undefined,
      domain: typeof item.domain === 'string' && item.domain ? item.domain : undefined,
      code: typeof item.code === 'string' && item.code ? item.code : undefined,
      observed: typeof item.observed === 'string' && item.observed ? item.observed : undefined,
      expected: typeof item.expected === 'string' && item.expected ? item.expected : undefined,
      verification_status: typeof item.verification_status === 'string' && item.verification_status ? item.verification_status : undefined,
      verification_note: typeof item.verification_note === 'string' && item.verification_note ? item.verification_note : undefined,
      numeric_summary: hasNum ? num : undefined,
      suggested_action: typeof item.suggested_action === 'string' ? item.suggested_action : undefined,
      human_decision: decision && Object.hasOwn(decisionLabels, decision.decision)
        ? { ...decision, comment: typeof decision.comment === 'string' ? decision.comment : '' } : null,
    }
  })
  return {
    ...run, items, progress: readProgress(run.progress),
    markdown_available: run.markdown_available === true,
    limitations: Array.isArray(run.limitations) ? run.limitations.filter(note => typeof note === 'string') : [],
  }
}

function readProgress(value: unknown): ReviewProgress | undefined {
  if (!value || typeof value !== 'object') return undefined
  const raw = value as { observedAt?: unknown; events?: unknown; parserBatch?: { done: number; total: number }; detail?: unknown }
  const observedAt = typeof raw.observedAt === 'string' ? Date.parse(raw.observedAt) : NaN
  if (!Number.isFinite(observedAt) || !Array.isArray(raw.events)) return undefined
  const events = raw.events.flatMap(event => {
    if (!event || typeof event.stage !== 'string' || !Object.hasOwn(runLabels, event.stage) ||
        typeof event.occurredAt !== 'string') return []
    const at = Date.parse(event.occurredAt)
    return Number.isFinite(at) && at <= observedAt ? [{ stage: String(event.stage), at }] : []
  })
  const batch = raw.parserBatch
  const parserBatch = batch && Number.isSafeInteger(batch.done) && Number.isSafeInteger(batch.total) &&
    batch.total > 0 && batch.done >= 0 && batch.done <= batch.total ? { done: batch.done, total: batch.total } : undefined
  const detail = typeof raw.detail === 'string' && raw.detail.trim() ? raw.detail.trim() : undefined
  return { events, observedAt, parserBatch, detail }
}

const phases = [
  { key: 'PARSING', label: '报告解析' },
  { key: 'REVIEWING', label: '规则审核' },
  { key: 'VALIDATING', label: '结果校验' },
] as const

/** 根据正式阶段和时间投影完成、进行中及终止状态，保留未知用时。 */
export function reviewStages(run: ReviewRun) {
  const events = run.progress?.events ?? []
  const active = phases.findIndex(phase => phase.key === run.status)
  const complete = run.status === 'COMPLETED' || run.status === 'COMPLETED_WITH_GAPS'
  const terminal = active < 0 && run.status !== 'QUEUED'
  const endEvent = terminal ? events.find(event => event.stage === run.status) : undefined
  const lastStarted = endEvent
    ? phases.reduce((last, phase, index) => events.some(event => event.stage === phase.key && event.at <= endEvent.at) ? index : last, -1)
    : -1

  return phases.map((phase, index) => {
    const state: 'done' | 'running' | 'stopped' | 'waiting' | 'unknown' = complete ||
      (active >= 0 && index < active) || (lastStarted >= 0 && index < lastStarted)
      ? 'done' : index === active ? 'running' : index === lastStarted ? 'stopped'
        : terminal && !endEvent ? 'unknown' : 'waiting'
    const start = events.find(event => event.stage === phase.key)
    const next = phases[index + 1]
    const end = state === 'running' ? run.progress?.observedAt
      : state === 'stopped' ? endEvent?.at
        : state === 'done' ? (next ? events.find(event => event.stage === next.key)?.at : endEvent?.at) : undefined
    const seconds = start && end !== undefined && end >= start.at ? Math.floor((end - start.at) / 1000) : undefined
    return { ...phase, state, seconds }
  })
}

/** 只有当前附件和字节摘要均与批次相符时才允许跳转和复核。 */
export function matchesRun(run: ReviewRun | null, attachment: string, digest: string) {
  return Boolean(run && attachment === run.attachment_id && digestPattern.test(digest) &&
    digest.toLowerCase() === run.report_sha256.toLowerCase())
}

/** 复用有序页索引查找前后问题页，当前页不进入前后结果。 */
export function adjacentIssuePage(pages: readonly number[], page: number, direction: -1 | 1) {
  let low = 0
  let high = pages.length
  while (low < high) {
    const middle = Math.floor((low + high) / 2)
    const value = pages[middle]!
    if (value < page || (direction === 1 && value === page)) low = middle + 1
    else high = middle
  }
  return pages[direction === 1 ? low : low - 1]
}

/** 只把人工确认且勾选的问题汇入补正草稿，保留实际物理页和备注。 */
export function correctionText(items: readonly Issue[], selected: ReadonlySet<string>) {
  return items.filter(item => selected.has(item.item_id) && item.human_decision?.decision === 'CONFIRMED')
    .map((item, index) => {
      const location = item.pages.length ? '第 ' + item.pages.join('、') + ' 页' : '整报级'
      const details = [item.human_decision?.comment?.trim(), item.suggested_action?.trim()].filter(Boolean)
      return (index + 1) + '. ' + location + '｜' + item.title + (details.length ? '\n   ' + details.join('；') : '')
    }).join('\n')
}

/** 物理页从 1 开始，工具栏只使用当前原件实际范围内的问题页。 */
export function issuePages(items: readonly Issue[], total: number) {
  return [...new Set(items.flatMap(item => item.pages).filter(page => page <= total))].sort((a, b) => a - b)
}

/** 问题标题优先定位主证据页，仅有关联证据时定位到第一个有效关联页。 */
export function issueTargetPage(issue: Issue, total: number) {
  if (issue.primary_page !== null && issue.primary_page <= total) return issue.primary_page
  return issue.pages.find(page => page <= total)
}

export const reviewModeLabels = {
  DETERMINISTIC: '确定性审核',
  SEMANTIC: '语义审核',
  AI: '全阶段审核',
} as const
export type ReviewMode = keyof typeof reviewModeLabels

export interface RunCapabilities {
  enabled: boolean
  profile?: string
  modes: ReviewMode[]
  maxPages: number
  processingNotice: string
  decisionsEnabled?: boolean
}

export interface ReviewJob {
  id: string
  reportId: string
  requestedBy?: string
  attachmentId: string
  fileName?: string
  sourceSha256: string
  pages: string
  mode: ReviewMode
  status: string
  cancelRequested?: boolean
  stale?: boolean
  failureCode?: string
  createdAt?: string
  startedAt?: string
  finishedAt?: string
}

export interface ReviewJobPage {
  items: ReviewJob[]
  materialRevision: number
  hasMore?: boolean
}

export interface UploadedReportSummary {
  id: string
  kind: string
  fileName: string
  size: number
  uploadedAt: string
  latestRunStatus?: string
  latestRunAt?: string
}

const activeStatuses = new Set(['QUEUED', 'PARSING', 'REVIEWING', 'VALIDATING'])

/** 判断任务是否仍处于排队或执行中。 */
export function isActiveJobStatus(status?: string) {
  return Boolean(status && activeStatuses.has(status))
}

/** 仅允许任务发起人或系统管理员取消运行中的任务。 */
export function canCancelJob(
  job: Pick<ReviewJob, 'status' | 'requestedBy' | 'cancelRequested'> | null | undefined,
  actor: { id?: string; roleCode?: string } | null | undefined,
) {
  if (!job || !actor || !isActiveJobStatus(job.status) || job.cancelRequested) return false
  return actor.roleCode === 'ROLE_SYS_ADMIN' || Boolean(job.requestedBy && actor.id === job.requestedBy)
}

/** 生成用于批次下拉框的简明中文标签（时间 · 模式 · 状态）。 */
export function formatBatchLabel(job: Pick<ReviewJob, 'createdAt' | 'mode' | 'status' | 'cancelRequested'>) {
  const parts: string[] = []
  if (job.createdAt) {
    const date = new Date(job.createdAt)
    if (Number.isFinite(date.valueOf())) {
      parts.push(date.toLocaleString('zh-CN', {
        month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
        hour12: false, timeZone: 'Asia/Shanghai',
      }))
    }
  }
  parts.push(reviewModeLabels[job.mode] ?? job.mode)
  parts.push(job.cancelRequested && isActiveJobStatus(job.status) ? '取消中' : (runLabels[job.status] ?? job.status))
  return parts.join(' · ')
}

/** 为当前材料和运行配置构造任务请求，调用方在同一请求重试时复用幂等键。 */
export function reviewStartInput(attachmentId: string, materialRevision: number, capabilities: RunCapabilities,
  pages: string, mode: ReviewMode, idempotencyKey: string) {
  if (!attachmentId || !Number.isSafeInteger(materialRevision) || materialRevision < 0 ||
      !capabilities.enabled || !capabilities.profile || !capabilities.modes.includes(mode)) {
    throw new Error('请刷新并核对当前原件和审核配置。')
  }
  return { attachmentId, expectedRevision: materialRevision, expectedProfile: capabilities.profile,
    pages: pages.trim() || 'all', mode, idempotencyKey, authorizeExternalProcessing: true }
}
