<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { findFilingPdfQuote } from '../../lib/filingReviewEvidence'
import { loadPdfModule, pdfAssetRoot, pdfFailureText } from '../../lib/pdfAssets'

const props = defineProps<{
  url: string
  page: number
  zoom: number
  rotation: number
  fill?: boolean
  highlight?: [number, number, number, number]
  normalizedHighlight?: [number, number, number, number]
  citationKey?: object
  quote?: string
  quotePage?: number
}>()
const emit = defineEmits<{
  'update:page': [page: number]
  'update:total': [total: number]
  'update:scale': [scale: number]
  failed: [message: string, error?: unknown]
  pageRendered: [url: string, page: number, anchor: Element]
  quoteLocated: [page: number | undefined]
}>()

const paper = ref<HTMLElement>()
const status = ref('')
const failure = ref('')
const total = ref(0)
const rendered = ref(false)
let pdfDocument: any
let loadingTask: any
let renderTask: any
let frame = 0
let documentRevision = 0
let prefetchFrame = 0
let quoteRevision = 0
let quoteMatch: Awaited<ReturnType<typeof findFilingPdfQuote>>
const quoteStatus = ref('')
const pageText = new Map<number, ReturnType<Parameters<typeof findFilingPdfQuote>[2]>>()

/**
 * 用途 按容器宽度绘制当前物理页，快速翻页时取消上一次绘制。
 * 参数 无，页号、缩放与旋转来自分栏属性。
 * 返回值 单页绘制任务。
 */
async function draw() {
  if (!pdfDocument || !paper.value) return
  const page = Math.min(Math.max(1, props.page), pdfDocument.numPages)
  const own = ++frame
  renderTask?.cancel()
  cancelAnimationFrame(prefetchFrame)
  failure.value = ''
  const canvasHost = paper.value
  status.value = '正在渲染第 ' + page + ' 页…'
  try {
    const source = await pdfDocument.getPage(page)
    if (own !== frame) return
    const rotation = (source.rotate + props.rotation) % 360
    const base = source.getViewport({ scale: 1, rotation })
    const padding = getComputedStyle(canvasHost)
    const width = canvasHost.clientWidth - parseFloat(padding.paddingLeft) - parseFloat(padding.paddingRight)
    const fit = props.zoom > 0 ? props.zoom : Math.max(1, width) / base.width
    emit('update:scale', fit)
    const viewport = source.getViewport({ scale: fit, rotation })
    const pixelRatio = Math.min(window.devicePixelRatio || 1, 8192 / viewport.width,
      8192 / viewport.height, Math.sqrt(16000000 / (viewport.width * viewport.height)))
    const canvas = canvasHost.ownerDocument.createElement('canvas')
    canvas.width = Math.ceil(viewport.width * pixelRatio)
    canvas.height = Math.ceil(viewport.height * pixelRatio)
    canvas.style.width = viewport.width + 'px'
    canvas.style.height = viewport.height + 'px'
    canvas.setAttribute('role', 'img')
    canvas.setAttribute('aria-label', '报告原件第 ' + page + ' 页')
    renderTask = source.render({ canvas, viewport, transform: [pixelRatio, 0, 0, pixelRatio, 0, 0] })
    await renderTask.promise
    if (own !== frame) return
    const sheet = canvasHost.ownerDocument.createElement('div')
    sheet.className = 'ar-canvas-page'
    sheet.append(canvas)
    const anchor = page === props.page ? drawCitationBox(sheet, viewport, quoteMatch?.page === page
      ? quoteMatch.bbox : undefined) : undefined
    canvasHost.replaceChildren(sheet)
    rendered.value = true
    status.value = ''
    emit('pageRendered', props.url, page, anchor ?? sheet)
    if (page < pdfDocument.numPages) {
      prefetchFrame = requestAnimationFrame(() => {
        if (own === frame) void pdfDocument?.getPage(page + 1).catch(() => {})
      })
    }
  } catch (error: any) {
    if (own === frame && error?.name !== 'RenderingCancelledException') {
      status.value = ''
      failure.value = pdfFailureText(error)
      emit('failed', failure.value, error)
    }
  }
}

/**
 * 用途 在当前 PDF 文本层检索同一引文并翻到命中页。
 * 参数 无，引用和可能已有的页码来自当前附件。
 * 返回值 搜索和触发绘制的异步任务，切换原件或引文后丢弃旧结果。
 */
