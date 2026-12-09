// 审核批注工作台：同源 PDF.js 预览报告原件，并承载机器审核结果的人工复核。
const assetRoot = '/assets/review-pdf-6.5.438/'
const demoPages = {
  3: { title: '报告签署栏', before: '批准人签署日期需对照原件核验。', quote: '' },
  12: {
    title: '等级测评问题汇总表',
    before: '依据本表汇总各测评项的风险与扣分。档案统计显示，',
    quote: '累计扣分 15.8 分，复算得分 84.2 分。',
  },
  88: {
    title: '总体评价与测评结论',
    before: '经综合评定，',
    quote: '被测系统综合得分为 86.5 分。',
  },
}
const demoItems = [
  {
    id: 'score', category: 'finding', primary: 88, pages: [88, 12],
    rule: 'LP-SCORE-003', title: '综合得分与扣分项复算不一致',
    description: '第 88 页的综合得分与第 12 页的扣分汇总相差 2.3 分。',
  },
  {
    id: 'section', category: 'finding', primary: null, pages: [],
    title: '缺少整改建议汇总章节', description: '请核对目录与正文，确认整改建议是否单独成章。',
  },
  {
    id: 'signature', category: 'gap', primary: 3, pages: [3],
    rule: 'LP-SIGN-001', title: '签署日期笔迹模糊',
    description: '请对照第 3 页签署栏，确认签署日期是否填写。',
  },
]
const exampleDecisionLabels = { confirmed: '已确认', dismissed: '已驳回', check: '待核实' }
const exampleButtons = [
  ['confirmed', '确认采纳'], ['dismissed', '误报驳回'], ['check', '待核实'],
]

// escapeHTML 用于所有服务端文字，正文和来源始终按纯文本展示。
const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, ch => (
  { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]
))

/* ---------- 审核结果解析：与 report_ai_review_web_server_plan.md §4.2 契约一致 ---------- */
export const decisionLabels = Object.freeze({
  CONFIRMED: '已确认', DISMISSED: '已驳回', NEEDS_CHECK: '待核实',
})
export const runStatusLabels = Object.freeze({
  QUEUED: '排队中', PARSING: '解析中', REVIEWING: '审核中',
  COMPLETED: '审核完成', COMPLETED_WITH_GAPS: '审核完成（存在解析缺口）', FAILED: '审核失败',
})
const kindLabels = {
  REPORT_QUALITY: '报告质量', NUMERIC: '数值口径', TEXT: '文字校对',
  CROSS_PAGE: '前后矛盾', PARSER_GAP: '解析缺口', SIGNATURE: '签署核验',
}

const isRecord = value => typeof value === 'object' && value !== null && !Array.isArray(value)
const text = value => typeof value === 'string' ? value : ''
const count = value => typeof value === 'number' && Number.isInteger(value) && value >= 0 ? value : 0

/**
 * 用途 把服务端的页级问题计数对象转成按页排序的映射，非法页号会被丢弃。
 * 参数 value 为 page_issue_counts 原始对象。
 * 返回值 以物理页号（1 起）为键的计数映射。
 */
export function readPageIssueCounts(value) {
  const pages = new Map()
  if (!isRecord(value)) return pages
  for (const [key, entry] of Object.entries(value)) {
    const page = Number(key)
    if (!Number.isInteger(page) || page < 1 || !isRecord(entry)) continue
    pages.set(page, {
      p0: count(entry.finding_p0), p1: count(entry.finding_p1),
      p2: count(entry.finding_p2), gap: count(entry.gap),
    })
  }
  return pages
}

/**
 * 用途 解析单条问题的页码与原文摘录，非报告页锚点不会进入跳转数组。
 * 参数 value 为服务端返回的单条问题。
 * 返回值 主跳页、关联页数组与逐页摘录。页码非法时主跳页为空。
 */
function readPages(value) {
  const raw = Array.isArray(value.pages) ? value.pages : []
  const primary = Number.isSafeInteger(value.primary_page) && value.primary_page >= 1
    ? value.primary_page : null
  const pages = [...new Set([...raw, primary].filter(page => Number.isSafeInteger(page) && page >= 1))]
  pages.sort((left, right) => left - right)
  const quotes = []
  if (Array.isArray(value.page_quotes)) {
    for (const entry of value.page_quotes) {
      if (!isRecord(entry)) continue
      const page = Number.isInteger(entry.page_no) ? entry.page_no : 0
      if (page < 1) continue
      // bbox 为预留字段：后端若随摘录返回原文坐标（PDF 用户坐标点 [x1,y1,x2,y2]），高亮直接用坐标而不检索文本层。
      const bbox = Array.isArray(entry.bbox) && entry.bbox.length === 4 && entry.bbox.every(Number.isFinite)
        ? entry.bbox.map(Number) : null
      quotes.push({ pageNo: page, role: entry.role === 'PRIMARY' ? 'PRIMARY' : 'RELATED',
        quote: text(entry.quote).slice(0, 200), bbox })
    }
  }
  return { primaryPage: primary, pages, quotes }
}

/**
 * 用途 从审核结果或 PDF 元数据读取物理页对应的逻辑页标签。
 * 参数 value 为物理页到标签的映射，或从物理第 1 页起的标签数组。
 * 返回值 以物理页号为键的标签表；无法识别的页号和标签被忽略。
 */
function readPageLabels(value) {
  if (!isRecord(value) && !Array.isArray(value)) return new Map()
  const entries = Array.isArray(value) ? value.map((label, i) => [i + 1, label]) : Object.entries(value)
  const labels = new Map()
  for (const [key, value] of entries) {
    const page = Number(key)
    const label = typeof value === 'number' && Number.isFinite(value) ? String(value) : text(value).trim()
    if (Number.isSafeInteger(page) && page > 0 && label) labels.set(page, label.slice(0, 48))
  }
  return labels
}

/**
 * 用途 生成同时标明 PDF 物理页和逻辑页的定位说明。
 * 参数 page 为物理页号，labels 为逻辑页标签，total 为工具栏可选的物理页总数。
 * 返回值 可直接展示的页码文字。
 */
function reviewPageLabel(page, labels, total = 0) {
  const logical = labels?.get(page)
  const physical = total ? `${page} / ${total}` : page
  return `PDF 第 ${physical} 页 · ${logical ? `逻辑第 ${logical} 页` : '逻辑页未标注'}`
}

/**
 * 用途 解析人工判定记录，未判定或状态无法识别时按未处理处理。
 * 参数 value 为 human_decision 字段。
 * 返回值 人工判定记录或未定义。
 */
function readDecision(value) {
  if (!isRecord(value)) return undefined
  const decision = value.decision
  if (!['CONFIRMED', 'DISMISSED', 'NEEDS_CHECK'].includes(decision)) return undefined
  return { decision, comment: text(value.comment), decidedBy: text(value.decided_by),
    decidedAt: text(value.decided_at) }
}

/**
 * 用途 把一条页面级问题拍平为前端可直接渲染的结构。
 * 参数 value 为服务端 items[] 中的一项。
 * 返回值 问题项；缺少标题和标识的条目返回未定义。
 */
export function readItem(value) {
  if (!isRecord(value)) return undefined
  const itemId = text(value.item_id), title = text(value.title)
  if (!itemId || !title) return undefined
  // 数值汇总既可能是字符串也可能是数字，统一按文字展示。
  const scalar = entry => typeof entry === 'number' && Number.isFinite(entry) ? String(entry) : text(entry)
  const numbers = isRecord(value.numeric_summary) ? {
    printed: scalar(value.numeric_summary.printed_total),
    computed: scalar(value.numeric_summary.computed),
    difference: scalar(value.numeric_summary.difference),
  } : undefined
  const priority = value.priority
  return {
    itemId,
    itemType: value.item_type === 'GAP' ? 'GAP' : 'FINDING',
    ruleId: text(value.rule_id),
    kind: text(value.kind),
    priority: ['P0', 'P1', 'P2'].includes(priority) ? priority : 'GAP',
    title,
    observed: text(value.observed),
    expected: text(value.expected),
    reason: text(value.reason),
    suggestedAction: text(value.suggested_action),
    numbers: numbers && (numbers.printed || numbers.computed) ? numbers : undefined,
    ...readPages(value),
    decision: readDecision(value.human_decision),
  }
}

/**
 * 用途 按 PDF 主跳页和标题稳定排序，便于逐页复核。
 * 参数 items 为任意顺序的问题列表。
 * 返回值 新数组，整报级条目排在末尾。
 */
export function sortItems(items) {
  const pageRank = item => item.primaryPage ?? item.pages[0] ?? Number.MAX_SAFE_INTEGER
  return [...items].sort((left, right) =>
    pageRank(left) - pageRank(right) ||
    left.title.localeCompare(right.title, 'zh-Hans-CN'))
}

/**
 * 用途 校验并解析审核批次的完整响应。
 * 参数 value 为 GET /reports/{id}/ai-review/runs/latest 的响应体。
 * 返回值 已排序的问题列表与页级计数；结构不合法时抛出错误。
 */
export function readRun(value) {
  if (!isRecord(value)) throw new Error('审核结果结构无效')
  const runId = text(value.run_id)
  if (!runId) throw new Error('审核批次缺少标识')
  const summary = isRecord(value.summary) ? value.summary : {}
  const items = []
  if (Array.isArray(value.items)) {
    for (const entry of value.items) {
      const item = readItem(entry)
      if (item) items.push(item)
    }
  }
  return {
    runId,
    attachmentId: text(value.attachment_id),
    reportSha256: text(value.report_sha256),
    status: text(value.status),
    startedAt: text(value.started_at),
    finishedAt: text(value.finished_at),
    summary: {
      sourcePageCount: count(summary.source_page_count),
      processedPageCount: count(summary.processed_page_count),
      findingTotal: count(summary.finding_total),
      gapTotal: count(summary.gap_total),
    },
    pageIssueCounts: readPageIssueCounts(value.page_issue_counts),
    pageLabels: readPageLabels(value.page_labels),
    limitations: Array.isArray(value.limitations) ? value.limitations.map(text).filter(Boolean) : [],
    items: sortItems(items),
  }
}

/**
 * 用途 按页签、处置状态和当前页联动筛选问题。
 * 参数 items 为全量问题，filters 为面板上的筛选条件。
 * 返回值 过滤后的问题列表，保持原有排序。
 */
export function filterItems(items, filters) {
  return items.filter(item => {
    if ((item.itemType === 'GAP' ? 'gap' : 'finding') !== filters.tab) return false
    if (filters.decision === 'PENDING') {
      if (item.decision) return false
    } else if (filters.decision !== 'ALL' && item.decision?.decision !== filters.decision) return false
    if (filters.currentPageOnly && !item.pages.includes(filters.page)) return false
    return true
  })
}

/**
 * 用途 在目标页选择应同步打开的审核记录。
 * 参数 items 为当前筛选范围内的记录，page 为目标物理页，selectedID 为原选中记录标识。
 * 返回值 与该页关联的记录，优先保留现有选择，再选择主证据页匹配的记录。
 */
export function reviewIssueOnPage(items, page, selectedID) {
  const matches = items.filter(item => item.pages.includes(page))
  return matches.find(item => item.itemId === selectedID) ??
    matches.find(item => item.primaryPage === page) ?? matches[0]
}

/**
 * 用途 在当前问题范围内寻找下一条未判定的问题，末尾回到尚未处理的前项。
 * 参数 items 为有序问题列表，itemId 为刚确认的条目，filters 为当前筛选。
 * 返回值 下一条问题，无剩余问题时返回 undefined。
 */
export function nextUnreviewedItem(items, itemId, filters) {
  const index = items.findIndex(item => item.itemId === itemId)
  if (index < 0) return undefined
  const ordered = [...items.slice(index + 1), ...items.slice(0, index)]
  return filterItems(ordered, { ...filters, decision: 'PENDING' })[0]
}

/**
 * 用途 统计当前批次各处置状态数量，用于底栏。
 * 参数 items 为全量问题。
 * 返回值 已确认、已驳回、待处理与总数。
 */
