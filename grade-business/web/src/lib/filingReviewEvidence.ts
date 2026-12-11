import type { Attachment, FilingAuditCoverage, FilingAuditIssue, FilingReviewItem, FilingRuleCheck, FilingRuleEvidence, FilingTopologyComparison } from './domain'
import { filingDocumentKind } from './materialIssues.ts'

export interface FilingTextDocument {
  fileName: string
  member?: string
  category: string
  sections: Array<{
    title: string
    titleParagraph?: number
    paragraphs: string[]
    paragraphNumbers?: number[]
  }>
  truncated?: boolean
  message?: string
}

export type WordCell = { table: number; row: number; column: number }

export interface WordEvidenceTarget {
  attachment: Attachment
  member?: string
  paragraph?: number
  page?: number
  pdfBBox?: [number, number, number, number]
  pdfNormalizedBBox?: [number, number, number, number]
  wordCell?: WordCell
  rawWordCell?: WordCell
  highlightSnippet?: string
  quote?: string
  pictureName?: string
  reviewRange?: boolean
}

const rulesByMaterial = new Map<string, readonly string[]>([
  ['filing_form', ['object_number', 'system_information', 'unit_information', 'system_and_unit', 'classification_date',
    'seals', 'responsible_person', 'protection_level', 'assets', 'business_description', 'carried_data',
    'responsible_entity', 'filing_certificate']],
  ['classification_report', ['system_information', 'unit_information', 'system_and_unit', 'classification_date',
    'seals', 'responsible_person', 'protection_level', 'assets', 'business_description', 'carried_data',
    'responsible_entity']],
])

/**
 * 用途 将旧批次的表六张数归到承载数据业务大类。
 * 参数 ruleId、checkKey 为原规则与业务检查点。
 * 返回值 页面和 CSV 共用的规则标识。
 */
export function filingReviewRuleId(ruleId?: string, checkKey?: string) {
  return checkKey === 'filing_table_6_count' ? 'carried_data' : ruleId
}

/**
 * 用途 按原件和规则归组审核事项，分离已有明确归属及供整条规则参考的引文。
 * 参数 items、checks 为规则及结论，attachment、member 为当前范围，issues、coverage 为事项及范围内回执。
 * 返回值 每条规则的事项及剩余参考原文。每条跨材料事项保留自身完整引用。
 */
export function reviewRows<T extends FilingReviewItem>(items: readonly T[],
  checks: ReadonlyMap<string, FilingRuleCheck>, attachment?: Attachment, member?: string,
  issues: readonly FilingAuditIssue[] = [], coverage?: FilingAuditCoverage,
) {
  const applicable = attachment && !member ? rulesByMaterial.get(attachment.kind) : undefined
  const byRule = new Map<string, FilingAuditIssue[]>()
  for (const issue of issues) {
    const rule = filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field)
    if (!rule) continue
    const grouped = byRule.get(rule)
    if (grouped) grouped.push(issue)
    else byRule.set(rule, [issue])
  }
  return items.flatMap(item => {
    const candidate = checks.get(item.ruleId)
    const check = !candidate?.ruleId || candidate.ruleId === item.ruleId ? candidate : undefined
    const allCitations = (check?.evidence ?? []).map((evidence, index) => ({ evidence, index }))
    const scopeCitations = allCitations.filter(({ evidence }) => evidenceInReviewScope(evidence, attachment, member))
    const ruleIssues = byRule.get(item.ruleId) ?? []
    const scopedIssues = ruleIssues.filter(issue => issueInReviewScope(issue, attachment, member))
    const references = ruleIssues.flatMap(issue => issue.evidence ?? [])
    const citations = scopeCitations.filter(({ evidence }) => !references.some(ref => sameCitation(ref, evidence)))
    const appliesWithoutCitations = !allCitations.length &&
      (attachment?.kind === filingDocumentKind || applicable?.includes(item.ruleId))
    const hasCoverage = coverage?.subchecks?.some(entry => filingReviewRuleId(entry.ruleId, entry.key) === item.ruleId) ||
      coverage?.gaps?.some(entry => filingReviewRuleId(entry.subcheckRuleId, entry.subcheckKey) === item.ruleId)
    if (attachment && !scopedIssues.length && !scopeCitations.length && !appliesWithoutCitations && !hasCoverage) return []
    return [{ item, check, citations, issues: scopedIssues, scopeCitations }]
  })
}

/**
 * 用途 判断原文是否属于当前附件及可选归档成员，防止同名文件串用。
 * 参数 evidence 为原文引用，attachment、member 为当前附件与成员范围。
 * 返回值 未限制附件或原文在当前范围时为真。
 */
function evidenceInReviewScope(evidence: FilingRuleEvidence, attachment?: Attachment, member?: string) {
  return !attachment || (evidence.attachmentId === attachment.id &&
    (!member || evidence.fileName === `${attachment.fileName} / ${member}`))
}