async function locateQuote() {
  const own = ++quoteRevision
  const document = pdfDocument
  const quote = props.quote
  const previous = quoteMatch
  quoteMatch = undefined
  quoteStatus.value = ''
  emit('quoteLocated', undefined)
  if (!document || !quote) {
    if (previous) void draw()
    return
  }
  quoteStatus.value = '正在查找引文所在页…'
  const current = () => own === quoteRevision && pdfDocument === document
  try {
    const found = await findFilingPdfQuote(document.numPages, quote, page => {
      const cached = pageText.get(page)
      if (cached) return cached
      const loaded = document.getPage(page).then(async (source: any) =>
        (await source.getTextContent()).items.filter((item: any) => typeof item.str === 'string'))
      pageText.set(page, loaded)
      return loaded
    }, props.quotePage, current)
    if (!current()) return
    quoteMatch = found
    quoteStatus.value = found ? '' : 'PDF 文字层未能唯一定位该引文。'
    if (found) {
      emit('quoteLocated', found.page)
      if (props.page !== found.page) emit('update:page', found.page)
      else void draw()
    } else if (previous) void draw()
  } catch {
    if (current()) quoteStatus.value = 'PDF 文字层暂时无法检索。'
  }
}

/**
 * 用途 用 SVG 在当前物理页上标出已核验原文。
 * 参数 sheet、viewport、textBox 为画布容器、视图坐标系及文本搜索命中的原始页框。
 * 返回值 已插入的矩形元素。不合法的定位不绘制高亮。
 */
function drawCitationBox(sheet: HTMLElement, viewport: {
  width: number
  height: number
  convertToViewportPoint: (x: number, y: number) => number[]
}, textBox?: [number, number, number, number]) {
  const original = props.highlight ?? textBox
  const box = props.normalizedHighlight
    ? normalizedBoxPoints(props.normalizedHighlight, viewport)
    : original
      ? [...viewport.convertToViewportPoint(original[0], original[1]),
          ...viewport.convertToViewportPoint(original[2], original[3])]
      : undefined
  if (!box || box.length !== 4 || !box.every(Number.isFinite)) return
  const [x1 = 0, y1 = 0, x2 = 0, y2 = 0] = box
  const left = Math.max(0, Math.min(x1, x2))
  const top = Math.max(0, Math.min(y1, y2))
  const width = Math.min(viewport.width, Math.max(x1, x2)) - left
  const height = Math.min(viewport.height, Math.max(y1, y2)) - top
  if (width <= 0 || height <= 0) return
  const ns = 'http://www.w3.org/2000/svg'
  const overlay = sheet.ownerDocument.createElementNS(ns, 'svg')
  overlay.setAttribute('class', 'ar-pdf-overlay')
  overlay.setAttribute('viewBox', `0 0 ${viewport.width} ${viewport.height}`)
  overlay.setAttribute('aria-hidden', 'true')
  const region = sheet.ownerDocument.createElementNS(ns, 'rect')
  for (const [name, value] of Object.entries({ x: left, y: top, width, height })) {
    region.setAttribute(name, String(value))
  }
  overlay.append(region)
  sheet.append(overlay)
  return region
}

/**
 * 用途 将原件左上角坐标转换到当前缩放、旋转后的画面。
 * 参数 box、viewport 分别为归一化矩形及实际视图尺寸。
 * 返回值 两个角的画面坐标 [x1,y1,x2,y2]；尺寸不合时为空。
 */
function normalizedBoxPoints(box: NonNullable<typeof props.normalizedHighlight>, viewport: {
  width: number
  height: number
}) {
  if (!box.every(value => Number.isFinite(value) && value >= 0 && value <= 1) ||
    box[2] <= box[0] || box[3] <= box[1]) return
  const rotation = (props.rotation % 360 + 360) % 360
  const points = [[box[1], box[0]], [box[3], box[2]]] as const
  return points.flatMap(([x, y]) => {
    if (rotation === 90) return [(1 - y) * viewport.width, x * viewport.height]
    if (rotation === 180) return [(1 - x) * viewport.width, (1 - y) * viewport.height]
    if (rotation === 270) return [y * viewport.width, (1 - x) * viewport.height]
    return [x * viewport.width, y * viewport.height]
  })
}

/**
 * 用途 释放当前 PDF 会话与未完成绘制，避免切换报告后旧页面回填。
 * 参数 无。
 * 返回值 无。
 */
function close() {
  frame += 1
  documentRevision += 1
  quoteRevision += 1
  quoteMatch = undefined
  quoteStatus.value = ''
  pageText.clear()
  cancelAnimationFrame(prefetchFrame)
  renderTask?.cancel()
  renderTask = undefined
  if (loadingTask) {
    const task = loadingTask
    const release = () => { void task.destroy().catch(() => {}) }
    if (pdfDocument) release()
    else {
      // 切换原件时给正在初始化的 Worker 短暂收尾时间，超时后仍释放资源。
      const deadline = setTimeout(release, 5000)
      const settled = () => {
        clearTimeout(deadline)
        if (!task.destroyed) release()
      }
      void task.promise.then(settled, settled)
    }
  }
  loadingTask = undefined
  pdfDocument = undefined
  total.value = 0
  rendered.value = false
  paper.value?.replaceChildren()
}

/**
 * 用途 按需打开同源附件流并渲染当前页。
 * 参数 无，附件地址来自分栏属性。
 * 返回值 PDF 打开任务。
 */
