<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ArrowLeft, ChevronLeft, ChevronRight, FileText, Minus, Plus, RefreshCw, RotateCw, ScanLine, SlidersHorizontal, Square } from '@lucide/vue'
import PdfPageCanvasViewer from '../components/aireview/PdfPageCanvasViewer.vue'
import ReviewIssuePanel from '../components/aireview/ReviewIssuePanel.vue'
import ReviewRunProgress from '../components/aireview/ReviewRunProgress.vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import type { Attachment, CaseAttachmentPage, CaseDetail } from '../lib/domain'
import { session } from '../lib/session'
import {
  adjacentIssuePage, canCancelJob, decisionLabels, formatBatchLabel, isActiveJobStatus, issuePages, issueTargetPage,
  matchesRun, readReviewRun, reviewModeLabels, reviewStartInput, runLabels,
  type Decision, type HumanDecision, type Issue, type ReviewRun, type ReviewJob, type ReviewJobPage,
  type ReviewMode, type RunCapabilities,
} from '../lib/reportAiReview'

const props = defineProps<{ id: string; uploaded?: boolean }>()
const report = ref<Pick<CaseDetail, 'systemName' | 'number'> | null>(null)
const files = ref<Attachment[]>([])
const attachment = ref('')
const archivedChoice = 'review-original'
const verifiedOriginal = ref<{ url: string; runID: string; digest: string }>()
const run = ref<ReviewRun | null>(null)
const loading = ref(false)
const issueNotice = ref('')
const progressRetrying = ref(false)
const capabilities = ref<RunCapabilities | null>(null)
const materialRevision = ref<number>()
const reviewPages = ref('')
const mode = ref<ReviewMode>('AI')
const jobs = ref<ReviewJob[]>([])
const currentJob = ref<ReviewJob | null>(null)
const selectedJob = computed(() => jobs.value.find(job => job.id === run.value?.run_id) ?? currentJob.value)
const canStart = computed(() => Boolean(capabilities.value?.enabled && capabilities.value.profile &&
  capabilities.value.modes.length && materialRevision.value !== undefined))
const runResolved = ref(false)
const setupOpen = ref(false)
const showSetup = computed(() => Boolean(currentAttachment.value && canStart.value) &&
  (setupOpen.value || (runResolved.value && !run.value)))
const hasMultipleOriginals = computed(() => files.value.length > 1 || Boolean(archiveURL.value))
const failure = ref('')
const actionNotice = ref('')
const actionError = ref('')
const submitting = ref(false)
const cancelling = ref(false)
const consent = ref(false)
const deciding = ref('')
const active = ref('')
const page = ref(1)
const pageInput = ref('1')
const total = ref(0)
const zoom = ref(0)
const renderedScale = ref(0)
const zoomPercent = computed(() => Math.round((zoom.value || renderedScale.value) * 100))
const minZoomPercent = 25
const maxZoomPercent = 300
const rotation = ref(0)
const split = ref(59)

const casePath = computed(() => '/reports/' + encodeURIComponent(props.id))
const uploadPath = computed(() => '/ai-review/uploads/' + encodeURIComponent(props.id))
const runsPath = computed(() => casePath.value + '/ai-review/runs')
const archiveURL = computed(() => run.value && isComplete(run.value)
  ? '/api/v1' + runsPath.value + '/' + encodeURIComponent(run.value.run_id) + '/original' : '')
const markdownURL = computed(() => run.value && isComplete(run.value) && run.value.markdown_available
  ? '/api/v1' + runsPath.value + '/' + encodeURIComponent(run.value.run_id) + '/markdown' : '')
const viewingArchive = computed(() => attachment.value === archivedChoice)
const viewedAttachmentID = computed(() => viewingArchive.value ? run.value?.attachment_id ?? '' : attachment.value)
const streamURL = computed(() => viewingArchive.value ? archiveURL.value : attachment.value
  ? '/api/v1' + (props.uploaded ? uploadPath.value + '/pdf'
    : casePath.value + '/attachments/' + encodeURIComponent(attachment.value) + '/pdf-stream') : '')
const digest = computed(() => {
  const verified = verifiedOriginal.value
  return verified?.url === streamURL.value && verified.runID === run.value?.run_id ? verified.digest : ''
})
const linked = computed(() => matchesRun(run.value, viewedAttachmentID.value, digest.value))
const reviewable = computed(() => linked.value && isComplete(run.value))
const canDecide = computed(() => reviewable.value && capabilities.value?.decisionsEnabled === true)
const activeIssue = computed(() => run.value?.items.find(item => item.item_id === active.value))
const evidencePages = computed(() => reviewable.value
  ? activeIssue.value?.pages.filter(number => number <= total.value) ?? [] : [])
const knownIssues = computed(() => linked.value && run.value ? issuePages(run.value.items, total.value) : [])
const previousIssue = computed(() => adjacentIssuePage(knownIssues.value, page.value, -1))
const nextIssue = computed(() => adjacentIssuePage(knownIssues.value, page.value, 1))
const hasActiveRun = computed(() => run.value ? activeRun(run.value) :
  Boolean(currentJob.value && isActiveJobStatus(currentJob.value.status)))