/**
 * 用途 将覆盖回执限制到当前附件，跨文件子项保留其完整依据。
 * 参数 coverage、attachment 为同批覆盖结果及当前附件。
 * 返回值 页面和 CSV 可共同使用的覆盖范围。
 */
export function scopedFilingReviewCoverage(coverage?: FilingAuditCoverage, attachment?: Attachment) {
  if (!coverage || !attachment) return coverage
  const gaps = coverage.gaps?.filter(gap => gap.attachmentId === attachment.id)
  return { ...coverage, gaps, subchecks: coverage.subchecks?.filter(item =>
    item.evidence?.some(evidence => evidenceInReviewScope(evidence, attachment)) ||
    gaps?.some(gap => gap.subcheckRuleId === item.ruleId && gap.subcheckKey === item.key &&
      gap.subcheckScopeKey === item.scopeKey)),
  conclusions: coverage.conclusions?.filter(item => {
    const citations = issueReviewCitations(item)
    return !citations.length || citations.some(({ evidence }) => evidenceInReviewScope(evidence, attachment))
  }) }
}

/**
 * 用途 选出当前附件关联的完整事项，保留跨材料事项的对照来源。
 * 参数 issue 为该条复核记录，attachment、member 为可选原件范围。
 * 返回值 未限制附件或至少一个确切引用属于当前附件时为真。
 */
export function issueInReviewScope(issue: FilingAuditIssue, attachment?: Attachment, member?: string) {
  return !attachment || issueReviewCitations(issue).some(({ evidence }) => evidenceInReviewScope(evidence, attachment, member))
}

/**
 * 用途 优先展示可以在原件中准确跳转的引用，保留证据与查阅范围的来源区别。
 * 参数 issue 为某项审核问题及可选导航位置。
 * 返回值 可独立点击的原件引用与人工复核范围。
 */
export function issueReviewCitations(issue: Pick<FilingAuditIssue, "evidence" | "reviewLocations">) {
  const proof: { evidence: FilingRuleEvidence; label?: string; reviewRange: boolean }[] =
    (issue.evidence ?? []).map(evidence => ({ evidence, reviewRange: false }))
  return proof.concat((issue.reviewLocations ?? []).map(evidence => ({
    evidence, label: evidence.label, reviewRange: true,
  }))).sort((left, right) => Number(hasPhysicalFilingLocation(right.evidence)) -
    Number(hasPhysicalFilingLocation(left.evidence)))
}

/**
 * 用途 判断引用是否带有 Word 段号、表格坐标或 PDF 页码。
 * 参数 evidence 为证据或可供人工查阅的原件范围。
 * 返回值 原件预览具有实际跳转位置时为真。
 */
export function hasPhysicalFilingLocation(evidence: FilingRuleEvidence) {
  const word = evidence.wordAnchor
  const hasCell = (word?.table ?? 0) > 0 && (word?.row ?? 0) > 0 && (word?.column ?? 0) > 0
  return (word?.paragraph ?? 0) > 0 || hasCell || Boolean(evidence.visualRegionId) ||
    (evidence.pdfAnchor?.page ?? 0) > 0 || (evidence.pdfAnchor?.normalized?.page_num ?? 0) > 0 ||
    /^第\s*[1-9]\d*\s*(?:段(?:$|\s*[·・])|页$)/u.test(evidence.location)
}

type IndexedCitation = { evidence: FilingRuleEvidence; index: number }
type CitationGroup = { comparison?: FilingTopologyComparison; citations: IndexedCitation[] }

/**
 * 用途 把正式逐设备回执按来源分到拓扑原图和 R02 正文两列。
 * 参数 comparisons 为已发布资产回执，attachment 为当前批注附件范围。
 * 返回值 当前范围内的设备及两侧原件出处，缺少的一侧为空。
 */
export function filingTopologyInventory(comparisons: readonly FilingTopologyComparison[], attachment?: Attachment) {
  return comparisons.flatMap((item, index) => {
    if (!item.evidence.some(ref => evidenceInReviewScope(ref, attachment))) return []
    return [{
      ...item, index,
      diagram: item.evidence.filter(ref => ref.kind === 'image' || ref.kind === 'image_location'),
      report: item.evidence.filter(ref => !ref.kind || ref.kind === 'text'),
    }]
  })
}

/**
 * 用途 将同一设备的图像和正文出处放在一起，沿用原有的跳转索引。
 * 参数 citations 为当前材料可见的引用，comparisons 为资产规则的逐项结果。
 * 返回值 逐项图文依据与其他未绑定的审核依据。
 */
