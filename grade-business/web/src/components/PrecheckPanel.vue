<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { CheckCircle2, Clock3, FileSearch, LoaderCircle } from '@lucide/vue'
import { api, ApiError, attachmentURL, errorText, isAbort, params } from '../lib/api'
import { filingAuditScopeLabels } from '../lib/domain'
import type { FilingRuleEvidence, Precheck } from '../lib/domain'
import {
  formatPrecheckDuration, precheckFieldProgress, precheckObservationOffset, precheckProgress,
  precheckResumeWaitDuration, precheckTotalDuration, visualRecheckTarget,
} from '../lib/precheckProgress'
import type { PrecheckCoverageGap } from '../lib/precheckProgress'
import { hasPermission } from '../lib/session'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ path: string; revision: string; reviewLink?: string }>()
const latest = shallowRef<Precheck>()
const loading = ref(false)
type PrecheckStartMode = 'regular' | 'fresh' | 'visual'
const starting = ref<PrecheckStartMode>()
const cancelling = ref(false)
const canRecheckVisual = computed(() => hasPermission('admin.grade.filing.audit'))
const hasActiveJob = computed(() =>
  latest.value?.status === 'queued' || latest.value?.status === 'running')
const startDisabled = computed(() => Boolean(starting.value) || cancelling.value || loading.value || hasActiveJob.value)
const failure = ref('')
const publishedChecks = computed(() => latest.value && !latest.value.stale &&
  (latest.value.status === 'succeeded' || latest.value.status === 'failed') ? latest.value.checks : undefined)
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined
let observationReceivedAt = performance.now()
const timeSinceObservation = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | undefined
const reviewStates = {
  pending: '等待审核', reviewing: '独立审核中', retrying: '正在续审',
  reviewed: '已审核', unreadable: '未读取到可审核内容', failed: 'AI 审核失败',
}
const ruleExecutionLabels = {
  checked: '已检查', issue_found: '发现问题', insufficient_evidence: '证据不足',
  execution_failed: '执行失败', not_applicable: '不适用',
}
const isActive = computed(() => !latest.value?.stale && hasActiveJob.value)
const activeMaterialCount = computed(() => latest.value?.materialReviews?.filter(item =>
  item.status === 'reviewing' || item.status === 'retrying').length ?? 0)
const progress = computed(() => precheckProgress(latest.value, timeSinceObservation.value))
const fieldProgress = computed(() => precheckFieldProgress(latest.value?.coverage?.subchecks))
const timingLabels = {
  queued: '首次排队', materials: '读取材料', deepseek: '主材料及适用附件独立审核',
  deepseek_compare: '续审与跨材料核对', deepseek_vision: '图像核验', deepseek_summary: '汇总终审',
  local_rules: '本地规则', fallback: '本地规则兜底',
} satisfies Record<keyof NonNullable<Precheck['stageDurationsMs']>, string>
const totalDuration = computed(() => precheckTotalDuration(latest.value, timeSinceObservation.value))
const resumeWaitDuration = computed(() => precheckResumeWaitDuration(latest.value, timeSinceObservation.value))
const ruleCounts = computed(() => latest.value?.recommendation?.ruleCounts)
const ruleTotal = computed(() => Object.values(ruleCounts.value ?? {}).reduce((sum, count) => sum + count, 0))
const ruleTitles = computed(() => new Map(latest.value?.coverage?.ruleExecutions?.map(rule => [rule.ruleId, rule.title])))
const stageTimes = computed(() => {
  const durations = latest.value?.stageDurationsMs
  if (latest.value?.stale || !durations) return []
  return (Object.keys(timingLabels) as Array<keyof typeof timingLabels>).flatMap(stage => {
    const ms = durations[stage]
    return ms === undefined ? [] : [{ label: timingLabels[stage], duration: formatPrecheckDuration(ms) }]
  })
})
const adviceTitles = { correct: '建议补正', manual_review: '建议人工复核', pass: '建议通过材料审核' }
const issueLists = computed(() => {
  const recommendation = latest.value?.recommendation
  return [
    { title: '已确认问题', items: recommendation?.confirmedIssues },
    { title: '待人工核实事项', items: recommendation?.pendingIssues },
  ].filter(list => list.items?.length)
})

