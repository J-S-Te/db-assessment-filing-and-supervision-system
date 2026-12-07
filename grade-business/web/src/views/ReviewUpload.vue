<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowLeft, FileText, RefreshCw, Upload } from '@lucide/vue'
import { api, errorText, isAbort, params } from '../lib/api'
import type { Attachment } from '../lib/domain'
import { runLabels, type UploadedReportSummary } from '../lib/reportAiReview'
import { reportImportMaxSize } from '../lib/reportImport'
import { createRequestId } from '../lib/requestId'

const router = useRouter()
const selected = ref<File>()
const dragging = ref(false)
const busy = ref(false)
const error = ref('')
const history = ref<UploadedReportSummary[]>([])
const historyLoading = ref(false)
const historyError = ref('')
let requestId = ''
let uploadRequest: AbortController | undefined
let historyRequest: AbortController | undefined

function formatBytes(size: number) {
  if (!Number.isSafeInteger(size) || size < 0) return '—'
  if (size >= 1048576) return (size / 1048576).toFixed(1) + ' MB'
  if (size >= 1024) return (size / 1024).toFixed(1) + ' KB'
  return size + ' B'
}

function formatUploadedAt(value: string) {
  const date = new Date(value)
  return value && Number.isFinite(date.valueOf())
    ? date.toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' })
    : '—'
}

function selectFile(file: File | undefined, input?: HTMLInputElement) {
  selected.value = undefined
  error.value = ''
  if (!file) return
  if (!/\.pdf$/i.test(file.name) || file.size < 1 || file.size > reportImportMaxSize) {
    error.value = '请选择非空且不超过 200 MB 的 PDF。'
    if (input) input.value = ''
    return
  }
  selected.value = file
  requestId = createRequestId()
}

/** 选择新文件时建立独立请求身份，同一文件的重试沿用该身份。 */
function choose(event: Event) {
  const input = event.target as HTMLInputElement
  selectFile(input.files?.[0], input)
}

function handleDrop(event: DragEvent) {
  dragging.value = false
  if (busy.value) return
  selectFile(event.dataTransfer?.files?.[0])
}

/** 读取当前账号已上传的独立审核原件，便于随时回到历史审阅。 */
async function loadHistory() {
  historyRequest?.abort()
  const current = new AbortController()
  historyRequest = current
  historyLoading.value = true
  historyError.value = ''
  try {
    const response = await api<{ items?: UploadedReportSummary[] }>('/ai-review/uploads', { signal: current.signal })
    if (current.signal.aborted) return
    history.value = Array.isArray(response?.items) ? response.items : []
  } catch (failure) {
    if (!current.signal.aborted && !isAbort(failure)) historyError.value = errorText(failure)
  } finally {
    if (!current.signal.aborted) historyLoading.value = false
  }
}

/** 保存独立原件，成功后使用服务器返回的标识直接打开审阅。 */
async function upload() {
  if (busy.value || !selected.value) return
  const current = new AbortController()
  uploadRequest = current
  const body = new FormData()
  body.append('file', selected.value)
  busy.value = true
  error.value = ''
  try {
    const material = await api<Attachment>('/ai-review/uploads' + params({ requestId }), {
      method: 'POST', body, signal: current.signal,
    })
    if (current.signal.aborted) return
    if (material?.kind !== 'report_file' || typeof material.id !== 'string' || !material.id) {
      error.value = '未取得报告的审阅地址，请重试。'
      return
    }
    await router.replace('/reports/review-upload/' + encodeURIComponent(material.id) + '/ai-review')
  } catch (failure) {
    if (!isAbort(failure)) error.value = errorText(failure)
  } finally {
    busy.value = false
  }
}

onMounted(() => void loadHistory())
onBeforeUnmount(() => {
  uploadRequest?.abort()
  historyRequest?.abort()
})
</script>

