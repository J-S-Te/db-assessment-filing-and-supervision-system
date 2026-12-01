import type { Risk } from './domain'

export const operatorAssessmentPath = '/operator/assessment-history'

export const assessmentConclusions = {
  conforming: '符合',
  basically_conforming: '基本符合',
  nonconforming: '不符合',
} as const

export const reportConclusionLabel = '等级测评结论'

export const reportConclusions: Record<Risk, string> = {
  low: assessmentConclusions.conforming,
  medium: assessmentConclusions.basically_conforming,
  high: assessmentConclusions.nonconforming,
}

export type ReportConclusionChange = 'increased' | 'decreased' | 'same'

const conclusionChanges: Record<ReportConclusionChange, string> = {
  increased: '变差',
  decreased: '改善',
  same: '一致',
}

/**
 * 用途 将测评报告保存的结论编码转换成三端共用的显示文本。
 * 参数 risk 为报告原有字段中的结论编码，历史未登记记录可留空。
 * 返回值 对应等级测评结论，空值或未知值显示未登记。
 */
export function formatReportConclusion(risk?: Risk | '') {
  return (risk ? reportConclusions[risk] : undefined) ?? '未登记'
}

/**
 * 用途 用等级测评结论的口径显示两期已登记报告的变化。
 * 参数 from、to 为前后期结论编码，change 为服务端给出的等级变化。
 * 返回值 结论变化的显示文本，任一期缺少结论时显示资料不足。
 */
export function formatReportConclusionChange(
  from: Risk | '' | undefined, to: Risk | '' | undefined, change: ReportConclusionChange,
) {
  return from && reportConclusions[from] && to && reportConclusions[to] ? conclusionChanges[change] : '资料不足'
}

export type AssessmentConclusion = keyof typeof assessmentConclusions

export interface AssessmentSystem {
  id: string
  number: string
  systemName: string
}

export interface AssessmentSummary {
  score: number
  conclusion: AssessmentConclusion
  high: number
  medium: number
  low: number
}

export interface AssessmentPoint {
  id: string
  number: string
  assessmentOrg: string
  risk: Risk
  assessedAt: string
  result?: AssessmentSummary
}

export interface AssessmentArchive {
  system: AssessmentSystem
  items: AssessmentPoint[]
  nextCursor?: string
}

export interface AssessmentComparison {
  from: AssessmentPoint
  to: AssessmentPoint
  riskChange: ReportConclusionChange
  scoreDelta?: number
  highDelta?: number
  mediumDelta?: number
  lowDelta?: number
}

export interface AnnualAssessment {
  year: number
  reportNumber?: string
  score?: number
}

export interface IssueComparison {
  fromAvailable: boolean
  toAvailable: boolean
  items: {
    description: string
    change: 'recurring' | 'added' | 'not_listed'
    fromRisk?: Risk
    toRisk?: Risk
  }[]
}

export interface AssessmentRevision extends AssessmentSummary {
  version: number
  evidenceId: string
  actor: string
  recordedAt: string
}

export interface AssessmentEvidence {
  id: string
  fileName: string
  kind: 'assessment_conclusion' | 'report_file'
}

export interface AssessmentEditor {
  result?: AssessmentRevision
  evidence: AssessmentEvidence[]
  editable: boolean
}

export interface AssessmentRevisionsPage {
  items: AssessmentRevision[]
  nextBefore?: number
}
