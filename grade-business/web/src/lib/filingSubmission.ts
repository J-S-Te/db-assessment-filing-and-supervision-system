import { api, params } from './api.ts'
import { levels, materials, type CaseMutation } from './domain.ts'

export const filingSubmissionMaterials = {
  filingForm: materials.filings.filing_form,
  classificationReport: materials.filings.classification_report,
} as const

export type FilingSubmissionMaterial = keyof typeof filingSubmissionMaterials

export type FilingSubmissionFiles = Partial<Record<FilingSubmissionMaterial, File>>

interface FilingSubmissionFields {
  systemName: string
  level: string
  organizationName?: string
}

type ReadyFilingSubmission = FilingSubmissionFields & Required<FilingSubmissionFiles>

const maxFileSize = 20 * 1024 * 1024

/**
 * 用途 校验所选材料的可上传条件，使准备状态和提交检查使用同一判断。
 * 参数 kind 为材料类别，file 为本地待上传的原件。
 * 返回值 具体的材料错误，类型和大小符合要求时为空。
 */
function filingSubmissionFileError(kind: FilingSubmissionMaterial, file: File): string | undefined {
  const label = filingSubmissionMaterials[kind]
  if (!file.size || !/\.(pdf|docx?)$/i.test(file.name)) return `${label}须为非空的 PDF、DOC 或 DOCX 文件。`
  if (file.size > maxFileSize) return `${label}不能超过 20 MiB。`
}

/**
 * 用途 替换同一类别待上传的有效原件，保留取消或选错文件之前的材料。
 * 参数 files 为当前材料，kind 为选中的类别，file 为新选择的本地原件。
 * 返回值 更新后的材料和需要展示的文件错误。
 */
export function selectFilingSubmissionFile(files: FilingSubmissionFiles, kind: FilingSubmissionMaterial, file?: File) {
  if (!file) return { files }
  const error = filingSubmissionFileError(kind, file)
  if (error) return { files, error }
  return { files: { ...files, [kind]: file } }
}

/**
 * 用途 核对两份必要原件及基本信息，准备一次完整的送审输入。
 * 参数 fields 为系统名称、拟定级和机构端使用的所属单位，files 为两类待上传材料。
 * 返回值 已去除名称首尾空白的提交快照，缺项或无效时为空。
 */
export function prepareFilingSubmission(fields: FilingSubmissionFields, files: FilingSubmissionFiles):
  ReadyFilingSubmission | undefined {
  const systemName = fields.systemName.trim()
  const organizationName = fields.organizationName?.trim()
  if (!systemName || systemName.length > 200 || !Object.hasOwn(levels, fields.level) ||
    (fields.organizationName !== undefined && (!organizationName || organizationName.length > 200))) return
  const { filingForm, classificationReport } = files
  if (!filingForm || !classificationReport || filingSubmissionFileError('filingForm', filingForm) ||
    filingSubmissionFileError('classificationReport', classificationReport)) return
  return { systemName, level: fields.level, organizationName, filingForm, classificationReport }
}

/**
 * 用途 把已核对的两类原件和基本信息放进同一次提交请求。
 * 参数 submission 为完整输入，requestId 为对应这次输入的重试标识。
 * 返回值 两端共用的 multipart 载荷，机构端额外包含所属单位。
 */
export function filingSubmissionBody(submission: ReadyFilingSubmission, requestId: string) {
  const body = new FormData()
  body.append('requestId', requestId)
  body.append('systemName', submission.systemName)
  body.append('level', submission.level)
  if (submission.organizationName !== undefined) body.append('organizationName', submission.organizationName)
  body.append('filingForm', submission.filingForm)
  body.append('classificationReport', submission.classificationReport)
  return body
}

/**
 * 用途 为需要额外材料的运营者保留基本备案信息，随后可在草稿详情补传。
 * 参数 organization 为当前运营单位范围，submission 为已校验的系统名称和拟定级。
 * 返回值 草稿回执或接口错误；请求不包含本地选择的材料。
 */
export function saveOperatorFilingDraft(organization: string, submission: Pick<FilingSubmissionFields,
  'systemName' | 'level'>) {
  const { systemName, level } = submission
  return api<CaseMutation>('/operator/filings' + params({ organization }), {
    method: 'POST',
    body: { systemName, level },
  })
}