export function groupTopologyCitations(citations: IndexedCitation[],
  comparisons: FilingTopologyComparison[] = [],
): CitationGroup[] {
  const groups: CitationGroup[] = []
  const groupedIndexes = new Set<number>()
  for (const comparison of comparisons) {
    const references = comparison.evidence.flatMap(evidence => {
      const citation = citations.find(item => sameCitation(item.evidence, evidence))
      return citation ? [citation] : []
    })
    if (!references.length || references.length !== comparison.evidence.length) continue
    groups.push({ comparison, citations: references })
    for (const reference of references) groupedIndexes.add(reference.index)
  }
  const remaining = citations.filter(item => !groupedIndexes.has(item.index))
  if (remaining.length) groups.push({ citations: remaining })
  return groups
}

/**
 * 用途 核对两条引用是否指向同一个原件区域和同一摘录。
 * 参数 first、second 为需要匹配的原件引用。
 * 返回值 引用可共用跳转索引时为真。
 */
function sameCitation(first: FilingRuleEvidence, second: FilingRuleEvidence) {
  return sameFilingCitationPosition(first, second) && first.quote === second.quote &&
    first.kind === second.kind && first.visualRegionId === second.visualRegionId
}

/**
 * 用途 核对两条引文是否位于同一材料及实际原文位置。
 * 参数 first、second 为两个原件引用，可能来自旧批次且没有精确坐标。
 * 返回值 来源一致且已有的精确格位或页框相容时为真。
 */
export function sameFilingCitationPosition(first: FilingRuleEvidence, second: FilingRuleEvidence) {
  if (first.attachmentId !== second.attachmentId || first.fileName !== second.fileName ||
    (first.scopeId ?? '') !== (second.scopeId ?? '') || first.location !== second.location) return false
  const left = first.wordAnchor
  const right = second.wordAnchor
  if (left?.table && right?.table) {
    return left.table === right.table && left.row === right.row && left.column === right.column
  }
  if (left && right && left.paragraph !== right.paragraph) return false
  const firstPDF = first.pdfAnchor
  const secondPDF = second.pdfAnchor
  if (!firstPDF || !secondPDF) return true
  if (firstPDF.page !== secondPDF.page) return false
  if (firstPDF.normalized && secondPDF.normalized) {
    const bounds = secondPDF.normalized
    return firstPDF.normalized.page_num === bounds.page_num &&
      firstPDF.normalized.bbox.every((value, index) => value === bounds.bbox[index])
  }
  return firstPDF.bbox.every((value, index) => value === secondPDF.bbox[index])
}

/**
 * 用途 数据刷新后按真实出处恢复已选引文，允许引文排序改变。
 * 参数 anchors 为该事项的现有引文，selected 为此前选中的引文。
 * 返回值 当前引文索引，原出处已移除时为 -1。
 */
export function findFilingCitationIndex(anchors: readonly FilingRuleEvidence[], selected: FilingRuleEvidence) {
  return anchors.findIndex(evidence => sameCitation(evidence, selected))
}

/**
 * 用途 判断统一结论是否有可以交给预览器定位的原文依据。
 * 参数 target 为权限及附件校验后的原文位置。
 * 返回值 具备段、格、页、图片或原文摘录时为真。
 */
export function hasFilingEvidenceAnchor(target?: WordEvidenceTarget) {
  return Boolean(target && (target.paragraph || target.page || target.wordCell || target.rawWordCell ||
    target.pictureName || target.quote))
}

/**
 * 用途 判断所选材料是否支持现有 Word 文字预览。
 * 参数 attachment 为备案附件，member 为可选的备案包成员路径。
 * 返回值 可尝试解析时为真。
 */
export function canPreviewWord(attachment: Attachment, member?: string) {
  return member ? /\.docx?$/i.test(member) : /\.docx?$/i.test(attachment.fileName) ||
    attachment.kind === 'filing_package' && /\.zip$/i.test(attachment.fileName)
}

/**
 * 用途 将已有审核依据映射到准确的附件、归档成员及原文段号或 PDF 页码。
 * 参数 evidence、attachments 为审核依据与有权读取的附件，reviewRange 表示人工查阅线索。
 * 返回值 真实出处，缺少对应附件时为空。
 */