export function decisionTally(items) {
  let confirmed = 0, dismissed = 0
  for (const item of items) {
    if (item.decision?.decision === 'CONFIRMED') confirmed += 1
    else if (item.decision?.decision === 'DISMISSED') dismissed += 1
  }
  return { confirmed, dismissed, pending: items.length - confirmed - dismissed, total: items.length }
}

/**
 * 用途 列出所有存在问题的物理页，供页地图和问题页跳转使用。
 * 参数 run 为已解析的审核批次。
 * 返回值 升序页号数组。
 */
export function issuePages(run) {
  return Array.from(run.pageIssueCounts.keys()).sort((left, right) => left - right)
}

/**
 * 用途 在问题页序列中查找当前位置之后或之前的相邻页。
 * 参数 pages 为升序问题页，current 为当前页，direction 为跳转方向。
 * 返回值 相邻问题页号，已到端点时返回空。
 */
export function neighborPage(pages, current, direction) {
  const ordered = direction === 1 ? pages : [...pages].reverse()
  for (const page of ordered) {
    if (direction === 1 ? page >= current + 1 : page <= current - 1) return page
  }
  return null
}

/**
 * 用途 生成页地图上每个问题页的标记数据。
 * 参数 pages 为升序问题页，counts 为页级计数，total 为原件总页数，related 为当前选中问题的关联页。
 * 返回值 含百分比位置和分类计数提示的标记数组；总页数不足两页时为空。
 */
export function pageMapMarkers(pages, counts, total, related = []) {
  if (!Number.isInteger(total) || total < 2) return []
  return pages.map(page => {
    const entry = counts.get(page)
    const findings = (entry?.p0 ?? 0) + (entry?.p1 ?? 0) + (entry?.p2 ?? 0)
    const parts = [
      findings ? '审核发现 ' + findings : '', entry?.gap ? '解析缺口 ' + entry.gap : '',
    ].filter(Boolean)
    return {
      page, related: related.includes(page),
      left: ((page - 1) / (total - 1)) * 100,
      title: '第 ' + page + ' 页' + (parts.length ? ' · ' + parts.join(' / ') : ''),
    }
  })
}

/**
 * 用途 判断一条问题是否属于"前后不一致"：跨页引用或规则类别为前后矛盾。
 * 参数 item 为已解析的问题项。
 * 返回值 布尔值，此类问题选中后自动切换双列对照。
 */
export function isInconsistent(item) {
  return Boolean(item) && (item.pages.length > 1 || item.kind === 'CROSS_PAGE')
}

/**
 * 用途 给批注中提供的摘录编号，按当前页与主证据页优先排列。
 * 参数 item 为问题项，page 为当前左栏页号。
 * 返回值 带 index 的摘录列表（最多 3 条），空摘录与无关页不参与。
 */
export function orderedQuotes(item, page) {
  if (!item) return []
  const rank = quote => (quote.pageNo === page ? 0 : 1) * 2 + (quote.role === 'PRIMARY' ? 0 : 1)
  return item.quotes
    .filter(quote => quote.quote && item.pages.includes(quote.pageNo))
    .sort((left, right) => rank(left) - rank(right))
    .slice(0, 3)
    .map((quote, index) => ({ ...quote, index: index + 1 }))
}

/**
 * 用途 为批注选择当前 PDF 物理页和并排对照页。
 * 参数 item 为批注，requested 为显式点击的页码，current 为当前阅读页，total 为物理页总数。
 * 返回值 主视图和对照视图页码，批注无页码时保留当前位置。
 */
export function reviewPagePair(item, requested, current, total = Number.MAX_SAFE_INTEGER) {
  const pages = item.pages.filter(number => number <= total)
  const primary = pages.includes(item.primaryPage) ? item.primaryPage : pages[0]
  const page = pages.includes(requested) ? requested : (primary ?? current)
  const comparePage = primary && primary !== page ? primary : pages.find(number => number !== page)
  return { page, comparePage: comparePage ?? null }
}

/**
 * 用途 检查审核批次能否与当前 PDF 建立可信的页码关联。
 * 参数 run 为审核批次，fileID 为当前附件标识，total 为实际物理页数，fileCount 为正文候选数。
 * 返回值 禁用问题定位时的原因，可用时为空。
 */
export function reviewPDFBinding(run, fileID, total, fileCount) {
  if (!fileID) return '当前报告没有可预览的 PDF，暂时无法定位批注。'
  if (run.attachmentId && run.attachmentId !== fileID) return '此批次对应另一份 PDF，已暂停批注定位。'
  if (!run.attachmentId && fileCount > 1) return '审核结果未指定对应附件，已暂停批注定位。'
  if (total && run.summary.sourcePageCount && total !== run.summary.sourcePageCount) {
    return '审核结果与当前 PDF 的页数不一致，已暂停批注定位。'
  }
  return ''
}

/**
 * 用途 把已确认问题整理成可直接粘贴到退回补正意见的全文。
 * 参数 items 为全量问题，reportTitle 为报告名称。
 * 返回值 多行文本，无确认项时为空串。
 */
export function correctionDraft(items, reportTitle) {
  const confirmed = items.filter(item => item.decision?.decision === 'CONFIRMED')
  const sorted = [...confirmed].sort((left, right) =>
    (left.primaryPage ?? Number.MAX_SAFE_INTEGER) - (right.primaryPage ?? Number.MAX_SAFE_INTEGER))
  if (!sorted.length) return ''
  const head = reportTitle ? `《${reportTitle}》智能审阅意见：` : '智能审阅意见：'
  const lines = sorted.map((item, index) => {
    const where = item.primaryPage ? `第 ${item.primaryPage} 页` : '整报级'
    const action = item.suggestedAction || item.title
    return `${index + 1}. ${where}：${item.title}——${action}`
  })
  return [head, ...lines].join('\n')
}

/**
 * 用途 在本地覆盖单条问题的人工判定，保持列表顺序不变。
 * 参数 items 为全量问题，itemId 为目标条目，decision 为新判定记录。
 * 返回值 新数组；条目不存在时返回原数组引用。
 */
export function applyDecision(items, itemId, decision) {
  let hit = false
  const next = items.map(item => {
    if (item.itemId !== itemId) return item
    hit = true
    return { ...item, decision }
  })
  return hit ? next : items
}

/**
 * 用途 把 PDF.js 打开原件时的异常翻译成监管员能理解的提示。
 * 参数 error 为阅读器捕获的异常，读取其异常名与 HTTP 状态。
 * 返回值 文件不存在、无效、需要密码或通用失败对应的中文提示。
 */
export function pdfFailureText(error) {
  const source = (typeof error === 'object' && error) || {}
  const name = typeof source.name === 'string' ? source.name : ''
  const status = typeof source.status === 'number' ? source.status : 0
  if (status === 404 || name === 'UnexpectedResponseException' || name === 'MissingPDFException') {
    return '报告原件不存在或当前账号无权读取。'
  }
  if (name === 'InvalidPDFException') return '报告原件不是有效的 PDF 文件，请在报告详情重新上传。'
  if (name === 'PasswordException') return '报告原件已加密，请先解除密码保护后重新上传。'
  return '连接业务服务失败，请稍后重试。'
}

/* ---------- 原件与示例 ---------- */
/**
 * 用途 从已授权的报告材料中选择测评报告正文 PDF。
 * 参数 attachments 为当前报告的材料列表。
 * 返回值 可内联预览的正文附件，保留原列表顺序。
 */
export function reportPDFs(attachments) {
  return attachments.filter((file) => file.kind === 'report_file' && /\.pdf$/i.test(file.fileName))
}

/**
 * 用途 在原文与批注之间绘制只在栏间弯曲的索引线。
 * 参数 startX、startY 为起点，pageRight 为纸张右边界，endX、endY 为批注连接点。
 * 返回值 SVG 路径，栏位纵向排列或无法连接时为空。
 */
export function evidenceCurve({ startX, startY, pageRight, endX, endY }) {
  if (endX <= pageRight) return ''
  const gutterCenter = (pageRight + endX) / 2
  return `M ${startX} ${startY} H ${pageRight} C ${gutterCenter} ${startY} ${gutterCenter} ${endY} ${endX} ${endY}`
}

/**
 * 用途 绘制示例批注中的来源、证据页和人工复核操作。
 * 参数 item 为内置示例批注，page 是当前物理页，decision 为该批注的模拟判定。
 * 返回值 已组装的批注卡片 HTML，数据只来自固定示例。
 */
function exampleComment(item, page, decision) {
  const notePage = item.pages.includes(page) ? page : item.primary
  const quote = notePage ? demoPages[notePage].quote : ''
  const location = notePage ? `第 ${notePage} 页 · ${quote ? '原文定位' : '页级定位'}` : '整报级 · 无特定页'
  const buttons = exampleButtons.map(([action, label]) =>
    `<button type="button" class="button" data-evidence-decision="${action}"
      aria-pressed="${action === decision}">${label}</button>`).join('')
  return `<article class="m8-evidence-comment" data-evidence-comment>
    <header data-evidence-comment-head>
      <div><strong>${item.category === 'gap' ? '解析缺口' : 'AI 审核发现'}</strong>
        ${item.rule ? `<small>${item.rule}</small>` : ''}</div>
      <span class="badge">${exampleDecisionLabels[decision] || '待复核'}</span>
    </header>
    <h3>${item.title}</h3>
    <p>${item.description}</p>
    ${item.pages.length ? `<div class="button-row">${item.pages.map((number) => `<button type="button" class="button"
      data-evidence-page="${number}" aria-pressed="${number === page}">第 ${number} 页 · ${number === item.primary ? '主证据' : '关联'}</button>`).join('')}</div>` : ''}
    ${item.pages.length > 1 ? '<p class="m8-run-hint">前后不一致：已自动切换为双列对照，两页中标出的原文即不一致处。</p>' : ''}
    ${item.id === 'score' ? `<dl class="m8-evidence-score">
      <div><dt>报告原值</dt><dd>86.5</dd></div><div><dt>机器复算值</dt><dd>84.2</dd></div>
      <div><dt>差值</dt><dd>+2.3</dd></div></dl>` : ''}
    <blockquote><small>${location}</small>${quote ? `<p>${quote}</p>` : ''}</blockquote>
    <div class="button-row" aria-label="示例人工复核">${buttons}</div>
  </article>`
}

/**
 * 用途 计算 PDF 页或示例样张在预览区内"整页可见"的显示尺寸。
 * 参数 box 为预览区可用宽高，page 为原始宽高，zoom 为缩放倍率，fitWidth 表示优先铺满宽度。
 * 返回值 显示宽高，缩放限制在 0.3 到 2.5 倍之间，避免过小或过度放大。
 */
export function fitPageSize({ box, page, zoom = 1, fitWidth = false }) {
  const widthRatio = box.width / page.width
  const fit = fitWidth ? widthRatio : Math.min(widthRatio, box.height / page.height)
  const scale = Math.min(2.5, Math.max(0.3, fit * (Number.isFinite(zoom) ? zoom : 1)))
  return { width: page.width * scale, height: page.height * scale, scale }
}

/**
 * 用途 按屏幕像素密度绘制清晰的 PDF，保持页面显示宽度并限制大画布内存。
 * 参数 page 为 PDF.js 页面，canvas 为预览画布，viewport 为 CSS 尺寸下的页面视口。
 * 返回值 PDF.js 绘制任务，调用方负责等待完成和取消过期任务。
 */
export function renderPDFCanvas(page, canvas, viewport) {
  const { width, height } = viewport
  const ratio = canvas.ownerDocument.defaultView?.devicePixelRatio || 1
  const scale = Math.min(
    Math.max(1, ratio),
    4096 / Math.max(width, height),
    Math.sqrt((8 * 1024 * 1024) / (width * height)),
  )
  canvas.style.width = Math.ceil(width) + 'px'
  canvas.width = Math.max(1, Math.floor(width * scale))
  canvas.height = Math.max(1, Math.floor(height * scale))
  const transform = [canvas.width / width, 0, 0, canvas.height / height, 0, 0]
  return page.render({ canvas, viewport, transform })
}

/**
 * 用途 创建报告原件和审核批注共用的双栏界面（无审核结果或示例模式）。
 * 参数 options.example 控制是否显示独立示例，options.hasPDF 表示是否存在正文 PDF，
 *        options.notice 为尚未取得审核结果时的说明。
 * 返回值 双栏工作台的静态 HTML，正式报告始终使用真实结果空态。
 */
