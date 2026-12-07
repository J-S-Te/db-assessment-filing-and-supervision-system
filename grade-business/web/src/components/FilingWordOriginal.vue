<script setup lang="ts">
import type { Options } from 'docx-preview'
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { wordCitationPictureIndex, wordLayoutParagraphIndex, wordParagraphKey, type FilingTextDocument } from '../lib/filingReviewEvidence'
import { wordLayoutGridCell, wordLayoutParagraphText, wordLayoutRenderElement } from '../lib/filingWordLayout'
import { fitWordCellPictures, markWordCitationPictures, prepareWordCellPictures,
  wordCitationPicturePlan } from '../lib/filingWordPictures'

type LayoutCitation = {
  document?: FilingTextDocument
  paragraph: number
  quote?: string
  pictureName?: string
  wordCell?: { table: number; row: number; column: number }
}
const props = defineProps<{
  url: string
  active: boolean
  citation?: LayoutCitation
  reviewAtStart?: boolean
}>()
const emit = defineEmits<{ failed: []; located: [found: boolean]; geometry: [] }>()
const documentHTML = ref('')
const frame = ref<HTMLIFrameElement>()
let request: AbortController | undefined
let loadedContent: Document | undefined
let convertedLegacy = false

/**
 * 用途 在隔离的页面中显示原始 DOCX 的版式，禁止文档脚本及外部资源加载。
 * 参数 无，地址来自当前授权的备案附件。
 * 返回值 DOCX 读取及浏览器渲染任务。
 */
