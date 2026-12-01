import type { FilingReviewItem, FilingRuleCheck } from './domain'

type ReviewExportData = {
  number: string
  systemName: string
  organizationName: string
  materialRevision: number
  items: readonly FilingReviewItem[]
  checks: ReadonlyMap<string, FilingRuleCheck>
  source?: 'deepseek' | 'local_rules'
}

const checkLabels = { pass: '通过', fail: '不通过', manual: '待人工核实', not_applicable: '不适用' }
const reviewLabels = { pending: '未审核', pass: '通过', fail: '不通过' }

/**
 * 用途 生成可在电子表格中打开的当前材料版本记录，使用已保存的人工审核和有权限查看的预审依据。
 * 参数 data 为当前备案、服务端逐项审核记录和当前有效的预审结果。
 * 返回值 含 UTF-8 BOM 的 CSV 文字，不读取编辑草稿。
 */
export function filingReviewCSV(data: ReviewExportData): string {
  const headers = [
    '备案编号', '系统名称', '所属单位', '材料版本', '审核项', '审核方法',
    '预审来源', '预审结论', '预审说明', '原件依据', '人工审核', '已保存备注', '审核人', '保存时间',
  ]
  const rows = data.items.map(item => {
    const check = data.checks.get(item.ruleId)
    const review = item.review
    const evidence = check?.evidence?.map(ref => `${ref.fileName} · ${ref.location}\n${ref.quote}`).join('\n\n')
    return [
      data.number, data.systemName, data.organizationName, String(data.materialRevision), item.title, item.method,
      check && data.source ? (data.source === 'deepseek' ? 'AI 预审' : '规则预审') : '',
      check ? checkLabels[check.status] : '', check?.message ?? '', evidence ?? '',
      review ? reviewLabels[review.status] : '未审核', review?.remark ?? '', review?.reviewer ?? '',
      review?.reviewedAt ?? '',
    ]
  })
  return '\uFEFF' + [headers, ...rows].map(row => row.map(csvText).join(',')).join('\r\n') + '\r\n'
}

/**
 * 用途 将备案编号收敛为适合常见文件系统的 CSV 文件名。
 * 参数 number 为页面已加载的备案编号。
 * 返回值 电子表格下载文件名。
 */
export function filingReviewCSVName(number: string): string {
  const stem = number.replace(/[<>:"/\\|?*\p{Cc}\p{Cf}]/gu, '_').trim().replace(/^\.+|\.+$/gu, '').slice(0, 90)
  return stem ? `${stem}-材料审核记录.csv` : '材料审核记录.csv'
}

/**
 * 用途 转义 CSV 分隔符，并将可能被电子表格当作公式的内容保持为纯文本。
 * 参数 value 为当前单元格的文字。
 * 返回值 已转义并带双引号的 CSV 单元格。
 */
function csvText(value: string): string {
  const prefix = value.match(/^[\s\p{Cc}\p{Cf}]*/u)?.[0] ?? ''
  const firstValue = value.slice(prefix.length)
  const formula = /^[=+\-@＝＋－＠［]/u.test(firstValue) || /[\t\r\n]/u.test(prefix)
  return '"' + (formula ? "'" : '') + value.replaceAll('"', '""') + '"'
}