export function evidenceMarkup({ example, hasPDF, notice = '' }) {
  const empty = escapeHTML(notice) || '审核发现和解析缺口将在结果可用后显示。'
  const right = example
    ? `<div class="m8-evidence-example-controls" aria-label="问题类型">
        <button type="button" class="button" data-evidence-category="finding" aria-pressed="true">审核发现</button>
        <button type="button" class="button" data-evidence-category="gap" aria-pressed="false">解析缺口</button>
      </div>
      <div data-evidence-detail>${exampleComment(demoItems[0], 88)}</div>
      <div class="m8-evidence-items" aria-label="批注目录" data-evidence-items></div>
      <div class="m8-evidence-draft">
        <button type="button" class="button primary" data-evidence-draft disabled>整理补正意见</button>
        <label data-evidence-draft-label hidden>补正意见草稿<textarea rows="3" readonly></textarea></label>
      </div>`
    : `<div class="m8-empty">
        <h3>暂无机器审核结果</h3>
        <p>${hasPDF ? '可以翻阅当前报告原件。' : ''}${empty}</p>
        <button type="button" class="button" data-evidence-example>查看批注示例</button>
      </div>`
  return `<div class="m8-evidence-workbench">
    ${example ? `<div class="m8-evidence-demo-banner">
      <span><strong>示例数据</strong> · 以下批注与当前报告无关，复核仅作演示。</span>
      <button type="button" class="button" data-evidence-original>返回报告原件</button>
    </div>` : ''}
    <div class="m8-evidence-grid" data-evidence-grid>
      ${example ? `<svg class="m8-evidence-curve" data-evidence-curve aria-hidden="true" focusable="false" hidden>
        <path vector-effect="non-scaling-stroke"></path><circle r="3"></circle><circle r="3"></circle>
      </svg>` : ''}
      <section class="panel m8-evidence-document" aria-label="报告原件">
        <div class="panel-heading"><h2>${example ? '报告原件样张' : '报告原件'}</h2>
          ${!example && hasPDF ? `<label data-evidence-files hidden>报告附件
            <select aria-label="报告附件"></select>
          </label>` : ''}</div>
        ${example || hasPDF ? `<div class="m8-evidence-toolbar">
          <button type="button" class="button" data-evidence-step="-1" aria-label="上一页">‹</button>
          <label>第 <input type="number" min="1" aria-label="物理页码" data-evidence-number>
            / <span data-evidence-total>—</span> 页</label>
          <button type="button" class="button" data-evidence-step="1" aria-label="下一页">›</button>
          ${example ? '<span class="m8-evidence-pair" data-evidence-pair hidden></span>' : ''}
          ${example ? '' : `<span class="m8-evidence-zoom" role="group" aria-label="预览缩放">
            <button type="button" class="button" data-evidence-zoom="-1" aria-label="缩小">－</button>
            <button type="button" class="button" data-evidence-zoom="0" aria-label="适应页面">适应页面</button>
            <button type="button" class="button" data-evidence-zoom="1" aria-label="放大">＋</button>
          </span>`}
          ${example ? `<button type="button" class="button" data-evidence-jump="-1">上一问题页</button>
            <button type="button" class="button" data-evidence-jump="1">下一问题页</button>` : ''}
        </div>` : ''}
        ${example ? `<div class="m8-evidence-stage" data-evidence-stage>
          <div class="m8-evidence-stage-inner" data-evidence-stage-inner>
            <article class="m8-evidence-paper" data-evidence-paper="a">
              <header>网络安全等级保护测评报告 · 示例</header>
              <div data-evidence-paper-text></div>
              <footer data-evidence-paper-footer></footer>
              <span class="m8-evidence-marker" data-evidence-marker hidden></span>
              <span class="m8-run-panetag" data-evidence-tag="a" hidden></span>
            </article>
            <article class="m8-evidence-paper" data-evidence-paper="b" hidden>
              <header>网络安全等级保护测评报告 · 示例</header>
              <div data-evidence-paper-text></div>
              <footer data-evidence-paper-footer></footer>
              <span class="m8-run-panetag" data-evidence-tag="b" hidden></span>
            </article>
          </div>
        </div>` : hasPDF ? `<div class="m8-evidence-stage" data-evidence-stage>
          <p class="muted" data-evidence-load role="status"></p>
          <button type="button" class="button" data-evidence-retry hidden>重试预览</button>
          <div data-evidence-canvas></div>
        </div>` : '<div class="panel-body muted">当前报告暂无可在线预览的 PDF 正文。</div>'}
      </section>
      <section class="panel m8-evidence-notes" aria-label="审核批注">
        <div class="panel-heading"><h2>审核批注</h2>${example ? '<span class="muted" data-evidence-pending aria-live="polite"></span>' : ''}</div>
        ${right}
      </section>
    </div>
  </div>`
}

/**
 * 用途 渲染示例样张和选中证据的原文标记。
 * 参数 root 为工作台节点，item 为所选批注，page 为当前物理页，key 为左栏 a 或右栏 b，interactive 表示原文是否可点击聚焦。
 * 返回值 无，样张未收录的页显示样张范围说明。
 */
function paintExamplePaper(root, item, page, key = 'a', interactive = true) {
  const paper = root.querySelector(`[data-evidence-paper="${key}"]`)
  if (!paper) return
  const contents = paper.querySelector('[data-evidence-paper-text]')
  const marker = paper.querySelector('[data-evidence-marker]')
  const example = demoPages[page]
  const indexed = item.pages.includes(page)
  const quote = example?.quote || ''
  // 左栏的原文锚点可点击聚焦批注，右栏只做高亮，避免一个批注出现两个焦点。
  const anchor = indexed && quote
    ? (interactive ? `<button type="button" class="m8-evidence-anchor" data-evidence-anchor>${quote}</button>`
      : `<mark class="m8-evidence-anchor">${quote}</mark>`)
    : quote
  contents.innerHTML = example ? `<h3>${example.title}</h3><p>${example.before}${anchor}</p>`
    : '<p class="muted">样张集中在第 3、12、88 页。</p>'
  paper.querySelector('[data-evidence-paper-footer]').textContent = '物理页 ' + page
  if (marker) marker.hidden = !indexed
  if (marker) marker.textContent = (indexed && quote ? '原文定位 · ' : '页级定位 · ') + page
  const tag = paper.querySelector('[data-evidence-tag]')
  if (tag) {
    tag.hidden = false
    tag.textContent = '第 ' + page + ' 页' + (indexed ? (item.primary === page ? ' · 主证据' : ' · 关联') : '')
  }
}

/**
 * 用途 根据当前样张和批注位置更新 SVG 曲线。
 * 参数 root 为已挂载的工作台节点。
 * 返回值 无，缺少有效定位时收起曲线。
 */
function paintCurve(root) {
  const svg = root.querySelector('[data-evidence-curve]')
  if (!svg) return
  const marker = root.querySelector('[data-evidence-marker]')
  svg.toggleAttribute('hidden', true)
  if (marker.hidden || !root.isConnected) return

  const grid = root.querySelector('[data-evidence-grid]').getBoundingClientRect()
  const pageEdge = marker.getBoundingClientRect()
  const rects = root.querySelector('[data-evidence-anchor]')?.getClientRects()
  const from = rects?.[rects.length - 1] || pageEdge
  const comment = root.querySelector('[data-evidence-comment]').getBoundingClientRect()
  const head = root.querySelector('[data-evidence-comment-head]').getBoundingClientRect()
  const startX = from.right - grid.left, startY = from.top + from.height / 2 - grid.top
  const endX = comment.left - grid.left, endY = head.top + head.height / 2 - grid.top
  const path = evidenceCurve({ startX, startY, pageRight: pageEdge.right - grid.left, endX, endY })
  if (!path) return

  svg.setAttribute('viewBox', `0 0 ${grid.width} ${grid.height}`)
  svg.querySelector('path').setAttribute('d', path)
  const [source, target] = svg.querySelectorAll('circle')
  source.setAttribute('cx', startX)
  source.setAttribute('cy', startY)
  target.setAttribute('cx', endX)
  target.setAttribute('cy', endY)
  svg.toggleAttribute('hidden', false)
}

/**
 * 用途 更新示例批注、页码联动和复核统计；跨页批注自动改为双列对照。
 * 参数 root 为工作台节点，state 为当前页、批注和示例状态，resize 用于在栏数变化后重算样张尺寸。
 * 返回值 无。
 */
function updateExample(root, state, resize) {
  const items = demoItems.filter((item) => item.category === state.category)
  const item = items.find((entry) => entry.id === state.selected) || items[0]
  state.selected = item.id
  // 前后不一致的批注跨两页：当前页在左栏，另一页在右栏并排，两页分别标出原文。
  const pairPage = item.pages.length > 1 && item.pages.includes(state.page)
    ? item.pages.find((page) => page !== state.page) : null
  paintExamplePaper(root, item, state.page, 'a')
  const paperB = root.querySelector('[data-evidence-paper="b"]')
  paperB.hidden = !pairPage
  if (pairPage) paintExamplePaper(root, item, pairPage, 'b', false)
  const pair = root.querySelector('[data-evidence-pair]')
  pair.hidden = !pairPage
  pair.innerHTML = pairPage ? `· 右 <b>${pairPage}</b> / 486 页` : ''
  root.querySelector('[data-evidence-number]').value = state.page
  root.querySelector('[data-evidence-total]').textContent = '486'
  root.querySelectorAll('[data-evidence-category]').forEach((button) => {
    button.setAttribute('aria-pressed', String(button.dataset.evidenceCategory === state.category))
  })
  root.querySelector('[data-evidence-detail]').innerHTML = exampleComment(item, state.page, state.decisions.get(item.id))
  root.querySelector('[data-evidence-items]').innerHTML = items.map((entry) =>
    `<button type="button" class="button" data-evidence-item="${entry.id}"
      aria-pressed="${item.id === entry.id}">${entry.title}</button>`).join('')
  const pending = demoItems.filter(({ id }) => !['confirmed', 'dismissed'].includes(state.decisions.get(id))).length
  root.querySelector('[data-evidence-pending]').textContent = `待复核 ${pending}`
  const draft = root.querySelector('[data-evidence-draft]')
  const draftLabel = root.querySelector('[data-evidence-draft-label]')
  draft.disabled = ![...state.decisions.values()].includes('confirmed')
  if (draft.disabled) draftLabel.hidden = true
  else if (!draftLabel.hidden) showDraft(root, state)
  root.querySelector('[data-evidence-step="-1"]').disabled = state.page === 1
  root.querySelector('[data-evidence-step="1"]').disabled = state.page === 486
  root.querySelector('[data-evidence-jump="-1"]').disabled = state.page <= 3
  root.querySelector('[data-evidence-jump="1"]').disabled = state.page >= 88
  // 栏数变化会改变样张宽度，先重算尺寸再画连接线，曲线才能对准原文锚点。
  resize?.()
  paintCurve(root)
}

/**
 * 用途 将示例中的页面操作更新为可预览的物理页及批注。
 * 参数 state 为示例状态，button 为当前交互按钮。
 * 返回值 布尔值，表明按钮是否改变批注或页码。
 */
function applyExampleClick(state, button) {
  const { evidencePage, evidenceStep, evidenceJump, evidenceCategory, evidenceItem, evidenceDecision } = button.dataset
  if (evidencePage) state.page = Number(evidencePage)
  else if (evidenceStep) state.page = Math.max(1, Math.min(486, state.page + Number(evidenceStep)))
  else if (evidenceJump) {
    const target = evidenceJump === '-1' ? [88, 12, 3].find((page) => page < state.page)
      : [3, 12, 88].find((page) => page > state.page)
    if (target) {
      state.page = target
      const item = demoItems.find((entry) => entry.pages.includes(target))
      state.category = item.category
      state.selected = item.id
    }
  } else if (evidenceCategory) state.category = evidenceCategory
  else if (evidenceItem) {
    const item = demoItems.find((entry) => entry.id === evidenceItem)
    state.selected = item.id
    if (item.primary) state.page = item.primary
  } else if (evidenceDecision) state.decisions.set(state.selected, evidenceDecision)
  else return false
  return true
}

