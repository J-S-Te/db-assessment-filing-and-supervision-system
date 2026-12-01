/**
 * 用途 把 Word 表格图片放回所属单元格的文档流，保留图片内容和方向。
 * 参数 page 为 docx-preview 渲染后、装入预览框前的版式。
 * 返回值 无。
 */
export function prepareWordCellPictures(page: HTMLElement) {
  const pictures = page.querySelectorAll<HTMLImageElement | SVGSVGElement>(
    'td img, th img, td svg:has(> image), th svg:has(> image)',
  )
  for (const picture of pictures) {
    const parent = picture.parentElement
    if (!parent) continue
    // docx-preview 用 div 包装 DrawingML 和 VML。单图改成行内容器，保留所属段落。
    const container = parent.localName === 'div' && parent.childNodes.length === 1 ? parent : picture
    if (picture.localName === 'svg' && !picture.style.transform) {
      const rotation = picture.getAttribute('style')?.match(/(?:^|;)\s*rotation:\s*(-?\d+(?:\.\d+)?)\s*(?:deg)?\s*(?:;|$)/i)
      if (rotation) picture.style.transform = `rotate(${Number(rotation[1]) % 360}deg)`
    }
    const slot = page.ownerDocument.createElement('span')
    const layer = page.ownerDocument.createElement('span')
    slot.dataset.wordCellPicture = ''
    layer.dataset.wordPictureLayer = ''
    container.replaceWith(slot)
    layer.append(picture)
    slot.append(layer)
  }
}

/**
 * 用途 在 Word 预览中按旋转后的实际边界等比缩放，给图片留出正确的行内高度。
 * 参数 frame 为已完成版式装载的同源预览框。
 * 返回值 无。
 */
export function fitWordCellPictures(frame: HTMLIFrameElement) {
  const view = frame.contentWindow
  const content = frame.contentDocument
  if (!view || !content) return
  const pictures = [...content.querySelectorAll<HTMLElement>('[data-word-cell-picture]')].flatMap(slot => {
    const layer = slot.querySelector<HTMLElement>('[data-word-picture-layer]')
    const picture = layer?.firstElementChild
    const cell = slot.closest<HTMLTableCellElement>('td, th')
    return layer && picture && cell ? [{ slot, layer, picture, cell }] : []
  })
  for (const { slot, layer } of pictures) {
    slot.style.width = '0px'
    slot.style.height = '0px'
    layer.style.transform = 'none'
    delete slot.dataset.wordPictureFitted
  }
  // 先量出没有图片撑宽的表格，再集中写入所有图片尺寸。
  const layouts = pictures.flatMap(({ slot, layer, picture, cell }) => {
    const bounds = picture.getBoundingClientRect()
    if (bounds.width <= 0 || bounds.height <= 0) return []
    const origin = layer.getBoundingClientRect()
    const style = view.getComputedStyle(cell)
    const cellWidth = cell.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)
    const paragraph = slot.closest('p')
    let lineWidth = cellWidth
    if (paragraph && cell.contains(paragraph)) {
      const line = view.getComputedStyle(paragraph)
      lineWidth = paragraph.clientWidth - parseFloat(line.paddingLeft) - parseFloat(line.paddingRight)
        - Math.max(0, parseFloat(line.textIndent) || 0)
    }
    const row = cell.closest('tr')
    const cellHeight = row?.style.height && cell.rowSpan === 1
      ? cell.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom) : Infinity
    const scale = Math.min(1, Math.min(cellWidth, lineWidth) / bounds.width, cellHeight / bounds.height)
    if (!(scale > 0)) return []
    return [{ slot, layer, bounds, origin, scale }]
  })
  for (const { slot, layer, bounds, origin, scale } of layouts) {
    slot.style.width = `${bounds.width * scale}px`
    slot.style.height = `${bounds.height * scale}px`
    const left = (origin.left - bounds.left) * scale
    const top = (origin.top - bounds.top) * scale
    layer.style.transform = `translate(${left}px, ${top}px) scale(${scale})`
    slot.dataset.wordPictureFitted = ''
  }
}
