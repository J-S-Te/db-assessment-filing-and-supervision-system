import type { DirectorySnapshot } from './directory'
import type { ClassificationAssessment } from './classification'
import type { FilingMaterialRule } from './filingPolicy'

export type CaseKind = 'filings' | 'reports'
export type Status = 'draft' | 'pending_initial' | 'pending_final' | 'approved' | 'returned' | 'withdrawn'
export type Risk = 'low' | 'medium' | 'high'
export type Category = 'regulation' | 'standard' | 'vulnerability' | 'case' | 'template'
export type ReviewAction = 'approve' | 'return_for_correction'
export type CaseAction = ReviewAction | 'edit' | 'submit'

export interface CaseSummary {
  id: string
  number: string
  systemName: string
  organizationName: string
  assessmentOrg: string
  status: Status
  level?: string
  risk?: Risk
  filingNumber?: string
  submittedAt?: string
  cancelledAt?: string
  initialReviewAudience?: 'institution'
  precheckStatus?: Precheck['status']
  industryType?: string
  industryStatus?: 'verified' | 'manual'
}

export interface CaseDetail extends CaseSummary {
  filingNumberProvisional?: boolean
  filingIndustryOptions?: string[]
  assessmentOrgOptional?: boolean
  classificationAssessment?: ClassificationAssessment
  policyMaterials?: FilingMaterialRule[]
  version: number
  allowedActions: CaseAction[]
  filingId?: string
  implementationId?: string
  filingAssociationLocked?: boolean
  requiredMaterials?: string[]
  receiptAvailable?: boolean
  assessmentPersonId?: string
  directorySnapshot?: DirectorySnapshot
}

export interface CaseMutation {
  id: string
  status: Status
  version: number
}

export interface Attachment {
  id: string
  kind: string
  fileName: string
  size: number
  uploadedAt: string
  coversKinds?: string[]
}

export interface CaseAttachmentPage extends Page<Attachment> {
  requiredMaterials?: string[]
}

export interface Review {
  action: string
  fromStatus: Status
  toStatus: Status
  operator: string
  comment?: string
  occurredAt: string
  directorySnapshot?: DirectorySnapshot
}

export interface RuleFinding {
  ruleId: string
  message: string
  attachmentId?: string
}

export type FilingAuditMaterialScope = 'filing_form' | 'classification_report'

export const filingAuditScopeLabels = {
  filing_form: '备案表',
  classification_report: '定级报告',
} satisfies Record<FilingAuditMaterialScope, string>

export type FilingWindowObligation = {
  ruleId: string
  subcheckId?: string
  scopeDigest?: string
  planned: boolean
  contextSent: boolean
  parsed: boolean
  verified: boolean
  outcome?: string
  legacyCheckpoint?: boolean
}

export type FilingWindowCoverage = {
  windowId: string
  windowNumber: number
  materialDigest?: string
  attachmentId?: string
  fileName?: string
  scopeId?: FilingAuditMaterialScope
  first?: string
  last?: string
  obligations: FilingWindowObligation[]
}

export type FilingRuleExecutionStatus = 'checked' | 'issue_found' | 'insufficient_evidence' |
  'execution_failed' | 'not_applicable'

export const filingRuleExecutionLabels: Record<FilingRuleExecutionStatus, string> = {
  checked: '已检查', issue_found: '发现问题', insufficient_evidence: '证据不足',
  execution_failed: '执行失败', not_applicable: '不适用',
}

export interface FilingAuditSubcheck {
  publicationKey?: string
  ruleId: string
  key: string
  scopeKey?: string
  title: string
  status: FilingRuleExecutionStatus
  message?: string
  evidence?: FilingRuleEvidence[]
}

export interface FilingAuditQualityFinding {
  category: 'text' | 'business_description' | 'system_description' | 'classification'
  type?: string
  severity: 'advisory' | 'defect'
  message: string
  wrong?: string
  correct?: string
  location?: string
  carriedOver?: boolean
  evidence?: FilingRuleEvidence[]
}

export interface FilingAuditQuality {
  status: 'complete' | 'partial' | 'skipped' | 'disabled' | string
  findings?: FilingAuditQualityFinding[]
  dropped?: number
}