<template>
  <main class="review-upload">
    <a class="back-link" href="/review/#reports"><ArrowLeft :size="16" aria-hidden="true" />返回报告审核</a>
    <form class="upload-panel" aria-labelledby="upload-title" @submit.prevent="upload">
      <h1 id="upload-title">上传审核报告</h1>
      <div class="drop-zone" :class="{ dragging }"
        @dragover.prevent="dragging = !busy" @dragleave.prevent="dragging = false" @drop.prevent="handleDrop">
        <label class="drop-label" for="review-pdf">
          <Upload :size="20" aria-hidden="true" />
          <span>拖拽报告 PDF 到此处，或点击选择文件</span>
        </label>
        <input id="review-pdf" type="file" accept=".pdf,application/pdf" aria-describedby="review-pdf-help"
          :disabled="busy" @change="choose" />
        <p v-if="selected" class="selected-file">
          <FileText :size="15" aria-hidden="true" />
          <strong>{{ selected.name }}</strong>
          <span>{{ formatBytes(selected.size) }}</span>
        </p>
      </div>
      <p id="review-pdf-help">单份 PDF，最大 200 MB。独立原件仅当前账号可见，上传后自动进入智能对照审阅。</p>
      <p v-if="error" class="upload-error" role="alert">{{ error }}</p>
      <div class="upload-actions">
        <button class="button primary" type="submit" :disabled="!selected || busy">
          <Upload :size="16" aria-hidden="true" />{{ busy ? '正在上传…' : '上传并打开审阅' }}
        </button>
        <span v-if="busy" role="status">正在上传并校验 PDF 原件，请稍候…</span>
      </div>
    </form>

    <section class="upload-history" aria-labelledby="upload-history-title">
      <header class="history-head">
        <div>
          <h2 id="upload-history-title">我的独立上传记录</h2>
          <p>重新打开之前上传的 PDF 及其智能审核结果，无需重复上传。</p>
        </div>
        <button type="button" class="button neutral small" :disabled="historyLoading" @click="loadHistory">
          <RefreshCw :size="14" aria-hidden="true" />刷新
        </button>
      </header>
      <p v-if="historyLoading && !history.length" class="history-state" role="status">正在读取历史上传记录…</p>
      <p v-else-if="historyError" class="upload-error" role="alert">{{ historyError }}</p>
      <p v-else-if="!history.length" class="history-state">暂无独立上传记录。</p>
      <ul v-else class="history-list">
        <li v-for="item in history" :key="item.id" class="history-item">
          <div class="history-meta">
            <strong>{{ item.fileName }}</strong>
            <span>{{ formatBytes(item.size) }} · 上传于 {{ formatUploadedAt(item.uploadedAt) }}</span>
          </div>
          <div class="history-actions">
            <span class="history-status" :data-status="item.latestRunStatus || 'NONE'">
              {{ item.latestRunStatus ? (runLabels[item.latestRunStatus] ?? item.latestRunStatus) : '未开始审核' }}
            </span>
            <RouterLink class="button neutral small" :to="'/reports/review-upload/' + encodeURIComponent(item.id) + '/ai-review'">
              打开审阅
            </RouterLink>
          </div>
        </li>
      </ul>
    </section>
  </main>
</template>

<style scoped>
.review-upload { max-width: 780px; margin: 0 auto; padding: 24px 20px 40px; display: grid; gap: 18px; }
.back-link { display: inline-flex; align-items: center; gap: 6px; width: fit-content; color: #52647a; text-decoration: none; font-size: 14px; }
.back-link:hover { color: var(--c-primary, #185fa5); }
.upload-panel, .upload-history { display: grid; gap: 12px; padding: clamp(18px, 3vw, 28px); border: 1px solid #dce4ee; border-radius: 12px; background: #fff; }
.upload-panel h1 { margin: 0; font-size: 22px; color: #1f334b; }
.drop-zone { display: grid; gap: 10px; padding: 16px; border: 1.5px dashed #b9cbe0; border-radius: 10px; background: #f8fbff; transition: border-color .15s, background .15s; }
.drop-zone.dragging { border-color: var(--c-primary, #185fa5); background: #ebf4fc; }
.drop-label { display: inline-flex; align-items: center; gap: 8px; font-weight: 650; color: #1f334b; cursor: pointer; }
.drop-zone input { width: 100%; box-sizing: border-box; padding: 10px; border: 1px solid #cdd9e6; border-radius: 8px; background: #fff; }
.selected-file { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px; margin: 0; padding: 8px 10px; border-radius: 7px; background: #eaf3fc; color: #164878; font-size: 13px; }
.selected-file strong { overflow-wrap: anywhere; }
.upload-panel p { margin: 0; color: #52647a; font-size: 13px; }
.upload-error { margin: 0; color: #a32929; font-size: 13px; }
.upload-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-top: 4px; }
.history-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.history-head h2 { margin: 0; font-size: 17px; color: #1f334b; }
.history-head p { margin: 4px 0 0; color: #52647a; font-size: 13px; }
.history-state { margin: 0; padding: 14px 0; color: #52647a; font-size: 13px; text-align: center; }
.history-list { display: grid; gap: 0; margin: 0; padding: 0; list-style: none; border-top: 1px solid #e9eef4; }
.history-item { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px 16px; padding: 12px 0; border-bottom: 1px solid #e9eef4; }
.history-meta { display: grid; gap: 3px; min-width: 0; flex: 1 1 260px; }
.history-meta strong { font-size: 14px; color: #1f334b; overflow-wrap: anywhere; }
.history-meta span { font-size: 12px; color: #52647a; font-variant-numeric: tabular-nums; }
.history-actions { display: flex; align-items: center; gap: 10px; flex: none; }
.history-status { display: inline-flex; align-items: center; padding: 2px 9px; border-radius: 999px; background: #eef3f8; color: #4d6278; font-size: 12px; font-weight: 600; }
.history-status:is([data-status="COMPLETED"], [data-status="COMPLETED_WITH_GAPS"]) { background: #e7f4ec; color: #256140; }
.history-status:is([data-status="QUEUED"], [data-status="PARSING"], [data-status="REVIEWING"], [data-status="VALIDATING"]) { background: #e6f1fb; color: #18568f; }
.history-status:is([data-status="FAILED"], [data-status="INTERRUPTED"]) { background: #fbe9e8; color: #9a2825; }
</style>