/**
 * 用途 显示具体原件、合订材料范围和证据位置，便于区分同一附件的双方引用。
 * 参数 evidence 为当前预审发布的原文依据。
 * 返回值 证据链接文字，缺少可展示描述时使用查看材料。
 */
function evidenceLabel(evidence: FilingRuleEvidence) {
  return [evidence.fileName, evidence.scopeId && filingAuditScopeLabels[evidence.scopeId], evidence.location]
    .filter(Boolean).join(' · ') || '查看材料'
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
 * 用途 查询预审任务并只在执行中安排下一次刷新。
 * 参数 identifier 为任务标识或 latest，quiet 表示是否为后台刷新。
 * 返回值 查询任务。
 */
async function read(identifier = 'latest', quiet = false) {
  const next = renewRequest()
  const path = props.path
  if (!quiet) loading.value = true
  failure.value = ''
  try {
    const result = await api<Precheck>(path + '/prechecks/' + encodeURIComponent(identifier), { signal: next.signal })
    if (request === next) update(result)
  } catch (error) {
    if (request !== next || isAbort(error)) return
    if (identifier === 'latest' && error instanceof ApiError && error.status === 404) latest.value = undefined
    else failure.value = errorText(error)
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
  latest.value = result
  if (result.status === 'queued' || result.status === 'running') {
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
 * 用途 为当前备案发起普通预审或从头重新预审。
 * 参数 fromScratch 表示是否忽略历史 AI 审核结果。
 * 返回值 提交预审的异步任务。
 */
function start(fromScratch = false) {
  const endpoint = props.path + '/prechecks' + params({ force: fromScratch ? 'true' : undefined })
  return submit(endpoint, fromScratch ? 'fresh' : 'regular')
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
  latest.value = undefined
  starting.value = undefined
  cancelling.value = false
  void read()
}, { immediate: true })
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
        <button class="text-action" type="button" :disabled="Boolean(starting)" @click="read()">重新查询</button>
      </p>
      <p v-else-if="loading" class="hint-row" role="status">正在读取预审状态…</p>
      <p v-else-if="cancelling" class="hint-row" role="status">正在结束本次预审…</p>
      <p v-else-if="starting" class="hint-row" role="status">
        {{ starting === 'visual' ? '正在提交此处图像复核…' : '正在提交预审…' }}
      </p>
      <p v-else-if="!latest" class="hint-row">预审完成后可查看审核结论、需补正事项和待核实问题。</p>
      <template v-else>
        <p v-if="latest.status === 'cancelled'" class="hint-row" role="status">本次预审已结束，可重新发起。</p>
        <p v-else-if="latest.stale" class="form-message warning-message" role="status">材料或规则已更新，请重新预审。</p>
        <p v-if="!latest.stale && latest.fallbackReason" class="form-message warning-message" role="status">
          {{ latest.fallbackReason.replace(/DeepSeek/g, 'AI') }}
        </p>
        <div v-if="progress" class="precheck-progress">
          <div class="precheck-progress-heading" role="status">
            <span class="precheck-progress-label">
              <CheckCircle2 v-if="'complete' in progress && progress.complete" :size="17" aria-hidden="true" />
              <Clock3 v-else :size="17" aria-hidden="true" />{{ progress.message }}
            </span>
            <span v-if="ruleCounts" class="precheck-progress-count">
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
          <div v-if="progress.detail" class="precheck-stage-detail">
            <span>{{ progress.detail }}</span>
            <span v-if="progress.elapsedSeconds !== undefined" class="precheck-progress-count">
              {{ latest.resumeWaitStartedAt ? '本次已等待' : '本阶段已用时' }}
              {{ formatPrecheckDuration(progress.elapsedSeconds * 1000) }}
            </span>
          </div>
          <div class="precheck-meter" :class="{ 'precheck-meter-running': progress.value === undefined }">
            <progress :value="progress.value" :max="progress.max"
              :aria-label="latest.status === 'running' && latest.progressStage === 'deepseek' && progress.count
                ? '逐份审核进度' : '材料预审进度'" />
          </div>
        </div>
        <p v-if="latest.status === 'failed'" class="form-message error-message" role="alert">
          {{ latest.failure || '本次预审失败，请重新发起。' }}
        </p>
        <dl v-if="totalDuration !== undefined || resumeWaitDuration || stageTimes.length" class="precheck-stage-times" aria-label="预审耗时">
          <div v-if="totalDuration !== undefined" class="precheck-total-time">
            <dt>总用时</dt>
            <dd>{{ formatPrecheckDuration(totalDuration) }}</dd>
          </div>
          <div v-if="resumeWaitDuration">
            <dt>累计续审等待</dt>
            <dd>{{ formatPrecheckDuration(resumeWaitDuration) }}</dd>
          </div>
          <div v-for="stage in stageTimes" :key="stage.label">
            <dt>{{ stage.label }}</dt>
            <dd>{{ stage.duration }}</dd>
          </div>
        </dl>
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
              <li v-for="(gap, index) in latest.coverage.gaps" :key="index" class="precheck-gap">
                <span>{{ [gap.fileName, gap.scopeId && filingAuditScopeLabels[gap.scopeId], gap.location, gap.reason]
                  .filter(Boolean).join(' · ') }}</span>
                <span v-if="gap.attachmentId" class="precheck-gap-actions">
                  <a class="text-action" :href="attachmentURL(path, gap.attachmentId)">查看材料</a>
                  <button v-if="canRecheckVisual && visualRecheckTarget(latest, gap)" class="button neutral small"
                    type="button" :disabled="startDisabled" :aria-label="'复核此处图像 ' + gap.location"
                    @click="recheckVisual(gap)">复核此处图像</button>
                </span>
              </li>
            </ul>
          </details>
          <p v-else-if="latest.coverage?.status === 'unknown'" class="hint-row">审核覆盖情况待核实，请查看原件。</p>
          <details v-if="latest.coverage?.ruleExecutions?.length" class="material-checklist">
            <summary>逐项审核状态<span v-if="fieldProgress">
              · 字段已核对 {{ fieldProgress.checked }} / {{ fieldProgress.total }} 项
              <template v-if="fieldProgress.remaining"> · 待核对 {{ fieldProgress.remaining }} 项</template>
            </span></summary>
            <ul class="finding-list">
              <li v-for="rule in latest.coverage.ruleExecutions" :key="rule.ruleId">
                {{ rule.title }} · {{ ruleExecutionLabels[rule.status] }}
                <ul v-if="latest.coverage.subchecks?.some(item => item.ruleId === rule.ruleId)" class="finding-list">
                  <template v-for="(item, subcheckIndex) in latest.coverage.subchecks" :key="subcheckIndex">
                    <li v-if="item.ruleId === rule.ruleId">
                      <span>{{ item.title }} · {{ ruleExecutionLabels[item.status] }}</span>
                      <p v-if="item.message">{{ item.message }}</p>
                      <ul v-if="item.evidence?.length" class="precheck-issue-evidence">
                        <li v-for="(evidence, evidenceIndex) in item.evidence" :key="evidenceIndex">
                          <RouterLink v-if="reviewLink && evidence.wordAnchor && evidence.attachmentId" class="text-action"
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
                  </template>
                </ul>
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
            <p v-if="latest.recommendation.confirmedIssueCount || latest.recommendation.pendingIssueCount"
              class="precheck-progress-count">
              已确认 {{ latest.recommendation.confirmedIssueCount ?? 0 }} 个问题
              · 待核实 {{ latest.recommendation.pendingIssueCount ?? 0 }} 个事项
            </p>
            <details v-for="list in issueLists" :key="list.title" class="material-checklist">
              <summary>{{ list.title }} · {{ list.items?.length }} 项</summary>
              <ol class="precheck-issue-list">
                <li v-for="issue in list.items" :key="issue.issueId">
                  <strong v-if="issue.ruleId && ruleTitles.get(issue.ruleId)">{{ ruleTitles.get(issue.ruleId) }} · </strong>
                  <span>{{ issue.message }}</span>
                  <template v-if="issue.place"> · {{ issue.place }}</template>
                  <ul v-if="issue.evidence?.length" class="precheck-issue-evidence">
                    <li v-for="(evidence, index) in issue.evidence" :key="index">
                      <a v-if="evidence.attachmentId" class="text-action"
                        :href="attachmentURL(path, evidence.attachmentId)">
                        {{ evidenceLabel(evidence) }}
                      </a>
                      <span v-else>{{ [evidence.fileName, evidence.location].filter(Boolean).join(' · ') }}</span>
                      <span v-if="evidence.quote"> {{ evidence.quote }}</span>
                    </li>
                  </ul>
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
  <slot :job="latest" :checks="publishedChecks" :loading="loading" :failure="failure" :refresh="() => read()" />
</template>

<style scoped>
.precheck-heading { flex-wrap: wrap; }
.precheck-actions { display: flex; flex-wrap: wrap; gap: .5rem; margin-inline-start: auto; }
.precheck-gap { flex-wrap: wrap; }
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
.precheck-stage-detail { display: flex; flex-wrap: wrap; justify-content: space-between; gap: .35rem 1rem;
  color: var(--muted, #526476); font-size: .875rem; }
.precheck-progress-count { color: var(--muted, #526476); font-size: .875rem; font-variant-numeric: tabular-nums; }
.precheck-stage-times { display: flex; flex-wrap: wrap; gap: .3rem 1rem; margin-block: .6rem;
  color: var(--muted, #526476); font-size: .875rem; }
.precheck-stage-times div { display: flex; gap: .4rem; }
.precheck-stage-times dd { margin: 0; font-variant-numeric: tabular-nums; }
.precheck-total-time { font-weight: 650; color: var(--text, #243445); }
.precheck-meter { position: relative; overflow: hidden; border-radius: 9px; }
.precheck-meter progress { display: block; width: 100%; height: .55rem; appearance: none; border: 0;
  background: color-mix(in srgb, var(--primary, #155f9e) 12%, white); }
.precheck-meter progress::-webkit-progress-bar { background: transparent; }
.precheck-meter progress::-webkit-progress-value { background: var(--primary, #155f9e); border-radius: 9px; }
.precheck-meter progress::-moz-progress-bar { background: var(--primary, #155f9e); border-radius: 9px; }
.precheck-meter-running progress::-webkit-progress-value { background: transparent; }
.precheck-meter-running progress::-moz-progress-bar { background: transparent; }
.precheck-meter-running::after { content: ''; position: absolute; inset-block: 0; inset-inline-start: 0;
  width: 35%; border-radius: 9px; background: var(--primary, #155f9e);
  animation: precheck-sweep 1.6s ease-in-out infinite; }
@keyframes precheck-sweep { from { transform: translateX(-100%); } to { transform: translateX(290%); } }
@media (prefers-reduced-motion: reduce) {
  .precheck-meter-running::after { animation: none; inset-inline-start: 32.5%; }
}
.precheck-advice { border-block-start: 1px solid var(--line, #d8e3ed); margin-block: .75rem; padding-block: .75rem; }
.precheck-advice h3 { margin: 0 0 .35rem; font-size: 1rem; }
.precheck-advice p, .precheck-advice ul { margin-block: .35rem; }
.precheck-issue-list { margin: .5rem 0; padding-inline-start: 1.6rem; overflow-wrap: anywhere; }
.precheck-issue-list > li + li { border-block-start: 1px solid var(--line, #d8e3ed); padding-block-start: .5rem; }
.precheck-issue-list > li { margin-block-end: .5rem; }
.precheck-issue-evidence { padding-inline-start: 1.2rem; color: var(--muted, #526476); font-size: .875rem; }
.precheck-advice small { color: var(--muted, #526476); }
.review-link { margin-block-start: .75rem; }
</style>
