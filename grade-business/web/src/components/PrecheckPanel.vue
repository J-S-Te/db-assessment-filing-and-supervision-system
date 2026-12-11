<script setup lang="ts">
import { auditCheckpointLabel, localizeAuditCheckpointText } from '../lib/filingAuditCheckpointLabels'
import { computed, onBeforeUnmount, ref, shallowRef, useId, watch } from 'vue'
import { Check, CheckCircle2, Clock3, FileSearch, LoaderCircle } from '@lucide/vue'
import { api, ApiError, attachmentURL, errorText, isAbort, params } from '../lib/api'
import { filingAuditScopeLabels, filingRuleExecutionLabels as ruleExecutionLabels } from '../lib/domain'
import { canReuseCompletedAudit } from '../lib/filingReviewExport'
import { filingReviewRuleId, issueReviewCitations } from '../lib/filingReviewEvidence'
import { precheckGapReview } from '../lib/precheckFocus'
import type { FilingAuditIssue, FilingRuleEvidence, Precheck, PrecheckTraceStage } from '../lib/domain'
import {
  formatPrecheckDuration, precheckFieldProgress, precheckFlowNodes, precheckObservationOffset,
  precheckProgress, precheckTotalDuration, precheckWindowObligationLabel, precheckWindowProgress, visualRecheckTarget,
} from '../lib/precheckProgress'
import type { PrecheckCoverageGap } from '../lib/precheckProgress'
import { hasPermission } from '../lib/session'
import PrecheckStageDetail from './PrecheckStageDetail.vue'
import V2RouteDialog from './V2RouteDialog.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ path: string; revision: string; reviewLink?: string }>()
const latest = shallowRef<Precheck>()
const loading = ref(false)
type PrecheckStartMode = 'regular' | 'fresh' | 'visual'
const starting = ref<PrecheckStartMode>()
const reuseNotice = ref('')
// 节点明细和调用正文入口暂时关闭；流程节点只展示耗时与状态，不展开内部明细。
const reviewInternalsEnabled = false
const authorizeTargetImages = ref(false)
const pendingStart = ref<boolean>()
const cancelling = ref(false)
const canRecheckVisual = computed(() => hasPermission('admin.grade.filing.audit'))
const hasActiveJob = computed(() =>
  latest.value?.status === 'queued' || latest.value?.status === 'running')
const startDisabled = computed(() =>
  Boolean(starting.value) || cancelling.value || loading.value || isActive.value)
const failure = ref('')
const retryingRead = ref(false)
const published = computed(() => latest.value && !latest.value.stale &&
  (latest.value.status === 'succeeded' || latest.value.status === 'failed') ? latest.value : undefined)
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined
let observationReceivedAt = performance.now()
const timeSinceObservation = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | undefined
const reviewStates = {
  pending: '等待审核', reviewing: '独立审核中', retrying: '正在续审',
  reviewed: '已审核', unreadable: '未读取到可审核内容', failed: 'AI 审核失败',
}
const isActive = computed(() => !latest.value?.stale && hasActiveJob.value)
const initialReview = computed(() => isActive.value ? latest.value?.initialReview : undefined)
const initialUploadedMaterials = computed(() => initialReview.value?.findings?.filter(finding =>
  finding.ruleId.endsWith('.present') && finding.attachmentId) ?? [])
const initialMissingMaterials = computed(() => initialReview.value?.findings?.filter(finding =>
  finding.ruleId.endsWith('.missing')) ?? [])
const initialReceipts = computed(() => initialReview.value?.coverage.subchecks?.filter(item =>
  (item.status === 'checked' || item.status === 'issue_found' || item.status === 'not_applicable') &&
  item.evidence?.some(evidence => evidence.attachmentId && evidence.location)) ?? [])
const activeMaterialCount = computed(() => latest.value?.materialReviews?.filter(item =>
  item.status === 'reviewing' || item.status === 'retrying').length ?? 0)
const progress = computed(() => precheckProgress(latest.value))
const flowNodes = computed(() => precheckFlowNodes(latest.value, timeSinceObservation.value))
const flowElement = ref<HTMLOListElement>()
const currentFlowStage = computed(() => flowNodes.value.find(node => node.status === 'current')?.stage)
const selectedFlowStage = ref<PrecheckTraceStage>()
const selectedFlowNode = computed(() => flowNodes.value.find(node => node.stage === selectedFlowStage.value))
const flowDetailId = useId()
const fieldProgress = computed(() => precheckFieldProgress(latest.value?.coverage?.subchecks))
const gapReviews = computed(() => {
  const job = latest.value
  return job?.coverage?.gaps?.map((gap, index) => ({ gap, review: precheckGapReview(job, index) })) ?? []
})
const windowRows = computed(() => latest.value?.coverage?.windowLedger?.map(window => ({
  ...window,
  progress: precheckWindowProgress(window.obligations),
})) ?? [])
const windowProgress = computed(() => precheckWindowProgress(windowRows.value.flatMap(window => window.obligations)))
const windowSubcheckTitles: Record<string, string> = {
  business_matrix: '业务信息等级矩阵', service_matrix: '系统服务等级矩阵',
}
const totalDuration = computed(() => latest.value?.elapsed_ms ?? precheckTotalDuration(latest.value, timeSinceObservation.value))
const ruleCounts = computed(() => latest.value?.recommendation?.ruleCounts)
const ruleTotal = computed(() => Object.values(ruleCounts.value ?? {}).reduce((sum, count) => sum + count, 0))
const ruleTitles = computed(() => new Map(latest.value?.coverage?.ruleExecutions?.map(rule => [rule.ruleId, rule.title])))
const ruleReceipts = computed(() => {
  const coverage = latest.value?.coverage
  return (coverage?.ruleExecutions ?? []).map(rule => ({
    ...rule,
    receipts: (coverage?.subchecks ?? []).flatMap((item, index) =>
      filingReviewRuleId(item.ruleId, item.key) === rule.ruleId ? [{ item, index }] : []),
  }))
})
const adviceTitles = { correct: '建议补正', manual_review: '建议人工复核', pass: '建议通过材料审核' }
const gapCodeLabels: Record<string, string> = {
  model_incomplete: '模型未完成规则',
  field_unverified: '字段未核验',
  visual_unverified: '图像未核验',
  budget_skipped: '预算耗尽跳过',
  unreadable: '原件不可读',
  no_text_layer: '无可读文本层',
  execution_failed: '执行中断',
}
const gapSummary = computed(() => (latest.value?.gapCodes ?? []).map(code => gapCodeLabels[code] ?? code))
const integrityProblems = computed(() => latest.value?.integrityProblems ?? [])
const issueLists = computed(() => {
  const recommendation = latest.value?.recommendation
  const pending = recommendation?.pendingIssues ?? []
  // 覆盖缺口与结构性待核单独分组，避免淹没需要人工判断的正式问题。
  const isGap = (issue: FilingAuditIssue) => issue.kind === 'coverage' || issue.source === 'coverage'
  const gaps = pending.filter(isGap)
  const rest = pending.filter(issue => !isGap(issue))
  const originals = rest.filter(issueNeedsOriginalInspection)
  const others = rest.filter(issue => !issueNeedsOriginalInspection(issue))
  return [
    { title: '已确认问题', items: recommendation?.confirmedIssues },
    { title: '待人工核实', items: others },
    { title: '需查看原件（用章/图像）', items: originals },
    { title: '审核缺口（未能核验）', items: gaps },
  ].filter(list => list.items?.length)
})