async function read() {
  request?.abort()
  const current = new AbortController()
  request = current
  documentHTML.value = ''
  loadedContent = undefined
  convertedLegacy = false
  try {
    const [response, { defaultOptions, parseAsync, renderDocument }] = await Promise.all([
      fetch(props.url, { signal: current.signal, redirect: 'error' }),
      import('docx-preview'),
    ])
    if (!response.ok) throw new Error('Word 原件读取失败')
    const prefix = response.headers.get('X-Filing-Word-Anchor-Prefix') ?? ''
    const legacy = response.headers.get('X-Filing-Word-Legacy') === '1'
    const data = await response.blob()
    if (current.signal.aborted) return
    const page = document.createElement('div')
    const options: Partial<Options> = {
      breakPages: true, ignoreLastRenderedPageBreak: false, renderAltChunks: false,
      renderComments: false, useBase64URL: true,
      h: value => wordLayoutRenderElement(value, defaultOptions.h, legacy),
    }
    const word = await parseAsync(data, options)
    // 分页可能拆分正文树。先记录原始段落与图片关系，再生成页面。
    const pictures = wordCitationPicturePlan(prefix, word)
    page.append(...await renderDocument(word, options))
    if (current.signal.aborted) return
    if (!page.querySelector('section.docx')) throw new Error('Word 原件没有可预览的页面')
    if (/^filing_review_[a-f0-9]{16}_$/.test(prefix)) {
      await markWordCitationPictures(page, pictures)
      if (current.signal.aborted) return
      for (const marker of page.querySelectorAll<HTMLElement>(`[id^="${prefix}"]`)) {
        const paragraph = marker.closest('p')
        const number = marker.id.slice(prefix.length)
        if (paragraph && /^[1-9]\d*$/u.test(number)) paragraph.dataset.paragraphIndex = number
      }
    }
    prepareWordCellPictures(page)
    page.querySelectorAll('script,iframe,object,embed,link,meta,base,form').forEach(node => node.remove())
    page.querySelectorAll('a[href]').forEach(link => link.removeAttribute('href'))
    for (const style of page.querySelectorAll('style')) {
      style.textContent = (style.textContent ?? '').replaceAll('<', '\\3c ')
    }
    const policy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'"
    convertedLegacy = legacy
    documentHTML.value = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
      <meta http-equiv="Content-Security-Policy" content="${policy}">
      <style>body{margin:0;background:#e9f0f8}.docx-wrapper{min-width:max-content}
      [data-word-layout-citation]{outline:2px solid #8a5c14;outline-offset:2px}
      p[data-word-layout-citation]:not(td p,th p){background-color:#fff0ac!important}
      [data-word-layout-citation]{animation:word-citation-pulse 1.45s ease-out}
      @keyframes word-citation-pulse{0%,40%{box-shadow:0 0 0 5px #ffbe57b5}100%{box-shadow:none}}
      @media(prefers-reduced-motion:reduce){[data-word-layout-citation]{animation:none}}
      [data-word-layout-symbol="☑"],[data-word-layout-symbol="□"]{
        position:relative;display:inline-block;box-sizing:border-box;width:.9em;height:.9em;
        border:1px solid currentColor;vertical-align:-.1em}
      [data-word-layout-symbol="☑"]::after{
        content:"";position:absolute;left:.24em;top:.04em;box-sizing:border-box;
        width:.32em;height:.56em;border:solid currentColor;border-width:0 .1em .1em 0;
        transform:rotate(45deg)}
      [data-word-cell-picture]{display:inline-block;position:relative;vertical-align:middle;width:0;height:0;line-height:0}
      [data-word-cell-picture]:not([data-word-picture-fitted]){visibility:hidden}
      [data-word-picture-layer]{position:absolute;inset:0 auto auto 0;transform-origin:0 0}
      [data-word-picture-layer]>img,[data-word-picture-layer]>svg{
        position:absolute!important;inset:0 auto auto 0!important;float:none!important;margin:0!important}
      </style>
      </head><body>${page.innerHTML}</body></html>`
  } catch {
    if (!current.signal.aborted) emit('failed')
  }
}

/**
 * 用途 让原版中可靠对应的图片或段落居中并标出当前批注。
 * 参数 无，目标来自附件的已核验段号及解析正文。
 * 返回值 无，通知父组件是否定位成功。
 */
function revealCitation() {
  if (!props.active || !frame.value?.getClientRects().length) return
  const content = frame.value?.contentDocument
  const view = frame.value?.contentWindow
  if (!content || content !== loadedContent || !view) return
  content.querySelector('[data-word-layout-citation]')?.removeAttribute('data-word-layout-citation')
  const citation = props.citation
  if (!citation) {
    if (props.reviewAtStart) view.scrollTo({ top: 0, left: 0 })
    emit('geometry')
    return
  }
  const match = layoutCitationElement(content, citation)
  const anchor = match?.getClientRects().length ? match : undefined
  emit('located', Boolean(anchor))
  if (anchor) {
    anchor.dataset.wordLayoutCitation = wordParagraphKey(citation.document?.member, citation.paragraph) ?? 'citation'
    anchor.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' })
    if (matchMedia('(max-width: 860px)').matches) frame.value?.scrollIntoView({ block: 'nearest' })
  }
  emit('geometry')
}

/**
 * 用途 为当前引用查找同段同媒体的原图或对应的正文段落。
 * 参数 content 为隔离的原文版式，citation 为已核引文及解析后的文档。
 * 返回值 可可靠定位的原版节点，证据不足时为空。
 */
function layoutCitationElement(content: Document, citation: LayoutCitation) {
  if (citation.pictureName) {
    const pictures = Array.from(content.querySelectorAll<HTMLImageElement>(
      'img[data-word-picture-paragraph][data-word-picture-name]',
    ))
    const index = wordCitationPictureIndex(pictures.map(picture => ({
      paragraph: Number(picture.dataset.wordPictureParagraph), name: picture.dataset.wordPictureName ?? '',
    })), citation.paragraph, citation.pictureName)
    const picture = index === undefined ? undefined : pictures[index]
    if (picture) return picture.closest('p') ?? picture
    return
  }
  const paragraphs = Array.from(content.querySelectorAll<HTMLElement>('section.docx > article p'))
  const pages = Array.from(content.querySelectorAll('section.docx'))
  const pageNumbers = new Map<Element | null, number>(pages.map((page, index) => [page, index]))
  const number = String(citation.paragraph)
  const cell = citation.wordCell
  const table = cell ? content.querySelectorAll<HTMLTableElement>('section.docx > article table')[cell.table - 1] : undefined
  const cellNode = cell && table ? wordLayoutGridCell(table.rows, cell.row, cell.column) : undefined
  const exact = paragraphs.flatMap((paragraph, index) =>
    paragraph.dataset.paragraphIndex === number ? [index] : [])
  const cellIndexes = cellNode
    ? paragraphs.flatMap((paragraph, index) => paragraph.closest('td,th') === cellNode ? [index] : []) : []
  const anchorIndexes = cellIndexes.length ? cellIndexes : exact

  const match = wordLayoutParagraphIndex(citation.document ?? { fileName: '', sections: [], category: '' }, citation.paragraph,
    paragraphs.map(wordLayoutParagraphText), {
      pages: paragraphs.map(paragraph => pageNumbers.get(paragraph.closest('section.docx'))),
      quote: citation.quote,
      anchorIndexes,
      convertedLegacy,
      recoverOffset: true,
    })
  return match === undefined ? undefined : paragraphs[match]
}

/**
 * 用途 Word 版式装载后跟随框内滚动更新批注连线。
 * 参数 无，监听随该版式销毁而清理。
 * 返回值 无。
 */
function onFrameLoad() {
  const preview = frame.value
  if (!preview) return
  const content = preview.contentDocument
  if (!content?.querySelector('section.docx')) return
  loadedContent = content
  const options = { signal: request?.signal }
  preview.contentWindow?.addEventListener('scroll', notifyGeometry, options)
  preview.contentWindow?.addEventListener('resize', fitActivePictures, options)
  void resumeLayout()
}

/**
 * 用途 恢复可见预览的表格图片布局并应用当前批注。
 * 参数 无，使用已挂载的 Word 版式。
 * 返回值 预览重新可见后的调整任务。
 */
async function resumeLayout() {
  await nextTick()
  fitActivePictures()
  revealCitation()
}

/**
 * 用途 仅在 Word 版式可见时按当前画面尺寸调整表格图片和连线。
 * 参数 无，尺寸从活动预览框获取。
 * 返回值 无。
 */
function fitActivePictures() {
  if (!props.active || !frame.value) return
  fitWordCellPictures(frame.value)
  notifyGeometry()
}

/**
 * 用途 通知父组件重新测量当前 Word 批注的位置。
 * 参数 无。
 * 返回值 无。
 */
function notifyGeometry() {
  if (props.active) emit('geometry')
}

watch(() => props.url, () => void read(), { immediate: true })
watch([() => props.active, () => props.citation, () => props.reviewAtStart], ([active], [previouslyActive]) => {
  if (active && !previouslyActive) void resumeLayout()
  else revealCitation()
}, { flush: 'post' })
onBeforeUnmount(() => request?.abort())
</script>

<template>
  <iframe v-if="documentHTML" ref="frame" class="filing-word-frame" :data-filing-word-frame="active ? '' : undefined"
    sandbox="allow-same-origin" title="Word 原文版式" :srcdoc="documentHTML" @load="onFrameLoad" />
  <p v-else class="word-layout-state muted" role="status">正在读取 Word 原文版式…</p>
</template>

<style scoped>
.filing-word-frame { display: block; width: 100%; height: var(--review-pane-height); border: 0; }
.word-layout-state { padding: 1rem; }
</style>
