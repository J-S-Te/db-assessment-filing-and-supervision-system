<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowReactive, shallowRef, watch } from 'vue'
import { Download, FileText } from '@lucide/vue'
import { api, attachmentURL, errorText, isAbort, params } from '../lib/api'
import type { Attachment } from '../lib/domain'
import PdfPageCanvasViewer from './aireview/PdfPageCanvasViewer.vue'
import FilingWordOriginal from './FilingWordOriginal.vue'
import type { WordLayoutCitation } from '../lib/filingWordLayout'
import { canPreviewWord, wordParagraphKey, wordTextCitationParagraph,
  type FilingTextDocument, type WordEvidenceTarget } from '../lib/filingReviewEvidence'

const props = defineProps<{
  path: string; attachments: Attachment[]; attachment?: Attachment; target?: WordEvidenceTarget
  linkedAnchors: ReadonlySet<string>
}>()
const emit = defineEmits<{ selectAttachment: [id: string]; returnToCitation: []; geometry: [] }>()
const attachmentId = computed(() => props.attachment?.id ?? '')
const activeTarget = computed(() => props.target?.attachment.id === attachmentId.value ? props.target : undefined)
const member = computed(() => activeTarget.value?.member)
const textPreviews = shallowReactive(new Map<string, {
  request: AbortController; items?: FilingTextDocument[]; failure?: string
}>())
const wordLayouts = shallowRef<string[]>([])
const wordLayoutUse = new Set<string>()
const paper = ref<HTMLElement>()
const supported = computed(() => props.attachment && canPreviewWord(props.attachment, member.value))
const textURL = computed(() => supported.value ? props.path + '/attachments/' +
  encodeURIComponent(attachmentId.value) + '/text' + params({ review: 1, member: member.value }) : '')
const textPreview = computed(() => textPreviews.get(textURL.value))
const documents = computed(() => textPreview.value?.items ?? [])
const failure = computed(() => textPreview.value?.failure ?? '')
const loading = computed(() => Boolean(textURL.value) && !textPreview.value?.items && !failure.value)
const format = ref<'layout' | 'text'>('layout')
const layoutMember = ref('')
const layoutFailure = ref(false)
const page = ref(1)
const pageCount = ref(0)
const layoutChoices = computed(() => documents.value.filter(document => document.member &&
  /\.docx?$/i.test(document.fileName)))
const originalURL = computed(() => attachmentId.value ? attachmentURL(props.path, attachmentId.value) : '')
const isPDF = computed(() => /\.pdf$/i.test(member.value ?? props.attachment?.fileName ?? ''))
const evidencePage = computed(() => isPDF.value ? activeTarget.value?.page : undefined)
const searchedPage = ref<number>()
const pdfQuote = computed(() => isPDF.value && !activeTarget.value?.pdfBBox && !activeTarget.value?.pdfNormalizedBBox
  ? activeTarget.value?.quote : undefined)
let revealedPDF: WordEvidenceTarget | undefined
const layoutURL = computed(() => {
  const attachment = props.attachment
  if (!attachment) return ''
  if (isPDF.value) return member.value
    ? originalURL.value + '/text' + params({ layout: 'pdf', member: member.value }) : originalURL.value
  if (attachment.kind === 'filing_package') {
    const selected = member.value ?? (layoutMember.value || layoutChoices.value[0]?.member)
    return selected && /\.docx?$/i.test(selected)
      ? originalURL.value + '/text' + params({ layout: 'word', anchors: 1, member: selected }) : ''
  }
  return /\.docx?$/i.test(attachment.fileName) ? originalURL.value + '/text?layout=word&anchors=1' : ''
})
const showLayout = computed(() => Boolean(layoutURL.value) && (isPDF.value || format.value === 'layout'))
const activeWordLayout = computed(() => showLayout.value && !isPDF.value && !layoutFailure.value ? layoutURL.value : '')
const unlocatedWordCitation = shallowRef<WordLayoutCitation>()
const targetDocument = computed(() => documents.value.find(document => document.member === member.value))
const layoutCitation = computed(() => {
  const target = activeTarget.value
  return target && (target.paragraph || target.quote || target.pictureName || target.wordCell || target.rawWordCell)
    ? { document: targetDocument.value, paragraph: target.paragraph ?? 0, quote: target.quote,
        pictureName: target.pictureName, wordCell: target.wordCell, rawWordCell: target.rawWordCell,
        highlightSnippet: target.highlightSnippet }
    : undefined
})
const locatedParagraph = computed(() => {
  const target = activeTarget.value
  const document = targetDocument.value
  return target && (target.paragraph || target.quote) && document
    ? wordTextCitationParagraph(document, target.paragraph ?? 0, target.quote, true) : undefined
})
const located = computed(() => locatedParagraph.value !== undefined)