const showCancel = computed(() => canCancelJob(selectedJob.value, session.value))
const cancelPending = computed(() => Boolean(selectedJob.value?.cancelRequested && isActiveJobStatus(selectedJob.value?.status)))
const currentAttachment = computed(() => files.value.find(file => file.id === attachment.value))
const mismatch = computed(() => {
  if (!isComplete(run.value) || linked.value) return ''
  if (viewingArchive.value) return '尚未验证本次审核的存档原件。'
  if (run.value?.attachment_id !== attachment.value) return '当前原件与审核批次不一致。'
  return digest.value ? '当前原件字节摘要与审核批次不一致。'
    : '尚未确认当前原件的字节摘要。'
})

let pageRequest: AbortController | undefined
let checksumRequest: AbortController | undefined
let actionRequest: AbortController | undefined
let refreshTimer: ReturnType<typeof setTimeout> | undefined
let focusedJob = ''
let statusAttempt = 0
let manualOriginalChoice = false
let startRetry: { signature: string; key: string } | undefined

function isComplete(value: ReviewRun | null) {
  return value?.status === 'COMPLETED' || value?.status === 'COMPLETED_WITH_GAPS'
}
function activeRun(value: ReviewRun | null) {
  return Boolean(value && ['QUEUED', 'PARSING', 'REVIEWING', 'VALIDATING'].includes(value.status))
}

/** 只轮询活动任务，同一页面离开后终止请求。 */
async function readLatest(signal: AbortSignal) {
  clearTimeout(refreshTimer)
  const own = ++statusAttempt
  issueNotice.value = ''
  try {
    const suffix = focusedJob ? '/' + encodeURIComponent(focusedJob) + '/page-view' : '/latest'
    const value = await api<unknown>(runsPath.value + suffix, { signal })
    if (signal.aborted || own !== statusAttempt) return
    progressRetrying.value = false
    const wasActive = activeRun(run.value)
    const nextRun = value === undefined || value === null ? null : readReviewRun(value)
    const switchedOrCompleted = nextRun && isComplete(nextRun) &&
      (run.value?.run_id !== nextRun.run_id || !isComplete(run.value))
    run.value = nextRun
    runResolved.value = true
    if (nextRun && switchedOrCompleted && !manualOriginalChoice) {
      attachment.value = files.value.some(file => file.id === nextRun.attachment_id)
        ? nextRun.attachment_id : archivedChoice
    } else if (!isComplete(nextRun) && viewingArchive.value) {
      attachment.value = files.value[0]?.id ?? ''
    }
    if (wasActive && !activeRun(nextRun) && pageRequest) {
      void readConfiguration(pageRequest.signal)
    }
  } catch (error) {
    if (signal.aborted || own !== statusAttempt || isAbort(error)) return
    runResolved.value = true
    const deniesRead = error instanceof ApiError && [401, 403, 404].includes(error.status)
    progressRetrying.value = !deniesRead && activeRun(run.value)
    if (!progressRetrying.value && error instanceof ApiError && [401, 403, 404, 501, 503].includes(error.status)) {
      if ([401, 403, 404].includes(error.status)) run.value = null
      issueNotice.value = error.status === 404 ? '当前报告暂无可读取的审核批次。' : '暂时无法读取任务，原件仍可独立查看。'
    } else if (!progressRetrying.value) issueNotice.value = errorText(error)
  }
  if (!signal.aborted && activeRun(run.value)) {
    refreshTimer = setTimeout(() => void readLatest(signal), 3500)
  }
}

/** 从服务端读取当前材料版本、任务和可用运行模式。 */
async function readConfiguration(signal: AbortSignal) {
  try {
    const [settings, jobPage] = await Promise.all([
      api<RunCapabilities>('/ai-review/capabilities', { signal }),
      api<ReviewJobPage>(runsPath.value, { signal }),
    ])
    if (signal.aborted) return
    if (!Array.isArray(settings.modes) || !Array.isArray(jobPage.items) ||
        !Number.isSafeInteger(jobPage.materialRevision)) throw new Error('任务配置回执不完整。')
    capabilities.value = settings
    materialRevision.value = jobPage.materialRevision
    jobs.value = jobPage.items
    currentJob.value = jobPage.items[0] ?? null
    if (!settings.modes.includes(mode.value)) {
      mode.value = settings.modes.includes('AI') ? 'AI' : settings.modes.includes('SEMANTIC') ? 'SEMANTIC' : 'DETERMINISTIC'
    }
  } catch (error) {
    if (signal.aborted || isAbort(error)) return
    capabilities.value = null
    materialRevision.value = undefined
    actionError.value = error instanceof ApiError && [404, 503].includes(error.status)
      ? '暂时无法读取审核任务配置，请刷新重试。' : errorText(error)
  }
}