export function wordEvidenceTarget(evidence: FilingRuleEvidence, attachments: Attachment[],
  reviewRange = false,
): WordEvidenceTarget | undefined {
  const attachment = attachments.find(item => item.id === evidence.attachmentId)
  if (!attachment) return
  const prefix = attachment.fileName + ' / '
  const member = attachment.kind === 'filing_package' && evidence.fileName.startsWith(prefix)
    ? evidence.fileName.slice(prefix.length) || undefined : undefined
  const imagePosition = /^第\s*([1-9]\d*)\s*段\s*[·・]\s*(?:内嵌图像\s*|旧版内嵌图像(?:$|\s*[·・]\s*))/u
  const explicitImageRegion = !evidence.kind && Boolean(evidence.visualRegionId) &&
    imagePosition.test(evidence.location) && /\s*[·・]\s*[a-z_]+\s+图像区域 \(\d+,\d+ [1-9]\d*×[1-9]\d*\)$/u.test(evidence.location)
  const legacyEmbeddedImage = !evidence.kind &&
    /^第\s*[1-9]\d*\s*段\s*[·・]\s*内嵌图像\s+[^\s·・]+$/u.test(evidence.location)
  const image = evidence.kind === 'image' || evidence.kind === 'image_location' ||
    explicitImageRegion || legacyEmbeddedImage
  const embeddedProof = evidence.kind === 'embedded_certificate_image_cloud' ||
    evidence.kind === 'embedded_certificate_image_bigdata'
  const position = image ? imagePosition : /^第\s*([1-9]\d*)\s*段$/u
  const anchored = evidence.wordAnchor?.paragraph
  const found = anchored !== undefined && Number.isSafeInteger(anchored) && anchored > 0
    ? anchored : Number(position.exec(evidence.location)?.[1])
  const word = (attachment.kind !== 'filing_package' || member) && canPreviewWord(attachment, member)
  const paragraph = found > 0 && word && (!evidence.kind || evidence.kind === 'text' || image || embeddedProof) ? found : undefined
  const pictureName = image && word
    ? /^第\s*[1-9]\d*\s*段\s*[·・]\s*内嵌图像\s*(.+)$/u.exec(evidence.location)?.[1]
      ?.replace(/\s*[·・]\s*[a-z_]+\s+图像区域 \(\d+,\d+ \d+×\d+\)$/u, '') : undefined
  const pdf = /\.pdf$/i.test(member ?? attachment.fileName)
  const anchor = pdf ? evidence.pdfAnchor : undefined
  const box = anchor?.bbox
  const hasBox = !!anchor && Number.isSafeInteger(anchor.page) && anchor.page > 0 &&
    Array.isArray(box) && box.length === 4 && box.every(Number.isFinite) && box[2] > box[0] && box[3] > box[1]
  const normalized = anchor?.normalized
  const ratios = normalized?.bbox
  const hasNormalized = !!normalized && Number.isSafeInteger(normalized.page_num) && normalized.page_num > 0 &&
    (!anchor?.page || normalized.page_num === anchor.page) && ratios?.length === 4 &&
    ratios.every(value => Number.isFinite(value) && value >= 0 && value <= 1) &&
    ratios[2] > ratios[0] && ratios[3] > ratios[1]
  const knownPage = anchor?.page && Number.isSafeInteger(anchor.page) && anchor.page > 0 ? anchor.page : undefined
  const page = hasNormalized ? normalized.page_num : knownPage ?? (
    pdf ? Number(/^第\s*([1-9]\d*)\s*页$/u.exec(evidence.location)?.[1]) : NaN)
  const { table = 0, row = 0, column = 0, tableIndex = 0, rawRow = 0, rawCol = 0 } = evidence.wordAnchor ?? {}
  const wordText = word && !image && !embeddedProof
  const wordCell = wordText && [table, row, column].every(value => Number.isSafeInteger(value) && value > 0)
    ? { table, row, column } : undefined
  const rawWordCell = wordText && [tableIndex, rawRow, rawCol].every(value => Number.isSafeInteger(value) && value > 0)
    ? { table: tableIndex, row: rawRow, column: rawCol } : undefined
  const highlightSnippet = wordText && evidence.highlightSnippet?.trim()
  return {
    attachment, member, paragraph, quote: (word || pdf) && !image && !embeddedProof && evidence.quote?.trim() ? evidence.quote : undefined,
    ...(Number.isSafeInteger(page) && page > 0 ? { page } : {}),
    ...(hasBox ? { pdfBBox: box } : {}),
    ...(hasNormalized ? { pdfNormalizedBBox: ratios } : {}),
    ...(wordCell ? { wordCell } : {}),
    ...(rawWordCell ? { rawWordCell } : {}),
    ...(highlightSnippet ? { highlightSnippet } : {}),
    ...(pictureName ? { pictureName } : {}),
    ...(reviewRange ? { reviewRange: true } : {}),
  }
}

type FilingPdfText = { str: string; transform: number[]; width: number; height: number }
type FilingPdfQuote = { page: number; bbox: [number, number, number, number] }

/**
 * 用途 用 PDF.js 文本层找到唯一的连续引文及其物理页和原始坐标。
 * 参数 total、quote、readPage 为页数、实际引文和按页读取文本的函数，knownPage 为已有实证页码。
 * 返回值 唯一可定位的引文。多个候选或已经取消的检索返回空。
 */
