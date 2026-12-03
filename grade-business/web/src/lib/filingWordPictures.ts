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

type RenderedWordNode = {
  type?: string
  name?: string
  src?: string
  children?: RenderedWordNode[]
}

type RenderedWordImageLink = { id: string; target: string; type: string; targetMode?: string }
type RenderedWordMainPart = { path: string; body?: RenderedWordNode; rels?: RenderedWordImageLink[] }
type RenderedWordDocument = {
  documentPart?: RenderedWordMainPart
  loadDocumentImage?: (id: string, part: RenderedWordMainPart) => Promise<string | null>
}
type WordImageParagraph = { markers: string[]; links: string[] }

/**
 * 用途 在渲染器拆分分页段落前冻结原段号与内部媒体的关联。
 * 参数 anchorPrefix 为服务端书签前缀，rendered 为解析完成且尚未渲染的 Word 结构。
 * 返回值 可传给渲染后定位步骤的计划，缺少原件关联时为空。
 */
export function wordCitationPicturePlan(anchorPrefix: string, rendered: unknown) {
  if (!/^filing_review_[a-f0-9]{16}_$/.test(anchorPrefix) || !rendered || typeof rendered !== 'object') return
  const word = rendered as RenderedWordDocument
  const part = word.documentPart
  if (part?.path !== 'word/document.xml' || !part.body || !Array.isArray(part.rels) ||
    typeof word.loadDocumentImage !== 'function') return

  const paragraphs = new Map<string, WordImageParagraph | undefined>()
  const allLinks: string[] = []
  collectWordPictureParagraphs(part.body, anchorPrefix, paragraphs, allLinks)
  const relationships = new Map<string, string | undefined>()
  for (const link of part.rels) {
    relationships.set(link.id, relationships.has(link.id) ? undefined : wordPictureFilename(link))
  }
  return { anchorPrefix, word, part, paragraphs, allLinks, relationships }
}

/**
 * 用途 在版式序列化前为可靠匹配的原图登记原始段号和媒体成员名。
 * 参数 page 为 docx-preview 构造的版式，plan 为分页渲染前冻结的原件关联。
 * 返回值 完成图片标记的异步任务，未能唯一核验的节点保持原样。
 */
export async function markWordCitationPictures(page: HTMLElement, plan: ReturnType<typeof wordCitationPicturePlan>): Promise<void> {
  if (!plan) return
  const { anchorPrefix, word, part, paragraphs, allLinks, relationships } = plan
  const markers = new Map<string, HTMLElement | undefined>()
  for (const marker of page.querySelectorAll<HTMLElement>('section.docx > article [id]')) {
    if (!paragraphs.has(marker.id)) continue
    markers.set(marker.id, markers.has(marker.id) ? undefined : marker)
  }

  const cache = new Map<string, Promise<string | undefined>>()
  let allSources: Map<string, string | undefined> | undefined
  let documentImages: HTMLImageElement[] | undefined
  for (const [id, marker] of markers) {
    const paragraph = paragraphs.get(id)
    if (!marker || !paragraph?.links.length) continue
    const block = marker.closest('p')
    const inline = block
      ? [...block.querySelectorAll<HTMLImageElement>('img')].filter(image => image.closest('p') === block) : []
    const images = inline.length ? inline : adjacentWordPictures(marker, block)
    if (!images.length) continue
    const sources = await wordPictureDataUrls(word, part, paragraph.links, relationships, cache)
    if (!inline.length) {
      allSources ??= await wordPictureDataUrls(word, part, allLinks, relationships, cache)
      documentImages ??= [...page.querySelectorAll<HTMLImageElement>('section.docx > article img')]
    }
    for (const image of images) {
      const src = image.getAttribute('src')
      const name = src && sources.get(src)
      if (!name) continue
      const candidates = inline.length ? inline : documentImages ?? []
      if ((!inline.length && allSources?.get(src) !== name) ||
        candidates.filter(other => other.getAttribute('src') === src).length !== 1) continue
      image.dataset.wordPictureParagraph = id.slice(anchorPrefix.length)
      image.dataset.wordPictureName = name
    }
  }
}