/**
 * 用途 显示示例中已采纳的条目整理出的补正草稿。
 * 参数 root 为工作台节点，state 记录本轮模拟复核，focusField 表示用户主动打开草稿。
 * 返回值 无，草稿仅保留在当前页面。
 */
function showDraft(root, state, focusField = false) {
  const draft = root.querySelector('[data-evidence-draft-label]')
  const field = draft.querySelector('textarea')
  field.value = demoItems.filter(({ id }) => state.decisions.get(id) === 'confirmed')
    .map((item) => `${item.pages.length ? '第 ' + item.pages.join('、') + ' 页' : '整报级'}：${item.title}。`).join('\n')
  draft.hidden = false
  if (focusField) field.focus()
}

/* ---------- 真实审核结果工作台 ---------- */
const verdictButtons = [
  ['CONFIRMED', '确认采纳', 'accept'], ['DISMISSED', '误报驳回', 'dismiss'], ['NEEDS_CHECK', '待核实', 'check'],
]
const decisionFilters = ['ALL', 'PENDING', 'CONFIRMED', 'DISMISSED']
const zoomSteps = [0.5, 0.75, 1, 1.25, 1.5, 2, 2.5, 3]

/**
 * 用途 创建带审核结果的双栏工作台静态骨架：左侧原件与页地图，右侧问题流与判定。
 * 参数 run 为已解析的审核批次，hasPDF 表示是否存在正文 PDF。
 * 返回值 工作台 HTML；动态内容（问题列表、页地图）由控制器渲染。
 */
export function runMarkup(run, hasPDF) {
  const status = runStatusLabels[run.status]
  return `<div class="m8-evidence-workbench m8-run-workbench" data-run-workbench>
    <div class="m8-run-context" data-run-context aria-live="polite"></div>
    ${run.limitations.length ? `<p class="m8-run-limitations">审核限制：${run.limitations.map(escapeHTML).join('；')}</p>` : ''}
    ${status && !['COMPLETED', 'COMPLETED_WITH_GAPS'].includes(run.status) ? `<p class="m8-run-limitations is-danger" role="status">本批次状态：${escapeHTML(status)}，以下为当前已返回的条目。</p>` : ''}
    <div class="m8-evidence-grid m8-run" data-evidence-grid>
      <section class="panel m8-evidence-document" aria-label="报告原件">
        <div class="panel-heading m8-run-head">
          <h2>报告原件</h2>
          <span class="m8-run-focus-title" data-run-focus-title hidden></span>
          <span class="m8-run-indicator" data-run-indicator>第 <b>1</b> / — 页</span>
          ${hasPDF ? `<label data-evidence-files hidden>报告附件<select aria-label="报告附件"></select></label>` : ''}
          <div class="m8-run-tools">
            <button type="button" class="button m8-run-icon" data-run-zoom="-1" aria-label="缩小">－</button>
          <button type="button" class="button m8-run-zoomlabel" data-run-fit
            aria-label="适应宽度" aria-pressed="false" title="切换适应页面或适应宽度">适应页面</button>
            <button type="button" class="button m8-run-icon" data-run-zoom="1" aria-label="放大">＋</button>
            <button type="button" class="button m8-run-icon" data-run-rotate aria-label="旋转 90 度">⟳</button>
            <span class="m8-run-divider" aria-hidden="true"></span>
            <button type="button" class="button" data-run-jump="-1">‹ 上一问题页</button>
            <button type="button" class="button" data-run-jump="1">下一问题页 ›</button>
            <button type="button" class="button" data-run-compare aria-pressed="false" disabled>并排对照</button>
            <button type="button" class="button primary" data-run-focus aria-pressed="false">全屏复核</button>
          </div>
        </div>
        <p class="m8-run-index-notice" data-run-index-notice role="status" hidden></p>
        <div class="m8-run-pagemap" data-run-pagemap hidden></div>
        <div class="m8-evidence-stage" data-evidence-stage>
          <div class="m8-run-status"><span class="muted" data-evidence-load role="status"></span>
            <button type="button" class="button" data-evidence-retry hidden>重试预览</button></div>
          <div class="m8-run-stage-inner" data-run-stage-inner>
            <div class="m8-run-pane" data-run-pane="a"><span class="m8-run-panetag" data-run-tag="a">第 1 页</span>
              <div data-evidence-canvas></div></div>
            <div class="m8-run-pane" data-run-pane="b" hidden>
              <span class="m8-run-panetag m8-run-panetag-tool"><button type="button" data-run-pane-step="-1" aria-label="对照页上一页">‹</button>
                <span data-run-tag="b">第 2 页</span>
                <button type="button" data-run-pane-step="1" aria-label="对照页下一页">›</button></span>
              <div data-evidence-canvas></div></div>
          </div>
        </div>
        <footer class="m8-run-foot"><span>← → 翻页 · J / K 切换问题页 · <span data-run-escape>Esc 退出对照</span></span>
          <span class="is-danger" data-run-notice aria-live="polite"></span></footer>
      </section>
      <div class="m8-run-split" data-run-split role="separator" tabindex="0"
        aria-label="调整批注栏宽度" aria-orientation="vertical" aria-valuemin="300"
        aria-valuemax="410" aria-valuenow="300" title="拖动分隔线调整原件和批注的宽度"></div>
      <aside class="panel m8-evidence-notes m8-run-issues" aria-label="审核问题列表">
        <div class="panel-heading m8-run-issues-head">
          <div class="m8-run-tabs" role="tablist" aria-label="结果分类">
            <button type="button" role="tab" class="m8-run-tab" data-run-tab="finding" aria-selected="true">审核发现 <b></b></button>
            <button type="button" role="tab" class="m8-run-tab" data-run-tab="gap" aria-selected="false" tabindex="-1">解析缺口 <b></b></button>
          </div>
        </div>
        <div class="m8-run-filter" data-run-filter="decision"></div>
        <div class="m8-run-feedback" data-run-feedback role="status"></div>
        <div class="m8-run-pinned" data-run-pinned hidden>
          <button type="button" class="text-button" data-run-return-to-item></button>
          <span class="m8-run-pinned-reason" data-run-pinned-reason></span>
          <small data-run-pinned-page></small>
        </div>
        <div class="m8-run-list" data-run-list></div>
        <div class="m8-run-review-bar" data-run-review-bar hidden>
          <p class="m8-run-decision-error" data-run-decision-error role="alert"></p>
          <span data-run-review-position></span>
          <button type="button" class="button primary m8-run-verdict-next" data-run-decide-next>确认并下一条</button>
        </div>
        <footer class="m8-run-tally" data-run-tally></footer>
      </aside>
      <svg class="m8-evidence-curve m8-run-curve" data-run-curve aria-hidden="true" focusable="false" hidden>
        <path></path><circle r="2.5"></circle><circle r="2.5"></circle>
      </svg>
    </div>
    <div class="m8-run-drawer-scrim" data-run-scrim hidden></div>
    <aside class="m8-run-drawer" role="dialog" aria-modal="true" aria-label="补正意见草稿" data-run-drawer hidden>
      <header><div><strong>补正意见草稿</strong><small data-run-draft-summary></small></div>
        <button type="button" class="text-button" data-run-drawer-close>关闭</button></header>
      <textarea class="m8-run-drawer-text" readonly data-run-draft-text aria-label="补正意见草稿内容"></textarea>
      <div class="m8-run-drawer-foot"><span class="muted" data-run-copied>复制后可直接粘贴到报告退回意见。</span>
        <button type="button" class="button primary" data-run-copy>复制意见</button></div>
    </aside>
  </div>`
}

/**
 * 用途 渲染单条问题卡片；选中项展开摘录、建议处置与判定按钮。
 * 参数 item 为问题项，view 为工作台状态（选中项、保存中条目、当前页）。
 * 返回值 列表项 HTML，所有服务端文字均转义。
 */
export function runCard(item, view) {
  const open = item.itemId === view.selected
  const decision = item.decision?.decision
  const done = decision === 'CONFIRMED' || decision === 'DISMISSED'
  const page = view.filters.page
  const quotes = orderedQuotes(item, page)
  const pair = item.pages.length > 1
  const kind = kindLabels[item.kind] || item.kind
  const jumpAvailable = !view.indexNotice && view.total > 0
  const pageButtons = item.pages.map(number => {
    const outside = view.total > 0 && number > view.total
    const active = open && jumpAvailable && !outside && number === page
    const label = outside ? `PDF 第 ${number} 页 · 超出原件页数` : reviewPageLabel(number, view.logicalLabels)
    return `<button type="button" class="m8-run-pill${active ? ' on' : ''}"
      data-run-page="${number}" aria-pressed="${active}" ${jumpAvailable && !outside ? '' : 'disabled'}>${escapeHTML(label)}${item.primaryPage === number ? ' · 主证据' : ''}</button>`
  }).join('')
  const classes = ['m8-run-card', open && 'is-open', done && 'is-done', decision === 'DISMISSED' && 'is-dismissed']
    .filter(Boolean).join(' ')
  return `<li><article class="${classes}" tabindex="0" data-run-item="${escapeHTML(item.itemId)}"
      aria-current="${open}">
      <header class="m8-run-meta">
        ${pair ? '<span class="m8-run-kind is-cross">跨页对照</span>' : ''}
        ${kind && item.kind !== 'CROSS_PAGE' ? `<span class="m8-run-kind">${escapeHTML(kind)}</span>` : ''}
        ${item.ruleId ? `<span class="m8-run-rule">${escapeHTML(item.ruleId)}</span>` : ''}
        <span class="m8-run-state${done ? ' done' : ''}">${decision ? decisionLabels[decision] : '待复核'}</span>
      </header>
      <h3 data-run-card-title>${escapeHTML(item.title)}</h3>
      ${item.numbers ? `<dl class="m8-run-numbers">
        <div><dt>报告原值</dt><dd>${escapeHTML(item.numbers.printed)}</dd></div>
        <div><dt>机器复算值</dt><dd>${escapeHTML(item.numbers.computed)}</dd></div>
        <div class="is-diff"><dt>差值</dt><dd>${escapeHTML(item.numbers.difference)}</dd></div></dl>` : ''}
      ${item.reason ? `<p class="m8-run-reason">${escapeHTML(item.reason)}</p>` : ''}
      ${pageButtons ? `<div class="m8-run-pages">${pageButtons}
        ${open && jumpAvailable && item.pages.some(number => number <= view.total)
          ? '<button type="button" class="text-button m8-run-locate" data-run-locate>跳到原文</button>' : ''}</div>` : ''}
      ${open && jumpAvailable && item.pages.filter(number => number <= view.total).length > 1
        ? '<p class="m8-run-hint">自动并排打开标注的 PDF 页。可点击页码切换主视图。</p>' : ''}
      ${open ? quotes.map((quote) => `<blockquote class="m8-run-quote"><span class="m8-run-quote-page"><i
        class="m8-run-quote-no">${quote.index}</i>第 ${quote.pageNo} 页</span><p>${escapeHTML(quote.quote)}</p></blockquote>`).join('') : ''}
      ${open && item.suggestedAction ? `<p class="m8-run-action"><strong>建议处置</strong>${escapeHTML(item.suggestedAction)}</p>` : ''}
      ${open ? `<div class="m8-run-verdict">${verdictButtons.map(([value, label, tone]) => `<button type="button"
        class="m8-run-verdict-button ${tone}${decision === value ? ' on' : ''}" data-run-decide="${value}"
        ${view.pending ? 'disabled' : ''}>${label}</button>`).join('')}</div>` : ''}
    </article></li>`
}

/**
 * 用途 按需加载同源 PDF.js 并打开当前报告的已授权附件。
 * 参数 id 为当前报告的附件标识，urlFor 为附件地址生成器。
 * 返回值 加载任务与文档；调用方负责在过期时销毁。
 */