export interface FilingAuditConclusion {
  id: string
  domain: string
  domainLabel: string
  title: string
  conclusion: string
  reason: string
  conflict?: string
  blocker?: string
  carriedOver?: boolean
  relatedCount?: number
  blockedChecks?: string[]
  checkKey?: string
  scopeKey?: string
  change?: 'new' | 'changed' | 'existing' | 'fixed'
  previousConclusion?: string
  evidence?: FilingRuleEvidence[]
  reviewLocations?: FilingAuditIssue["reviewLocations"]
  sources?: string[]
  ruleIds?: string[]
  quality?: boolean
}

export interface FilingConclusionReview {
  conclusionId: string
  decision: 'confirmed' | 'dismissed' | 'checked'
  remark: string
  version: number
  reviewer: string
  reviewedAt: string
}

export interface FilingConclusionReviewItem extends FilingAuditConclusion {
  effectiveConclusion?: string
  review?: FilingConclusionReview
}

export interface FilingConclusionReviewPage {
  materialRevision: number
  available: boolean
  items: FilingConclusionReviewItem[]
}

export interface FilingAuditCoverage {
  status: 'complete' | 'partial' | 'unknown'
  gaps?: {
    publicationKey?: string
    attachmentId?: string
    fileName?: string
    scopeId?: FilingAuditMaterialScope
    location?: string
    reason: string
    subcheckRuleId?: string
    subcheckKey?: string
    subcheckScopeKey?: string
    visualRecheck?: 'topology' | 'unsupported'
  }[]
  ruleExecutions?: {
    ruleId: string
    title: string
    status: FilingRuleExecutionStatus
  }[]
  subchecks?: FilingAuditSubcheck[]
  quality?: FilingAuditQuality
  conclusions?: FilingAuditConclusion[]
  fixedConclusions?: FilingAuditConclusion[]
  conclusionDiff?: {
    new: number; changed: number; existing: number; fixed: number
    previousTotal?: number; currentTotal?: number; matched?: number; consistencyRate?: number
    previousCounts?: Record<string, number>; currentCounts?: Record<string, number>
    recalls?: Record<string, { expected: number; matched: number; rate: number }>
    recallExpected?: number; recallMatched?: number; recallRate?: number
  }
  windowLedger?: FilingWindowCoverage[]
}

export interface Precheck {
  id: string
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled'
  stale: boolean
  preparingMaterials?: boolean
  queueReason?: 'preprocessing' | 'capacity'
  queueAhead?: number
  findings?: RuleFinding[]
  checks?: FilingRuleCheck[]
  checkSource?: 'deepseek' | 'local_rules'
  industryType?: string
  coverage?: FilingAuditCoverage
  initialReview?: {
    findings?: RuleFinding[]
    coverage: FilingAuditCoverage & { status: 'partial' }
    confirmedIssues?: FilingAuditIssue[]
  }
  fallbackReason?: string
  failure?: string
  progressStage?: 'materials' | 'deepseek' | 'deepseek_compare' | 'deepseek_vision' | 'deepseek_summary' | 'local_rules' | 'fallback'
  createdAt?: string
  authorizedBy?: string
  authorizedAt?: string
  completedWithGaps?: boolean
  gapCodes?: string[]
  integrityProblems?: {
    code: string
    message: string
    ruleId?: string
    issueId?: string
  }[]
  finishedAt?: string
  observedAt?: string
  resumeWaitStartedAt?: string
  resumeWaitDurationMs?: number
  stageStartedAt?: string
  checked_rule_count?: number
  passed_rules?: string[]
  elapsed_ms?: number
  stageDurationsMs?: Partial<Record<NonNullable<Precheck['progressStage']> | 'queued', number>>
  reviewStages?: {
    stage: 'queued' | 'materials' | 'deepseek' | 'deepseek_vision' | 'deepseek_summary'
    label: string
    status: 'pending' | 'current' | 'completed' | 'skipped'
    durationMs?: number
    reason?: string
    imageCount?: number
  }[]
  materialReviewTotal?: number
  materialReviews?: {
    attachmentId: string
    fileName: string
    scopeId?: FilingAuditMaterialScope
    status: 'pending' | 'reviewing' | 'retrying' | 'reviewed' | 'unreadable' | 'failed'
    failureReason?: string
    failedChecks?: number
    manualChecks?: number
    activeGroup?: string
    completedRules?: number
    totalRules?: number
  }[]
  recommendation?: {
    action: 'correct' | 'manual_review' | 'pass'
    summary?: string
    missingMaterials?: string[]
    failedChecks?: string[]
    manualChecks?: string[]
    incomplete?: boolean
    ruleCounts?: { verified: number; pending: number; notApplicable: number; withoutResult: number }
    confirmedIssueCount?: number
    pendingIssueCount?: number
    confirmedIssues?: FilingAuditIssue[]
    pendingIssues?: FilingAuditIssue[]
  }
}