export async function findFilingPdfQuote(total: number, quote: string,
  readPage: (page: number) => Promise<readonly FilingPdfText[]>, knownPage?: number,
  current: () => boolean = () => true,
): Promise<FilingPdfQuote | undefined> {
  const wanted = normalizeWordCitation(quote)
  if (!wanted) return
  const pages = knownPage && knownPage > 0 && knownPage <= total
    ? [knownPage] : Array.from({ length: total }, (_, index) => index + 1)
  let found: FilingPdfQuote | undefined
  for (const page of pages) {
    if (!current()) return
    const items = await readPage(page)
    if (!current()) return
    let text = ''
    const ranges = items.map(item => {
      const start = text.length
      text += normalizeWordCitation(item.str)
      return { item, start, end: text.length }
    })
    const offset = text.indexOf(wanted)
    if (offset < 0) continue
    if (found || text.indexOf(wanted, offset + 1) !== -1) return
    const boxes = ranges.filter(range => range.start < offset + wanted.length && offset < range.end)
      .map(range => filingPdfTextBox(range.item))
    found = { page, bbox: [
      Math.min(...boxes.map(box => box[0])), Math.min(...boxes.map(box => box[1])),
      Math.max(...boxes.map(box => box[2])), Math.max(...boxes.map(box => box[3])),
    ] }
  }
  return found
}

/**
 * 用途 将 PDF.js 文字片段的基线与尺寸还原为当前页原始坐标矩形。
 * 参数 item 为 PDF.js 文字项。
 * 返回值 包含该片段的左下与右上坐标。
 */
function filingPdfTextBox(item: FilingPdfText): FilingPdfQuote['bbox'] {
  const [a = 0, b = 0, c = 0, d = 0, x = 0, y = 0] = item.transform
  const across = Math.atan2(b, a)
  const up = c || d ? Math.atan2(d, c) : across + Math.PI / 2
  const dx = item.width * Math.cos(across)
  const dy = item.width * Math.sin(across)
  const hx = item.height * Math.cos(up)
  const hy = item.height * Math.sin(up)
  return [Math.min(x, x + dx, x + hx, x + dx + hx), Math.min(y, y + dy, y + hy, y + dy + hy),
    Math.max(x, x + dx, x + hx, x + dx + hx), Math.max(y, y + dy, y + hy, y + dy + hy)]
}

/**
 * 用途 切换引文所属附件并等待挂载，同时阻止旧点击覆盖新目标。
 * 参数 target、active、switchTo、mounted、current 为目标、当前附件、切换、挂载等待和点击有效性。
 * 返回值 可以交给对应预览器的目标。旧点击或未切换成功时为空。
 */
export async function activateFilingEvidence(target: WordEvidenceTarget, active: () => string | undefined,
  switchTo: (id: string) => void, mounted: () => Promise<unknown>, current: () => boolean,
) {
  if (target.attachment.id !== active()) switchTo(target.attachment.id)
  await mounted()
  return current() && target.attachment.id === active() ? target : undefined
}

/**
 * 用途 在同份 Word 原件内定位图片，允许 OCR 虚拟段号回查至实际正文媒体。
 * 参数 pictures、paragraph、name 为已验证的媒体关系、声明段号及原件媒体名。
 * 返回值 唯一对应的图片索引。同名图片无法消歧时为空。
 */
export function wordCitationPictureIndex(pictures: readonly { name: string; paragraph: number }[],
  paragraph?: number, name?: string,
) {
  if (!name) return
  const candidates = pictures.flatMap((picture, index) => picture.name === name ? [index] : [])
  const exact = candidates.filter(index => pictures[index]?.paragraph === paragraph)
  if (exact.length === 1) return exact[0]
  if (candidates.length === 1) return candidates[0]
}

/**
 * 用途 为证据和原文生成一致的段落标识，区分归档中同名文件。
 * 参数 member 是可选归档成员的完整路径，paragraph 是原件段号。
 * 返回值 可匹配的段落标识，缺少段号时为空。
 */
export function wordParagraphKey(member?: string, paragraph?: number) {
  return paragraph === undefined ? undefined : JSON.stringify([member ?? '', paragraph])
}

/**
 * 用途 判断指定原始段号是否存在于本次实际返回的文字预览。
 * 参数 document 为已加载的 Word，number 为原件的解析段号。
 * 返回值 标题或段落文字，缺失或超出预览范围时为空。
 */
export function wordPreviewParagraph(document: FilingTextDocument, number: number) {
  for (const section of document.sections) {
    if (section.titleParagraph === number) return section.title
    const index = section.paragraphNumbers?.indexOf(number) ?? -1
    if (index >= 0) return section.paragraphs[index]
  }
}