/**
 * 用途 读取并复用当前审阅页的文字预览和进行中的请求。
 * 参数 无，完整接口地址含备案、附件和可选归档成员。
 * 返回值 预览请求任务。
 */
async function read() {
  const url = textURL.value
  if (!url) return
  const cached = textPreviews.get(url)
  textPreviews.delete(url)
  if (cached && !cached.failure) {
    textPreviews.set(url, cached)
    return
  }
  const request = new AbortController()
  textPreviews.set(url, { request })
  if (textPreviews.size > 6) {
    const oldest = textPreviews.keys().next().value!
    textPreviews.get(oldest)?.request.abort()
    textPreviews.delete(oldest)
  }
  try {
    const { items } = await api<{ items: FilingTextDocument[] }>(url, { signal: request.signal })
    if (!request.signal.aborted) textPreviews.set(url, { request, items })
  } catch (error) {
    if (!request.signal.aborted && !isAbort(error)) {
      textPreviews.set(url, { request, failure: errorText(error) })
    }
  }
}

/**
 * 用途 保留最近使用的三份 Word 版式，命中时保持 iframe 的挂载位置。
 * 参数 url 为当前启用版式的附件或归档成员地址。
 * 返回值 无。
 */
function keepWordLayout(url: string) {
  if (!url) return
  const existed = wordLayoutUse.delete(url)
  wordLayoutUse.add(url)
  if (existed) return
  if (wordLayoutUse.size > 3) wordLayoutUse.delete(wordLayoutUse.values().next().value!)
  // 保持已挂载版式的 DOM 顺序，避免移动 iframe 使浏览器重载内部文档。
  wordLayouts.value = [...wordLayouts.value.filter(item => wordLayoutUse.has(item)), url]
}

/**
 * 用途 移除失败的 Word 预览，使重试重新读取该附件。
 * 参数 url 为发生错误的版式地址。
 * 返回值 无，当前版式失败时显示文字定位。
 */
function onWordFailed(url: string) {
  if (url === activeWordLayout.value) layoutFailure.value = true
  wordLayoutUse.delete(url)
  wordLayouts.value = wordLayouts.value.filter(item => item !== url)
}

/**
 * 用途 仅对当前版式中的当前出处报告定位结果。
 * 参数 url、citation、found 分别为原件地址、请求的引用和定位结果。
 * 返回值 无。
 */
function onWordCitationResolved(url: string, citation: WordLayoutCitation, found: boolean) {
  if (url !== activeWordLayout.value || citation !== layoutCitation.value) return
  unlocatedWordCitation.value = found ? undefined : citation
}

/**
 * 用途 判断一个实际渲染的标题或段落是否为当前证据。
 * 参数 document 为预览文档，paragraph 为该位置的原始段号。
 * 返回值 该段可以当作连线锚点时为真。
 */
function isAnchor(document: FilingTextDocument, paragraph?: number) {
  return Boolean(located.value && document === targetDocument.value && paragraph === locatedParagraph.value)
}

/**
 * 用途 标记当前可见批注所引用的原文段落。
 * 参数 document、paragraph 为预览文档和原始段号。
 * 返回值 段落被可见批注引用时为真。
 */
function isLinked(document: FilingTextDocument, paragraph?: number) {
  if (/\.doc$/i.test(document.fileName)) return isAnchor(document, paragraph)
  const key = wordParagraphKey(document.member, paragraph)
  return key !== undefined && props.linkedAnchors.has(key)
}

/**
 * 用途 将匹配到的正文段落滚动到预览中部，窄屏时同步带入窗口视野。
 * 参数 无，滚动目标由当前证据决定。
 * 返回值 页面完成渲染后的滚动任务。
 */