async function openDocument(id, urlFor) {
  const pdf = await import(assetRoot + 'pdf.mjs')
  pdf.GlobalWorkerOptions.workerSrc = assetRoot + 'pdf.worker.mjs'
  const task = pdf.getDocument({
    url: urlFor(id), withCredentials: true, disableAutoFetch: true, disableStream: true,
    cMapUrl: assetRoot + 'cmaps/', cMapPacked: true,
    standardFontDataUrl: assetRoot + 'standard_fonts/', wasmUrl: assetRoot + 'wasm/',
    iccUrl: assetRoot + 'iccs/', useWasm: false, disableWorkerRendering: true,
  })
  return { task, document: await task.promise }
}

/**
 * 用途 创建单栏画布渲染器：按预览区尺寸整页适应绘制指定物理页，并防止旧页面回填。
 * 参数 session 为 PDF 会话，host 为画布挂载节点，onStatus 为状态文字回调，fail 为失败回调。
 * 返回值 支持绘制与取消的渲染器。
 */
function paneRenderer(session, host, onStatus, fail) {
  let frame = 0, painting
  /**
   * 用途 绘制指定物理页，并在画布就绪后通知页码索引。
   * 参数 page 为页号，选项提供阅读区尺寸、缩放、旋转和完成回调。
   * 返回值 绘制任务，已被替换的任务不更新画布。
   */
  async function draw(page, { box, zoom = 1, fitWidth = false, rotation = 0, onDraw }) {
    const pdfDocument = session.document
    if (!pdfDocument || !host.isConnected || !Number.isInteger(page) || page < 1 || page > pdfDocument.numPages) return
    const own = ++frame
    painting?.cancel()
    onStatus('正在渲染第 ' + page + ' 页…')
    try {
      const source = await pdfDocument.getPage(page)
      if (own !== frame) return
      const base = source.getViewport({ scale: 1, rotation })
      const { scale } = fitPageSize({ box, page: base, zoom, fitWidth })
      const viewport = source.getViewport({ scale, rotation })
      const canvas = host.ownerDocument.createElement('canvas')
      canvas.setAttribute('role', 'img')
      canvas.setAttribute('aria-label', '报告 PDF 第 ' + page + ' 页')
      canvas.dataset.pdfPage = String(page)
      painting = renderPDFCanvas(source, canvas, viewport)
      await painting.promise
      if (own !== frame) return
      host.replaceChildren(canvas)
      onDraw()
      onStatus('')
    } catch (error) {
      if (own === frame && error?.name !== 'RenderingCancelledException') fail(error)
    }
  }
  function cancel() {
    frame++
    painting?.cancel()
  }
  return { draw, cancel }
}

/**
 * 用途 在指定滚动区内显示证据或批注标题，避免把整页滚歪。
 * 参数 scroller 为目标滚动区，target 为需要露出的节点。
 * 返回值 无，目标已经可见时保持当前位置。
 */
function revealIn(scroller, target) {
  const clip = scroller.getBoundingClientRect()
  const rect = target.getBoundingClientRect()
  if (rect.top < clip.top || rect.bottom > clip.bottom) {
    scroller.scrollTop += (rect.top + rect.bottom - clip.top - clip.bottom) / 2
  }
  if (rect.left < clip.left || rect.right > clip.right) {
    scroller.scrollLeft += (rect.left + rect.right - clip.left - clip.right) / 2
  }
}

/**
 * 用途 判断索引线的连接点是否留在滚动区的可见范围内。
 * 参数 x、y 为连接点坐标，clip 为滚动区在视口中的边界。
 * 返回值 连接点在可见范围内时为真。
 */
function containsPoint(x, y, clip) {
  return x >= clip.left && x <= clip.right && y >= clip.top && y <= clip.bottom
}

/**
 * 用途 挂载真实审核结果工作台：原件预览、页地图、问题流、人工判定与补正草稿。
 * 参数 root 为工作台节点，options 含已解析批次、报告标题、附件地址、判定保存回调和会话错误处理。
 * 返回值 页面切换时用于释放 PDF 与监听器的销毁函数。
 */