/**
 * 用途 为文字预览核实批注段落，转换旧 DOC 后以唯一原文引文修正历史段号。
 * 参数 document、number、quote 为文字预览、段号及引文，recover 表示校验并恢复新定位的偏移。
 * 返回值 可靠的当前段号，无法证明匹配时为空。
 */
export function wordTextCitationParagraph(document: FilingTextDocument, number: number, quote?: string, recover = false) {
  if (recover && quote?.trim()) {
    const entries = document.sections.flatMap(section => [
      { number: section.titleParagraph, text: section.title },
      ...section.paragraphs.map((text, index) => ({ number: section.paragraphNumbers?.[index], text })),
    ]).filter(entry => entry.number !== undefined)
    const exact = entries.flatMap((entry, index) => entry.number === number ? [index] : [])
    const position = recoverWordQuoteIndex(entries.map(entry => entry.text), quote, exact)
    return position === undefined ? undefined : entries[position]?.number
  }
  if (!/\.doc$/i.test(document.fileName)) return wordPreviewParagraph(document, number) === undefined ? undefined : number
  const wanted = normalizeWordLayoutText(quote ?? '').replace(/…$/u, '')
  if (!wanted) return
  const matches = new Set<number>()
  for (const section of document.sections) {
    if (section.titleParagraph !== undefined && normalizeWordLayoutText(section.title).includes(wanted)) {
      matches.add(section.titleParagraph)
    }
    section.paragraphs.forEach((paragraph, index) => {
      const position = section.paragraphNumbers?.[index]
      if (position !== undefined && normalizeWordLayoutText(paragraph).includes(wanted)) matches.add(position)
    })
  }
  return matches.size === 1 ? matches.values().next().value : undefined
}

/**
 * 用途 将解析段号对应到 DOCX 正文章节或表格单元的渲染段落。
 * 参数 document 为带原始段号的文字，number 为批注段号，rendered 为版式中的段落文字。
 * 参数 options 提供实际渲染页、原文依据摘录和当前原件版本的书签位置。
 * 返回值 可可靠定位的版式段落索引，内容缺失或有歧义时为空。
 */
export function wordLayoutParagraphIndex(document: FilingTextDocument, number: number, rendered: readonly string[],
  options: {
    pages?: readonly (number | undefined)[]; quote?: string; anchorIndexes?: readonly number[]
    convertedLegacy?: boolean; recoverOffset?: boolean
  } = {},
): number | undefined {
  const anchors = options.anchorIndexes?.filter(index => index >= 0 && index < rendered.length) ?? []
  if (options.recoverOffset && options.quote?.trim()) {
    const recovered = recoverWordQuoteIndex(rendered, options.quote, anchors)
    if (recovered !== undefined) return recovered
    const original = wordPreviewParagraph(document, number)
    if (!original || !containsWordQuote(original, options.quote)) return
    // 保留已核实的跨页原段拼接，普通错段不能仅凭书签跳转。
    const exact = wordLayoutParagraphIndex(document, number, rendered, { ...options, recoverOffset: false })
    if (exact !== undefined && containsWordQuote(rendered[exact] ?? '', options.quote)) return exact
    return
  }
  const wanted = normalizeWordLayoutText(options.quote ?? '').replace(/…$/u, '')
  const anchoredQuotes = wanted ? anchors.filter(index => normalizeWordLayoutText(rendered[index]!).includes(wanted)) : []
  if (options.convertedLegacy) {
    // 已发布的旧段号可能来自转换前，先用原文确认实际的版式段落。
    if (!wanted) return
    const matches = rendered.flatMap((text, index) =>
      normalizeWordLayoutText(text).includes(wanted) ? [index] : [])
    return matches.length === 1 ? matches[0] : undefined
  }
  if (anchoredQuotes.length === 1) return anchoredQuotes[0]
  if (anchors.length > 1) return
  const anchor = anchors[0]
  const source = document.sections.flatMap(section => [
    ...(section.titleParagraph === undefined ? [] : [{ text: section.title, number: section.titleParagraph }]),
    ...section.paragraphs.map((text, index) => ({ text, number: section.paragraphNumbers?.[index] })),
  ]).map(entry => ({ ...entry, text: normalizeWordLayoutText(entry.text) })).filter(entry => entry.text)
  const position = source.findIndex(entry => entry.number === number)
  const target = source[position]
  if (!target || document.truncated && position === source.length - 1) return anchor

  const rawQuote = normalizeWordLayoutText(options.quote ?? '')
  const quote = target.text.includes(rawQuote) ? rawQuote : rawQuote.replace(/…$/u, '')
  const renderedText = rendered.map((text, index) => ({
    index, page: options.pages?.[index], text: normalizeWordLayoutText(text),
  })).filter(entry => entry.text)
  const layout = options.pages ? joinedWordLayoutParagraphs(source, renderedText, target.text, quote) : renderedText
  if (anchor !== undefined) {
    // 末尾书签到最后一页。摘录落在前一页时，用完整拼接结果定位该片段。
    const split = layout.find(entry => entry.text === target.text && entry.index !== anchor)
    return quote && split && !renderedText.some(entry => entry.index === split.index && entry.text === target.text)
      ? split.index : anchor
  }
  const matches = layout.filter(entry => entry.text === target.text)
  if (matches.length === 1 && source.filter(entry => entry.text === target.text).length === 1) {
    return matches[0]?.index
  }
  if (!document.truncated && layout.length === source.length &&
    source.every((entry, index) => entry.text === layout[index]?.text)) return layout[position]?.index

  const context = wordLayoutContext(source, layout, position, Boolean(document.truncated))
  if (!context) return
  if (!matches.length) return quotedWordLayoutParagraphIndex(source, layout, position, quote, context)

  const { start, end, sourceOffsets, layoutOffsets } = context
  // 仅允许一侧独有的文字差异，例如被分页拆开的段落。
  const sharedSource = source.slice(start.source, end.source).filter(entry => layoutOffsets.has(entry.text))
  const sharedLayout = layout.slice(start.layout, end.layout).filter(entry => sourceOffsets.has(entry.text))
  if (sharedSource.length === sharedLayout.length &&
    sharedSource.every((entry, index) => entry.text === sharedLayout[index]?.text)) {
    return sharedLayout[sharedSource.indexOf(target)]?.index
  }
}

