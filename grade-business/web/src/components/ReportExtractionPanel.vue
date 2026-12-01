<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import AsyncState from './AsyncState.vue'
import { api, ApiError, attachmentURL, errorText, isAbort } from '../lib/api'
import { formatTime, type Attachment } from '../lib/domain'

const props = defineProps<{
  path: string
  attachments: Attachment[]
  uploadSource?: (body: FormData) => Promise<Attachment>
  uploading?: boolean
  attachmentError?: string
  sourceOnly?: boolean
}>()
const emit = defineEmits<{ retryAttachments: [] }>()

const names = {
  assets: '资产清单',
  findings: '漏洞详情',
  risk: '风险等级',
  recommendations: '整改建议',
}
type FieldKey = keyof typeof names
interface ExtractedField {
  key: FieldKey
  original: string
  value?: string
  startParagraph: number
  endParagraph: number
  startPage?: number
  endPage?: number
  source?: keyof typeof evidenceSources
  truncated?: boolean
}
interface Extraction {
  fields: ExtractedField[]
  version: number
  confirmedAt?: string
  confirmedBy?: string
}
interface ExtractionJob {
  status: 'queued' | 'running' | 'succeeded' | 'failed'
  failure?: { code: string; message: string }
}

const evidenceSources = {
  pdf_text: 'PDF 文字层',
  pdf_ocr: '扫描识别',
  pdf_mixed: '文字层与扫描识别',
}
const sources = computed(() => props.attachments.filter(
  (file) => file.kind === 'report_file' && /\.(?:docx|pdf)$/i.test(file.fileName),
))
const source = ref('')
const isPDF = computed(() => sources.value.some((file) => file.id === source.value && /\.pdf$/i.test(file.fileName)))
const endpoint = computed(() => props.path + '/attachments/' + encodeURIComponent(source.value) + '/extraction')
const extraction = shallowRef<Extraction>()
const job = shallowRef<ExtractionJob>()
const pending = computed(() => job.value?.status === 'queued' || job.value?.status === 'running')
const corrections = ref<Partial<Record<FieldKey, string>>>({})
const loading = ref(false)
const busy = ref(false)
const failure = ref('')
const actionError = ref('')
const notice = ref('')
const conflict = ref(false)
const uploadError = ref('')
let request: AbortController | undefined
let pollTimer: ReturnType<typeof setTimeout> | undefined

/**
 * 用途 选中报告正文并加载已有的提取数据。
 * 参数 无。
 * 返回值 无。
 */
function syncSource() {
  if (!sources.value.some((file) => file.id === source.value)) {
    source.value = sources.value.at(-1)?.id ?? ''
  }
}

/**
 * 用途 为可编辑的测评报告上传用于抽取和审核的原件，并在刷新后选中该原件。
 * 参数 event 为上传表单的提交事件。
 * 返回值 文件登记任务，失败时显示服务端原因并保留所选文件。
 */
async function uploadReportSource(event: SubmitEvent) {
  if (!props.uploadSource || props.uploading) return
  const form = event.currentTarget as HTMLFormElement
  const body = new FormData(form)
  const file = body.get('file')
  uploadError.value = ''
  if (!(file instanceof File) || !file.size || !/\.(pdf|docx)$/i.test(file.name)) {
    uploadError.value = '请选择非空的 PDF 或 DOCX 报告。'
    return
  }
  body.append('kind', 'report_file')
  try {
    const stored = await props.uploadSource(body)
    if (sources.value.some(file => file.id === stored.id)) source.value = stored.id
    form.reset()
  } catch (error) {
    uploadError.value = errorText(error)
  }
}

/**
 * 用途 同步服务端已保存的数据和可编辑字段。
 * 参数 value 为当前附件的提取结果。
 * 返回值 无。
 */
function syncResult(value: Extraction) {
  corrections.value = Object.fromEntries(value.fields.map((field) => [field.key, field.value ?? field.original]))
  extraction.value = value
}

/**
 * 用途 停止上一次读取、写入和轮询。
 * 参数 无。
 * 返回值 当前附件使用的新请求控制器。
 */
function renewRequest(): AbortController {
  clearTimeout(pollTimer)
  request?.abort()
  request = new AbortController()
  return request
}

/**
 * 用途 获取当前附件的提取结果，尚无结果时恢复已有的后台任务。
 * 参数 无。
 * 返回值 初次加载结束后的任务。
 */