export type PrecheckTraceStage = keyof NonNullable<Precheck['stageDurationsMs']> | 'resume_wait'

export interface PrecheckStageItem {
  id: string
  title: string
  executor: 'code' | 'ai' | 'unknown'
  ruleId?: string
  field?: string
  action?: string
  status?: string
  message?: string
  requestCount?: number
  callIds?: string[]
}

export interface PrecheckStageDetail {
  stage: PrecheckTraceStage
  requestCount: number
  items: PrecheckStageItem[]
  publishedResults?: PrecheckStageItem[]
  requests: {
    id: string
    stage: string
    kind?: string
    contentAvailable?: boolean
    ruleIds?: string[]
    outcome: string
    validation?: string
    durationMs: number | null
    attempt?: number
    retryReason?: string
    returned?: {
      ruleId: string
      field?: string
      action?: string
      status: string
      kind?: string
      findingCount?: number
    }[]
  }[]
}

export interface PrecheckCallContent {
  content: {
    request?: { role: string; text: string }[]
    response?: string
    imagesOmitted?: boolean
    requestTruncated?: boolean
    responseTruncated?: boolean
  }
  validation: string
  validationReason?: string
}

export interface FilingRuleEvidence {
  attachmentId: string
  fileName: string
  scopeId?: FilingAuditMaterialScope
  location: string
  quote: string
  kind?: 'text' | 'image' | 'image_location' | 'embedded_certificate_image_cloud' | 'embedded_certificate_image_bigdata'
  visualRegionId?: string
  verificationStatus?: 'verified' | 'unverifiable' | 'not_checked'
  highlightSnippet?: string
  previewText?: string
  anchorRole?: 'source' | 'target'
  wordAnchor?: {
    paragraph: number
    table?: number
    row?: number
    column?: number
    tableIndex?: number
    rawRow?: number
    rawCol?: number
  }
  pdfAnchor?: {
    page: number
    bbox: [number, number, number, number]
    normalized?: { page_num: number; bbox: [number, number, number, number] }
  }
}

export interface FilingTopologyComparison {
  field?: string
  subject: string
  status: 'matched' | 'different' | 'pending'
  message: string
  evidence: FilingRuleEvidence[]
}

export interface FilingIndustry {
  status: 'verified' | 'manual'
  code?: string
  label?: string
  otherText?: string
  evidence?: FilingRuleEvidence
}

export interface FilingRuleCheck {
  ruleId: string
  status: 'pass' | 'fail' | 'manual' | 'not_applicable'
  message: string
  crossMaterial?: boolean
  topologyStatus?: 'pending' | 'observed' | 'partial' | 'unreadable' | 'failed'
  topologyComparisons?: FilingTopologyComparison[]
  evidence?: FilingRuleEvidence[]
  industry?: FilingIndustry
}

export type FilingReviewStatus = 'pending' | 'pass' | 'fail'

export const filingRuleCheckLabels = {
  pass: '通过', fail: '不通过', manual: '待人工核实', not_applicable: '不适用',
} satisfies Record<FilingRuleCheck['status'], string>

export const filingRuleReviewLabels = {
  pending: '未审核', pass: '通过', fail: '不通过',
} satisfies Record<FilingReviewStatus, string>

export interface FilingRuleReview {
  ruleId: string
  status: FilingReviewStatus
  remark: string
  version: number
  reviewer: string
  reviewedAt: string
}

export interface FilingReviewItem {
  ruleId: string
  title: string
  method: string
  review?: FilingRuleReview
}

export interface FilingMaterialReview {
  materialRevision: number
  items: FilingReviewItem[]
  legacyIdentityReview?: FilingRuleReview
}

export type FilingIssueDecision = 'confirmed' | 'dismissed' | 'checked'

export interface FilingAuditIssue {
  publicationKey?: string
  issueId: string
  occurrenceKey?: string
  findingType?: string
  terminalFinding?: boolean
  checkKey?: string
  field?: string
  ruleId?: string
  code?: string
  place?: string
  kind: string
  status: 'confirmed' | 'pending'
  message: string
  source: 'local_rules' | 'deepseek' | 'summary' | 'coverage' | 'human'
  evidence?: FilingRuleEvidence[]
  reviewLocations?: (FilingRuleEvidence & { label: string })[]
  review?: { decision: FilingIssueDecision; remark: string; version: number; reviewer: string; reviewedAt: string }
}