/**
 * 用途 先查可靠段号，再在同一已挂载文档中查唯一的引文。
 * 参数 rendered、quote、exact 为同册正文、审核引文和实际可用坐标。
 * 返回值 可唯一确认的原文段落索引。
 */
function recoverWordQuoteIndex(rendered: readonly string[], quote: string, exact: readonly number[]) {
  const matches = rendered.flatMap((part, index) => containsWordQuote(part, quote) ? [index] : [])
  const located = matches.filter(index => exact.includes(index))
  if (located.length === 1) return located[0]
  if (matches.length === 1) return matches[0]
}

/**
 * 用途 用于定位的归一化比对，忽略排版差异并按同一规则遮盖联系方式。
 * 参数 text、quote 为原文字面与页面已获准显示的引文。
 * 返回值 可定位的非空字符序列在正文中出现时为真。
 */
export function containsWordQuote(text: string, quote: string) {
  const marks = /[√✓✔□☑☐]/gu
  const wanted = normalizeWordCitation(quote.replace(marks, ''))
  return wanted.length > 0 && normalizeWordCitation(text.replace(marks, '')).includes(wanted)
}

/**
 * 用途 统一复制、排版与脱敏带来的引文差异。
 * 参数 value 为原件文字或引文。
 * 返回值 仅用于浏览器定位匹配的文字，不改展示内容。
 */
function normalizeWordCitation(value: string) {
  return value.normalize('NFKC')
    .replace(/\b(1[3-9]\d)\d{4}(\d{4})\b/gu, '$1****$2')
    .replace(/\b(0\d{2,3})[- ]?\d{7,8}\b/gu, '$1-****')
    .replace(/[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}/gu, '[邮箱]')
    .replace(/((?:公民身份号码|身份证(?:件)?(?:号码|编号|号)?)[\s:为]*)(?:\d{17}[\dXx]|\d{15})(?![\dXx])/gu,
      '$1【身份证号已脱敏】')
    .replace(/[\p{P}\p{Cf}\s]+/gu, '')
}

type WordLayoutText = { text: string }
type WordLayoutEntry = WordLayoutText & { index: number; page?: number }

/**
 * 用途 忽略 Office 渲染引入的空白差异，保留原文其余字符。
 * 参数 value 为提取的文字、渲染段落或证据摘录。
 * 返回值 用于比较的文字。
 */
function normalizeWordLayoutText(value: string) {
  return value.normalize('NFC').replace(/[\s\u200b]+/gu, '')
}

/**
 * 用途 把同一原段的连续跨页片段恢复为一个可比对条目。
 * 参数 source 和 layout 为原段与版式文字，target 为目标段全文，quote 为已提供的摘录。
 * 返回值 合并后仍保留版式位置的段落序列，位置优先指向实际摘录所在页。
 */
function joinedWordLayoutParagraphs(source: readonly WordLayoutText[], layout: readonly WordLayoutEntry[],
  target: string, quote: string,
) {
  const standalone = new Set(source.map(entry => entry.text))
  const quoteStart = uniqueWordLayoutQuoteOffset(target, quote) ?? 0
  const result: WordLayoutEntry[] = []
  for (let index = 0; index < layout.length; index++) {
    const entry = layout[index]!
    const end = splitWordLayoutParagraphEnd(layout, index, target, standalone)
    if (end === undefined) {
      result.push(entry)
      continue
    }
    let length = 0
    const fragment = layout.slice(index, end + 1).find(part => {
      length += part.text.length
      return length > quoteStart
    })
    result.push({ ...entry, index: fragment?.index ?? entry.index, text: target })
    index = end
  }
  return result
}