/** 加载当前授权报告的材料，切换报告时隔离旧结果、文件和复核草稿。 */
async function load() {
  pageRequest?.abort()
  actionRequest?.abort()
  clearTimeout(refreshTimer)
  const next = new AbortController()
  pageRequest = next
  const path = casePath.value
  report.value = null
  files.value = []
  capabilities.value = null
  materialRevision.value = undefined
  jobs.value = []
  currentJob.value = null
  focusedJob = ''
  manualOriginalChoice = false
  startRetry = undefined
  reviewPages.value = ''
  mode.value = 'AI'
  attachment.value = ''
  run.value = null
  runResolved.value = false
  setupOpen.value = false
  consent.value = false
  progressRetrying.value = false
  failure.value = issueNotice.value = actionNotice.value = actionError.value = active.value = ''
  loading.value = true
  try {
    if (props.uploaded) {
      const uploaded = await api<Attachment>(uploadPath.value, { signal: next.signal })
      if (next.signal.aborted) return
      if (uploaded.id !== props.id || uploaded.kind !== 'report_file' || !/\.pdf$/i.test(uploaded.fileName)) {
        throw new Error('上传回执不包含当前 PDF。')
      }
      report.value = { systemName: uploaded.fileName, number: '' }
      files.value = [uploaded]
    } else {
      const [record, materials] = await Promise.all([
        api<CaseDetail>(path, { signal: next.signal }),
        api<CaseAttachmentPage>(path + '/attachments', { signal: next.signal }),
      ])
      if (next.signal.aborted) return
      report.value = record
      files.value = materials.items.filter(file => file.kind === 'report_file' && /\.pdf$/i.test(file.fileName))
    }
    attachment.value = files.value[0]?.id ?? ''
    loading.value = false
    void readLatest(next.signal)
    void readConfiguration(next.signal)
  } catch (error) {
    if (!next.signal.aborted && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (!next.signal.aborted) loading.value = false
  }
}

/** 校对当前预览和完成批次的字节身份，必要时切换到该批次的存档原件。 */
watch([streamURL, () => isComplete(run.value), () => run.value?.run_id], async ([url, complete, runID]) => {
  checksumRequest?.abort()
  verifiedOriginal.value = undefined
  if (!url || !complete || !runID || run.value?.attachment_id !== viewedAttachmentID.value) return
  const next = new AbortController()
  checksumRequest = next
  let checksum = ''
  try {
    const response = await fetch(url, { method: 'HEAD', credentials: 'same-origin', cache: 'no-store', signal: next.signal })
    if (response.ok) checksum = response.headers.get('X-Report-SHA256') ?? ''
  } catch {
    // 由下方的摘要校对决定能否关联，网络失败不产生已验证身份。
  }
  if (next.signal.aborted || url !== streamURL.value || runID !== run.value?.run_id) return
  verifiedOriginal.value = { url, runID, digest: checksum }
  if (!manualOriginalChoice && !viewingArchive.value && !linked.value) {
    attachment.value = archivedChoice
  }
})

watch([attachment, streamURL], () => {
  actionRequest?.abort()
  total.value = 0
  page.value = 1
  pageInput.value = '1'
  active.value = ''
  renderedScale.value = 0
  consent.value = false
  actionNotice.value = actionError.value = ''
})
watch(() => run.value?.run_id, () => { active.value = '' })
watch(page, number => { pageInput.value = String(number) })
watch([reviewPages, mode, materialRevision, () => capabilities.value?.profile], () => { consent.value = false })
watch([() => props.id, () => props.uploaded], () => void load(), { immediate: true })
onBeforeUnmount(() => {
  pageRequest?.abort()
  actionRequest?.abort()
  checksumRequest?.abort()
  clearTimeout(refreshTimer)
})

function refreshReview() {
  if (!pageRequest) return
  void readLatest(pageRequest.signal)
  void readConfiguration(pageRequest.signal)
}

/** 切换到当前报告的指定历史审核批次，并自动对齐其原件与页级结果。 */
function switchBatch(runID: string) {
  if (!runID || runID === run.value?.run_id || !pageRequest) return
  focusedJob = runID
  manualOriginalChoice = false
  active.value = ''
  actionNotice.value = actionError.value = ''
  void readLatest(pageRequest.signal)
}

/** 取消正在排队或执行中的审核任务（仅发起人或系统管理员可用）。 */
async function cancelRun() {
  const target = selectedJob.value
  if (!target || !showCancel.value || cancelling.value || submitting.value || deciding.value) return
  const next = new AbortController()
  actionRequest = next
  cancelling.value = true
  actionError.value = actionNotice.value = ''
  try {
    const updated = await api<ReviewJob>(runsPath.value + '/' + encodeURIComponent(target.id) + '/cancel', {
      method: 'POST', body: {}, signal: next.signal,
    })
    if (next.signal.aborted) return
    jobs.value = jobs.value.map(item => item.id === updated.id ? updated : item)
    if (currentJob.value?.id === updated.id) currentJob.value = updated
    actionNotice.value = updated.status === 'CANCELLED' ? '已取消审核任务。' : '已提交取消请求，正在停止当前任务…'
    if (pageRequest) await readLatest(pageRequest.signal)
  } catch (error) {
    if (!next.signal.aborted && !isAbort(error)) actionError.value = errorText(error)
  } finally {
    cancelling.value = false
  }
}

function openArchivedOriginal() {
  manualOriginalChoice = true
  attachment.value = archivedChoice
}

function jump(number: number) {
  if (Number.isSafeInteger(number) && number >= 1 && number <= total.value) page.value = number
  pageInput.value = String(page.value)
}

function changeZoom(direction: -1 | 1) {
  const step = 25
  const current = zoomPercent.value / step
  const next = direction === 1 ? (Math.floor(current) + 1) * step : (Math.ceil(current) - 1) * step
  zoom.value = Math.max(minZoomPercent, Math.min(maxZoomPercent, next)) / 100
}

function fitWidth() {
  if (zoom.value === 0) return
  renderedScale.value = 0
  zoom.value = 0
}
function select(issue: Issue, target?: number) {
  active.value = issue.item_id
  const wanted = target ?? issueTargetPage(issue, total.value)
  if (linked.value && wanted !== undefined && issue.pages.includes(wanted)) jump(wanted)
}
function jumpToIssue(target?: number) {
  if (!linked.value || target === undefined) return
  jump(target)
  const current = run.value?.items.find(item => item.item_id === active.value && item.pages.includes(target))
  const matching = current ?? run.value?.items.find(item => item.primary_page === target)
    ?? run.value?.items.find(item => item.pages.includes(target))
  if (matching) active.value = matching.item_id
}

/** 提交当前 PDF 的审核任务，任务状态由平台回执更新。 */
async function start() {
  if (!currentAttachment.value || !consent.value || !canStart.value || hasActiveRun.value || submitting.value || deciding.value ||
      !capabilities.value || materialRevision.value === undefined) return
  const input = reviewStartInput(attachment.value, materialRevision.value, capabilities.value,
    reviewPages.value, mode.value, '')
  const signature = JSON.stringify(input)
  if (startRetry?.signature !== signature) startRetry = { signature, key: crypto.randomUUID() }
  input.idempotencyKey = startRetry.key
  const next = new AbortController()
  actionRequest = next
  submitting.value = true
  actionError.value = actionNotice.value = ''
  try {
    const job = await api<ReviewJob>(runsPath.value, { method: 'POST', body: input, signal: next.signal })
    if (next.signal.aborted) return
    if (!job || job.reportId !== props.id || job.attachmentId !== input.attachmentId || !job.id) {
      throw new Error('服务端任务回执与所选报告或原件不一致。')
    }
    focusedJob = job.id
    currentJob.value = job
    jobs.value = [job, ...jobs.value.filter(item => item.id !== job.id)]
    run.value = ['COMPLETED', 'COMPLETED_WITH_GAPS'].includes(job.status) ? null : readReviewRun({
      run_id: job.id, attachment_id: job.attachmentId, report_sha256: job.sourceSha256,
      status: job.status, items: [], limitations: [], failure_code: job.failureCode,
    })
    startRetry = undefined
    consent.value = false
    setupOpen.value = false
    actionNotice.value = '审核任务已提交。'
    if (pageRequest) await readLatest(pageRequest.signal)
  } catch (error) {
    if (!next.signal.aborted && !isAbort(error)) {
      actionError.value = errorText(error)
      if (error instanceof ApiError && error.status === 409 && pageRequest) {
        consent.value = false
        await Promise.all([readConfiguration(pageRequest.signal), readLatest(pageRequest.signal)])
      }
    }
  } finally {
    submitting.value = false
  }
}

/** 向业务平台追加判定，保存成功后用真实回执更新当前批次的单条状态。 */
async function save(issue: Issue, decision: Decision, comment: string) {
  if (!canDecide.value || !run.value || deciding.value || submitting.value) return
  const runID = run.value.run_id
  const next = new AbortController()
  actionRequest = next
  deciding.value = issue.item_id
  actionError.value = actionNotice.value = ''
  try {
    const response = await api<HumanDecision | { human_decision: HumanDecision }>(
      runsPath.value + '/' + encodeURIComponent(runID) + '/decisions',
      { method: 'POST', body: { item_id: issue.item_id, decision, comment: comment.trim() }, signal: next.signal },
    )
    if (next.signal.aborted || run.value?.run_id !== runID) return
    const recorded = response && ('human_decision' in response ? response.human_decision : response)
    if (!recorded || recorded.decision !== decision || !recorded.decided_at) {
      if (pageRequest) await readLatest(pageRequest.signal)
      return
    }
    run.value = { ...run.value, items: run.value.items.map(item =>
      item.item_id === issue.item_id ? { ...item, human_decision: recorded } : item) }
    actionNotice.value = decisionLabels[recorded.decision] + '已保存。'
  } catch (error) {
    if (!next.signal.aborted && !isAbort(error)) actionError.value = errorText(error)
  } finally {
    deciding.value = ''
  }
}

function setSplit(event: PointerEvent) {
  const divider = event.currentTarget as HTMLElement
  const bounds = divider.parentElement?.getBoundingClientRect()
  if (!bounds?.width) return
  divider.setPointerCapture(event.pointerId)
  divider.onpointermove = move => {
    split.value = Math.max(33, Math.min(72, Math.round((move.clientX - bounds.left) / bounds.width * 100)))
  }
  divider.onlostpointercapture = () => { divider.onpointermove = null }
}

function resizeByKey(event: KeyboardEvent) {
  if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
    event.preventDefault()
    split.value = Math.max(33, Math.min(72, split.value + (event.key === 'ArrowLeft' ? -3 : 3)))
  }
}
</script>