export const filingIssueDecisionLabels = {
  confirmed: '已确认', dismissed: '未采纳', checked: '已核验范围',
} satisfies Record<FilingIssueDecision, string>

export const filingIssueSourceLabels = {
  local_rules: '本地规则', deepseek: 'AI', summary: '预审摘要', coverage: '覆盖缺口', human: '人工补录',
} satisfies Record<FilingAuditIssue['source'], string>

export const filingIssueStatusLabels = {
  confirmed: '发现明确缺陷', pending: '待核实',
} satisfies Record<FilingAuditIssue['status'], string>

export interface FilingAuditIssuePage {
  materialRevision: number
  available: boolean
  items: FilingAuditIssue[]
  nextOffset?: number
}

export interface KnowledgeSummary {
  id: string
  title: string
  category: Category
  source: string
  updatedAt: string
  tags: string[]
}

export interface KnowledgeDetail extends KnowledgeSummary {
  body: string
  version: number
}

export interface Page<T> {
  items: T[]
  nextCursor?: string
}

export const statuses: Record<Status, string> = {
  draft: '草稿',
  pending_initial: '待初审',
  pending_final: '待终审',
  approved: '已通过',
  returned: '退回补正',
  withdrawn: '已撤回',
}

export const risks: Record<Risk, string> = { low: '低风险', medium: '中风险', high: '高风险' }
export const levels: Record<string, string> = {
  '1': '第一级', '2': '第二级', '3': '第三级', '4': '第四级', '5': '第五级',
}
export const categories: Record<Category, string> = {
  regulation: '法规政策',
  standard: '标准规范',
  vulnerability: '漏洞信息',
  case: '案例参考',
  template: '材料模板',
}
export const caseLabels: Record<CaseKind, { module: string; record: string; number: string }> = {
  filings: { module: '备案管理', record: '备案', number: '备案编号' },
  reports: { module: '测评管理', record: '测评报告', number: '报告编号' },
}
export const materials: Record<CaseKind, Record<string, string>> = {
  filings: { filing_form: '备案表', classification_report: '定级报告', supporting: '其他材料', filing_package: '备案材料包（ZIP）' },
  reports: { report_file: '测评报告', supporting: '配套材料' },
}
export const reportSubmissionMaterials: Record<string, string> = {
  report_file: '报告文件',
  remediation_plan: '整改规划',
  assessment_conclusion: '等级测评结论',
  issues_recommendations: '主要安全问题及整改建议',
  cover_basic_statement: '报告封面、基本信息表和声明',
  cloud_extension: '测评结论扩展表（云计算）',
  big_data_extension: '测评结论扩展表（大数据）',
  major_risk_recommendations: '重大风险隐患整改建议',
  supporting: '其他文件',
}
export const knownActions: Record<string, string> = {
  submit: '提交审核',
  approve: '审核通过',
  return_for_correction: '退回补正',
  withdraw: '确认撤回',
  create: '新建草稿',
  edit: '编辑草稿',
}

const moment = new Intl.DateTimeFormat('zh-CN', {
  dateStyle: 'medium', timeStyle: 'short', timeZone: 'Asia/Shanghai',
})

/**
 * 用途 将服务端时间转换为监管工作台使用的本地时间。
 * 参数 timestamp 为接口返回的时间戳。
 * 返回值 可读时间，缺失或无效时返回占位符。
 */
export function formatTime(timestamp?: string): string {
  if (!timestamp) return '—'
  const date = new Date(timestamp)
  return Number.isNaN(date.valueOf()) ? '—' : moment.format(date)
}

/**
 * 用途 为页面显示材料文件大小。
 * 参数 bytes 为附件字节数。
 * 返回值 带适当单位的可读大小。
 */
export function formatSize(bytes: number): string {
  if (bytes >= 1_048_576) return (bytes / 1_048_576).toFixed(1) + ' MB'
  if (bytes >= 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return bytes + ' B'
}

/**
 * 用途 区分运营者备案流程中两级审核的实际办理方。
 * 参数 status 为当前审核状态，audience 为服务端分派的初审端。
 * 返回值 涉及机构初审时的状态标签，其余状态沿用已有文案。
 */
export function filingReviewLabel(status: string, audience?: 'institution') {
  if (audience === 'institution' && status === 'pending_initial') return '待监管初审'
  if (audience === 'institution' && status === 'pending_final') return '待监管终审'
}