/**
 * 用途 为脱离段落的浮动图保留同一正文区中段尾书签前面的绘图候选。
 * 参数 marker、block 为已确认的段尾书签及仍存在时的段落节点。
 * 返回值 直接相邻绘图区内的图像，跨段或无正文归属时为空。
 */
function adjacentWordPictures(marker: HTMLElement, block: HTMLParagraphElement | null) {
  const boundary = block ?? marker
  const article = marker.closest('article')
  const drawing = boundary.previousElementSibling
  if (!article || boundary.parentElement !== article || drawing?.localName !== 'div') return []
  return [...drawing.querySelectorAll<HTMLImageElement>('img')].filter(image => !image.closest('p'))
}

/**
 * 用途 在固定版本 docx-preview 的原正文树中绑定生成的段落书签与 DrawingML 图片关系。
 * 参数 node、prefix、paragraphs、allLinks、current 为正文节点、前缀、段落关系、正文所有关系及当前段。
 * 返回值 无，重复书签或段内有多个定位标记时不登记该段。
 */
function collectWordPictureParagraphs(node: RenderedWordNode, prefix: string,
  paragraphs: Map<string, WordImageParagraph | undefined>, allLinks: string[], current?: WordImageParagraph,
) {
  const paragraph: WordImageParagraph | undefined = node.type === 'paragraph' ? { markers: [], links: [] } : current
  if (paragraph && node.type === 'bookmarkStart' && node.name?.startsWith(prefix) &&
    /^[1-9][0-9]*$/.test(node.name.slice(prefix.length))) paragraph.markers.push(node.name)
  if (node.type === 'image' && node.src) {
    allLinks.push(node.src)
    paragraph?.links.push(node.src)
  }
  for (const child of node.children ?? []) collectWordPictureParagraphs(child, prefix, paragraphs, allLinks, paragraph)
  if (node.type === 'paragraph' && paragraph) {
    for (const marker of paragraph.markers) {
      paragraphs.set(marker, paragraphs.has(marker) || paragraph.markers.length !== 1 ? undefined : paragraph)
    }
  }
}

/**
 * 用途 从正规正文图像关系提取原件 word/media 的直属成员名。
 * 参数 link 为同一正文部件解析的图像关系。
 * 返回值 可用于原图匹配的文件名，外链及歧义路径忽略。
 */
function wordPictureFilename(link: RenderedWordImageLink) {
  if (!link.id || (link.targetMode && link.targetMode !== 'Internal') ||
    !/^http:\/\/(?:schemas\.openxmlformats\.org\/officeDocument\/2006\/relationships|purl\.oclc\.org\/ooxml\/officeDocument\/relationships)\/image$/.test(link.type) ||
    /[?#\\\x00-\x1f\x7f]/u.test(link.target)) return
  try {
    const match = /^(?:media\/|\/word\/media\/)([^/\\\x00-\x1f\x7f]+)$/u.exec(decodeURIComponent(link.target))
    const name = match?.[1]
    return name && name !== '.' && name !== '..' ? name : undefined
  } catch {
    return undefined
  }
}

/**
 * 用途 用固定版 docx-preview 实际渲染所使用的 data URL 核对同一段的原图关系。
 * 参数 word、part 为已渲染的 Word 结构及正文部件，links、relationships、cache 为该段关系及字节读取缓存。
 * 返回值 按实际图像数据索引的原件媒体名，同段多处数据完全相同时保留歧义。
 */
async function wordPictureDataUrls(word: RenderedWordDocument, part: RenderedWordMainPart, links: string[],
  relationships: Map<string, string | undefined>, cache: Map<string, Promise<string | undefined>>,
) {
  const sources = new Map<string, string | undefined>()
  const byRelation = await Promise.all(links.map(async id => {
    const name = relationships.get(id)
    if (!name) return
    if (!cache.has(id)) {
      cache.set(id, Promise.resolve().then(() => word.loadDocumentImage?.(id, part))
        .then(value => value && /^data:image\/[a-z0-9.+-]+;base64,/i.test(value) ? value : undefined)
        .catch(() => undefined))
    }
    const src = await cache.get(id)
    return src ? { src, name } : undefined
  }))
  for (const picture of byRelation) {
    if (picture) sources.set(picture.src, sources.has(picture.src) ? undefined : picture.name)
  }
  return sources
}
