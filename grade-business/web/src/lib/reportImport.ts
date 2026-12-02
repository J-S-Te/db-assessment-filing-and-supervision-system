import { api, params } from './api'
import type { CaseMutation } from './domain'

export const reportImportLimit = 50
export const reportImportMaxSize = 200 * 1024 * 1024

export interface ReportImplementationPlan {
  filingNumber: string
  planStatus: string
  plannedStart: string
  plannedEnd: string
  createdAt: string
}

export interface ReportImportMatch extends Partial<ReportImplementationPlan> {
  state: 'matched' | 'not_approved' | 'unmatched' | 'ambiguous' | 'invalid_name'
  implementationId?: string
  filingId?: string
  assessmentOrg?: string
}

/**
 * 用途 将文件名发送给服务端精确匹配当前入口的备案或实施计划。
 * 参数 institution 为测评机构，监管入口传 undefined。names 为文件名列表，
 * query 为单份报告的可选检索词，signal 用于取消请求。
 * 返回值 服务端按输入顺序给出的匹配结果。
 */
export async function matchReportImports(institution: string | undefined, names: string[], query?: string, signal?: AbortSignal) {
  const base = institution === undefined ? '/reports' : '/institution/reports'
  const response = await api<{ items: ReportImportMatch[] }>(base + '/import-matches' + params({ institution }), {
    method: 'POST', body: { fileNames: names, query }, signal,
  })
  return response.items
}

/**
 * 用途 上传一份已匹配的原件，监管端保存草稿，机构端提交初审。
 * 参数 institution 为测评机构，监管入口传 undefined。file 为原件，
 * targetId 为关联备案或计划，id 为稳定的重试标识，assessmentPersonId 为机构单份新报的可选人员。
 * 返回值 草稿或初审提交回执，重试时复用已保存的报告。
 */
export function uploadMatchedReport(institution: string | undefined, file: File, targetId: string, id: string,
  assessmentPersonId?: string,
) {
  const regulator = institution === undefined
  const path = regulator ? '/reports/import-drafts' : '/institution/reports/import-submissions'
  const body = new FormData()
  body.append('file', file)
  body.append(regulator ? 'filingId' : 'implementationId', targetId)
  body.append('requestId', id)
  if (!regulator && assessmentPersonId) body.append('assessmentPersonId', assessmentPersonId)
  return api<CaseMutation>(path + params({ institution }), { method: 'POST', body })
}