async function refresh() {
  if (props.sourceOnly) return
  const next = renewRequest()
  const url = endpoint.value
  busy.value = false
  failure.value = ''
  actionError.value = ''
  notice.value = ''
  conflict.value = false
  extraction.value = undefined
  job.value = undefined
  loading.value = Boolean(source.value)
  if (!source.value) return
  try {
    const value = await readOptional<Extraction>(url, next, 'extraction_not_found')
    if (request !== next) return
    if (value) syncResult(value)
    else await refreshJob(url, next)
  } catch (error) {
    if (request === next && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (request === next) loading.value = false
  }
}

/**
 * 用途 将明确的业务缺失响应视为当前附件尚未处理。
 * 参数 url 为待查询地址，current 为请求控制器，missingCode 为可接受的缺失错误码。
 * 返回值 对应的业务对象或空值，其他错误抛给调用者。
 */
async function readOptional<T>(url: string, current: AbortController, missingCode: string) {
  try {
    return await api<T>(url, { signal: current.signal })
  } catch (error) {
    if (error instanceof ApiError && error.status === 404 && error.code === missingCode) return undefined
    throw error
  }
}

/**
 * 用途 刷新当前附件的任务状态，成功后读取持久化的报告字段。
 * 参数 url 为提取结果地址，current 为当前附件请求控制器。
 * 返回值 本次状态读取结束后的任务。
 */
async function refreshJob(url: string, current: AbortController) {
  try {
    const state = await readOptional<ExtractionJob>(url + '/job', current, 'extraction_job_not_found')
    if (request !== current) return
    if (state?.status === 'succeeded') {
      const value = await api<Extraction>(url, { signal: current.signal })
      if (request !== current) return
      syncResult(value)
      notice.value = '提取完成，请核对原文和字段。'
    }
    syncJob(state, url, current)
  } catch (error) {
    if (request === current && !isAbort(error)) failure.value = errorText(error)
  }
}

/**
 * 用途 展示任务状态，只在排队或提取中继续轮询。
 * 参数 state 为后台任务状态，url 和 current 绑定当前报告附件与请求。
 * 返回值 无。
 */
function syncJob(state: ExtractionJob | undefined, url: string, current: AbortController) {
  job.value = state
  if (pending.value) pollTimer = setTimeout(() => void refreshJob(url, current), 1000)
}

/**
 * 用途 发起报告提取或提交发生变更的校对字段。
 * 参数 mode 为提取或校对操作。
 * 返回值 写入结束后的任务。
 */
async function run(mode: 'POST' | 'PATCH') {
  if (!source.value || busy.value || pending.value || (mode === 'PATCH' && !extraction.value)) return
  const next = renewRequest()
  const url = endpoint.value
  busy.value = true
  actionError.value = ''
  notice.value = ''
  const current = extraction.value
  const changes = current?.fields.flatMap((field) => {
    const value = corrections.value[field.key] ?? ''
    return value === (field.value ?? field.original) ? [] : [{ key: field.key, value }]
  })
  try {
    const body = mode === 'PATCH' && current ? { expectedVersion: current.version, changes } : undefined
    const value = await api<Extraction | ExtractionJob>(url, { method: mode, body, signal: next.signal })
    if (request !== next) return
    if ('status' in value) {
      syncJob(value, url, next)
      return
    }
    syncResult(value)
    notice.value = mode === 'PATCH' ? '校对结果已保存。' : '提取完成，请核对原文和字段。'
  } catch (error) {
    if (request !== next || isAbort(error)) return
    actionError.value = errorText(error)
    conflict.value = error instanceof ApiError && error.status === 409
  } finally {
    if (request === next) busy.value = false
  }
}

const hasChanges = computed(() => extraction.value?.fields.some(
  (field) => corrections.value[field.key] !== (field.value ?? field.original),
) ?? false)

watch(sources, syncSource, { immediate: true })
watch(endpoint, refresh, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => {
  clearTimeout(pollTimer)
  request?.abort()
  request = undefined
})
</script>

<template>
  <section class="panel detail-panel" aria-labelledby="extract-title">
    <header class="panel-heading panel-compact"><h2 id="extract-title">{{ sourceOnly ? '报告原件' : '报告提取与校对' }}</h2></header>
    <form v-if="uploadSource" class="extract-source-upload" @submit.prevent="uploadReportSource">
      <label class="field"><span>报告原件</span>
        <input name="file" type="file" accept=".pdf,.docx" required :disabled="uploading" />
      </label>
      <button class="button neutral" type="submit" :disabled="uploading">{{ uploading ? '上传中…' : '上传报告原件' }}</button>
    </form>
    <p v-if="uploadError" class="form-message error-message" role="alert">{{ uploadError }}</p>
    <p v-if="attachmentError" class="form-message error-message" role="alert">
      {{ attachmentError }}<button class="text-action" type="button" @click="emit('retryAttachments')">重新加载原件</button>
    </p>
    <p v-if="!sources.length && !attachmentError">
      {{ sourceOnly ? '暂无报告原件。' : '上传含栏目标题的 DOCX 或 PDF 测评报告正文后可提取。' }}
    </p>
    <template v-if="sources.length">
      <label class="field">
        <span>测评报告正文</span>
        <select v-model="source">
          <option v-for="file in sources" :key="file.id" :value="file.id">
            {{ file.fileName }} · {{ formatTime(file.uploadedAt) }}
          </option>
        </select>
      </label>
      <a v-if="source" class="text-action" :href="attachmentURL(path, source)">下载所选原件</a>
      <p v-if="!sourceOnly && isPDF && !extraction">PDF 的扫描页使用本地文字识别，提取后请对照附件校对。</p>
      <AsyncState v-if="!sourceOnly" :loading="loading" :error="failure" @retry="refresh">
        <template v-if="extraction">
          <form class="extract-form" @submit.prevent="run('PATCH')">
            <div v-for="field in extraction.fields" :key="field.key" class="extract-field">
              <label class="field">
                <span>{{ names[field.key] }}</span>
                <textarea v-model="corrections[field.key]" rows="3" maxlength="4000" :disabled="busy || conflict" />
              </label>
              <details>
                <summary>
                  <template v-if="field.startPage && field.endPage">
                    PDF 第 {{ field.startPage }}<template v-if="field.endPage !== field.startPage">–{{ field.endPage }}</template> 页 ·
                  </template>
                  第 {{ field.startParagraph }}<template v-if="field.endParagraph !== field.startParagraph">–{{ field.endParagraph }}</template>
                  {{ field.startPage ? '个文本块' : '段' }}
                  <template v-if="field.source"> · {{ evidenceSources[field.source] }}</template>
                </summary>
                <p class="extract-original">{{ field.original }}<span v-if="field.truncated">（原文较长，请以附件为准）</span></p>
              </details>
            </div>
            <p v-if="extraction.confirmedAt"><strong>已校对</strong> · {{ extraction.confirmedBy }} · {{ formatTime(extraction.confirmedAt) }}</p>
            <button v-if="conflict" class="button neutral" type="button" @click="refresh">重新加载提取结果</button>
            <button v-else class="button primary" type="submit"
              :disabled="busy || Boolean(extraction.confirmedAt && !hasChanges)">
              {{ busy ? '保存中…' : '确认校对' }}
            </button>
          </form>
        </template>
        <p v-else-if="pending" class="request-state" role="status">
          {{ job?.status === 'queued' ? '已提交，等待后台提取。' : '正在后台提取报告字段。' }}
        </p>
        <template v-else>
          <p v-if="job?.status === 'failed'" class="form-message error-message" role="alert">
            {{ job.failure?.message ?? '提取失败，请重试。' }}
          </p>
          <button class="button primary" type="button" :disabled="busy" @click="run('POST')">
            {{ busy ? '提交中…' : job?.status === 'failed' ? '重新提取' : '提取报告字段' }}
          </button>
        </template>
      </AsyncState>
      <p v-if="!sourceOnly && actionError" class="form-message error-message" role="alert">{{ actionError }}</p>
      <p v-if="!sourceOnly && notice" class="form-message success-message" role="status">{{ notice }}</p>
    </template>
  </section>
</template>

<style scoped>
.extract-source-upload { display: flex; flex-wrap: wrap; align-items: end; gap: 0.75rem; margin-bottom: 1rem; }
.extract-form, .extract-field { display: grid; gap: 0.75rem; }
.extract-form { margin-top: 1rem; justify-items: start; }
.extract-field { width: 100%; }
.extract-original { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
