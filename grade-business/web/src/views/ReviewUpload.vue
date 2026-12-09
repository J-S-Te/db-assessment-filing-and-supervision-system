<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowLeft, Upload } from '@lucide/vue'
import { api, errorText, isAbort, params } from '../lib/api'
import type { Attachment } from '../lib/domain'
import { reportImportMaxSize } from '../lib/reportImport'
import { createRequestId } from '../lib/requestId'

const router = useRouter()
const selected = ref<File>()
const busy = ref(false)
const error = ref('')
let requestId = ''
let request: AbortController | undefined

/** 选择新文件时建立独立请求身份，同一文件的重试沿用该身份。 */
function choose(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  selected.value = undefined
  error.value = ''
  if (!file) return
  if (!/\.pdf$/i.test(file.name) || file.size < 1 || file.size > reportImportMaxSize) {
    error.value = '请选择非空且不超过 200 MB 的 PDF。'
    input.value = ''
    return
  }
  selected.value = file
  requestId = createRequestId()
}

/** 保存独立原件，成功后使用服务器返回的标识直接打开审阅。 */
async function upload() {
  if (busy.value || !selected.value) return
  const current = new AbortController()
  request = current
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

onBeforeUnmount(() => request?.abort())
</script>

<template>
  <main class="review-upload">
    <a class="back-link" href="/review/#dashboard"><ArrowLeft :size="16" aria-hidden="true" />返回审核工作台</a>
    <form class="upload-panel" aria-labelledby="upload-title" @submit.prevent="upload">
      <h1 id="upload-title">上传审核报告</h1>
      <label for="review-pdf">报告 PDF</label>
      <input id="review-pdf" type="file" accept=".pdf,application/pdf" aria-describedby="review-pdf-help"
        :disabled="busy" @change="choose" />
      <p id="review-pdf-help">单份 PDF，最大 200 MB。上传成功后打开原件审阅。</p>
      <p v-if="error" class="upload-error" role="alert">{{ error }}</p>
      <div class="upload-actions">
        <button class="button primary" type="submit" :disabled="!selected || busy">
          <Upload :size="16" aria-hidden="true" />{{ busy ? '正在上传…' : '上传并打开审阅' }}
        </button>
        <span v-if="busy" role="status">正在保存报告原件</span>
      </div>
    </form>
  </main>
</template>

<style scoped>
.review-upload { max-width: 680px; margin: 0 auto; padding: 28px 20px; }
.back-link { display: inline-flex; align-items: center; gap: 6px; margin-bottom: 16px; }
.upload-panel { display: grid; gap: 12px; padding: clamp(18px, 4vw, 32px); border: 1px solid #dce4ee; border-radius: 12px; background: #fff; }
.upload-panel h1 { margin: 0 0 6px; font-size: 24px; }
.upload-panel label { font-weight: 650; }
.upload-panel input { width: 100%; box-sizing: border-box; padding: 12px; border: 1px solid #cdd9e6; border-radius: 8px; }
.upload-panel p { margin: 0; color: #52647a; font-size: 14px; }
.upload-panel .upload-error { color: #a32929; }
.upload-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-top: 6px; }
</style>
