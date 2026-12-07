import type { Options } from 'docx-preview'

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