async function revealAnchor() {
  const requested = activeTarget.value
  await nextTick()
  if (showLayout.value || requested !== activeTarget.value) return
  const viewport = paper.value
  const anchor = viewport?.querySelector<HTMLElement>('[data-review-anchor]')
  if (anchor && viewport) {
    anchor.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' })
  } else if (viewport && props.target?.reviewRange && !props.target.paragraph && !props.target.page) {
    viewport.scrollTop = 0
  }
  emit('geometry')
}

/**
 * 用途 仅在当前 PDF 所需页渲染完毕后滚动至对应框或页。
 * 参数 url、renderedPage、anchor 为实际挂载的原件、物理页及高亮元素。
 * 返回值 DOM 更新后的滚动和定位连接线刷新任务。
 */
async function onPDFPageRendered(url: string, renderedPage: number, anchor: Element) {
  const citation = activeTarget.value
  if (!citation || citation === revealedPDF || url !== layoutURL.value ||
    renderedPage !== (searchedPage.value ?? evidencePage.value) || renderedPage !== page.value) return
  await nextTick()
  if (citation !== activeTarget.value || url !== layoutURL.value || renderedPage !== page.value ||
    renderedPage !== (searchedPage.value ?? evidencePage.value) || !anchor.isConnected) return
  revealedPDF = citation
  anchor.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' })
  emit('geometry')
}

watch([() => props.path, attachmentId], () => { layoutMember.value = '' })
watch(activeTarget, () => { searchedPage.value = undefined })
watch(layoutURL, () => {
  page.value = 1
  pageCount.value = 0
  layoutFailure.value = false
})
watch([layoutURL, () => props.target], () => {
  const requestedPage = evidencePage.value
  if (requestedPage && (!pageCount.value || requestedPage <= pageCount.value)) page.value = requestedPage
  else if (isPDF.value && props.target?.reviewRange && !requestedPage) page.value = 1
}, { immediate: true })
watch(textURL, () => void read(), { immediate: true })
watch(activeWordLayout, keepWordLayout, { immediate: true })
watch([() => props.target, documents, showLayout], () => void revealAnchor(), { flush: 'post' })
onBeforeUnmount(() => {
  for (const { request } of textPreviews.values()) request.abort()
  textPreviews.clear()
})
</script>