/**
 * 用途 判断事项是否必须回看原件：用章规则或仅有图像位置的依据。
 * 参数 issue 为待人工核实的机器问题。
 * 返回值 需要人工查看原件时为真。
 */
function issueNeedsOriginalInspection(issue: FilingAuditIssue) {
  if (issue.ruleId === 'seals') return true
  return issue.evidence?.some(item => item.kind === 'image_location') ?? false
}

/**
 * 用途 显示具体原件、合订材料范围和证据位置，便于区分同一附件的双方引用。
 * 参数 evidence 为当前预审发布的原文依据。
 * 返回值 证据链接文字，缺少可展示描述时使用查看材料。
 */
function evidenceLabel(evidence: FilingRuleEvidence) {
  const label = [evidence.fileName, evidence.scopeId && filingAuditScopeLabels[evidence.scopeId], evidence.location]
    .filter(Boolean).join(' · ') || '查看材料'
  // 引文回查开启后，未能在原件中定位的依据需要提示复核。
  return evidence.verificationStatus === 'unverifiable' ? `${label} · 未能定位` : label
}

/**
 * 用途 停止前一项预审的查询和计时。
 * 参数 无。
 * 返回值 新请求控制器。
 */
function renewRequest(): AbortController {
  clearTimeout(timer)
  request?.abort()
  request = new AbortController()
  return request
}

/**
 * 用途 查询预审任务并在当前任务遇到临时查询错误时继续刷新。
 * 参数 identifier 为任务标识或 latest，quiet 表示是否为后台刷新。
 * 返回值 异步查询任务，更新结果或错误提示。
 */
async function read(identifier = 'latest', quiet = false) {
  const next = renewRequest()
  const path = props.path
  if (!quiet) loading.value = true
  if (!retryingRead.value) failure.value = ''
  try {
    const result = await api<Precheck>(path + '/prechecks/' + encodeURIComponent(identifier), { signal: next.signal })
    if (request === next) update(result)
  } catch (error) {
    if (request !== next || isAbort(error)) return
    if (identifier === 'latest' && error instanceof ApiError && error.status === 404) {
      latest.value = undefined
      failure.value = ''
      retryingRead.value = false
      return
    }
    failure.value = errorText(error)
    const active = latest.value
    retryingRead.value = Boolean(active && isActive.value &&
      (!(error instanceof ApiError) || error.status === 408 || error.status === 429 || error.status >= 500))
    if (retryingRead.value && active) timer = setTimeout(() => void read(active.id, true), 2000)
  } finally {
    if (request === next) loading.value = false
  }
}

/**
 * 用途 将任务状态呈现在当前记录上，并在等待或运行中继续刷新。
 * 参数 result 为已经确认属于当前记录的任务。
 * 返回值 无。
 */
function update(result: Precheck) {
  const receivedAt = performance.now()
  const offset = precheckObservationOffset(latest.value, result, receivedAt - observationReceivedAt)
  observationReceivedAt = receivedAt - offset
  timeSinceObservation.value = offset
  failure.value = ''
  retryingRead.value = false
  if (latest.value?.id !== result.id) selectedFlowStage.value = undefined
  latest.value = result
  if (!result.stale && (result.status === 'queued' || result.status === 'running')) {
    timer = setTimeout(() => void read(result.id, true), 700)
  }
}

/**
 * 用途 提交预审或局部复核，沿用同一任务刷新机制。
 * 参数 endpoint 为当前备案的提交地址，mode 为本次操作，body 为可选请求数据。
 * 返回值 提交任务，成功后更新页面和轮询状态。
 */
async function submit(endpoint: string, mode: PrecheckStartMode, body?: object) {
  if (startDisabled.value) return
  const current = renewRequest()
  starting.value = mode
  failure.value = ''
  try {
    const result = await api<Precheck>(endpoint, { method: 'POST', body, signal: current.signal })
    if (request === current) update(result)
  } catch (error) {
    if (request === current && !isAbort(error)) {
      const message = errorText(error)
      failure.value = mode === 'visual' ? `图像复核提交失败。${message}` : message
    }
  } finally {
    if (request === current) starting.value = undefined
  }
}