/**
 * 用途 判断版式当前位置之后的相邻页片段能否完整还原目标原段。
 * 参数 layout 为版式段落，start 为起始位置，target 为目标原段，standalone 为单独原段文字集合。
 * 返回值 完整匹配时的片段结束位置，否则为空。
 */
function splitWordLayoutParagraphEnd(layout: readonly WordLayoutEntry[], start: number, target: string,
  standalone: ReadonlySet<string>,
) {
  const entry = layout[start]
  if (entry?.page === undefined || standalone.has(entry.text) || !target.startsWith(entry.text)) return
  let text = entry.text
  let page = entry.page
  for (let end = start + 1; end < layout.length; end++) {
    const next = layout[end]!
    if (next.page !== page + 1 || standalone.has(next.text)) return
    text += next.text
    if (text === target) return end
    if (!target.startsWith(text)) return
    page = next.page
  }
}

/**
 * 用途 在版式文字存在差异时，用同一出处的连续摘录辅助定位。
 * 参数 source 和 layout 为两侧原文，position 为出处位置，quote 为摘录，context 为已验证的相邻段约束。
 * 返回值 摘录在两侧唯一且处于相邻原文之间时的版式索引，否则为空。
 */
function quotedWordLayoutParagraphIndex(source: readonly WordLayoutText[], layout: readonly WordLayoutEntry[],
  position: number, quote: string, context: NonNullable<ReturnType<typeof wordLayoutContext>>,
) {
  if (context.start.source === 0 || context.end.source === source.length ||
    (quote.match(/[\p{L}\p{N}]/gu)?.length ?? 0) < 8) return
  const target = source[position]
  if (!target || uniqueWordLayoutQuoteOffset(target.text, quote) === undefined ||
    source.some((entry, index) => index !== position && entry.text.includes(quote))) return

  const index = layout.findIndex(entry => entry.text.includes(quote))
  const candidate = layout[index]
  if (index < context.start.layout || index >= context.end.layout || !candidate ||
    uniqueWordLayoutQuoteOffset(candidate.text, quote) === undefined ||
    layout.some((entry, offset) => offset !== index && entry.text.includes(quote))) return
  return candidate.index
}

/**
 * 用途 取得摘录在段内的唯一连续位置。
 * 参数 text 为段落文字，quote 为归一化后的连续摘录。
 * 返回值 出现一次时的文字偏移，否则为空。
 */
function uniqueWordLayoutQuoteOffset(text: string, quote: string) {
  if (!quote) return
  const index = text.indexOf(quote)
  if (index >= 0 && text.indexOf(quote, index + 1) < 0) return index
}

/**
 * 用途 用原文和版式共有的唯一段落限定重复表格文字的查找范围。
 * 参数 source 和 layout 为两边的有序文字，position 为出处位置，truncated 标识文字预览已截断。
 * 返回值 目标两侧的段落范围以及文字索引，顺序冲突时为空。
 */
function wordLayoutContext(source: readonly WordLayoutText[],
  layout: readonly WordLayoutEntry[], position: number, truncated: boolean,
) {
  const sourceOffsets = wordLayoutTextOffsets(source)
  const layoutOffsets = wordLayoutTextOffsets(layout)
  let start = { source: 0, layout: 0 }
  let end = { source: source.length, layout: layout.length }
  let previousLayoutOffset = -1
  for (const [text, sourceOffset] of sourceOffsets) {
    const layoutOffset = layoutOffsets.get(text) ?? -1
    if (sourceOffset < 0 || layoutOffset < 0) continue
    if (layoutOffset <= previousLayoutOffset) return
    previousLayoutOffset = layoutOffset
    if (sourceOffset < position) start = { source: sourceOffset + 1, layout: layoutOffset + 1 }
    if (sourceOffset > position && end.source === source.length) {
      end = { source: sourceOffset, layout: layoutOffset }
    }
  }
  const reachesEnd = end.source === source.length
  if (reachesEnd && (truncated || start.source === 0)) return
  return { start, end, sourceOffsets, layoutOffsets }
}

/**
 * 用途 记录可作顺序锚点的唯一文字，同时保留重复文字的存在标记。
 * 参数 entries 为原文或版式的有序非空文字。
 * 返回值 文字到段落偏移的映射，重复文字的偏移标为 -1。
 */
function wordLayoutTextOffsets(entries: readonly WordLayoutText[]) {
  const offsets = new Map<string, number>()
  entries.forEach(({ text }, index) => offsets.set(text, offsets.has(text) ? -1 : index))
  return offsets
}