<template>
  <main class="report-review">
    <header class="review-header">
      <div class="review-heading">
        <a v-if="uploaded" class="back-link" href="/review/#reports"><ArrowLeft :size="16" aria-hidden="true" />返回报告审核</a>
        <RouterLink v-else class="back-link" :to="casePath"><ArrowLeft :size="16" aria-hidden="true" />返回测评报告</RouterLink>
        <div class="review-title-line">
          <h1>智能报告审阅</h1>
          <p v-if="report" class="review-identity">
            <span>{{ report.systemName }}</span><span v-if="report.number" class="report-number">{{ report.number }}</span>
          </p>
        </div>
      </div>
      <div v-if="report" class="review-actions">
        <select v-if="jobs.length > 1" class="review-control batch-select" :value="run?.run_id || jobs[0]?.id"
          aria-label="切换审核批次" :disabled="loading || Boolean(deciding)"
          @change="switchBatch(($event.target as HTMLSelectElement).value)">
          <option v-for="job in jobs" :key="job.id" :value="job.id">{{ formatBatchLabel(job) }}</option>
        </select>
        <span v-if="run" class="review-status" :data-status="run.status">
          {{ cancelPending ? '取消中' : runLabels[run.status] }}
        </span>
        <button v-if="showCancel" type="button" class="review-control review-cancel"
          :disabled="cancelling || submitting" @click="cancelRun">
          <Square :size="13" aria-hidden="true" />{{ cancelling ? '取消中…' : '取消审核' }}
        </button>
        <button v-if="currentAttachment && canStart && run" type="button" class="review-control"
          :aria-expanded="showSetup" @click="setupOpen = !setupOpen">
          <SlidersHorizontal :size="15" aria-hidden="true" />{{ showSetup ? '收起审核设置' : '重新审核' }}
        </button>
        <button type="button" class="review-control" :disabled="loading || Boolean(deciding)" @click="refreshReview">
          <RefreshCw :size="15" aria-hidden="true" />刷新结果
        </button>
      </div>
    </header>

    <p v-if="loading" role="status">正在读取报告与原件…</p>
    <p v-if="failure" role="alert" class="review-warning">{{ failure }} <button type="button" @click="load">重试</button></p>
    <template v-if="report">
      <p v-if="!files.length && !archiveURL" class="review-warning" role="status">
        暂无报告正文 PDF。请在测评报告详情上传原件。
      </p>
      <form v-if="showSetup" class="review-setup" aria-labelledby="review-setup-title" @submit.prevent="start">
        <div class="setup-head">
          <h2 id="review-setup-title"><SlidersHorizontal :size="17" aria-hidden="true" />{{ run ? '发起新审核' : '开始审核' }}</h2>
          <button v-if="run" type="button" class="review-control setup-close" @click="setupOpen = false">收起</button>
        </div>
        <div class="setup-fields can-start">
          <label class="setup-field setup-original">
            <span>报告原件</span>
            <span v-if="uploaded && !isComplete(run)" class="setup-file">{{ currentAttachment?.fileName }}</span>
            <select v-else v-model="attachment" aria-label="报告原件" @change="manualOriginalChoice = true">
              <option v-for="file in files" :key="file.id" :value="file.id">{{ file.fileName }}</option>
              <option v-if="archiveURL" :value="archivedChoice">本次审核存档原件</option>
            </select>
          </label>
          <label class="setup-field">
            <span>审核模式</span>
            <select v-model="mode" aria-label="审核模式" :disabled="hasActiveRun || submitting">
              <option v-for="option in capabilities?.modes" :key="option" :value="option">
                {{ reviewModeLabels[option] }}
              </option>
            </select>
          </label>
        </div>
        <details class="setup-advanced">
          <summary>高级选项：按物理页范围审核<span v-if="reviewPages.trim()" class="setup-advanced-tag">已设置</span></summary>
          <label class="setup-field setup-pages">
            <span>物理页范围（留空为整份报告，例如 1-30,45）</span>
            <input v-model="reviewPages" maxlength="4096" placeholder="留空为整份报告"
              :disabled="hasActiveRun || submitting" aria-label="审核物理页范围" />
          </label>
        </details>
        <div class="setup-footer">
          <div class="setup-authorization">
            <label class="setup-consent"><input v-model="consent" type="checkbox" :disabled="hasActiveRun || submitting" />授权处理当前原件</label>
            <p v-if="capabilities?.processingNotice" class="setup-note">{{ capabilities.processingNotice }}</p>
          </div>
          <button type="submit" class="review-control review-start" :disabled="!consent || hasActiveRun || submitting || Boolean(deciding)">
            <ScanLine :size="17" aria-hidden="true" />{{ submitting ? '提交中…' : '开始审核' }}
          </button>
        </div>
      </form>
      <ReviewRunProgress v-if="run" :run="run" :retrying="progressRetrying" />
      <p v-if="run?.failure_code" role="alert" class="review-warning">任务诊断 {{ run.failure_code }}</p>
      <p v-if="actionError" class="review-warning" role="alert">{{ actionError }}</p>
      <p v-if="actionNotice" role="status" class="review-notice">{{ actionNotice }}</p>
      <p v-if="issueNotice" role="status" class="review-notice">{{ issueNotice }}</p>
      <p v-if="mismatch" class="review-warning" role="status">
        {{ mismatch }} 跳页与复核暂不可用。
        <button v-if="archiveURL && !viewingArchive" type="button" @click="openArchivedOriginal">查看本次审核原件</button>
      </p>
      <div class="review-columns" :class="{ 'with-setup': showSetup }" :style="{ '--review-split': split + '%' }">
        <section class="review-pdf" :aria-label="viewingArchive ? '本次审核存档原件' : currentAttachment ? '原件 ' + currentAttachment.fileName : '报告原件'">
          <header class="pdf-panel-head">
            <h2><FileText :size="17" aria-hidden="true" />报告原件</h2>
            <select v-if="hasMultipleOriginals && !showSetup" v-model="attachment" class="pdf-original-select"
              aria-label="切换报告原件" @change="manualOriginalChoice = true">
              <option v-for="file in files" :key="file.id" :value="file.id">{{ file.fileName }}</option>
              <option v-if="archiveURL" :value="archivedChoice">本次审核存档原件</option>
            </select>
            <span v-else-if="currentAttachment && !showSetup" class="pdf-original-name">{{ currentAttachment.fileName }}</span>
          </header>
          <div class="pdf-toolbar" role="group" aria-label="原件工具栏">
            <div class="pdf-tools" role="group" aria-label="原件页码">
              <button type="button" class="review-control icon-button" aria-label="上一页" title="上一页"
                :disabled="page <= 1" @click="jump(page - 1)"><ChevronLeft :size="17" aria-hidden="true" /></button>
              <form class="pdf-page-number" @submit.prevent="jump(Number(pageInput))">
                <input v-model="pageInput" type="text" inputmode="numeric" aria-label="物理页码" :disabled="!total" />
                <span>/ {{ total || '—' }} 页</span>
              </form>
              <button type="button" class="review-control icon-button" aria-label="下一页" title="下一页"
                :disabled="!total || page >= total" @click="jump(page + 1)"><ChevronRight :size="17" aria-hidden="true" /></button>
            </div>
            <div class="pdf-tools" role="group" aria-label="问题页导航">
              <button type="button" class="review-control" :disabled="previousIssue === undefined" @click="jumpToIssue(previousIssue)">上一问题页</button>
              <button type="button" class="review-control" :disabled="nextIssue === undefined" @click="jumpToIssue(nextIssue)">下一问题页</button>
            </div>
            <div class="pdf-tools pdf-view-controls" role="group" aria-label="原件显示设置">
              <div class="pdf-tools pdf-zoom" role="group" aria-label="原件缩放">
                <button type="button" class="review-control icon-button" aria-label="缩小原件" title="缩小原件"
                  :disabled="!total || !zoomPercent || zoomPercent <= minZoomPercent"
                  @click="changeZoom(-1)"><Minus :size="17" aria-hidden="true" /></button>
                <span class="zoom-percent" role="status">{{ zoomPercent ? zoomPercent + '%' : '—' }}</span>
                <button type="button" class="review-control icon-button" aria-label="放大原件" title="放大原件"
                  :disabled="!total || !zoomPercent || zoomPercent >= maxZoomPercent"
                  @click="changeZoom(1)"><Plus :size="17" aria-hidden="true" /></button>
              </div>
              <button type="button" class="review-control" :disabled="!total" :aria-pressed="zoom === 0"
                @click="fitWidth">适应页宽</button>
              <button type="button" class="review-control icon-button" aria-label="旋转 90°" title="旋转 90°"
                :disabled="!total" @click="rotation = (rotation + 90) % 360"><RotateCw :size="16" aria-hidden="true" /></button>
            </div>
            <div v-if="activeIssue && evidencePages.length" class="pdf-evidence-pages"
              role="group" aria-label="当前问题的原件页">
              <button v-for="number in evidencePages" :key="number" type="button" class="review-control" :aria-pressed="number === page"
                @click="jump(number)">第 {{ number }} 页{{ number === activeIssue.primary_page ? ' · 主' : ' · 关联' }}</button>
            </div>
          </div>
          <PdfPageCanvasViewer fill :url="streamURL" :page="page" :zoom="zoom" :rotation="rotation"
            @update:total="total = $event" @update:page="page = $event" @update:scale="renderedScale = $event" />
        </section>
        <div class="review-divider" role="separator" tabindex="0" aria-label="调整原件与问题栏宽度"
          aria-orientation="vertical" :aria-valuenow="split" :aria-valuemin="33" :aria-valuemax="72"
          @pointerdown="setSplit" @keydown="resizeByKey"></div>
        <ReviewIssuePanel :run="isComplete(run) ? run : null" :page="page" :linked="reviewable"
          :active="active" :busy="deciding" :writable="canDecide && !submitting"
          :markdown-url="markdownURL" @select="select" @decide="save" />
      </div>
      <details v-if="selectedJob?.id && run?.run_id === selectedJob.id" class="review-limits">
        <summary>本次审核参数</summary>
        <dl>
          <dt>审核模式</dt><dd>{{ reviewModeLabels[selectedJob.mode] }}</dd>
          <dt>物理页范围</dt><dd>{{ selectedJob.pages === 'all' ? '整份报告' : selectedJob.pages }}</dd>
        </dl>
      </details>
    </template>
  </main>