/**
 * 用途 为当前备案打开普通预审或从头重审的外部处理确认弹窗。
 * 参数 fromScratch 表示是否忽略历史 AI 审核结果。
 * 返回值 无。
 */
function start(fromScratch = false) {
  if (startDisabled.value) return
  reuseNotice.value = ''
  if (!fromScratch && latest.value?.status === 'succeeded' &&
    canReuseCompletedAudit(latest.value.stale, latest.value.coverage)) {
    const incomplete = latest.value.coverage?.status !== 'complete' || latest.value.coverage.quality?.status !== 'complete'
    reuseNotice.value = incomplete
      ? '材料与规则未变化，已复用上次审核结果；覆盖或质量不完整，建议从头重审。'
      : '材料与规则未变化，已复用上次完整审核结果；如需重新生成，请点“从头重新预审”。'
    return
  }
  authorizeTargetImages.value = false
  pendingStart.value = fromScratch
}

/**
 * 用途 用户确认外部处理后提交当前备案预审。
 * 参数 无。
 * 返回值 已确认时的异步提交任务，否则为空。
 */
function confirmStart() {
  const fromScratch = pendingStart.value
  if (fromScratch === undefined || startDisabled.value) return
  pendingStart.value = undefined
  const endpoint = props.path + '/prechecks' + params({ force_refresh: fromScratch ? 'true' : undefined })
  return submit(endpoint, fromScratch ? 'fresh' : 'regular', {
    authorizeExternalProcessing: true,
    ...(authorizeTargetImages.value ? { authorizeTargetImages: true } : {}),
  })
}

/**
 * 用途 仅对当前预审批次发布的一处拓扑缺口提交图像复核。
 * 参数 gap 为用户在本批覆盖结果中选中的待核验记录。
 * 返回值 符合权限和提交条件时返回提交任务，否则为空。
 */
function recheckVisual(gap: PrecheckCoverageGap) {
  const job = latest.value
  if (!canRecheckVisual.value || !job?.coverage?.gaps?.includes(gap)) return

  const target = visualRecheckTarget(job, gap)
  if (!target) return

  const endpoint = props.path + '/prechecks/' + encodeURIComponent(job.id) + '/visual-recheck'
  return submit(endpoint, 'visual', target)
}

/**
 * 用途 结束当前备案选中的待领或在途批次，更新其显示状态。
 * 参数 无。
 * 返回值 异步操作，失败时在预审面板显示错误。
 */
async function cancel() {
  const job = latest.value
  if (!job || !hasActiveJob.value || cancelling.value || loading.value) return
  const current = renewRequest()
  cancelling.value = true
  failure.value = ''
  retryingRead.value = false
  try {
    const endpoint = props.path + '/prechecks/' + encodeURIComponent(job.id) + '/cancel'
    const result = await api<Precheck>(endpoint, { method: 'POST', signal: current.signal })
    if (request === current) update(result)
  } catch (error) {
    if (request !== current || isAbort(error)) return
    if (error instanceof ApiError && error.status === 409) {
      cancelling.value = false
      void read()
    } else {
      failure.value = errorText(error)
    }
  } finally {
    if (request === current) cancelling.value = false
  }
}

watch(() => [props.path, props.revision], () => {
  selectedFlowStage.value = undefined
  latest.value = undefined
  starting.value = undefined
  pendingStart.value = undefined
  cancelling.value = false
  retryingRead.value = false
  void read()
}, { immediate: true })
watch(currentFlowStage, () => {
  const scroller = flowElement.value
  const current = scroller?.querySelector<HTMLElement>('[aria-current="step"]')
  if (!scroller || !current || scroller.scrollWidth <= scroller.clientWidth) return
  const view = scroller.getBoundingClientRect()
  const step = current.getBoundingClientRect()
  if (step.left < view.left || step.right > view.right) {
    scroller.scrollLeft += step.left - view.left - (view.width - step.width) / 2
  }
}, { flush: 'post' })
watch(isActive, active => {
  clearInterval(elapsedTimer)
  if (active) elapsedTimer = setInterval(() => {
    timeSinceObservation.value = performance.now() - observationReceivedAt
  }, 1000)
})
onBeforeUnmount(() => {
  clearInterval(elapsedTimer)
  clearTimeout(timer)
  request?.abort()
})
</script>

