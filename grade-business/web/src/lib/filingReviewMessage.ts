const closingMarks: Readonly<Record<string, string>> = {
  '（': '）', '(': ')', '【': '】', '[': ']', '《': '》', '“': '”', '‘': '’',
}
const sentenceEnd = /[。！？；;!?\n]/
const advicePrefix = /^(?:(?:怎么处理|处理建议|修改建议|审核建议|建议修改|建议补正|建议)\s*[：:]\s*|建议(?=补|核|更|改|确|重|按|在|提|联|将))/
const findingPrefix = /^(?:审核结论|核对结果|审核要点|已确认问题|另有问题|问题|待核实|需人工复核)\s*[：:]\s*/
const uncertainPrefix = /^(?:待核实|待确认|需人工复核)\s*[：:]/
const nextAction = /^(?:先|再|请)?(?:补填|补勾|补充|补选|补传|核对|核实|更正|修改|确认|上传|联系|重新|提供|按实际)|^[^，,。；;]{1,12}按实际(?:补填|补选|核对|确认)/
const listPrefix = /^(?:(?:[•·-]\s+|\d+[、．）)]\s*|\d+\.\s+))+/
const contrastPrefix = /^(?:但(?:是)?|然而|不过)[，,\s]*/
const explicitProblem = /不一致|不对应|不符合|不符|不通过|矛盾|冲突|相互排斥|互斥|缺失|缺少|漏填|空白|未填|未找到|未说明|未写|未见|未显示|未明确|无法|不明|待核|请核|待确认|需确认|应为|有误|多选|误选/
const checkedPrefix = /^【已核对】/
const overview = /^(?:经核对|总体|综合来看)[，,：:\s].*(?:待核实|如下|有以下问题)[：:]*$/
const issueLabel = /^(?:【(?:明确缺陷|前后不一致|待核实|待比对)】\s*|(?:待核实|需人工核实)[：:]\s*)+/
const issueTrailingReview = /[，,。\s]+(?:待核实|待确认|需人工核实)[。\s]*$/

type ReviewStatus = 'pass' | 'fail' | 'manual' | 'not_applicable'

/**
 * 用途 把新旧审核说明整理为逐条展示的问题及处理建议。
 * 参数 message、status 为原始说明和此审核项的结论。
 * 返回值 页面展示的完整要点、处理建议及原说明是否需要保留入口。
 */
export function filingReviewMessage(message: string, status: ReviewStatus) {
  const findings: string[] = []
  const advice: string[] = []
  const seen = new Set<string>()
  const sourceParts = reviewSentences(message)
  let previousWasAdvice = false
  for (const part of sourceParts) {
    let sentence = part.replace(listPrefix, '')
    const explicitAdvice = advicePrefix.test(sentence)
    const explicitFinding = findingPrefix.test(sentence) || uncertainPrefix.test(sentence)
    const isAdvice: boolean = explicitAdvice || (!explicitFinding && previousWasAdvice && nextAction.test(sentence))
    if (explicitAdvice) sentence = sentence.replace(advicePrefix, '')
    else if (explicitFinding && !uncertainPrefix.test(sentence)) sentence = sentence.replace(findingPrefix, '')
    sentence = sentence.replace(listPrefix, '').replace(contrastPrefix, '').trim()
    const destination = isAdvice ? advice : findings
    const key = (isAdvice ? 'advice:' : '') + reviewPointKey(sentence)
    if (sentence && !seen.has(key)) {
      destination.push(sentence)
      seen.add(key)
    }
    previousWasAdvice = isAdvice
  }
  const numbered = status === 'fail' || status === 'manual'
  const problems = findings.filter(point => !checkedPrefix.test(point) && !overview.test(point) &&
    (explicitProblem.test(point) || issueLabel.test(point)))
  const points = numbered && problems.length ? problems : findings
  return { points, advice, numbered, expandable: points.length < findings.length ||
    points.length + advice.length < sourceParts.length }
}

/**
 * 用途 归一相同问题的核实前缀和标点，保留实际位置和问题。
 * 参数 sentence 为页面提取的单条说明。
 * 返回值 判断两条说明是否重复的比对键。
 */
function reviewPointKey(sentence: string): string {
  return sentence.replace(issueLabel, '').replace(issueTrailingReview, '')
    .replaceAll('数据管理责任单位或部门', '数据管理责任单位部门')
    .normalize('NFKC').replace(/[\p{P}\s]/gu, '').toLowerCase()
}

/**
 * 用途 取独立说明，保留括号、引号或书名号内的原文关系。
 * 参数 message 为显示前的原始审核说明。
 * 返回值 按原文顺序排列的分句。
 */
function reviewSentences(message: string): string[] {
  const parts: string[] = []
  const expected: string[] = []
  let current = ''
  for (const character of message.replaceAll('\r\n', '\n').replaceAll('\r', '\n')) {
    if (character === expected.at(-1)) {
      expected.pop()
    } else if (closingMarks[character]) {
      expected.push(closingMarks[character])
    }
    if (!expected.length && sentenceEnd.test(character)) {
      if (current.trim()) parts.push(current.trim())
      current = ''
    } else {
      current += character
    }
  }
  if (current.trim()) parts.push(current.trim())
  return parts
}