export function mountRunWorkspace(root, { run, reportTitle, files, urlFor, onAuthError, decide, initialFileID }) {
  const query = name => root.querySelector('[data-run-' + name + ']')
  const byValue = (name, value) => root.querySelector(`[data-run-${name}="${value}"]`)
  const view = {
    pageA: 1, pageB: 1, total: 0, zoom: 1, fitWidth: false, rotation: 0, comparing: false,
    selected: '', pending: '', notice: '', copied: '', decisionError: null,
    focused: false, indexNotice: '', logicalLabels: new Map(),
    filters: { tab: 'finding',
      decision: run.items.some(item => item.itemType === 'FINDING' && !item.decision) ? 'PENDING' : 'ALL',
      currentPageOnly: false, page: 1 },
  }
  const events = new AbortController()
  let task, pdfDocument, revision = 0
  let fileID = initialFileID, resizeFrame = 0, curveFrame = 0, drag = null
  const grid = root.querySelector('[data-evidence-grid]')
  const split = query('split')
  const workbench = query('workbench')
  const stage = query('stage-inner')
  const list = query('list')
  const notes = root.querySelector('.m8-run-issues')
  const curve = query('curve')
  const panes = new Map()
  const selectedItem = () => run.items.find(item => item.itemId === view.selected)
  const reviewCandidates = () => filterItems(run.items, { ...view.filters, currentPageOnly: false })
  const issuePageList = () => view.indexNotice || !view.total ? [] :
    [...new Set(reviewCandidates().flatMap(item => item.pages).filter(page => page <= view.total))]
      .sort((left, right) => left - right)

  function fail(error) {
    if (error?.status === 401 || error?.status === 403) { onAuthError(error.status); return }
    console.error('报告原件预览失败', error)
    root.querySelector('[data-evidence-stage]').classList.add('is-failed')
    root.querySelector('[data-evidence-load]').textContent = pdfFailureText(error) + ' 可重试或从报告详情下载。'
    root.querySelector('[data-evidence-retry]').hidden = false
    curve.toggleAttribute('hidden', true)
  }

  /**
   * 用途 释放当前 PDF 的加载任务并使未完成绘制过期。
   * 参数 无。
   * 返回值 无。
   */
  function closeDocument() {
    revision++
    for (const pane of panes.values()) pane.cancel()
    void task?.destroy().catch(() => {})
    task = pdfDocument = null
    view.total = 0
    view.logicalLabels = new Map()
    stage.querySelectorAll('[data-evidence-canvas]').forEach(host => host.replaceChildren())
    curve.toggleAttribute('hidden', true)
  }

  /**
   * 用途 计算分栏在预览区内的可用宽高：双列时两栏平分宽度，保证两页同高并排。
   * 参数 无，读取当前对照状态与预览区实际尺寸。
   * 返回值 像素宽高；预览区未布局时给最小值。
   */
  function paneBox() {
    const inner = query('stage-inner')
    const style = getComputedStyle(inner)
    const padX = parseFloat(style.paddingLeft) + parseFloat(style.paddingRight)
    const padY = parseFloat(style.paddingTop) + parseFloat(style.paddingBottom)
    const width = inner.clientWidth - padX - (view.comparing ? 14 : 0)
    return {
      width: Math.max(1, (view.comparing ? width / 2 : width) - 2),
      height: Math.max(240, inner.clientHeight - padY - 2),
    }
  }

  /**
   * 用途 将当前批注连到对应 PDF 页的可见页边。
   * 参数 无，读取当前批注、已绘制页码和视口。
   * 返回值 无；页面或批注不可见时隐藏曲线。
   */
  function paintRunCurve() {
    curve.toggleAttribute('hidden', true)
    syncPinnedIssue()
    if (!pdfDocument || view.indexNotice || !split.offsetWidth ||
      !selectedItem()?.pages.includes(view.pageA)) return
    const title = list.querySelector('[aria-current="true"] [data-run-card-title]')
    const page = byValue('pane', 'a').querySelector(`canvas[data-pdf-page="${view.pageA}"]`)
    if (!title || !page || root.querySelector('[data-evidence-stage]').classList.contains('is-failed')) return
    const bounds = grid.getBoundingClientRect()
    const clip = stage.getBoundingClientRect()
    const rect = page.getBoundingClientRect()
    const card = title.closest('[data-run-item]').getBoundingClientRect()
    const head = title.getBoundingClientRect()
    const endY = (head.top + head.bottom) / 2
    if (!containsPoint(card.left, endY, list.getBoundingClientRect())) return
    const edge = Math.min(rect.right, clip.right - 8)
    const y = Math.max(rect.top, clip.top) + 16
    if (edge <= Math.max(rect.left, clip.left) || y >= Math.min(rect.bottom, clip.bottom)) return
    const startX = edge - bounds.left, startY = y - bounds.top
    const endX = card.left - bounds.left, localEndY = endY - bounds.top
    const path = evidenceCurve({
      startX, startY, pageRight: clip.right - bounds.left, endX, endY: localEndY,
    })
    if (!path) return
    curve.setAttribute('viewBox', `0 0 ${bounds.width} ${bounds.height}`)
    curve.dataset.runCurvePage = String(view.pageA)
    curve.querySelector('path').setAttribute('d', path)
    const [source, target] = curve.querySelectorAll('circle')
    source.setAttribute('cx', startX)
    source.setAttribute('cy', startY)
    target.setAttribute('cx', endX)
    target.setAttribute('cy', localEndY)
    curve.toggleAttribute('hidden', false)
  }

  /**
   * 用途 在当前记录滚出列表时保留标题和页码，供复核时快速回到这条记录。
   * 参数 无，读取当前选中记录和列表可见区域。
   * 返回值 无；没有选中记录或选中标题已可见时隐藏固定摘要。
   */
  function syncPinnedIssue() {
    const pinned = query('pinned')
    const card = list.querySelector('[aria-current="true"]')
    const head = card?.querySelector('[data-run-card-title]')
    if (!head) { pinned.hidden = true; return }
    const clip = list.getBoundingClientRect()
    const { top, bottom } = head.getBoundingClientRect()
    pinned.hidden = top >= clip.top && bottom <= clip.bottom
    const button = query('return-to-item')
    button.textContent = head.textContent
    button.setAttribute('aria-label', '回到所选审核记录：' + head.textContent)
    const item = selectedItem()
    const reason = query('pinned-reason')
    reason.textContent = item.reason
    reason.hidden = !item.reason
    const page = item.pages.includes(view.pageA) ? view.pageA : item.primaryPage ?? item.pages[0]
    query('pinned-page').textContent = page ? reviewPageLabel(page, view.logicalLabels) : '整报级'
  }

  /**
   * 用途 合并滚动、拖动、列表刷新等导致的索引线更新。
   * 参数 无。
   * 返回值 无，重绘安排在下一帧。
   */
  function scheduleCurve() {
    cancelAnimationFrame(curveFrame)
    curveFrame = requestAnimationFrame(paintRunCurve)
  }

  /**
   * 用途 按当前页码、缩放与旋转重绘所有可见分栏，并同步工具栏状态。
   * 参数 无。
   * 返回值 无。
   */
  function drawPanes() {
    curve.toggleAttribute('hidden', true)
    if (!pdfDocument) { syncDocument(); return }
    root.querySelector('[data-evidence-stage]').classList.remove('is-failed')
    root.querySelector('[data-evidence-load]').textContent = ''
    root.querySelector('[data-evidence-retry]').hidden = true
    // 右栏先解除隐藏、先切换对照样式，再测量预览区：双列会收起页地图，可用高度随之变化。
    byValue('pane', 'b').hidden = !view.comparing
    root.querySelector('[data-evidence-grid]').classList.toggle('is-comparing', view.comparing)
    const options = {
      zoom: view.zoom, fitWidth: view.fitWidth, rotation: view.rotation, box: paneBox(),
      onDraw: scheduleCurve,
    }
    void panes.get('a').draw(view.pageA, options)
    if (view.comparing) void panes.get('b').draw(view.pageB, options)
    syncDocument()
  }

  /**
   * 用途 同步页码指示、缩放文字、对照按钮、分栏标签与页地图光标。
   * 参数 无。
   * 返回值 无。
   */
  function syncDocument() {
    const total = view.total
    view.indexNotice = reviewPDFBinding(run, fileID, total, files.length)
    const pages = issuePageList()
    const indexNotice = query('index-notice')
    indexNotice.textContent = view.indexNotice
    indexNotice.hidden = !view.indexNotice
    query('indicator').textContent = total ? reviewPageLabel(view.pageA, view.logicalLabels, total) : ''
    const fit = query('fit')
    fit.setAttribute('aria-pressed', String(view.fitWidth))
    fit.textContent = view.zoom === 1 ? (view.fitWidth ? '适应宽度' : '适应页面') : Math.round(view.zoom * 100) + '%'
    const compare = query('compare')
    compare.disabled = !pdfDocument || view.total < 2
    compare.setAttribute('aria-pressed', String(view.comparing))
    compare.textContent = view.comparing ? '退出对照' : '并排对照'
    for (const direction of [-1, 1]) {
      const jump = byValue('jump', direction)
      jump.disabled = !pages.length || !pdfDocument ||
        (direction < 0 ? view.pageA <= pages[0] : view.pageA >= pages.at(-1))
    }
    const item = selectedItem()
    for (const key of ['a', 'b']) {
      const number = key === 'a' ? view.pageA : view.pageB
      const role = !view.indexNotice && item?.pages.includes(number)
        ? (item.primaryPage === number ? ' · 主证据' : ' · 关联') : ''
      byValue('tag', key).textContent = reviewPageLabel(number, view.logicalLabels) + role
      byValue('pane', key).classList.toggle('is-indexed', key === 'a' && Boolean(role))
    }
    byValue('pane', 'b').hidden = !view.comparing
    root.querySelector('[data-evidence-grid]').classList.toggle('is-comparing', view.comparing)
    byValue('pane-step', -1).disabled = view.pageB <= 1
    byValue('pane-step', 1).disabled = view.pageB >= (view.total || 1)
    query('notice').textContent = view.notice
    renderPageMap(total, pages)
  }

  /**
   * 用途 绘制问题页分布轨道，并把当前页与选中问题的关联页标出。
   * 参数 total 为原件总页数，pages 为升序问题页。
   * 返回值 无；总页数不足两页时收起页地图。
   */
  function renderPageMap(total, pages) {
    const map = query('pagemap')
    if (!total || total < 2 || !pages.length) { map.hidden = true; map.replaceChildren(); return }
    map.hidden = false
    const related = selectedItem()?.pages ?? []
    const cursor = ((Math.min(view.pageA, total) - 1) / (total - 1)) * 100
    // 页面 CSP 禁止内联 style 属性，标记位置在插入后通过 CSSOM 写入。
    const markers = pageMapMarkers(pages, run.pageIssueCounts, total, related)
    map.innerHTML = `<div class="m8-run-pagemap-track" role="list" aria-label="问题页分布">
        <span class="m8-run-pagemap-cursor" aria-hidden="true"></span>
        ${markers.map((marker) => `<button type="button" role="listitem" class="m8-run-pagemap-dot${marker.related ? ' is-related' : ''}"
          title="${escapeHTML(marker.title)}" aria-label="${escapeHTML(marker.title)}" data-run-dot="${marker.page}"></button>`).join('')}
      </div>
      <div class="m8-run-pagemap-scale" aria-hidden="true"><span>1</span><span>${Math.round(total / 4)}</span>
        <span>${Math.round(total / 2)}</span><span>${Math.round(total * 3 / 4)}</span><span>${total}</span></div>`
    map.querySelector('.m8-run-pagemap-cursor').style.left = cursor + '%'
    map.querySelectorAll('[data-run-dot]').forEach((dot, index) => { dot.style.left = markers[index].left + '%' })
  }

  /**
   * 用途 更新批次信息条的原件摘要、解析覆盖和复核进度。
   * 参数 无。
   * 返回值 无。
   */
  function syncContext() {
    const tally = decisionTally(run.items)
    query('context').innerHTML = `
      <span>批次 <b>${escapeHTML(run.runId)}</b></span>
      <span>原件摘要 <b>${escapeHTML(run.reportSha256.slice(0, 8) || '未登记')}</b></span>
      <span>原件 <b>${run.summary.sourcePageCount}</b> 页 · 已解析 <b>${run.summary.processedPageCount}</b> 页</span>
      <span>复核进度 <b>${tally.total - tally.pending} / ${tally.total}</b></span>`
  }

  /**
   * 用途 渲染筛选标签、问题卡片列表与底部统计。
   * 参数 无，读取当前筛选与选中状态。
   * 返回值 无；列表重新渲染后恢复原滚动位置。
   */
  function renderIssues() {
    const scrollTop = list.scrollTop
    const finding = run.items.filter(item => item.itemType === 'FINDING').length
    root.querySelectorAll('[data-run-tab]').forEach((tab) => {
      const active = tab.dataset.runTab === view.filters.tab
      tab.classList.toggle('active', active)
      tab.setAttribute('aria-selected', String(active))
      tab.tabIndex = active ? 0 : -1
      tab.querySelector('b').textContent = tab.dataset.runTab === 'finding' ? finding : run.items.length - finding
    })
    byValue('filter', 'decision').innerHTML = decisionFilters.map((state) => `<button type="button"
        class="m8-run-chip small${view.filters.decision === state ? ' on' : ''}" aria-pressed="${view.filters.decision === state}" data-run-decision="${state}">${state === 'ALL' ? '全部状态' : state === 'PENDING' ? '待复核' : decisionLabels[state]}</button>`).join('') +
      `<label class="m8-run-switch"><input type="checkbox" data-run-current-only ${view.filters.currentPageOnly ? 'checked' : ''}>
        <span class="m8-run-switch-track" aria-hidden="true"></span>仅看当前页</label>`
    const visible = filterItems(run.items, view.filters)
    const shown = visible.length ? `<ul class="m8-run-cards">${visible.map((item) => runCard(item, view)).join('')}</ul>`
      : run.items.length ? `<div class="m8-run-empty"><p>${view.filters.decision === 'PENDING'
        ? '当前筛选范围内没有待复核条目。' : '当前筛选条件下没有条目。'}</p>
        <button type="button" class="text-button" data-run-clear-filters>清除筛选</button></div>`
        : `<div class="m8-run-empty"><p>本批次暂无可判定条目。</p><p class="muted">如果报告尚未审核，请在报告详情触发智能审核后再查看结果。</p></div>`
    list.innerHTML = shown + `<p class="m8-run-list-hint">${view.filters.currentPageOnly ? `仅第 ${view.filters.page} 页 · ` : '共 '}${visible.length} 条</p>`
    list.scrollTop = scrollTop
    syncReviewBar(visible)
    const tally = decisionTally(run.items)
    const ready = tally.confirmed > 0
    query('tally').innerHTML = `<span>已确认 <b class="ok">${tally.confirmed}</b></span><span>已驳回 <b>${tally.dismissed}</b></span>
      <span>待复核 <b class="pending">${tally.pending}</b></span>
      <span class="m8-run-tally-note">判定结果逐条写入审核批次，原始 AI 产物不会被修改。</span>
      <button type="button" class="button primary" data-run-draft ${ready ? '' : 'disabled'}>整理补正意见${ready ? ` · ${tally.confirmed}` : ''}</button>`
    syncContext()
    scheduleCurve()
    syncDocument()
  }

  /**
   * 用途 在批注列表底部固定连续复核操作，并显示选中位置和相邻的保存错误。
   * 参数 visible 为筛选后可继续查看的问题列表。
   * 返回值 无，当前没有选中可见问题时隐藏操作栏。
   */
  function syncReviewBar(visible) {
    const index = visible.findIndex(item => item.itemId === view.selected)
    const current = index !== -1
    query('review-bar').hidden = !current
    query('review-position').textContent = current ? `第 ${index + 1} / ${visible.length} 条` : ''
    const button = query('decide-next')
    button.disabled = Boolean(view.pending)
    button.textContent = current && view.pending === view.selected ? '正在保存…' : '确认并下一条'
    query('decision-error').textContent = view.decisionError?.itemId === view.selected
      ? view.decisionError.message : ''
  }

  /**
   * 用途 跳转到指定物理页，并同步筛选条上的当前页。
   * 参数 page 为目标 PDF 物理页号。
   * 返回值 无。
   */
  function goTo(page) {
    if (!Number.isInteger(page) || page < 1 || page > view.total) return
    if (!selectedItem()?.pages.includes(page)) view.selected = ''
    if (view.comparing && page === view.pageB) view.pageB = view.pageA
    view.pageA = page
    view.filters.page = page
    stage.scrollTo(0, 0)
    drawPanes()
    renderIssues()
  }

  /**
   * 用途 选中问题并同步左侧页码；跨页问题自动进入并排对照。
   * 参数 item 为问题项，keepPage 为连续复核保留的当前证据页，可省略。
   * 返回值 无。
   */
  function select(item, keepPage) {
    view.selected = item.itemId
    if (!view.total || view.indexNotice) { renderIssues(); return }
    const { page, comparePage } = reviewPagePair(item, keepPage, view.pageA, view.total)
    view.pageA = view.filters.page = page
    view.comparing = comparePage !== null
    if (view.comparing) view.pageB = comparePage
    if (item.pages.length) stage.scrollTo(0, 0)
    drawPanes()
    renderIssues()
    showSelectedIssue()
  }

  /**
   * 用途 在右侧列表中露出当前审核记录，避免滚动整页或原件区。
   * 参数 无，读取已展开记录的标题。
   * 返回值 无，没有可见记录时保持当前位置。
   */
  function showSelectedIssue() {
    const title = list.querySelector('[aria-current="true"] [data-run-card-title]')
    if (title) revealIn(list, title)
    scheduleCurve()
  }

  /**
   * 用途 从问题页定位到对应审核记录，同时更新原件与右侧选中状态。
   * 参数 page 为问题对应的物理页。
   * 返回值 无；没有匹配记录时不改变选择。
   */
  function selectIssuePage(page) {
    const item = reviewIssueOnPage(reviewCandidates(), page, view.selected)
    if (item) select(item, page)
  }

  /**
   * 用途 在问题页序列中跳到相邻问题页，跳过无问题的原始记录页。
   * 参数 direction 为向前或向后。
   * 返回值 无。
   */
  function jumpIssue(direction) {
    const next = neighborPage(issuePageList(), view.pageA, direction)
    if (next === null) {
      view.notice = direction === 1 ? '已经是最后一个问题页。' : '已经是第一个问题页。'
      syncDocument()
      return
    }
    view.notice = ''
    selectIssuePage(next)
  }

  /**
   * 用途 切换并排对照；手动开启且当前问题不跨页时，右栏默认落在左栏的下一页。
   * 参数 无。
   * 返回值 无。
   */
  function toggleCompare() {
    if (!view.comparing && (selectedItem()?.pages.length ?? 0) < 2) {
      view.pageB = view.pageA < view.total ? view.pageA + 1 : Math.max(1, view.pageA - 1)
    }
    view.comparing = !view.comparing
    drawPanes()
  }

  /**
   * 用途 打开当前附件并建立两栏渲染器。
   * 参数 id 为当前报告的附件标识。
   * 返回值 打开任务。
   */
  async function openFile(id) {
    closeDocument()
    const own = revision
    syncDocument()
    renderIssues()
    root.querySelector('[data-evidence-load]').textContent = '正在读取 PDF 原件…'
    root.querySelector('[data-evidence-retry]').hidden = true
    try {
      const loaded = await openDocument(id, urlFor)
      if (own !== revision) { void loaded.task.destroy().catch(() => {}); return }
      task = loaded.task
      pdfDocument = loaded.document
      view.total = pdfDocument.numPages
      view.indexNotice = reviewPDFBinding(run, id, view.total, files.length)
      if (!view.indexNotice) view.logicalLabels = new Map(run.pageLabels)
      for (const key of ['a', 'b']) {
        panes.get(key)?.cancel()
        const host = byValue('pane', key).querySelector('[data-evidence-canvas]')
        host.replaceChildren()
        panes.set(key, paneRenderer({ get document() { return pdfDocument } }, host,
          (message) => { if (key === 'a') root.querySelector('[data-evidence-load]').textContent = message }, fail))
      }
      view.pageA = Math.min(view.pageA, view.total)
      view.pageB = Math.min(view.pageB, view.total)
      // 先同步页地图等随总页数出现的区块，再按最终布局测量预览区并绘制。
      syncDocument()
      drawPanes()
      renderIssues()
      void loadPDFPageLabels(loaded.document, own)
    } catch (error) {
      if (own === revision) fail(error)
    }
  }

  /**
   * 用途 加载 PDF 内嵌逻辑页标签，匹配附件的审核批次映射优先。
   * 参数 document 为当前 PDF 文档，own 为附件加载代次。
   * 返回值 加载任务；标签缺失时保留已有映射。
   */
  async function loadPDFPageLabels(document, own) {
    const embedded = await document.getPageLabels().catch(() => null)
    if (own !== revision || !embedded) return
    view.logicalLabels = new Map([...readPageLabels(embedded), ...view.logicalLabels])
    syncDocument()
    renderIssues()
  }

  /**
   * 用途 保存单条问题的人工判定并同步本地状态。
   * 参数 item 为目标问题，decision 为监管员判定，advance 为真时保存成功后推进复核。
   * 返回值 保存任务。
   */
  async function saveDecision(item, decision, advance = false) {
    if (view.pending) return
    const scope = { ...view.filters }
    const restoreFocus = document.activeElement?.matches('[data-run-decide-next], [data-run-decide]')
    view.pending = item.itemId
    view.decisionError = null
    query('feedback').textContent = ''
    renderIssues()
    try {
      const record = await decide(run.runId, item.itemId, decision)
      if (events.signal.aborted) return
      run.items = applyDecision(run.items, item.itemId, record)
    } catch (error) {
      if (events.signal.aborted) return
      const message = error.status === 403 || error.status === 404
        ? '未能保存判定，请核对当前账号的权限或审核批次状态。'
        : '保存判定失败，请重试。' + (error.message || '')
      view.decisionError = { itemId: item.itemId, message }
    } finally {
      view.pending = ''
    }
    const sameScope = view.selected === item.itemId &&
      Object.keys(scope).every(key => scope[key] === view.filters[key])
    const savedHere = sameScope && !view.decisionError
    const advanceNow = advance && savedHere
    const next = advanceNow ? nextUnreviewedItem(run.items, item.itemId, scope) : undefined
    if (next) {
      view.filters.decision = 'PENDING'
      select(next, scope.currentPageOnly ? scope.page : undefined)
    } else {
      if (savedHere && !filterItems([selectedItem()], scope).length) {
        view.selected = ''
        drawPanes()
      }
      renderIssues()
    }
    if (advanceNow) query('feedback').textContent = next
      ? '已确认，已进入下一条。' : '已确认，当前筛选范围内没有其他待复核条目。'
    const action = advance ? '[data-run-decide-next]' : `[data-run-decide="${decision}"]`
    restoreReviewPosition(next, sameScope && restoreFocus, action)
  }

  /**
   * 用途 保存后显示下一条批注，并在重绘拆除原控件时恢复审核焦点。
   * 参数 next 为待打开的问题，restoreFocus 表示是否可接回焦点，action 为原判定控件选择器。
   * 返回值 无。
   */
  function restoreReviewPosition(next, restoreFocus, action) {
    const card = list.querySelector('[aria-current="true"]')
    if (next && card) revealIn(list, card.querySelector('[data-run-card-title]'))
    if (!restoreFocus || ![document.body, query('decide-next')].includes(document.activeElement)) return
    const target = next ? card : card && root.querySelector(action)
    if (target) target.focus({ preventScroll: true })
  }

  /**
   * 用途 打开或关闭补正意见草稿抽屉，并按已确认条目生成全文。
   * 参数 open 为真表示打开并聚焦正文。
   * 返回值 无。
   */
  function toggleDraft(open) {
    const drawer = query('drawer')
    query('scrim').hidden = !open
    drawer.hidden = !open
    if (!open) return
    const tally = decisionTally(run.items)
    query('draft-summary').textContent = `自动汇总 ${tally.confirmed} 条已确认问题`
    query('draft-text').value = correctionDraft(run.items, reportTitle)
    view.copied = ''
    query('copied').textContent = '复制后可直接粘贴到报告退回意见。'
    query('draft-text').focus()
  }

  /**
   * 用途 把整理好的补正意见复制到剪贴板，供粘贴到案件办理意见。
   * 参数 无。
   * 返回值 复制任务。
   */
  async function copyDraft() {
    view.copied = ''
    try {
      await navigator.clipboard.writeText(correctionDraft(run.items, reportTitle))
      view.copied = '已复制'
    } catch {
      view.copied = '复制失败，请手动选中文本'
    }
    query('copied').textContent = view.copied
  }

  /**
   * 用途 让工作台高度贴合当前视口，原件区在固定高度内滚动而不拉长页面。
   * 参数 无。
   * 返回值 无。
   */
  function sizeGrid() {
    if (view.focused) return
    const top = grid.getBoundingClientRect().top + window.scrollY
    grid.style.height = Math.round(Math.min(1400, Math.max(520, window.innerHeight - top - 24))) + 'px'
  }

  /**
   * 用途 切换覆盖视口的复核模式，沿用同一个报告、批注和 PDF 阅读状态。
   * 参数 enabled 为真时进入全屏复核。
   * 返回值 无。
   */
  function setFocusMode(enabled) {
    view.focused = enabled
    const button = query('focus')
    workbench.classList.toggle('is-focused', enabled)
    if (enabled) {
      workbench.setAttribute('role', 'dialog')
      workbench.setAttribute('aria-modal', 'true')
      workbench.setAttribute('aria-label', '全屏复核')
    } else {
      workbench.removeAttribute('role')
      workbench.removeAttribute('aria-modal')
      workbench.removeAttribute('aria-label')
    }
    query('focus-title').hidden = !enabled || !reportTitle
    query('focus-title').textContent = reportTitle
    button.setAttribute('aria-pressed', String(enabled))
    button.textContent = enabled ? '退出全屏' : '全屏复核'
    query('escape').textContent = enabled ? 'Esc 退出全屏' : 'Esc 退出对照'
    if (enabled) grid.style.removeProperty('height')
    else sizeGrid()
    button.focus({ preventScroll: true })
    scheduleLayout()
  }

  /**
   * 用途 调整批注栏宽度，并公开分隔线当前值和可调整范围。
   * 参数 width 为期望的批注宽度（像素），省略时只同步无障碍状态。
   * 返回值 无。
   */
  function sizeSplit(width) {
    if (!split.offsetWidth) return
    const min = 300
    const max = Math.max(min, grid.clientWidth - split.offsetWidth - 420)
    if (width !== undefined) {
      grid.style.setProperty('--m8-notes-width', Math.round(Math.max(min, Math.min(max, width))) + 'px')
    }
    const actual = Math.round(notes.getBoundingClientRect().width)
    split.setAttribute('aria-valuemax', max)
    split.setAttribute('aria-valuenow', actual)
    split.setAttribute('aria-valuetext', `批注栏 ${actual} 像素`)
  }

  /**
   * 用途 在布局稳定后重绘原件，拖动期间只更新分栏和索引线位置。
   * 参数 无。
   * 返回值 无，布局更新安排在下一帧。
   */
  function scheduleLayout() {
    cancelAnimationFrame(resizeFrame)
    resizeFrame = requestAnimationFrame(() => {
      sizeGrid()
      sizeSplit()
      if (drag) scheduleCurve()
      else if (pdfDocument) drawPanes()
    })
  }

  split.addEventListener('pointerdown', (event) => {
    if (!event.isPrimary || event.button !== 0) return
    drag = { id: event.pointerId, x: event.clientX, width: notes.getBoundingClientRect().width }
    split.setPointerCapture(event.pointerId)
    grid.classList.add('is-resizing')
    split.focus({ preventScroll: true })
    event.preventDefault()
  }, { signal: events.signal })
  split.addEventListener('pointermove', (event) => {
    if (drag?.id !== event.pointerId) return
    sizeSplit(drag.width + drag.x - event.clientX)
    scheduleCurve()
  }, { signal: events.signal })
  split.addEventListener('lostpointercapture', (event) => {
    if (drag?.id !== event.pointerId) return
    drag = null
    grid.classList.remove('is-resizing')
    scheduleLayout()
  }, { signal: events.signal })
  split.addEventListener('keydown', (event) => {
    const width = notes.getBoundingClientRect().width
    const steps = { ArrowLeft: width + 24, ArrowRight: width - 24, Home: 0, End: grid.clientWidth }
    if (!Object.hasOwn(steps, event.key)) return
    event.preventDefault()
    event.stopPropagation()
    sizeSplit(steps[event.key])
    scheduleLayout()
  }, { signal: events.signal })
  stage.addEventListener('scroll', scheduleCurve, { passive: true, signal: events.signal })
  list.addEventListener('scroll', scheduleCurve, { passive: true, signal: events.signal })

  root.addEventListener('click', (event) => {
    const button = event.target.closest('button')
    if (button && button.disabled) return
    if (!button) {
      const card = event.target.closest('[data-run-item]')
      if (card) select(run.items.find(item => item.itemId === card.dataset.runItem))
      return
    }
    if (button.hasAttribute('data-evidence-retry') && fileID) void openFile(fileID)
    else if (button.hasAttribute('data-run-zoom')) {
      const index = zoomSteps.indexOf(view.zoom)
      const next = zoomSteps[Math.min(zoomSteps.length - 1, Math.max(0, (index < 0 ? 2 : index) + Number(button.dataset.runZoom)))]
      view.zoom = next
      drawPanes()
    } else if (button.hasAttribute('data-run-fit')) {
      view.fitWidth = !view.fitWidth
      view.zoom = 1
      drawPanes()
    } else if (button.hasAttribute('data-run-rotate')) { view.rotation = (view.rotation + 90) % 360; drawPanes() }
    else if (button.dataset.runJump) jumpIssue(Number(button.dataset.runJump))
    else if (button.hasAttribute('data-run-compare')) toggleCompare()
    else if (button.hasAttribute('data-run-focus')) setFocusMode(!view.focused)
    else if (button.dataset.runPaneStep) {
      view.pageB = Math.min(Math.max(1, view.pageB + Number(button.dataset.runPaneStep)), view.total || 1)
      drawPanes()
    } else if (button.dataset.runDot) selectIssuePage(Number(button.dataset.runDot))
    else if (button.dataset.runPage) {
      const card = button.closest('[data-run-item]')
      const item = run.items.find(entry => entry.itemId === card.dataset.runItem)
      select(item, Number(button.dataset.runPage))
    }
    else if (button.hasAttribute('data-run-locate')) select(selectedItem())
    else if (button.hasAttribute('data-run-return-to-item')) showSelectedIssue()
    else if (button.hasAttribute('data-run-decide-next')) void saveDecision(selectedItem(), 'CONFIRMED', true)
    else if (button.dataset.runDecide) void saveDecision(selectedItem(), button.dataset.runDecide)
    else if (button.dataset.runTab) { view.filters.tab = button.dataset.runTab; renderIssues() }
    else if (button.dataset.runDecision) { view.filters.decision = button.dataset.runDecision; renderIssues() }
    else if (button.hasAttribute('data-run-clear-filters')) {
      view.filters = { ...view.filters, decision: 'ALL', currentPageOnly: false }
      renderIssues()
    } else if (button.hasAttribute('data-run-draft')) toggleDraft(true)
    else if (button.hasAttribute('data-run-drawer-close') || button.hasAttribute('data-run-scrim')) toggleDraft(false)
    else if (button.hasAttribute('data-run-copy')) void copyDraft()
  }, { signal: events.signal })

  root.addEventListener('change', (event) => {
    const input = event.target
    if (input.matches('[data-run-current-only]')) {
      view.filters.currentPageOnly = input.checked
      renderIssues()
    } else if (input.matches('[data-evidence-files] select') && files.some(file => file.id === input.value)) {
      fileID = input.value
      view.pageA = 1
      void openFile(fileID)
    }
  }, { signal: events.signal })

  /**
   * 用途 全屏复核时把 Tab 焦点留在当前复核界面或打开的草稿抽屉内。
   * 参数 event 为当前键盘事件。
   * 返回值 无。
   */
  function keepReviewFocus(event) {
    const drawer = query('drawer')
    const scope = drawer.hidden ? workbench : drawer
    const controls = [...scope.querySelectorAll('button, select, textarea, [tabindex="0"]')]
      .filter(element => element.tabIndex >= 0 && !element.disabled && element.getClientRects().length)
    const first = controls[0], last = controls.at(-1)
    if (!first) return
    const active = document.activeElement
    if (controls.includes(active) && active !== (event.shiftKey ? first : last)) return
    event.preventDefault()
    const target = event.shiftKey ? last : first
    target.focus({ preventScroll: true })
  }

  /**
   * 用途 处理阅读器翻页键及全屏复核和对照的退出。
   * 参数 event 为键盘事件，输入控件保留文字和选择操作。
   * 返回值 无。
   */
  function onKeydown(event) {
    if (!root.isConnected) return
    if (view.focused && event.key === 'Tab') { keepReviewFocus(event); return }
    // Esc 无论焦点在哪都要能关掉草稿抽屉。
    if (event.key === 'Escape') {
      if (!query('drawer').hidden) toggleDraft(false)
      else if (view.focused) setFocusMode(false)
      else if (view.comparing) { view.comparing = false; drawPanes() }
      else return
      event.preventDefault()
      return
    }
    const target = event.target
    if (target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)) return
    if (event.key === 'ArrowRight') goTo(view.pageA + 1)
    else if (event.key === 'ArrowLeft') goTo(view.pageA - 1)
    else if (event.key === 'j' || event.key === 'J') jumpIssue(1)
    else if (event.key === 'k' || event.key === 'K') jumpIssue(-1)
    else return
    event.preventDefault()
  }
  document.addEventListener('keydown', onKeydown, { signal: events.signal })

  const filesLabel = root.querySelector('[data-evidence-files]')
  if (files.length > 1) {
    const select = filesLabel.querySelector('select')
    for (const file of files) select.add(new Option(file.fileName, file.id))
    select.value = fileID
    filesLabel.hidden = false
  }
  renderIssues()
  syncDocument()
  sizeGrid()
  sizeSplit()
  if (fileID) void openFile(fileID)
  else root.querySelector('[data-evidence-load]').textContent = '当前报告没有可预览的 PDF 正文，请先在报告详情上传测评报告。'
  const observer = new ResizeObserver(scheduleLayout)
  observer.observe(root)
  observer.observe(stage)
  window.addEventListener('resize', scheduleLayout, { signal: events.signal })
  return () => {
    observer.disconnect()
    events.abort()
    cancelAnimationFrame(resizeFrame)
    cancelAnimationFrame(curveFrame)
    closeDocument()
  }
}