<template>
  <section v-if="!$slots.default" v-bind="$attrs" class="panel detail-panel" aria-labelledby="precheck-title">
    <header class="panel-heading panel-compact precheck-heading">
      <div class="heading-icon"><FileSearch :size="20" aria-hidden="true" /><h2 id="precheck-title">材料规则预审</h2></div>
      <div class="precheck-actions">
        <button class="button neutral small" type="button" :disabled="startDisabled" @click="start()">
          <LoaderCircle v-if="starting === 'regular'" class="spinner" :size="16" aria-hidden="true" />发起预审
        </button>
        <button v-if="latest" class="button neutral small" type="button" :disabled="startDisabled" @click="start(true)">
          <LoaderCircle v-if="starting === 'fresh'" class="spinner" :size="16" aria-hidden="true" />从头重新预审
        </button>
        <button v-if="hasActiveJob" class="button neutral small" type="button"
          :disabled="cancelling || loading" @click="cancel">
          <LoaderCircle v-if="cancelling" class="spinner" :size="16" aria-hidden="true" />立即结束审核
        </button>
      </div>
    </header>
    <div class="precheck-body">
      <p v-if="failure" class="form-message error-message" role="alert">
        {{ failure }}
        <template v-if="retryingRead"> 正在自动重新查询。</template>
        <button class="text-action" type="button" :disabled="Boolean(starting) || loading" @click="read()">
          重新查询
        </button>
      </p>
      <p v-if="loading && !isActive && !failure" class="hint-row" role="status">正在读取预审状态…</p>
      <p v-else-if="cancelling" class="hint-row" role="status">正在结束本次预审…</p>
      <p v-else-if="starting" class="hint-row" role="status">
        {{ starting === 'visual' ? '正在提交此处图像复核…' : '正在提交预审…' }}
      </p>
      <p v-if="reuseNotice" class="hint-row" role="status">{{ reuseNotice }}</p>
      <p v-else-if="!latest && !failure" class="hint-row">提交后可先查看预审首版，审核完成后本页自动更新。</p>
      <template v-else-if="latest && (!failure || retryingRead)">
        <p v-if="latest.status === 'cancelled'" class="hint-row" role="status">本次预审已结束，可重新发起。</p>
        <p v-else-if="latest.stale" class="form-message warning-message" role="status">材料或规则已更新，请重新预审。</p>
        <p v-if="!latest.stale && latest.fallbackReason" class="form-message warning-message" role="status">
          {{ latest.fallbackReason.replace(/DeepSeek/g, 'AI') }}
        </p>
        <div v-if="progress || flowNodes.length" class="precheck-progress">
          <div v-if="progress" class="precheck-progress-heading" role="status">
            <span class="precheck-progress-label">
              <CheckCircle2 v-if="'complete' in progress && progress.complete" :size="17" aria-hidden="true" />
              <Clock3 v-else :size="17" aria-hidden="true" />{{ progress.message }}
            </span>
            <span v-if="latest.checked_rule_count !== undefined" class="precheck-progress-count">
              已核 {{ latest.checked_rule_count }} 条 · 通过 {{ latest.passed_rules?.length ?? 0 }} 条
            </span>
            <span v-else-if="ruleCounts" class="precheck-progress-count">
              共 {{ ruleTotal }} 项 · 已判定 {{ ruleCounts.verified }} 项
              · 待人工复核 {{ ruleCounts.pending }} 项
              <template v-if="ruleCounts.notApplicable">
                · 不适用 {{ ruleCounts.notApplicable }} 项
              </template>
              <template v-if="ruleCounts.withoutResult">
                · 未出结论 {{ ruleCounts.withoutResult }} 项
              </template>
            </span>
            <span v-else-if="latest.status === 'succeeded' && latest.checks?.length" class="precheck-progress-count">
              已返回 {{ latest.checks.length }} 条规则结果
            </span>
            <span v-else-if="progress.count" class="precheck-progress-count">
              <template v-if="latest.progressStage === 'deepseek' && activeMaterialCount">
                审核中 {{ activeMaterialCount }} 份 ·
              </template>
              已处理 {{ progress.count.processed }} / {{ progress.count.total }} 份
            </span>
          </div>
          <p v-if="progress && 'detail' in progress && progress.detail" class="precheck-stage-detail">
            {{ progress.detail }}
          </p>
          <ol v-if="flowNodes.length" ref="flowElement" class="precheck-flow" role="list" tabindex="0"
            aria-label="预审流转节点">
            <li v-for="node in flowNodes" :key="node.stage" class="precheck-flow-step"
              :data-stage="node.stage" :data-state="node.status" :aria-current="node.status === 'current' ? 'step' : undefined">
              <button type="button" class="precheck-flow-trigger" :aria-controls="flowDetailId"
                :aria-expanded="reviewInternalsEnabled && selectedFlowNode?.stage === node.stage" :title="node.reason"
                :disabled="!reviewInternalsEnabled"
                @click="reviewInternalsEnabled && (selectedFlowStage = selectedFlowStage === node.stage ? undefined : node.stage)">
                <span class="precheck-flow-time">
                  {{ node.status === 'skipped' ? '0.0 秒' : node.duration !== undefined ? formatPrecheckDuration(node.duration)
                    : node.status === 'pending' ? '未开始' : node.status === 'current' ? '计时中' : '—' }}
                </span>
                <span class="precheck-flow-dot" aria-hidden="true">
                  <Check v-if="node.status === 'complete'" :size="11" :stroke-width="3" />
                </span>
                <span class="precheck-flow-label">{{ node.label }}</span>
                <small v-if="node.status === 'skipped'">{{ node.reason || '已跳过' }}</small>
                <small v-else-if="node.stage === 'queued' && node.status === 'current' && node.reason">
                  {{ node.reason }}
                </small>
                <small v-else-if="node.status === 'complete' && node.imageCount !== undefined">{{ node.imageCount }} 张图像</small>
                <span v-if="node.status === 'complete'" class="precheck-flow-status">已结束</span>
              </button>
            </li>
          </ol>
          <div v-if="reviewInternalsEnabled && flowNodes.length" :id="flowDetailId" :hidden="!selectedFlowNode">
            <p v-if="selectedFlowNode?.status === 'skipped'" class="precheck-stage-detail">
              {{ selectedFlowNode.reason || '该阶段已跳过。' }}
            </p>
            <PrecheckStageDetail v-else-if="selectedFlowNode" :key="selectedFlowNode.stage" :path="path"
              :job-id="latest.id" :stage="selectedFlowNode.stage" :label="selectedFlowNode.label" :active="isActive" />
          </div>
        </div>
        <p v-if="latest.status === 'failed'" class="form-message error-message" role="alert">
          {{ latest.failure || '本次预审失败，请重新发起。' }}
        </p>
        <dl v-if="totalDuration !== undefined" class="precheck-total-time" aria-label="预审总耗时">
          <dt>总用时</dt>
          <dd>{{ formatPrecheckDuration(totalDuration) }}</dd>
        </dl>
        <section v-if="initialReview" class="precheck-advice" aria-labelledby="precheck-initial-title">
          <h3 id="precheck-initial-title">本地核验首版</h3>
          <p class="precheck-stage-detail" role="status">
            <template v-if="totalDuration !== undefined && totalDuration >= 180_000">自提交已满 3 分钟。</template>
            <template v-if="latest?.preparingMaterials">材料就绪后将补齐正文核验结果。</template>
            <template v-else>其余项目在后台核验，完成后本页自动更新。</template>
          </p>
          <details class="material-checklist" open>
            <summary>已核回执 · {{ initialUploadedMaterials.length + initialReceipts.length }} 项</summary>
            <ul v-if="initialUploadedMaterials.length || initialReceipts.length" class="finding-list precheck-rule-status">
              <li v-for="(finding, index) in initialUploadedMaterials" :key="'finding:' + finding.ruleId + ':' + index">
                <strong>必传材料</strong> · {{ finding.message }}
                <a v-if="finding.attachmentId" class="text-action"
                  :href="attachmentURL(path, finding.attachmentId)">查看材料</a>
              </li>
              <li v-for="(item, index) in initialReceipts" :key="'receipt:' + index">
                <strong>{{ auditCheckpointLabel(item.key, item.title) }}</strong> · {{ ruleExecutionLabels[item.status] }}
                <p v-if="item.message">{{ localizeAuditCheckpointText(item.message) }}</p>
                <ul v-if="item.evidence?.length" class="precheck-issue-evidence">
                  <li v-for="(evidence, evidenceIndex) in item.evidence" :key="evidenceIndex">
                    <a v-if="evidence.attachmentId" class="text-action"
                      :href="attachmentURL(path, evidence.attachmentId)">{{ evidenceLabel(evidence) }}</a>
                    <span v-else>{{ evidenceLabel(evidence) }}</span>
                    <span v-if="evidence.quote"> {{ evidence.quote }}</span>
                  </li>
                </ul>
              </li>
            </ul>
            <p v-else class="precheck-stage-detail">暂未取得可定位的核验回执。</p>
          </details>
          <details class="material-checklist" open>
            <summary>已确认缺陷 ·
              {{ initialMissingMaterials.length + (initialReview.confirmedIssues?.length ?? 0) }} 项
            </summary>
            <ul v-if="initialMissingMaterials.length || initialReview.confirmedIssues?.length"
              class="finding-list precheck-rule-status">
              <li v-for="(finding, index) in initialMissingMaterials" :key="'finding:' + finding.ruleId + ':' + index">
                <strong>必传材料</strong> · {{ finding.message }}
                <a v-if="finding.attachmentId" class="text-action"
                  :href="attachmentURL(path, finding.attachmentId)">查看材料</a>
              </li>
              <li v-for="issue in initialReview.confirmedIssues" :key="'issue:' + issue.issueId">
                <span>{{ localizeAuditCheckpointText(issue.message) }}</span>
                <template v-if="issue.place"> · {{ localizeAuditCheckpointText(issue.place) }}</template>
                <ul v-if="issue.evidence?.length" class="precheck-issue-evidence">
                  <li v-for="(evidence, index) in issue.evidence" :key="index">
                    <a v-if="evidence.attachmentId" class="text-action"
                      :href="attachmentURL(path, evidence.attachmentId)">{{ evidenceLabel(evidence) }}</a>
                    <span v-else>{{ evidenceLabel(evidence) }}</span>
                    <span v-if="evidence.quote"> {{ evidence.quote }}</span>
                  </li>
                </ul>
              </li>
            </ul>
            <p v-else class="precheck-stage-detail">当前暂无已确认缺陷。</p>
          </details>
          <details class="material-checklist" open>
            <summary>待核范围 · {{ initialReview.coverage.gaps?.length ?? 0 }} 处</summary>
            <ul v-if="initialReview.coverage.gaps?.length" class="finding-list">
              <li v-for="(gap, index) in initialReview.coverage.gaps" :key="index" class="precheck-gap">
                <span>{{ [gap.fileName, gap.scopeId && filingAuditScopeLabels[gap.scopeId], gap.location && localizeAuditCheckpointText(gap.location),
                  gap.subcheckKey && auditCheckpointLabel(gap.subcheckKey), localizeAuditCheckpointText(gap.reason)]
                  .filter(Boolean).join(' · ') }}</span>
                <a v-if="gap.attachmentId" class="text-action"
                  :href="attachmentURL(path, gap.attachmentId)">查看材料</a>
              </li>
            </ul>
            <p v-else class="precheck-stage-detail">具体待核范围将随后台审核更新。</p>
          </details>
        </section>
        <details v-if="!latest.stale && latest.status !== 'cancelled' && latest.materialReviews?.length"
          class="material-checklist"
          :open="latest.status === 'running' && latest.progressStage === 'deepseek' ? true : undefined">
          <summary>
            逐份审核记录
            <span v-if="!progress && latest.materialReviewTotal">
              · 已处理 {{ latest.materialReviews.filter(item => item.status !== 'pending' && item.status !== 'reviewing' && item.status !== 'retrying').length }} / {{ latest.materialReviewTotal }} 份
            </span>
          </summary>
          <ul class="finding-list" aria-live="polite">
            <li v-for="review in latest.materialReviews"
              :key="review.attachmentId + ':' + review.fileName + ':' + (review.scopeId ?? '')">
              <span>{{ review.fileName }}<template v-if="review.scopeId"> · {{ filingAuditScopeLabels[review.scopeId] }}</template>
                · {{ review.failureReason || reviewStates[review.status] }}</span>
              <span v-if="review.failedChecks"> · {{ review.failedChecks }} 项异常</span>
              <span v-if="review.manualChecks"> · {{ review.manualChecks }} 项待核实</span>
              <span v-if="review.activeGroup"> · 当前 {{ review.activeGroup }}</span>
              <span v-if="review.totalRules">
                · 已返回 {{ review.completedRules ?? 0 }} / {{ review.totalRules }} 条规则结果
              </span>
            </li>
          </ul>
        </details>
        <template v-if="!latest.stale &&
          (latest.status === 'succeeded' || latest.status === 'failed' && latest.checkSource === 'local_rules')">
          <details v-if="latest.coverage?.gaps?.length" class="material-checklist" open>
            <summary>待核验范围 · {{ latest.coverage.gaps.length }} 处</summary>
            <ul class="finding-list">
              <li v-for="({ gap, review }, index) in gapReviews" :key="index" class="precheck-gap">
                <span>{{ [gap.fileName, gap.scopeId && filingAuditScopeLabels[gap.scopeId], gap.location && localizeAuditCheckpointText(gap.location),
                  gap.subcheckKey && auditCheckpointLabel(gap.subcheckKey), localizeAuditCheckpointText(gap.reason)]
                  .filter(Boolean).join(' · ') }}</span>
                <span v-if="gap.attachmentId" class="precheck-gap-actions">
                  <RouterLink v-if="reviewLink && review" class="text-action"
                    :to="{ path: reviewLink, query: { focus: review.focus } }">
                    定位原文 · {{ review.evidence.location }}
                  </RouterLink>
                  <a v-else class="text-action" :href="attachmentURL(path, gap.attachmentId)">查看材料</a>
                  <button v-if="canRecheckVisual && visualRecheckTarget(latest, gap)" class="button neutral small"
                    type="button" :disabled="startDisabled" :aria-label="'复核此处图像 ' + localizeAuditCheckpointText(gap.location ?? '')"
                    @click="recheckVisual(gap)">复核此处图像</button>
                </span>
                <p v-if="review?.message && review.message !== gap.reason" class="precheck-gap-reason muted">{{ localizeAuditCheckpointText(review.message) }}</p>
              </li>
            </ul>
          </details>
          <p v-else-if="latest.coverage?.status === 'unknown'" class="hint-row">审核覆盖情况待核实，请查看原件。</p>
          <details v-if="latest.coverage?.ruleExecutions?.length" class="material-checklist">
            <summary>逐项审核状态<span v-if="fieldProgress">
              · 字段已核对 {{ fieldProgress.checked }} / {{ fieldProgress.total }} 项
              <template v-if="fieldProgress.remaining">
                · 待核对 {{ fieldProgress.remaining }} 项
                <template v-if="fieldProgress.evidencePending">（证据不足 {{ fieldProgress.evidencePending }}）</template>
                <template v-if="fieldProgress.executionPending">（执行缺项 {{ fieldProgress.executionPending }}）</template>
              </template>
            </span></summary>
            <ul class="finding-list precheck-rule-status">
              <li v-for="rule in ruleReceipts" :key="rule.ruleId">
                {{ rule.title }} · {{ ruleExecutionLabels[rule.status] }}
                <ul v-if="rule.receipts.length" class="finding-list">
                    <li v-for="{ item, index: subcheckIndex } in rule.receipts" :key="subcheckIndex">
                      <span>{{ auditCheckpointLabel(item.key, item.title) }} · {{ ruleExecutionLabels[item.status] }}</span>
                      <p v-if="item.message">{{ localizeAuditCheckpointText(item.message) }}</p>
                      <ul v-if="item.evidence?.length" class="precheck-issue-evidence">
                        <li v-for="(evidence, evidenceIndex) in item.evidence" :key="evidenceIndex">
                          <RouterLink v-if="reviewLink && evidence.attachmentId" class="text-action"
                            :to="{ path: reviewLink, query: { focus: [latest.id, subcheckIndex, evidenceIndex].join(':') } }">
                            {{ evidenceLabel(evidence) }}
                          </RouterLink>
                          <a v-else-if="evidence.attachmentId" class="text-action" :href="attachmentURL(path, evidence.attachmentId)">
                            {{ evidenceLabel(evidence) }}
                          </a>
                          <span v-if="evidence.quote"> {{ evidence.quote }}</span>
                        </li>
                      </ul>
                    </li>
                </ul>
              </li>
            </ul>
          </details>
          <details v-if="windowRows.length" class="material-checklist">
            <summary>长文执行记录 · {{ windowRows.length }} 个窗口 · 已验证 {{ windowProgress.verified }} /
              {{ windowProgress.planned }} 项
              <template v-if="windowProgress.executionPending"> · 执行缺项 {{ windowProgress.executionPending }} 项</template>
              <template v-if="windowProgress.evidencePending"> · 证据不足 {{ windowProgress.evidencePending }} 项</template>
              <template v-if="windowProgress.restored"> · 历史已核 {{ windowProgress.restored }} 项</template>
            </summary>
            <ul class="finding-list precheck-rule-status">
              <li v-for="window in windowRows" :key="window.windowId">
                <details>
                  <summary>
                    {{ [window.fileName, window.scopeId && filingAuditScopeLabels[window.scopeId],
                      '窗口 ' + window.windowNumber, window.first,
                      window.last && window.last !== window.first && '至 ' + window.last].filter(Boolean).join(' · ') }}
                    · 已送审 {{ window.progress.sent }} · 已解析 {{ window.progress.parsed }} · 已验证 {{ window.progress.verified }}
                  </summary>
                  <p v-if="window.attachmentId">
                    <a class="text-action" :href="attachmentURL(path, window.attachmentId)">查看原件</a>
                  </p>
                  <ul class="finding-list">
                    <li v-for="obligation in window.obligations"
                      :key="[obligation.ruleId, obligation.subcheckId, obligation.scopeDigest].join(':')">
                      {{ ruleTitles.get(obligation.ruleId) ?? '审核规则' }}
                      <span v-if="obligation.subcheckId">
                        · {{ windowSubcheckTitles[obligation.subcheckId] ?? auditCheckpointLabel(obligation.subcheckId) }}
                      </span>
                      · {{ precheckWindowObligationLabel(obligation) }}
                    </li>
                  </ul>
                </details>
              </li>
            </ul>
          </details>
          <details v-if="latest.findings?.length" class="material-checklist">
            <summary>必传材料检查</summary>
            <ul class="finding-list">
              <li v-for="(finding, index) in latest.findings" :key="finding.ruleId + ':' + index">
                <span>{{ finding.message }}</span>
                <a v-if="finding.attachmentId" class="text-action" :href="attachmentURL(path, finding.attachmentId)">查看材料</a>
              </li>
            </ul>
          </details>
          <section v-if="latest.recommendation" class="precheck-advice" aria-labelledby="precheck-advice-title">
            <h3 id="precheck-advice-title">{{ latest.checkSource === 'deepseek' ? 'AI 审核结论' : '预审结论' }}</h3>
            <strong>{{ adviceTitles[latest.recommendation.action] }}</strong>
            <p v-if="latest.recommendation.summary">{{ latest.recommendation.summary }}</p>
            <p v-else-if="latest.recommendation.action === 'pass'">必传材料齐全，适用的审核项均通过。</p>
            <p v-if="latest.completedWithGaps" class="precheck-progress-count">
              带缺口完成<template v-if="gapSummary.length">：{{ gapSummary.join('、') }}</template>
            </p>
            <details v-if="integrityProblems.length" class="material-checklist">
              <summary>自洽校验提示 · {{ integrityProblems.length }} 项</summary>
              <ul class="finding-list">
                <li v-for="(problem, index) in integrityProblems" :key="problem.code + ':' + index">
                  {{ problem.message }}
                  <template v-if="problem.code">（{{ problem.code }}）</template>
                </li>
              </ul>
            </details>
            <p v-if="latest.recommendation.confirmedIssueCount || latest.recommendation.pendingIssueCount"
              class="precheck-progress-count">
              已确认 {{ latest.recommendation.confirmedIssueCount ?? 0 }} 个问题
              · 待核实 {{ latest.recommendation.pendingIssueCount ?? 0 }} 个事项
            </p>
            <details v-for="list in issueLists" :key="list.title" class="material-checklist">
              <summary>{{ list.title }} · {{ list.items?.length }} 项</summary>
              <ol class="precheck-issue-list">
                <li v-for="issue in list.items" :key="issue.issueId">
                  <strong v-if="ruleTitles.get(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) ?? '')">{{ ruleTitles.get(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) ?? '') }} · </strong>
                  <span>{{ localizeAuditCheckpointText(issue.message) }}</span>
                  <template v-if="issue.place"> · {{ localizeAuditCheckpointText(issue.place) }}</template>
                  <ul v-if="issue.evidence?.length || issue.reviewLocations?.length" class="precheck-issue-evidence">
                    <li v-for="({ evidence, label, reviewRange }, index) in issueReviewCitations(issue)" :key="index">
                      <RouterLink v-if="reviewLink && evidence.attachmentId"
                        class="text-action"
                        :to="{ path: reviewLink, query: { focus: [latest.id, 'issue', issue.issueId, index].join(':') } }">
                        {{ label ?? evidenceLabel(evidence) }}
                      </RouterLink>
                      <a v-else-if="evidence.attachmentId" class="text-action"
                        :href="attachmentURL(path, evidence.attachmentId)">
                        {{ label ?? evidenceLabel(evidence) }}
                      </a>
                      <span v-else>{{ [evidence.fileName, evidence.location].filter(Boolean).join(' · ') }}</span>
                      <span v-if="reviewRange"> · {{ evidence.location || '待核查原件范围' }}</span>
                      <span v-else-if="evidence.quote"> {{ evidence.quote }}</span>
                    </li>
                  </ul>
                  <p v-else-if="issue.status === 'pending'" class="muted">本条回执未附可定位原文。</p>
                </li>
              </ol>
            </details>
            <details v-if="latest.recommendation.action !== 'pass' &&
              (latest.recommendation.missingMaterials?.length || latest.recommendation.failedChecks?.length ||
                latest.recommendation.manualChecks?.length || latest.recommendation.incomplete)"
              class="material-checklist" :open="!latest.recommendation.summary">
              <summary>查看涉及的规则和必传材料</summary>
              <ul>
                <li v-if="latest.recommendation.missingMaterials?.length">
                  补传 {{ latest.recommendation.missingMaterials.join('、') }}
                </li>
                <li v-if="latest.recommendation.failedChecks?.length">
                  核对标记为不通过的规则 {{ latest.recommendation.failedChecks.join('、') }}
                </li>
                <li v-if="latest.recommendation.manualChecks?.length">
                  人工复核 {{ latest.recommendation.manualChecks.join('、') }}
                </li>
                <li v-if="latest.recommendation.incomplete">部分材料或审核项尚未完成，请先核对逐份审核记录。</li>
              </ul>
            </details>
            <small>备案审核结果以监管员复核为准。</small>
          </section>
          <p v-if="!latest.checks?.length" class="hint-row">请重新发起预审以获取逐项审核结论。</p>
        </template>
      </template>
      <RouterLink v-if="reviewLink" class="button neutral small review-link" :to="reviewLink">进入材料审阅</RouterLink>
    </div>
  </section>
  <slot :job="latest" :checks="published?.checks" :coverage="published?.coverage" :loading="loading" :failure="failure" :refresh="() => read()" />
  <V2RouteDialog v-if="pendingStart !== undefined" label="确认备案预审外部处理" :width="460"
    @close="pendingStart = undefined">
    <form @submit.prevent="confirmStart">
      <h2>确认备案预审外部处理</h2>
      <p>预审可将脱敏后的材料文本发送至外部模型。图像按 Word 段落或 PDF 页码定位，发送前会在本地用 OCR 识别并遮盖敏感内容。</p>
      <label>
        <input v-model="authorizeTargetImages" type="checkbox">
        同意本次将定位并脱敏后的定级报告网络拓扑图和备案表表四云平台备案证明图发送至外部模型核验。
      </label>
      <div class="page-actions">
        <button class="button neutral" type="button" @click="pendingStart = undefined">取消</button>
        <button class="button primary" type="submit" :disabled="startDisabled">
          {{ pendingStart ? '确认并从头重审' : '确认并发起预审' }}
        </button>
      </div>
    </form>
  </V2RouteDialog>