<template>
  <section class="word-review" aria-labelledby="review-document-title">
    <header class="word-review-toolbar">
      <div class="word-review-title">
        <FileText :size="19" aria-hidden="true" /><h3 id="review-document-title">材料原文</h3>
      </div>
      <div v-if="attachments.length" class="document-picker">
        <select aria-label="附件" :value="attachmentId"
          @change="emit('selectAttachment', ($event.target as HTMLSelectElement).value)">
          <option v-for="file in attachments" :key="file.id" :value="file.id">{{ file.fileName }}</option>
        </select>
      </div>
      <a v-if="attachment" class="button neutral small original-download" :href="attachmentURL(path, attachment.id)">
        <Download :size="15" aria-hidden="true" />下载原件
      </a>
      <button v-if="target" type="button" class="text-action return-to-citation" @click="emit('returnToCitation')">
        返回批注
      </button>
    </header>
    <div v-if="layoutURL && supported" class="word-preview-controls" aria-label="材料显示方式">
      <button type="button" class="text-action" :aria-pressed="showLayout"
        @click="format = 'layout'; layoutFailure = false">原文版式</button>
      <button type="button" class="text-action" :aria-pressed="!showLayout"
        @click="format = 'text'">文字定位</button>
      <select v-if="showLayout && !member && layoutChoices.length > 1" aria-label="预览归档成员"
        :value="layoutMember || layoutChoices[0]?.member"
        @change="layoutMember = ($event.target as HTMLSelectElement).value">
        <option v-for="item in layoutChoices" :key="item.member" :value="item.member">{{ item.fileName }}</option>
      </select>
    </div>
    <div ref="paper" class="word-review-scroll" :class="{ 'word-review-scroll-docx': showLayout && !isPDF }"
      data-review-scroll data-review-preview tabindex="0" aria-label="材料预览">
      <p v-if="target?.reviewRange && !target.paragraph && !target.page" class="muted" role="status">
        已打开待核原件，具体位置请结合材料确认。
      </p>
      <div v-if="member" class="member-path muted">
        <span>归档成员 · {{ member }}</span>
        <button type="button" class="text-action" @click="emit('selectAttachment', attachmentId)">查看整个材料包</button>
      </div>
      <template v-if="showLayout && isPDF && !layoutFailure">
        <div v-if="pageCount" class="word-preview-pages" aria-label="材料分页">
          <button type="button" class="button neutral small" :disabled="page <= 1" @click="page--">上一页</button>
          <span aria-live="polite">第 {{ page }} / {{ pageCount }} 页</span>
          <button type="button" class="button neutral small" :disabled="page >= pageCount" @click="page++">下一页</button>
        </div>
        <p v-if="(searchedPage || evidencePage) && pageCount" class="muted" role="status">
          {{ (evidencePage ?? 0) > pageCount ? '依据所指页码超出当前原件范围，请核对原件。'
            : target?.reviewRange ? `复核范围位于第 ${evidencePage} 页。`
              : `依据位于第 ${searchedPage ?? evidencePage} 页，可结合右侧摘录核对。` }}
        </p>
        <PdfPageCanvasViewer :key="layoutURL" :url="layoutURL" :page="page" :zoom="0" :rotation="0"
          :highlight="evidencePage === page ? activeTarget?.pdfBBox : undefined"
          :normalized-highlight="evidencePage === page ? activeTarget?.pdfNormalizedBBox : undefined"
          :citation-key="activeTarget" :quote="pdfQuote" :quote-page="evidencePage"
          @quote-located="searchedPage = $event" @page-rendered="onPDFPageRendered"
          @update:page="page = $event" @update:total="pageCount = $event" @failed="layoutFailure = true" />
      </template>
      <p v-if="activeWordLayout && unlocatedWordCitation === layoutCitation && unlocatedWordCitation"
        class="muted" role="status">已打开引用原件。该处未能高亮，请按批注中的段号或摘录核对。</p>
      <div v-for="url in wordLayouts" v-show="url === activeWordLayout" :key="url" class="word-review-layout">
        <FilingWordOriginal :url="url" :active="url === activeWordLayout"
          :citation="url === activeWordLayout ? layoutCitation : undefined"
          :review-at-start="Boolean(target?.reviewRange && !target.paragraph)"
          @geometry="emit('geometry')" @failed="onWordFailed(url)"
          @citation-resolved="(citation, found) => onWordCitationResolved(url, citation, found)" />
      </div>
      <p v-if="layoutFailure && showLayout" class="muted" role="status">
        版式预览暂不可用。
        <button type="button" class="text-action" @click="layoutFailure = false">重试版式预览</button>
      </p>
      <template v-if="!showLayout">
        <p v-if="loading" class="muted" role="status">正在读取 Word 正文和表格文字…</p>
        <p v-else-if="failure" class="error-message" role="alert">
          {{ failure }} <button class="text-action" type="button" @click="read">重试</button>
        </p>
        <p v-else-if="!attachment" class="muted">暂无附件。</p>
        <p v-else-if="!supported" class="muted">该材料可下载原件核对。</p>
        <template v-else>
          <p v-if="target && !located" class="muted" role="status">
            本次依据无法定位到可预览的 Word 段落，请核对原件或右侧摘录。
          </p>
          <article v-for="document in documents" :key="document.member ?? document.fileName" class="word-review-paper">
            <header class="word-paper-heading">
              <FileText :size="21" aria-hidden="true" />
              <h4>{{ document.fileName }}</h4>
            </header>
            <p v-if="document.message" class="muted">{{ document.message }}</p>
            <p v-if="document.truncated" class="muted">当前展示部分文字，完整内容请查看原件。</p>
            <section v-for="(section, index) in document.sections" :key="index" class="word-section">
              <h5 :data-paragraph-index="section.titleParagraph"
                :data-review-paragraph="wordParagraphKey(document.member, section.titleParagraph)"
                :class="{ 'citation-linked': isLinked(document, section.titleParagraph) }"
                :data-review-anchor="isAnchor(document, section.titleParagraph) ? '' : undefined">
                {{ section.title }}
              </h5>
              <p v-for="(paragraph, number) in section.paragraphs" :key="number"
                :data-paragraph-index="section.paragraphNumbers?.[number]" :data-review-paragraph="wordParagraphKey(document.member, section.paragraphNumbers?.[number])"
                :class="{ 'citation-linked': isLinked(document, section.paragraphNumbers?.[number]) }"
                :data-review-anchor="isAnchor(document, section.paragraphNumbers?.[number]) ? '' : undefined">
                {{ paragraph }}
              </p>
            </section>
          </article>
        </template>
      </template>
    </div>
  </section>
