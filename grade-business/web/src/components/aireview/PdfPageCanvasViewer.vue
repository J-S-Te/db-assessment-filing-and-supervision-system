<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { loadPdfModule, pdfAssetRoot, pdfFailureText } from '../../lib/pdfAssets'

const props = defineProps<{
  url: string
  page: number
  zoom: number
  rotation: number
}>()
const emit = defineEmits<{
  'update:page': [page: number]
  'update:total': [total: number]
  failed: [message: string, error?: unknown]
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
  const canvasHost = paper.value
  status.value = '正在渲染第 ' + page + ' 页…'
  try {
    const source = await pdfDocument.getPage(page)
    if (own !== frame) return
    const base = source.getViewport({ scale: 1, rotation: props.rotation })
    const fit = props.zoom > 0 ? props.zoom : Math.max(320, canvasHost.clientWidth - 2) / base.width
    const viewport = source.getViewport({ scale: fit, rotation: props.rotation })
    const canvas = canvasHost.ownerDocument.createElement('canvas')
    canvas.width = Math.ceil(viewport.width)
    canvas.height = Math.ceil(viewport.height)
    canvas.style.width = viewport.width + 'px'
    canvas.setAttribute('role', 'img')
    canvas.setAttribute('aria-label', '报告原件第 ' + page + ' 页')
    renderTask = source.render({ canvas, viewport })
    await renderTask.promise
    if (own !== frame) return
    canvasHost.replaceChildren(canvas)
    rendered.value = true
    status.value = ''
  } catch (error: any) {
    if (own === frame && error?.name !== 'RenderingCancelledException') {
      status.value = ''
      failure.value = pdfFailureText(error)
      emit('failed', failure.value, error)
    }
  }
}

/**
 * 用途 释放当前 PDF 会话与未完成绘制，避免切换报告后旧页面回填。
 * 参数 无。
 * 返回值 无。
 */
function close() {
  frame += 1
  renderTask?.cancel()
  renderTask = undefined
  loadingTask?.destroy?.()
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
  const own = frame
  try {
    const pdf = await loadPdfModule()
    if (own !== frame) return
    loadingTask = pdf.getDocument({
      url: props.url, withCredentials: true, disableAutoFetch: true, disableStream: true,
      cMapUrl: pdfAssetRoot + 'cmaps/', cMapPacked: true,
      standardFontDataUrl: pdfAssetRoot + 'standard_fonts/',
      wasmUrl: pdfAssetRoot + 'wasm/', iccUrl: pdfAssetRoot + 'iccs/',
      useWasm: false, disableWorkerRendering: true,
    })
    const loaded = await loadingTask.promise
    if (own !== frame) return
    pdfDocument = loaded
    total.value = loaded.numPages
    emit('update:total', loaded.numPages)
    if (props.page > loaded.numPages) emit('update:page', loaded.numPages)
    await draw()
  } catch (error) {
    if (own === frame) {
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
  if (!paper.value || typeof ResizeObserver === 'undefined') return
  resizeObserver = new ResizeObserver(() => {
    if (props.zoom > 0 || !pdfDocument) return
    cancelAnimationFrame(resizeFrame)
    resizeFrame = requestAnimationFrame(() => void draw())
  })
  resizeObserver.observe(paper.value)
}

watch(() => props.url, () => void open(), { immediate: true })
watch(() => [props.page, props.zoom, props.rotation], () => void draw())
onMounted(observeResize)
onBeforeUnmount(() => {
  cancelAnimationFrame(resizeFrame)
  resizeObserver?.disconnect()
  close()
})
</script>

<template>
  <div class="ar-page-canvas">
    <p v-if="failure" class="ar-canvas-state" role="alert">{{ failure }}</p>
    <p v-else-if="status && !rendered" class="ar-canvas-state">{{ status }}</p>
    <div ref="paper" class="ar-canvas-paper"></div>
  </div>
</template>