/**
 * 用途 使用同源 PDF.js 读取报告正文并管理单页画布（无审核结果时的原件浏览）。
 * 参数 root 为工作台节点，urlFor 生成当前报告的附件下载地址，onAuthError 接收会话错误。
 * 返回值 支持打开、翻页、缩放和销毁的预览控制器。
 */
function pdfPreview(root, urlFor, onAuthError) {
  let task, pdfDocument, painting
  let revision = 0, frame = 0, page = 1, zoom = 1
  const query = (name) => root.querySelector('[data-evidence-' + name + ']')

  /**
   * 用途 释放当前 PDF 的工作线程并使未完成任务过期。
   * 参数 无。
   * 返回值 无。
   */
  function close() {
    revision++
    frame++
    painting?.cancel()
    // 离开工作台时的主动取消无须提示用户。
    void task?.destroy().catch(() => {})
    task = pdfDocument = painting = null
  }

  /**
   * 用途 同步当前页码、总页数和可用的翻页操作。
   * 参数 无。
   * 返回值 无。
   */
  function syncControls() {
    const number = query('number')
    number.disabled = !pdfDocument
    number.value = page
    number.max = pdfDocument?.numPages ?? 1
    query('total').textContent = pdfDocument?.numPages ?? '—'
    root.querySelector('[data-evidence-step="-1"]').disabled = !pdfDocument || page === 1
    root.querySelector('[data-evidence-step="1"]').disabled = !pdfDocument || page === pdfDocument.numPages
  }

  /**
   * 用途 处理原件读取失败并保留现有会话错误处理。
   * 参数 error 为 PDF 请求或渲染返回的错误。
   * 返回值 无。
   */
  function fail(error) {
    if (error?.status === 401 || error?.status === 403) {
      onAuthError(error.status)
      return
    }
    query('canvas').replaceChildren()
    query('load').textContent = pdfFailureText(error) + ' 可重试或从报告详情下载。'
    query('retry').hidden = false
  }

  /**
   * 用途 按预览区可用宽高整页绘制指定物理页，并防止旧页面回填。
   * 参数 value 为用户输入或导航计算的物理页。
   * 返回值 单页渲染任务。
   */
  async function draw(value) {
    if (!pdfDocument) return
    if (!Number.isInteger(value) || value < 1 || value > pdfDocument.numPages) {
      syncControls()
      return
    }
    const own = ++frame
    painting?.cancel()
    page = value
    syncControls()
    query('load').textContent = '正在渲染第 ' + page + ' 页…'
    query('retry').hidden = true
    try {
      const source = await pdfDocument.getPage(value)
      if (own !== frame) return
      const canvas = root.ownerDocument.createElement('canvas')
      const size = source.getViewport({ scale: 1 })
      const stage = query('stage')
      const style = getComputedStyle(stage)
      const box = {
        width: Math.max(240, stage.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)),
        height: Math.max(320, stage.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom) - 2),
      }
      const viewport = source.getViewport({ scale: fitPageSize({ box, page: size, zoom }).scale })
      canvas.setAttribute('role', 'img')
      canvas.setAttribute('aria-label', '报告 PDF 第 ' + value + ' 页')
      painting = renderPDFCanvas(source, canvas, viewport)
      await painting.promise
      if (own !== frame) return
      query('canvas').replaceChildren(canvas)
      query('load').textContent = ''
    } catch (error) {
      if (own === frame && error?.name !== 'RenderingCancelledException') fail(error)
    }
  }

  /**
   * 用途 按需加载 PDF.js 并打开当前报告的已授权附件。
   * 参数 id 为当前报告的附件标识。
   * 返回值 PDF 原件加载任务。
   */
  async function open(id) {
    close()
    page = 1
    const own = revision
    syncControls()
    query('canvas').replaceChildren()
    query('retry').hidden = true
    query('load').textContent = '正在读取 PDF 原件…'

    try {
      const loaded = await openDocument(id, urlFor)
      if (own !== revision) { void loaded.task.destroy().catch(() => {}); return }
      task = loaded.task
      pdfDocument = loaded.document
      await draw(1)
    } catch (error) {
      if (own === revision) fail(error)
    }
  }
  /**
   * 用途 设置缩放倍率并重绘当前页；0 表示恢复"整页适应"，±1 为在当前基础上增减。
   * 参数 value 为 -1、0 或 1。
   * 返回值 无。
   */
  function setZoom(value) {
    zoom = value === 0 ? 1 : Math.min(3, Math.max(0.5, zoom + value * 0.25))
    if (pdfDocument) void draw(page)
  }
  return { open, draw, close, setZoom, get page() { return page } }
}