</template>

<style scoped>
.word-review { min-width: 0; border: 1px solid var(--review-border); border-radius: 14px;
  overflow: hidden; box-shadow: 0 6px 18px #1734590d; }
.word-review-toolbar, .word-review-title, .word-paper-heading { display: flex; align-items: center; gap: .65rem; }
.word-review-toolbar { flex-wrap: wrap; min-height: var(--review-toolbar-height); padding: .6rem .9rem;
  background: var(--review-panel); border-bottom: 1px solid var(--review-border); }
.word-review-title { flex: none; }
.word-review-title svg, .word-paper-heading svg { color: var(--review-accent); flex: none; }
.word-review-toolbar h3 { margin: 0; font-size: 1rem; }
.document-picker { flex: 1 1 11rem; min-width: 0; }
.document-picker select { width: 100%; min-width: 0; min-height: 2.25rem; background: #fff; text-overflow: ellipsis; }
.original-download { color: var(--review-accent); white-space: nowrap; }
.member-path { display: flex; flex-wrap: wrap; justify-content: space-between; gap: .45rem;
  margin: 0 auto .65rem; max-width: 64rem; font-size: .86rem; overflow-wrap: anywhere; }
.word-review-scroll { max-height: var(--review-pane-height); overflow: auto; scrollbar-gutter: stable;
  padding: clamp(.8rem, 1.75vw, 1.65rem); background: #e9f0f8; }
.word-review-scroll-docx { padding: 0; scrollbar-gutter: auto; }
.word-review-scroll-docx .member-path { margin: .45rem .9rem; }
.word-review-paper { width: min(100%, 64rem); margin: 0 auto 1rem; overflow-wrap: anywhere;
  padding: clamp(1rem, 2.75vw, 2.6rem); border: 1px solid #dbe5ef; border-radius: 11px;
  background: #fff; box-shadow: 0 5px 18px #24456613; }
.word-paper-heading { align-items: flex-start; padding-block-end: .9rem; margin-block-end: .9rem;
  border-bottom: 1px solid #e1e9f2; }
.word-review-paper h4 { margin: 0; font-size: 1.15rem; line-height: 1.4; }
.word-section + .word-section { margin-block-start: .9rem; }
.word-review-paper h5, .word-review-paper p { margin: 0 0 .35rem; padding: .28rem .6rem;
  white-space: pre-wrap; line-height: 1.65; }
.word-review-paper h5 { font-size: 1rem; color: #244668; }
.citation-linked, [data-review-anchor] { background: #e8f3ff; border-radius: 6px; box-shadow: inset 3px 0 #2387ac; }
[data-review-anchor] { background: #dcecff; box-shadow: inset 3px 0 #285bb5; animation: citation-pulse 1.4s ease-out; }
@keyframes citation-pulse { 0%, 40% { outline: 3px solid #2e69b9; } 100% { outline: 3px solid transparent; } }
@media (prefers-reduced-motion: reduce) { [data-review-anchor] { animation: none; } }
.return-to-citation { display: none; }
.word-preview-controls, .word-preview-pages { display: flex; flex-wrap: wrap; align-items: center; gap: .65rem;
  padding: .4rem .9rem; }
.word-preview-controls { background: var(--review-panel); border-bottom: 1px solid var(--review-border); }
.word-preview-controls button[aria-pressed="true"] { color: var(--review-accent); font-weight: 700; }
.word-preview-controls select { max-width: 100%; }
.word-preview-pages { justify-content: center; padding-top: 0; font-size: .87rem; }
.word-review-scroll :deep(.ar-canvas-paper) { display: flex; justify-content: center; min-width: 0; }
.word-review-scroll :deep(canvas) { display: block; flex: none; max-width: 100%; height: auto; background: #fff;
  box-shadow: 0 5px 18px #24456620; }
@media (max-width: 860px) { .return-to-citation { display: inline-flex; } }
</style>