</template>

<style scoped>
.report-review {
  --review-border: #dce4ee;
  --review-text: #1f334b;
  --review-muted: #52647a;
  --review-accent: var(--c-primary, #185fa5);
  --review-surface: #fff;
  --review-radius: 12px;
  --review-shadow: 0 2px 5px #1e3a5710;
  --review-heading-height: 46px;
  box-sizing: border-box;
  width: 100%;
  max-width: 1680px;
  margin-inline: auto;
  padding: 12px clamp(14px, 2.4vw, 32px) 22px;
  color: var(--review-text);
  container: review / inline-size;
}
.back-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 28px;
  color: var(--review-muted);
  font-size: 13px;
  text-decoration: none;
}
.back-link:hover { color: var(--review-accent); }
.review-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 20px;
  margin: 0 0 12px;
}
.review-heading { min-width: 0; display: grid; gap: 3px; }
.review-title-line { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 14px; }
.review-heading h1 { margin: 0; font-size: clamp(20px, 2vw, 24px); line-height: 1.25; letter-spacing: -.02em; }
.review-identity { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 10px; margin: 0; overflow-wrap: anywhere; }
.review-identity > :first-child { color: var(--review-muted); font-size: 14px; }
.report-number { color: var(--review-muted); font-size: 12px; font-variant-numeric: tabular-nums; }
.review-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.review-status {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-height: 28px;
  padding: 3px 10px;
  border-radius: 999px;
  background: #e6f1fb;
  color: #18568f;
  font-size: 12px;
  font-weight: 650;
}
.review-status::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.review-status:is([data-status="COMPLETED"], [data-status="COMPLETED_WITH_GAPS"]) { background: #e7f4ec; color: #256140; }
.review-control {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 36px;
  padding: 5px 11px;
  border: 1px solid var(--review-border);
  border-radius: 7px;
  background: var(--review-surface);
  color: var(--review-text);
  font: inherit;
  font-size: 13px;
  line-height: 1.3;
  cursor: pointer;
}
.review-control:enabled:hover { border-color: #9eb6cd; background: #f1f6fb; }
.review-control:disabled { opacity: .55; cursor: default; }
.batch-select { max-width: 260px; text-overflow: ellipsis; font-variant-numeric: tabular-nums; }
.review-cancel { border-color: #e4b4b0; color: #9a2825; background: #fff6f5; }
.review-cancel:enabled:hover { border-color: #d08882; background: #fdeae8; }
.review-cancel svg { color: currentColor; }
.report-review :is(button, input, select, a, summary, [role="separator"]):focus-visible {
  outline: 2px solid var(--review-accent);
  outline-offset: 2px;
}
.review-setup, .review-pdf, .review-limits {
  min-width: 0;
  border: 1px solid var(--review-border);
  border-radius: var(--review-radius);
  background: var(--review-surface);
  box-shadow: var(--review-shadow);
}
.review-setup { margin: 0 0 12px; }
.setup-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 16px 10px; }
.review-setup h2, .pdf-panel-head h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 15px; line-height: 1.25; }
.setup-close { min-height: 30px; padding: 3px 10px; font-size: 12px; }
.review-setup h2 svg, .pdf-panel-head h2 svg, .review-actions svg { color: var(--review-accent); flex: none; }
.setup-fields { display: grid; align-items: start; gap: 12px; padding: 0 16px 12px; }
.setup-fields.can-start { grid-template-columns: minmax(0, 2fr) minmax(0, 1.15fr); }
.setup-field { display: grid; min-width: 0; gap: 5px; color: var(--review-muted); font-size: 13px; font-weight: 600; }
.setup-file { display: block; padding: 9px 11px; border: 1px solid var(--review-border); border-radius: 7px; color: var(--review-text); overflow-wrap: anywhere; }
.setup-advanced { padding: 0 16px 12px; font-size: 13px; color: var(--review-muted); }
.setup-advanced summary { display: inline-flex; align-items: center; gap: 8px; cursor: pointer; font-weight: 600; }
.setup-advanced-tag { padding: 1px 7px; border-radius: 999px; background: #e6f1fb; color: #18568f; font-size: 11px; }
.setup-pages { margin-top: 8px; max-width: 420px; }
.setup-field input, .setup-field select, .pdf-page-number input, .pdf-original-select {
  box-sizing: border-box;
  min-width: 0;
  min-height: 38px;
  margin: 0;
  padding: 5px 10px;
  border: 1px solid #cdd9e6;
  border-radius: 7px;
  background: var(--review-surface);
  color: var(--review-text);
  font: inherit;
}
.setup-field input, .setup-field select { width: 100%; font-size: 14px; font-weight: 450; }
.setup-field select, .pdf-original-select { text-overflow: ellipsis; }
.setup-field input:disabled, .setup-field select:disabled { background: #f5f7fb; color: var(--review-muted); }
.setup-empty, .setup-note { margin: 0; color: var(--review-muted); font-size: 13px; overflow-wrap: anywhere; }
.setup-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px 22px;
  padding: 10px 16px;
  border-top: 1px solid #e9eef4;
  border-radius: 0 0 var(--review-radius) var(--review-radius);
  background: #f8fafd;
}
.setup-authorization { min-width: 0; }
.setup-consent { display: flex; align-items: center; gap: 8px; min-height: 30px; width: fit-content; font-size: 14px; font-weight: 600; cursor: pointer; }
.setup-consent input { margin: 0; width: 17px; height: 17px; flex: none; accent-color: var(--review-accent); }
.setup-note { padding: 0 0 2px 25px; line-height: 1.5; }
.review-start { flex: none; min-width: 112px; min-height: 40px; padding-inline: 14px; border-color: transparent; background: var(--review-accent); color: white; font-size: 14px; font-weight: 650; }
.review-start:enabled:hover { border-color: transparent; background: var(--c-primary-hover, #104c86); }
.review-start:disabled { opacity: 1; color: #50657d; background: #e6edf5; }
.review-warning { margin: 0 0 10px; padding: 8px 12px; border: 1px solid #f4ddb1; border-radius: 8px; background: #fff6e5; color: #734416; font-size: 13px; overflow-wrap: anywhere; }
.review-warning button { margin-inline-start: 6px; }
.review-notice { margin: 0 0 10px; color: var(--review-muted); font-size: 13px; }
.review-columns {
  display: grid;
  grid-template-columns: minmax(0, calc(var(--review-split) - 7px)) 14px minmax(0, 1fr);
  block-size: clamp(500px, calc(100dvh - 185px), 1120px);
}
.review-columns.with-setup {
  block-size: clamp(440px, calc(100dvh - 385px), 960px);
}
.review-pdf { display: flex; min-height: 0; flex-direction: column; overflow: hidden; }
.pdf-panel-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: var(--review-heading-height); padding: 0 14px; border-bottom: 1px solid #e9eef4; }
.pdf-original-select { min-height: 30px; max-width: min(55%, 360px); padding: 3px 8px; font-size: 12px; }
.pdf-original-name { min-width: 0; overflow: hidden; color: var(--review-muted); font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
.pdf-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; padding: 9px 12px; border-bottom: 1px solid var(--review-border); background: #f8fafd; }
.pdf-tools { display: flex; align-items: center; gap: 5px; flex-wrap: wrap; max-width: 100%; }
.pdf-tools .review-control, .pdf-evidence-pages .review-control, .pdf-page-number input { min-height: 34px; }
.icon-button { width: 34px; padding-inline: 0; }
.pdf-page-number { display: flex; align-items: center; gap: 6px; white-space: nowrap; color: var(--review-muted); font-size: 13px; font-variant-numeric: tabular-nums; }
.pdf-page-number input { width: 3.4em; padding-inline: 3px; text-align: center; }
.pdf-view-controls { margin-left: auto; flex-wrap: nowrap; }
.pdf-zoom { flex-wrap: nowrap; }
.zoom-percent { min-width: 3.1em; color: var(--review-muted); font-size: 13px; font-variant-numeric: tabular-nums; text-align: center; }
.pdf-view-controls .review-control[aria-pressed="true"] { color: #135189; background: #e6f1fb; border-color: #a8c1dc; }
.pdf-evidence-pages { display: flex; flex-wrap: wrap; gap: 6px; flex: 1 0 100%; max-height: 92px; padding: 2px; overflow: auto; }
.pdf-evidence-pages button[aria-pressed="true"] { color: #135189; background: #e6f1fb; border-color: #91b4dc; }
.review-divider { display: grid; place-items: center; cursor: col-resize; touch-action: none; }
.review-divider::before { content: ''; width: 4px; height: 28px; border-radius: 4px; background: #a8b9cc; }
.review-divider:hover::before, .review-divider:focus-visible::before { background: var(--review-accent); }
.review-limits { margin-top: 12px; padding: 10px 15px; font-size: 13px; overflow-wrap: anywhere; }
.review-limits summary { width: fit-content; font-weight: 650; cursor: pointer; }
.review-limits dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 6px 15px; margin-bottom: 0; }
.review-limits dd { margin: 0; color: var(--review-muted); }
@container review (max-width: 810px) {
  .review-columns, .review-columns.with-setup { grid-template-columns: minmax(0, 1fr); block-size: auto; gap: 14px; }
  .review-pdf { block-size: clamp(385px, 64dvh, 680px); }
  .review-divider { display: none; }
  .setup-fields.can-start { grid-template-columns: minmax(0, 1fr); }
}
@container review (max-width: 480px) {
  .review-header { align-items: flex-start; margin-bottom: 12px; }
  .setup-head, .setup-fields, .setup-advanced, .setup-footer { padding-inline: 13px; }
  .setup-footer { align-items: stretch; flex-direction: column; }
  .review-start { width: 100%; }
  .pdf-view-controls { margin-left: 0; }
}
</style>