</template>

<style scoped>
.precheck-heading { flex-wrap: wrap; }
.precheck-actions { display: flex; flex-wrap: wrap; gap: .5rem; margin-inline-start: auto; }
.precheck-gap { flex-wrap: wrap; }
.precheck-gap-reason { flex-basis: 100%; margin: 0; }
.precheck-gap-actions { display: inline-flex; align-items: center; gap: .65rem; margin-inline-start: auto; }
.precheck-progress {
  display: grid;
  gap: .7rem;
  margin-block: .8rem;
  padding: .85rem 1rem;
  border: 1px solid var(--line, #d8e3ed);
  border-radius: 10px;
  background: color-mix(in srgb, var(--primary, #155f9e) 3%, white);
}
.precheck-progress-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between;
  gap: .35rem .9rem; }
.precheck-progress-label { display: inline-flex; align-items: center; gap: .5rem; font-weight: 650; }
.precheck-progress-label svg { flex: none; color: var(--primary, #155f9e); }
.precheck-stage-detail { margin: 0; color: var(--muted, #526476); font-size: .875rem; }
.precheck-progress-count { color: var(--muted, #526476); font-size: .875rem; font-variant-numeric: tabular-nums; }
.precheck-flow {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: minmax(6.5rem, 1fr);
  overflow-x: auto;
  scrollbar-width: thin;
  list-style: none;
  margin: 0;
  padding: .25rem 0 .45rem;
}
.precheck-flow-step {
  position: relative;
  color: var(--muted, #526476);
  font-size: .8125rem;
}
.precheck-flow-trigger {
  position: relative;
  display: grid;
  grid-template-rows: 1.35rem 1.4rem auto;
  align-content: start;
  justify-items: center;
  align-items: center;
  gap: .25rem;
  inline-size: 100%;
  block-size: 100%;
  border: 0;
  border-radius: .4rem;
  padding: 0 .25rem;
  background: transparent;
  color: inherit;
  font: inherit;
}
.precheck-flow-trigger:is(:hover, [aria-expanded='true']) {
  background: color-mix(in srgb, var(--primary, #155f9e) 9%, transparent);
  color: var(--primary, #155f9e);
}
.precheck-flow-trigger:focus-visible { outline-offset: -2px; }
.precheck-flow-step + .precheck-flow-step::before {
  content: '';
  position: absolute;
  inset-block-start: 2.3rem;
  inset-inline: -50% 50%;
  border-block-start: 2px solid var(--line, #d8e3ed);
}
.precheck-flow-step[data-state='complete']::before,
.precheck-flow-step[data-state='current']::before { border-color: var(--primary, #155f9e); }
.precheck-flow-step[data-stage='resume_wait']::before,
.precheck-flow-step[data-state='skipped']::before,
.precheck-flow-step[data-state='skipped'] + .precheck-flow-step::before {
  border-block-start-style: dashed;
  border-color: var(--line, #d8e3ed);
}
.precheck-flow-time { white-space: nowrap; font-variant-numeric: tabular-nums; }
.precheck-flow-dot {
  position: relative;
  display: grid;
  place-items: center;
  inline-size: 1rem;
  block-size: 1rem;
  border: 2px solid var(--line, #d8e3ed);
  border-radius: 50%;
  background: var(--surface, white);
}
.precheck-flow-step[data-state='complete'] .precheck-flow-dot {
  border-color: var(--primary, #155f9e);
  background: var(--primary, #155f9e);
  color: white;
}
.precheck-flow-step[data-state='skipped'] .precheck-flow-dot { border-style: dashed; }
.precheck-flow-step[data-state='current'] { color: var(--primary, #155f9e); font-weight: 700; }
.precheck-flow-step[data-state='current'] .precheck-flow-dot {
  border-color: currentColor;
  box-shadow: 0 0 0 3px color-mix(in srgb, currentColor 18%, transparent);
}
.precheck-flow-step[data-state='current'] .precheck-flow-dot::after {
  content: '';
  inline-size: .375rem;
  block-size: .375rem;
  border-radius: 50%;
  background: currentColor;
}
.precheck-flow-label { white-space: nowrap; }
.precheck-flow-status { position: absolute; inline-size: 1px; block-size: 1px; clip-path: inset(50%); overflow: hidden; }
.precheck-total-time {
  display: flex;
  gap: .4rem;
  margin-block: .6rem;
  color: var(--text, #243445);
  font-size: .875rem;
  font-weight: 650;
}
.precheck-total-time dd { margin: 0; font-variant-numeric: tabular-nums; }
.precheck-advice { border-block-start: 1px solid var(--line, #d8e3ed); margin-block: .75rem; padding-block: .75rem; }
.precheck-advice h3 { margin: 0 0 .35rem; font-size: 1rem; }
.precheck-advice p, .precheck-advice ul { margin-block: .35rem; }
.precheck-issue-list { margin: .5rem 0; padding-inline-start: 1.6rem; overflow-wrap: anywhere; }
.precheck-issue-list > li + li { border-block-start: 1px solid var(--line, #d8e3ed); padding-block-start: .5rem; }
.precheck-issue-list > li { margin-block-end: .5rem; }
.precheck-issue-evidence { padding-inline-start: 1.2rem; color: var(--muted, #526476); font-size: .875rem; }
.precheck-rule-status li { display: block; overflow-wrap: anywhere; }
.precheck-rule-status .precheck-issue-evidence .text-action { margin-inline: 0 .5rem; }
.precheck-advice small { color: var(--muted, #526476); }
.review-link { margin-block-start: .75rem; }
</style>