async function open() {
  close()
  failure.value = ''
  if (!props.url) {
    status.value = '当前报告没有可预览的 PDF 正文，请先在报告详情上传测评报告。'
    return
  }
  status.value = '正在读取 PDF 原件…'
  const own = documentRevision
  try {
    const pdf = await loadPdfModule()
    if (own !== documentRevision) return
    loadingTask = pdf.getDocument({
      url: props.url, withCredentials: true, disableAutoFetch: true, disableStream: true,
      rangeChunkSize: 256 * 1024,
      cMapUrl: pdfAssetRoot + 'cmaps/', cMapPacked: true,
      standardFontDataUrl: pdfAssetRoot + 'standard_fonts/',
      wasmUrl: pdfAssetRoot + 'wasm/', iccUrl: pdfAssetRoot + 'iccs/',
      useWasm: false, disableWorkerRendering: true,
    })
    const loaded = await loadingTask.promise
    if (own !== documentRevision) return
    pdfDocument = loaded
    total.value = loaded.numPages
    emit('update:total', loaded.numPages)
    if (props.page > loaded.numPages) emit('update:page', loaded.numPages)
    void locateQuote()
    await draw()
  } catch (error) {
    if (own === documentRevision) {
      status.value = ''
      failure.value = pdfFailureText(error)
      emit('failed', failure.value, error)
    }
  }
}

let resizeObserver: ResizeObserver | undefined
let resizeFrame = 0

/**
 * 用途 容器宽度变化（进入并排、侧栏折叠、窗口缩放）时按新宽度重新适应重绘。
 * 参数 无，仅适应宽度模式生效，用户手动缩放后保持比例。
 * 返回值 无。
 */
function observeResize() {
  const host = paper.value
  if (!host || typeof ResizeObserver === 'undefined') return
  let width = host.clientWidth
  resizeObserver = new ResizeObserver(() => {
    const nextWidth = host.clientWidth
    if (nextWidth === width) return
    width = nextWidth
    if (props.zoom > 0 || !pdfDocument) return
    cancelAnimationFrame(resizeFrame)
    resizeFrame = requestAnimationFrame(() => void draw())
  })
  resizeObserver.observe(host)
}

watch(() => props.url, () => void open(), { immediate: true })
watch(() => [props.page, props.zoom, props.rotation, props.highlight, props.normalizedHighlight, props.citationKey],
  () => void draw(), { flush: 'post' })
watch(() => [props.quote, props.quotePage, props.citationKey], () => void locateQuote(), { flush: 'post' })
onMounted(() => {
  observeResize()
  if (pdfDocument && !rendered.value) void draw()
})
onBeforeUnmount(() => {
  cancelAnimationFrame(resizeFrame)
  resizeObserver?.disconnect()
  close()
})
</script>

<template>
  <div class="ar-page-canvas" :class="{ 'ar-page-fill': fill }">
    <p v-if="failure" class="ar-canvas-state" role="alert">{{ failure }}</p>
    <p v-else-if="status" class="ar-canvas-state" :class="{ floating: rendered }" role="status">{{ status }}</p>
    <p v-if="quoteStatus" class="ar-canvas-state" role="status">{{ quoteStatus }}</p>
    <div ref="paper" class="ar-canvas-paper"></div>
  </div>
</template>

<style scoped>
.ar-page-canvas { position: relative; background: #eef3f9; border-radius: 0 0 8px 8px; }
.ar-canvas-paper { overflow: auto; min-height: 240px; max-height: calc(100vh - 245px); padding: 4px; box-sizing: border-box; }
.ar-canvas-paper :deep(.ar-canvas-page) { position: relative; width: max-content; margin-inline: auto; flex: none; }
.ar-canvas-paper :deep(.ar-pdf-overlay) { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; overflow: visible; }
.ar-canvas-paper :deep(.ar-pdf-overlay rect) { fill: #fda29b44; stroke: #b42318; stroke-width: 2; vector-effect: non-scaling-stroke;
  animation: pdf-citation-pulse 1.4s ease-out; }
@keyframes pdf-citation-pulse { 0%, 45% { fill: #fda29b99; stroke-width: 4; } 100% { fill: #fda29b44; stroke-width: 2; } }
@media (prefers-reduced-motion: reduce) { .ar-canvas-paper :deep(.ar-pdf-overlay rect) { animation: none; } }
.ar-canvas-paper :deep(canvas) { display: block; margin-inline: auto; background: white; }
.ar-canvas-state { margin: 0; padding: 10px; color: #526780; }
.ar-page-fill { display: flex; flex: 1; flex-direction: column; min-height: 0; background: #e9eff6; }
.ar-page-fill .ar-canvas-paper { flex: 1; min-height: 0; max-height: none; padding: clamp(8px, 2vw, 18px); scrollbar-gutter: stable; }
.ar-page-fill :deep(canvas) { box-shadow: 0 2px 7px #233d5526; }
.ar-page-fill .ar-canvas-state { padding: 14px; }
.ar-canvas-state.floating { position: absolute; right: 15px; top: 10px; z-index: 1; background: #f5f9fe; border-radius: 5px; }
</style>