/**
 * 用途 将双栏证据工作台挂载到当前已授权报告的内容区。
 * 参数 root 为内容节点，files 为正文 PDF，urlFor 为附件地址生成器，onAuthError 为会话错误处理，
 *        run 为已解析的审核批次（无结果时为空），runNotice 为无结果说明，reportTitle 用于补正草稿，
 *        decide 保存人工判定并返回判定记录。
 * 返回值 页面切换时用于释放 PDF、监听器和示例状态的清理函数。
 */
export function mountEvidenceWorkspace(root, options) {
  const { files, urlFor, onAuthError, run, runNotice = '', reportTitle = '', decide } = options
  const example = { page: 88, category: 'finding', selected: 'score', decisions: new Map() }
  const pdf = pdfPreview(root, urlFor, onAuthError)
  const events = new AbortController()
  let showExample = false
  let fileID = files.find(file => file.id === run?.attachmentId)?.id ?? files.at(-1)?.id
  let runView, observer

  /**
   * 用途 让预览区高度贴合当前视口，并把示例样张按 A4 比例整页放入预览区；双列时两张样张平分宽度。
   * 参数 无，读取工作台当前的预览区节点。
   * 返回值 无，预览区不存在时不做任何处理。
   */
  function sizeStage() {
    const stage = root.querySelector('[data-evidence-stage]')
    if (!stage || run) return
    const top = stage.getBoundingClientRect().top + window.scrollY
    stage.style.height = Math.round(Math.min(1400, Math.max(420, window.innerHeight - top - 24))) + 'px'
    if (!showExample) return
    const style = getComputedStyle(stage)
    const paperB = root.querySelector('[data-evidence-paper="b"]')
    const pair = Boolean(paperB && !paperB.hidden)
    const width = stage.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)
    const box = {
      width: pair ? (width - 16) / 2 : width,
      height: stage.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom) - 2,
    }
    const paper = fitPageSize({ box, page: { width: 210, height: 297 } })
    stage.style.setProperty('--page-w', Math.round(paper.width) + 'px')
    stage.style.setProperty('--page-h', Math.round(paper.height) + 'px')
  }

  function paint() {
    pdf.close()
    runView?.()
    runView = undefined
    if (run) {
      root.innerHTML = runMarkup(run, files.length > 0)
      runView = mountRunWorkspace(root, { ...options, initialFileID: fileID })
      return
    }
    root.innerHTML = evidenceMarkup({ example: showExample, hasPDF: files.length > 0, notice: runNotice })
    sizeStage()
    if (showExample) {
      updateExample(root, example, sizeStage)
      return
    }
    if (!fileID) return
    const label = root.querySelector('[data-evidence-files]')
    const select = label.querySelector('select')
    for (const file of files) select.add(new Option(file.fileName, file.id))
    select.value = fileID
    label.hidden = false
    void pdf.open(fileID)
  }

  // 真实结果工作台自带监听；以下只处理示例与无结果的原件浏览。
  root.addEventListener('click', (event) => {
    const button = event.target.closest('button')
    if (!button || button.disabled || run) return
    if (button.matches('[data-evidence-example], [data-evidence-original]')) {
      showExample = button.hasAttribute('data-evidence-example')
      paint()
      root.querySelector(showExample ? '[data-evidence-original]' : '[data-evidence-example]')?.focus()
    } else if (showExample) {
      if (button.hasAttribute('data-evidence-anchor')) {
        root.querySelector(`[data-evidence-page="${example.page}"]`)?.focus()
      } else if (button.hasAttribute('data-evidence-draft')) showDraft(root, example, true)
      else if (applyExampleClick(example, button)) {
        updateExample(root, example, sizeStage)
        if (!button.isConnected) {
          const attribute = [...button.attributes].find(({ name }) => name.startsWith('data-evidence-'))
          root.querySelector(`[${attribute.name}="${CSS.escape(attribute.value)}"]`)?.focus()
        }
      }
    } else if (button.hasAttribute('data-evidence-retry') && fileID) void pdf.open(fileID)
    else if (button.hasAttribute('data-evidence-zoom')) pdf.setZoom(Number(button.dataset.evidenceZoom))
    else if (button.dataset.evidenceStep) void pdf.draw(pdf.page + Number(button.dataset.evidenceStep))
  }, { signal: events.signal })

  root.addEventListener('change', (event) => {
    const input = event.target
    if (run) return
    if (input.matches('[data-evidence-number]')) {
      const page = input.valueAsNumber
      if (!showExample) void pdf.draw(page)
      else {
        if (Number.isInteger(page) && page >= 1 && page <= 486) example.page = page
        updateExample(root, example, sizeStage)
      }
    } else if (input.matches('[data-evidence-files] select') && files.some((file) => file.id === input.value)) {
      fileID = input.value
      void pdf.open(fileID)
    }
  }, { signal: events.signal })

  paint()
  observer = new ResizeObserver(() => {
    sizeStage()
    if (showExample) paintCurve(root)
  })
  observer.observe(root)
  window.addEventListener('resize', sizeStage, { signal: events.signal })
  return () => {
    observer.disconnect()
    events.abort()
    pdf.close()
    runView?.()
  }
}
