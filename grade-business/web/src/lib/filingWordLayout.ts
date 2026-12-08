import type { Options } from 'docx-preview'
import { containsWordQuote, wordCitationPictureIndex, wordLayoutParagraphIndex } from './filingReviewEvidence.ts'
import type { FilingTextDocument } from './filingReviewEvidence.ts'

export type WordLayoutCitation = {
  document?: FilingTextDocument
  paragraph: number
  quote?: string
  pictureName?: string
  wordCell?: { table: number; row: number; column: number }
}

const symbolAttribute = 'data-word-layout-symbol'
const legacyCheckboxText = /([\uf030\uf052\uf0a3])/u

/**
 * 用途 将 Word 的已知勾选符号交给预览绘制，并保留定位使用的状态。
 * 参数 value 是节点描述，render 是默认构造方法，legacy 表示旧版 DOC 转换结果。
 * 返回值 已知勾选符号为可访问的复选框图形，其他符号保留原渲染。
 */
export function wordLayoutRenderElement(value: Parameters<Options['h']>[0], render: Options['h'], legacy = false) {
  if (legacy && typeof value === 'string' && legacyCheckboxText.test(value)) {
    const children = value.split(legacyCheckboxText).map((part, index) =>
      index % 2 === 0 ? part : wordLayoutCheckbox(render({ tagName: 'span' }), part === '\uf052' ? '☑' : '□'))
    return render({ tagName: 'span', children })
  }
  const node = render(value)
  // docx-preview 的普通 Word 文本使用有命名空间的 run，w:sym 另生成字体 span。
  if (typeof value === 'object' && 'tagName' in value && value.tagName === 'span' &&
    value.ns === undefined && typeof value.style === 'object' && value.style.fontFamily) {
    const code = node.textContent?.codePointAt(0) ?? 0
    const family = value.style.fontFamily.trim().replace(/^['"]|['"]$/gu, '').toLowerCase()
    const wingdings = family === 'wingdings 2'
    const checked = code === 0x0052 || code === 0xf052
    const unchecked = [0x0030, 0xf030, 0x00a3, 0xf0a3].includes(code)
    const checkbox = wingdings && checked ? '☑' : wingdings && unchecked ? '□' : ''
    return wordLayoutCheckbox(node, checkbox)
  }
  return node
}

/**
 * 用途 标记勾选框供浏览器绘制，并给屏幕阅读器提供可辨认的状态。
 * 参数 node 为渲染器生成的跨度节点，checkbox 为空时仅登记一个未知 Word 符号。
 * 返回值 已写入定位符号和可访问状态的节点。
 */
function wordLayoutCheckbox(node: Node, checkbox: '' | '☑' | '□') {
  const symbol = node as HTMLSpanElement
  symbol.setAttribute(symbolAttribute, checkbox)
  if (checkbox) {
    symbol.textContent = ''
    symbol.style.removeProperty('font-family')
    symbol.setAttribute('role', 'img')
    symbol.setAttribute('aria-label', checkbox === '☑' ? '已勾选' : '未勾选')
  }
  return symbol
}

/**
 * 用途 取与后端正文提取口径一致的版式文字，保留正文文字自身包含的符号。
 * 参数 paragraph 为 iframe 内渲染的正文或表格段落。
 * 返回值 用于定位的文字，按后端口径识别复选框并忽略其他 w:sym 字形。
 */
export function wordLayoutParagraphText(paragraph: HTMLElement) {
  const selector = `[${symbolAttribute}]`
  if (!paragraph.querySelector(selector)) return paragraph.textContent ?? ''
  const copy = paragraph.cloneNode(true) as HTMLElement
  copy.querySelectorAll(selector).forEach(symbol => symbol.replaceWith(symbol.getAttribute(symbolAttribute) ?? ''))
  return copy.textContent ?? ''
}

/**
 * 用途 按 Word 网格坐标找到含跨行、跨列合并的实际预览单元格。
 * 参数 rows、row、column 为渲染表格各行及从 1 起算的原件行列。
 * 返回值 对应实体值格，目标没有渲染时为空。
 */
export function wordLayoutGridCell<T extends { colSpan: number; rowSpan: number }>(
  rows: ArrayLike<{ cells: ArrayLike<T> }>, row: number, column: number,
) {
  const occupied: { cell: T; through: number }[] = []
  for (let y = 1; y <= row; y++) {
    const current = rows[y - 1]
    if (!current) return
    let x = 1
    for (const cell of Array.from(current.cells)) {
      while ((occupied[x]?.through ?? 0) >= y) x++
      const width = Math.max(1, cell.colSpan)
      const through = cell.rowSpan === 0 ? rows.length : y + Math.max(1, cell.rowSpan) - 1
      for (let offset = 0; offset < width; offset++) occupied[x + offset] = { cell, through }
      x += width
    }
  }
  return (occupied[column]?.through ?? 0) >= row ? occupied[column]?.cell : undefined
}

/**
 * 用途 绑定原件书签段号及正文顶层表格的物理单元格位置。
 * 参数 page 为 Word 渲染结果，prefix 为原件预览返回的书签前缀。
 * 返回值 无，坐标随版式 DOM 一起进入预览框。
 */
export function markWordLayoutAnchors(page: HTMLElement, prefix: string) {
  if (/^filing_review_[a-f0-9]{16}_$/.test(prefix)) {
    for (const marker of page.querySelectorAll<HTMLElement>(`[id^="${prefix}"]`)) {
      const paragraph = marker.closest('p')
      const number = marker.id.slice(prefix.length)
      if (paragraph && /^[1-9]\d*$/u.test(number)) paragraph.dataset.paragraphIndex = number
    }
  }
  const tables = page.querySelectorAll<HTMLTableElement>('section.docx > article > table')
  tables.forEach((table, tableIndex) => Array.from(table.rows).forEach((row, rowIndex) => {
    let column = 1
    for (const cell of Array.from(row.cells)) {
      // 跳过渲染器为 gridBefore/gridAfter 补出的占位格，沿用 Go 的原表格列口径。
      if (!cell.childElementCount && cell.style.border === 'none') continue
      cell.dataset.table = String(tableIndex + 1)
      cell.dataset.row = String(rowIndex + 1)
      cell.dataset.column = String(column)
      column += cell.colSpan
    }
  }))
}

/**
 * 用途 在当前 Word 版式上高亮实际节点并滚动到视口中间。
 * 参数 content 为原文预览 DOM，citation 为批注出处，convertedLegacy 表示旧 DOC 转换版式。
 * 返回值 已加红框的段落、单元格或图片。缺少可辨认的出处时为空。
 */
export function revealWordLayoutCitation(content: Document, citation?: WordLayoutCitation, convertedLegacy = false) {
  content.querySelector('[data-word-layout-citation]')?.removeAttribute('data-word-layout-citation')
  if (!citation) return
  const anchor = wordLayoutCitationElement(content, citation, convertedLegacy)
  if (!anchor?.getClientRects().length) return
  anchor.dataset.wordLayoutCitation = ''
  anchor.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' })
  return anchor
}

/**
 * 用途 用 Word 节点自身的格位、段落书签或当前文档内的引文找出处。
 * 参数 content、citation、convertedLegacy 为版式 DOM、批注出处和旧 DOC 转换标志。
 * 返回值 可直接高亮的节点。出现多处相同引文且坐标无法消歧时为空。
 */
function wordLayoutCitationElement(content: Document, citation: WordLayoutCitation, convertedLegacy: boolean) {
  if (citation.pictureName) {
    const pictures = [...content.querySelectorAll<HTMLImageElement>(
      'img[data-word-picture-paragraph][data-word-picture-name]',
    )]
    const index = wordCitationPictureIndex(pictures.map(picture => ({
      paragraph: Number(picture.dataset.wordPictureParagraph), name: picture.dataset.wordPictureName ?? '',
    })), citation.paragraph, citation.pictureName)
    const picture = index === undefined ? undefined : pictures[index]
    return picture?.closest('p') ?? picture
  }

  const cell = citation.wordCell
  const quote = citation.quote?.trim()
  const physicalCell = cell ? content.querySelector<HTMLTableCellElement>(
    `[data-table="${cell.table}"][data-row="${cell.row}"][data-column="${cell.column}"]`,
  ) : undefined
  const table = physicalCell?.closest<HTMLTableElement>('table')
  const cellNode = cell && table && physicalCell?.style.display === 'none'
    ? wordLayoutGridCell(Array.from(table.rows, row => ({
        cells: Array.from(row.cells).filter(item => item.dataset.column && item.style.display !== 'none'),
      })), cell.row, cell.column)
    : physicalCell
  if (cellNode && cellNode.style.display !== 'none' && (!quote || containsWordQuote(wordLayoutParagraphText(cellNode), quote))) return cellNode

  const paragraphs = [...content.querySelectorAll<HTMLElement>('section.docx > article p')]
    .filter(paragraph => paragraph.closest<HTMLElement>('td,th')?.style.display !== 'none')
  const exact = paragraphs.flatMap((paragraph, index) =>
    paragraph.dataset.paragraphIndex === String(citation.paragraph) ? [index] : [])
  const pages = new Map<Element | null, number>([...content.querySelectorAll('section.docx')]
    .map((page, index) => [page, index]))
  const index = !quote && exact.length === 1 ? exact[0] : wordLayoutParagraphIndex(
    citation.document ?? { fileName: '', sections: [], category: '' }, citation.paragraph,
    paragraphs.map(wordLayoutParagraphText), {
      quote, anchorIndexes: exact, convertedLegacy, recoverOffset: true,
      pages: paragraphs.map(paragraph => pages.get(paragraph.closest('section.docx'))),
    })
  const paragraph = index === undefined ? undefined : paragraphs[index]
  return (cell && paragraph?.closest<HTMLElement>('td,th')) || paragraph
}
