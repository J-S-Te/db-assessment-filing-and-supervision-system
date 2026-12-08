<script setup lang="ts">
import { hasPermission } from '../lib/session'
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ArrowLeft, Check, ChevronRight, FileSearch, History, Pencil, Send } from '@lucide/vue'
import AsyncState from '../components/AsyncState.vue'
import BusinessReceiptDialog from '../components/BusinessReceiptDialog.vue'
import FilingWithdrawalPanel from '../components/FilingWithdrawalPanel.vue'
import AttachmentPanel from '../components/AttachmentPanel.vue'
import PrecheckPanel from '../components/PrecheckPanel.vue'
import ClassificationSummary from '../components/ClassificationSummary.vue'
import FilingPolicyMaterials from '../components/FilingPolicyMaterials.vue'
import ReportFeedbackReceipts from '../components/ReportFeedbackReceipts.vue'
import { filingReviewLabel } from '../lib/domain'
import StatusBadge from '../components/StatusBadge.vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import { formatReportConclusion, reportConclusionLabel } from '../lib/assessmentHistory'
import { directorySnapshotLabel } from '../lib/directory'
import { refreshWorkbench } from '../lib/workbench'
import { filingDocumentKind } from '../lib/materialIssues'
import { takeFilingCorrectionDraft } from '../lib/filingCorrectionDraft'
import { caseLabels, formatTime, knownActions, levels, statuses,
  type Attachment, type CaseAttachmentPage, type CaseDetail, type CaseKind, type CaseMutation,
  type Page, type Review, type ReviewAction,
} from '../lib/domain'

const props = defineProps<{ kind: CaseKind }>()
const ReportExtractionPanel = defineAsyncComponent(() => import('../components/ReportExtractionPanel.vue'))
const ReportHistory = defineAsyncComponent(() => import('../components/ReportHistory.vue'))
const ReportCompliance = defineAsyncComponent(() => import('../components/ReportCompliance.vue'))
const AssessmentResultPanel = defineAsyncComponent(() => import('../components/AssessmentResultPanel.vue'))
const route = useRoute()
const id = computed(() => typeof route.params.id === 'string' ? route.params.id : '')
const path = computed(() => '/' + props.kind + '/' + encodeURIComponent(id.value))
const label = computed(() => caseLabels[props.kind])
const record = shallowRef<CaseDetail>()
const canEditCase = computed(() => hasPermission('admin.grade.case.edit'))
const canReviewCase = computed(() => hasPermission(
  props.kind === 'filings' ? 'admin.grade.filing.audit' : 'admin.grade.report.audit',
))
const filingSections = [
  { id: 'filing-overview', title: '基本信息' },
  { id: 'filing-materials', title: '业务材料' },
  { id: 'filing-precheck', title: '材料规则预审' },
  { id: 'filing-history', title: '审核记录' },
]
const reportTab = ref<'overview' | 'compliance' | 'comparison' | 'result' | 'history'>('overview')
const attachmentPage = shallowRef<CaseAttachmentPage>({ items: [] })
const attachments = computed(() => attachmentPage.value.items)
const hasReviewPDF = computed(() => attachments.value.some(file => file.kind === 'report_file' && /\.pdf$/i.test(file.fileName)))
const history = shallowRef<Review[]>([])
const loading = ref(false)
const attachmentsLoading = ref(false)
const historyLoading = ref(false)
const failure = ref('')
const attachmentError = ref('')
const historyError = ref('')
const dialog = ref<HTMLDialogElement>()
const command = ref<ReviewAction | 'submit'>('submit')
const comment = ref('')
const commentLimit = 1000
const commentTooLong = computed(() => [...comment.value.trim()].length > commentLimit)
const correctionDraftFailure = ref('')
const assignedFilingNumber = ref('')
const confirmedFilingIndustry = ref('')
const needsFilingIndustry = ref(false)
const changing = ref(false)
const reportSourceSaving = ref(false)
const actionError = ref('')
const actionNotice = ref('')
const stale = ref(false)
let summaryRequest: AbortController | undefined
let attachmentRequest: AbortController | undefined
let historyRequest: AbortController | undefined
let reportRefresh: ReturnType<typeof setInterval> | undefined
const decisionText = computed(() => record.value?.status === 'pending_final' ? '终审通过' : '初审通过')
const filingFinalApproval = computed(() => props.kind === 'filings' && command.value === 'approve'
  && record.value?.status === 'pending_final')
const assignsFilingNumber = computed(() => filingFinalApproval.value
  && Boolean(record.value?.number && record.value.filingNumberProvisional))
const generatesFilingNumber = computed(() => filingFinalApproval.value && !record.value?.number)
const numberLabel = computed(() => record.value?.number && record.value.filingNumberProvisional
  ? '预填备案编号' : label.value.number)
const numberPlaceholder = computed(() => props.kind === 'reports' ? '未登记' : '待分配')
const returnedCase = computed(() => record.value?.status === 'returned')
const submitText = computed(() => returnedCase.value ? '重新提交' : '提交审核')
const returnReason = computed(() => returnedCase.value
  ? history.value.find(item => item.action === 'return_for_correction')?.comment
  : undefined)
const dialogHeading = computed(() => {
  if (command.value === 'submit') return submitText.value
  return command.value === 'approve' ? decisionText.value : knownActions[command.value]
})
const revision = computed(() => (record.value?.version ?? '') + ':' + attachments.value.map(({ id }) => id).join(','))

/**
 * 用途 刷新业务详情及当前可提交动作。
 * 参数 observe 表示前台检查，仅在版本变化并且没有确认窗口时应用结果。
 * 返回值 详情加载任务。
 */
async function loadRecord(observe = false) {
  summaryRequest?.abort()
  const next = new AbortController()
  summaryRequest = next
  loading.value = !record.value
  failure.value = ''
  try {
    const detail = await api<CaseDetail>(path.value, { signal: next.signal })
    if (summaryRequest !== next || next.signal.aborted) return
    if (observe && (dialog.value?.open || changing.value || record.value?.version === detail.version)) return
    record.value = detail
    if (observe) {
      actionNotice.value = ''
      void refreshWorkbench()
      await Promise.all([loadAttachments(), loadHistory()])
    }
  } catch (error) {
    if (summaryRequest === next && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (summaryRequest === next) {
      summaryRequest = undefined
      loading.value = false
    }
  }
}

/**
 * 用途 获取当前记录的附件摘要。
 * 参数 无。
 * 返回值 附件加载任务。
 */
async function loadAttachments() {
  attachmentRequest?.abort()
  const next = new AbortController()
  attachmentRequest = next
  attachmentsLoading.value = true
  attachmentError.value = ''
  try {
    const page = await api<CaseAttachmentPage>(path.value + '/attachments', { signal: next.signal })
    if (attachmentRequest === next) attachmentPage.value = page
  } catch (error) {
    if (attachmentRequest === next && !isAbort(error)) attachmentError.value = errorText(error)
  } finally {
    if (attachmentRequest === next) attachmentsLoading.value = false
  }
}

/**
 * 用途 从服务端重新获取审核时间线。
 * 参数 无。
 * 返回值 时间线加载任务。
 */
async function loadHistory() {
  historyRequest?.abort()
  const next = new AbortController()
  historyRequest = next
  historyLoading.value = true
  historyError.value = ''
  try {
    const page = await api<Page<Review>>(path.value + '/review-history', { signal: next.signal })
    if (historyRequest === next) history.value = page.items
  } catch (error) {
    if (historyRequest === next && !isAbort(error)) historyError.value = errorText(error)
  } finally {
    if (historyRequest === next) historyLoading.value = false
  }
}

/**
 * 用途 并行刷新详情、材料和流转记录。
 * 参数 无。
 * 返回值 三项读取完成后的任务。
 */
function refresh() {
  return Promise.all([loadRecord(), loadAttachments(), loadHistory()])
}

/**
 * 用途 上传监管端报告原件，并在允许送审前刷新对应的记录版本。
 * 参数 body 为含报告原件及材料类别的上传表单。
 * 返回值 已登记的附件，上传失败时返回服务端错误。
 */
async function saveReportSource(body: FormData) {
  const sourcePath = path.value
  reportSourceSaving.value = true
  try {
    const file = await api<Attachment>(sourcePath + '/attachments', { method: 'POST', body })
    if (path.value === sourcePath) await refresh()
    return file
  } finally {
    reportSourceSaving.value = false
  }
}

/**
 * 用途 在备案详情窗口内滚动到指定分区，并将键盘焦点移入该分区。
 * 参数 id 为分区的元素标识。
 * 返回值 无。
 */
function jumpToFilingSection(id: string) {
  const section = document.getElementById(id)
  section?.scrollIntoView({ block: 'start' })
  section?.focus({ preventScroll: true })
}

/**
 * 用途 打开本次业务操作的确认窗口，并重置行业核实输入。
 * 参数 value 为流转动作，draftComment 为材料审阅带入的补正原因。
 * 返回值 无。
 */
function confirm(value: ReviewAction | 'submit', draftComment = '') {
  if (changing.value || loading.value || reportSourceSaving.value || !record.value?.allowedActions.includes(value)) return
  command.value = value
  comment.value = draftComment
  assignedFilingNumber.value = assignsFilingNumber.value ? record.value.number : ''
  confirmedFilingIndustry.value = ''
  needsFilingIndustry.value = false
  actionError.value = ''
  stale.value = false
  dialog.value?.showModal()
}

/**
 * 用途 结束过期确认并刷新详情，要求基于当前审核阶段重新发起动作。
 * 参数 无。
 * 返回值 详情刷新任务。
 */
function reloadForReview() {
  dialog.value?.close()
  comment.value = ''
  return refresh()
}

/**
 * 用途 按当前版本提交业务决定，必要时携带管理员已核实的行业。
 * 参数 无，使用确认窗口的审核意见。
 * 返回值 提交任务。
 */
async function act() {
  const snapshot = record.value
  const pathAtStart = path.value
  const selected = command.value
  if (!snapshot || changing.value || stale.value || !snapshot.allowedActions.includes(selected)) return
  const note = comment.value.trim()
  const filingNumber = assignedFilingNumber.value.trim()
  if (assignsFilingNumber.value && !filingNumber) {
    actionError.value = '请填写正式备案编号。'
    return
  }
  if (selected === 'return_for_correction' && !note) {
    actionError.value = '请填写退回原因。'
    return
  }
  if (commentTooLong.value) return
  changing.value = true
  actionError.value = ''
  actionNotice.value = ''
  try {
    const endpoint = selected === 'submit' ? '/submit' : '/review-actions'
    const body = selected === 'submit' ? { expectedVersion: snapshot.version }
      : { decision: selected, expectedVersion: snapshot.version, ...(note ? { comment: note } : {}),
        ...(assignsFilingNumber.value ? { filingNumber } : {}),
        ...(needsFilingIndustry.value ? { filingIndustry: confirmedFilingIndustry.value } : {}) }
    await api<CaseMutation>(pathAtStart + endpoint, { method: 'POST', body })
    void refreshWorkbench()
    if (path.value !== pathAtStart) return
    dialog.value?.close()
    actionNotice.value = selected === 'submit' ? '已提交审核。' : '审核结果已保存。'
    await refresh()
  } catch (error) {
    if (path.value !== pathAtStart) return
    actionError.value = errorText(error)
    if (error instanceof ApiError) {
      if (error.code === 'filing_industry_unverified') needsFilingIndustry.value = true
      if (error.status === 409 && !['duplicate_number', 'filing_serial_exhausted'].includes(error.code)) {
        stale.value = true
      }
    }
  } finally {
    changing.value = false
  }
}

/**
 * 用途 在切换记录时清空前一项界面状态并加载新数据。
 * 参数 无。
 * 返回值 刷新任务。
 */
function navigateRecord() {
  reportTab.value = 'overview'
  record.value = undefined
  attachmentPage.value = { items: [] }
  history.value = []
  actionNotice.value = ''
  correctionDraftFailure.value = ''
  dialog.value?.close()
  return refresh()
}

/**
 * 用途 在监管备案和测评详情同步机构补正和其他会话已推进的状态。
 * 参数 无。
 * 返回值 无，确认中的审核继续使用其原先读取的版本。
 */
function syncVisibleReport() {
  if (document.visibilityState !== 'visible' || !record.value ||
    summaryRequest || changing.value || reportSourceSaving.value || dialog.value?.open) return
  void loadRecord(true)
}

watch(path, navigateRecord, { immediate: true })
watch(record, snapshot => {
  if (props.kind !== 'filings' || !snapshot) return
  const draft = takeFilingCorrectionDraft(snapshot.id)
  if (!draft) return
  if (!canReviewCase.value || draft.version !== snapshot.version || !snapshot.allowedActions.includes('return_for_correction')) {
    correctionDraftFailure.value = '备案状态或版本已变化，请重新审阅当前材料后生成补正草稿。'
    return
  }
  confirm('return_for_correction', draft.comment)
}, { flush: 'post' })
onMounted(() => {
  reportRefresh = setInterval(syncVisibleReport, 10_000)
  document.addEventListener('visibilitychange', syncVisibleReport)
})
onBeforeUnmount(() => {
  clearInterval(reportRefresh)
  document.removeEventListener('visibilitychange', syncVisibleReport)
  summaryRequest?.abort()
  attachmentRequest?.abort()
  historyRequest?.abort()
})
</script>

<template>
  <section>
    <RouterLink class="back-link" :to="'/' + kind"><ArrowLeft :size="16" aria-hidden="true" />返回{{ label.module }}</RouterLink>

    <AsyncState :loading="loading" :error="failure" @retry="refresh">
      <template v-if="record">
        <header class="page-header detail-header">
          <div>
            <div class="detail-title">
              <h1>{{ record.systemName }}</h1>
              <span v-if="record.cancelledAt" class="level-tag">已注销</span>
              <StatusBadge v-else :status="record.status" :label="filingReviewLabel(record.status, record.initialReviewAudience)" />
            </div>
            <p>{{ numberLabel }} <span class="code">{{ record.number || numberPlaceholder }}</span></p>
          </div>
          <div v-if="canEditCase || canReviewCase" class="page-actions">
            <RouterLink v-if="kind === 'reports' && canReviewCase && hasReviewPDF" class="button neutral"
              :to="path + '/ai-review'">智能对照审阅</RouterLink>
            <template v-if="canEditCase">
            <BusinessReceiptDialog v-if="kind === 'filings'" resource="filings" :record-id="record.id" />
            <RouterLink v-if="kind === 'reports' && record.status === 'approved'" class="button neutral"
              :to="{ path: '/material-expiries', query: { reportId: record.id } }">测评材料有效期</RouterLink>
            <RouterLink v-if="kind === 'filings' && record.status === 'approved' && !record.cancelledAt"
              class="button neutral" :to="{ path: '/assessment-dues', query: { filingId: record.id } }">
              系统测评到期
            </RouterLink>
            <RouterLink v-if="!changing && record.allowedActions.includes('edit')" class="button neutral"
              :to="{ path: path + '/edit', query: route.query }">
              <Pencil :size="16" aria-hidden="true" />{{ returnedCase ? '编辑补正' : '编辑草稿' }}
            </RouterLink>
            <button v-if="record.allowedActions.includes('submit')" type="button" class="button primary"
              :disabled="changing || reportSourceSaving" @click="confirm('submit')">
              <Send :size="16" aria-hidden="true" />{{ submitText }}
            </button>
            </template>
            <button v-if="canReviewCase && record.allowedActions.includes('return_for_correction')" type="button"
              class="button neutral" :disabled="changing" @click="confirm('return_for_correction')">退回补正</button>
            <button v-if="canReviewCase && record.allowedActions.includes('approve')" type="button" class="button primary"
              :disabled="changing" @click="confirm('approve')">
              <Check :size="17" aria-hidden="true" />{{ decisionText }}
            </button>
          </div>
        </header>
        <nav v-if="kind === 'filings'" class="v2-tabs filing-section-nav" aria-label="备案详情分区">
          <a v-for="section in filingSections" :key="section.id" class="v2-tab"
            :href="'#' + section.id" @click.prevent="jumpToFilingSection(section.id)">{{ section.title }}</a>
        </nav>
        <p v-if="actionNotice" class="form-message success-message detail-notice" role="status">{{ actionNotice }}</p>
        <p v-if="correctionDraftFailure" class="form-message warning-message detail-notice" role="status">
          {{ correctionDraftFailure }}
        </p>
        <FilingWithdrawalPanel v-if="hasPermission('admin.grade.filing.audit') && kind === 'filings' && record.initialReviewAudience"
          :path="path" :version="record.version" :disabled="changing" @changed="refresh" />
        <div v-if="returnReason" class="form-message warning-message detail-notice">
          <strong>最近退回意见</strong>
          <div class="return-reason">{{ returnReason }}</div>
        </div>
        <nav v-if="kind === 'reports'" class="v2-tabs v2-detail-tabs" aria-label="测评报告详情分区">
          <button class="v2-tab" type="button" :class="{ active: reportTab === 'overview' }"
            :aria-pressed="reportTab === 'overview'" @click="reportTab = 'overview'">基本信息</button>
          <button v-if="hasPermission('admin.grade.case.edit')" class="v2-tab" type="button"
            :class="{ active: reportTab === 'compliance' }"
            :aria-pressed="reportTab === 'compliance'" @click="reportTab = 'compliance'">合规比对</button>
          <button v-if="hasPermission('admin.grade.case.edit')" class="v2-tab" type="button"
            :class="{ active: reportTab === 'comparison' }"
            :aria-pressed="reportTab === 'comparison'" @click="reportTab = 'comparison'">历史对比</button>
          <button v-if="hasPermission('admin.grade.case.edit')" class="v2-tab" type="button"
            :class="{ active: reportTab === 'result' }"
            :aria-pressed="reportTab === 'result'" @click="reportTab = 'result'">测评结论登记</button>
          <button class="v2-tab" type="button" :class="{ active: reportTab === 'history' }"
            :aria-pressed="reportTab === 'history'" @click="reportTab = 'history'">审核留痕</button>
        </nav>
        <div class="detail-grid">
          <div v-show="kind === 'filings' || reportTab !== 'history'" class="detail-main">
            <section v-show="kind === 'filings' || reportTab === 'overview'" class="panel detail-panel"
              :id="kind === 'filings' ? 'filing-overview' : undefined"
              :tabindex="kind === 'filings' ? -1 : undefined"
              aria-labelledby="overview-title">
              <header class="panel-heading panel-compact"><h2 id="overview-title">基本信息</h2></header>
              <dl class="facts">
                <div><dt>{{ numberLabel }}</dt><dd class="code">{{ record.number || numberPlaceholder }}</dd></div>
                <div><dt>所属单位</dt><dd>{{ record.directorySnapshot?.unit?.name || record.organizationName }}</dd></div>
                <div><dt>测评机构</dt><dd>{{ record.directorySnapshot?.institution?.name || record.assessmentOrg }}</dd></div>
                <template v-if="kind === 'filings'">
                  <div><dt>定级</dt><dd>{{ levels[record.level ?? ''] ?? '—' }}</dd></div>
                  <div v-if="record.cancelledAt"><dt>注销时间</dt><dd>{{ formatTime(record.cancelledAt) }}</dd></div>
                </template>
                <template v-else>
                  <div><dt>关联备案</dt><dd>
                    <RouterLink v-if="record.filingId" class="text-action" :to="'/filings/' + encodeURIComponent(record.filingId)">
                      {{ record.filingNumber }}<ChevronRight :size="14" aria-hidden="true" />
                    </RouterLink>
                    <span v-else>—</span>
                  </dd></div>
                  <div><dt>{{ reportConclusionLabel }}</dt>
                    <dd :class="'risk-' + (record.risk ?? '')">{{ formatReportConclusion(record.risk) }}</dd></div>
                  <div><dt>提交时间</dt><dd>{{ formatTime(record.submittedAt) }}</dd></div>
                  <div v-if="record.directorySnapshot?.person"><dt>测评人员</dt>
                    <dd>{{ record.directorySnapshot.person.name }}<template v-if="record.directorySnapshot.person.certificateNo">（{{ record.directorySnapshot.person.certificateNo }}）</template></dd>
                  </div>
                </template>
              </dl>
              <div v-if="kind === 'filings' && record.status === 'approved' && hasPermission('admin.grade.case.edit')" class="panel-footer page-actions">
                <RouterLink class="button neutral" :to="{ path: '/filing-applications', query: { filingId: record.id } }">
                  变更与注销记录
                </RouterLink>
                <template v-if="!record.cancelledAt">
                  <RouterLink class="button neutral" :to="{ path: '/filing-applications/new', query: { filingId: record.id, type: 'change' } }">申请变更</RouterLink>
                  <RouterLink class="button neutral" :to="{ path: '/filing-applications/new', query: { filingId: record.id, type: 'cancel' } }">申请注销</RouterLink>
                </template>
              </div>
            </section>
            <AttachmentPanel v-if="kind === 'filings'" :key="path" id="filing-materials" tabindex="-1"
              :path="path" kind="filings" :attachments="attachments"
              :required="attachmentPage.requiredMaterials ?? record.requiredMaterials"
              :editable="canEditCase && record.allowedActions.includes('edit')
                && !record.requiredMaterials?.includes(filingDocumentKind)"
              :loading="attachmentsLoading" :error="attachmentError"
              @uploaded="refresh" @retry="loadAttachments" />
            <ClassificationSummary v-if="kind === 'filings' && record.classificationAssessment"
              :assessment="record.classificationAssessment" :declared="record.level" />
            <FilingPolicyMaterials v-if="kind === 'filings' && record.policyMaterials?.length"
              :rules="record.policyMaterials" :files="attachments" />
            <template v-if="kind === 'filings'">
              <PrecheckPanel v-if="canEditCase || canReviewCase" id="filing-precheck" tabindex="-1"
                :path="path" :revision="revision" :review-link="path + '/material-review'" />
              <section v-else id="filing-precheck" tabindex="-1" class="panel detail-panel"
                aria-labelledby="precheck-title">
                <header class="panel-heading panel-compact">
                  <div class="heading-icon">
                    <FileSearch :size="20" aria-hidden="true" /><h2 id="precheck-title">材料规则预审</h2>
                  </div>
                </header>
                <div class="precheck-body">
                  <p class="hint-row">当前账号无权查看或发起材料规则预审。</p>
                </div>
              </section>
            </template>
            <ReportExtractionPanel v-if="kind === 'reports' && canEditCase && reportTab === 'overview'"
              :key="path" :path="path" :attachments="attachments" source-only
              :upload-source="record.allowedActions.includes('edit') ? saveReportSource : undefined"
              :uploading="reportSourceSaving" :attachment-error="attachmentError"
              @retry-attachments="loadAttachments" />
            <ReportHistory v-if="kind === 'reports' && reportTab === 'comparison'" :key="path" :path="path" />
            <AssessmentResultPanel v-if="kind === 'reports' && reportTab === 'result'" :key="path"
              :path="path" :report-version="record.version" :report-status="record.status" />
            <ReportCompliance v-if="kind === 'reports' && reportTab === 'compliance'" :key="path" :path="path"
              :attachments="attachments" :report-version="record.version" :report-status="record.status"
              @refresh="refresh" />
          </div>

          <section v-show="kind === 'filings' || reportTab === 'history'" class="panel detail-panel timeline-panel"
            :id="kind === 'filings' ? 'filing-history' : undefined"
            :tabindex="kind === 'filings' ? -1 : undefined"
            aria-labelledby="history-title">
            <header class="panel-heading panel-compact">
              <div class="heading-icon"><History :size="20" aria-hidden="true" /><h2 id="history-title">审核记录</h2></div>
            </header>
            <AsyncState :loading="historyLoading" :error="historyError" :empty="!history.length"
              empty-text="暂无审核记录。" @retry="loadHistory">
              <ol class="timeline">
                <li v-for="(item, index) in history" :key="item.occurredAt + ':' + index">
                  <span class="timeline-dot" aria-hidden="true"></span>
                  <strong>{{ knownActions[item.action] ?? item.action }}</strong>
                  <span>{{ statuses[item.fromStatus] }} → {{ statuses[item.toStatus] }}</span>
                  <p v-if="item.comment">{{ item.comment }}</p>
                  <p v-if="directorySnapshotLabel(item.directorySnapshot)">{{ directorySnapshotLabel(item.directorySnapshot) }}</p>
                  <small>{{ item.operator }} · {{ formatTime(item.occurredAt) }}</small>
                </li>
              </ol>
            </AsyncState>
          </section>
          <ReportFeedbackReceipts v-if="hasPermission('admin.grade.case.edit') && kind === 'reports' && reportTab === 'history'"
            :path="path" :institution="record.assessmentOrg" />
        </div>
      </template>
    </AsyncState>

    <dialog ref="dialog" class="decision-dialog" aria-labelledby="decision-title" @cancel.prevent="!changing && dialog?.close()">
      <form @submit.prevent="act">
        <h2 id="decision-title">{{ dialogHeading }}</h2>
        <p v-if="command === 'submit'">{{ submitText }}后将进入待初审状态。</p>
        <label v-else class="field">
          <span>{{ command === 'return_for_correction' ? '退回原因' : '审核意见（选填）' }}</span>
          <textarea v-model="comment" rows="4" :maxlength="commentLimit" :required="command === 'return_for_correction'"
            :disabled="changing" placeholder="填写本次审核意见" />
          <small v-if="commentTooLong" class="form-message warning-message" role="alert">
            审核意见超过 {{ commentLimit }} 字，请删减后再提交。
          </small>
        </label>
        <label v-if="assignsFilingNumber" class="field">
          <span>正式备案编号</span>
          <input v-model="assignedFilingNumber" maxlength="80" required :disabled="changing">
          <small class="muted">可确认预填编号或另填，终审通过后生效。</small>
        </label>
        <p v-if="generatesFilingNumber">终审通过时，系统按备案的行业类型生成正式编号。</p>
        <p v-if="actionError" class="form-message error-message" role="alert">{{ actionError }}</p>
        <label v-if="needsFilingIndustry" class="field">
          <span>核实后的行业类型</span>
          <select v-model="confirmedFilingIndustry" required :disabled="changing || stale">
            <option disabled value="">请选择核实后的行业</option>
            <option v-for="industry in record?.filingIndustryOptions" :key="industry" :value="industry">{{ industry }}</option>
          </select>
        </label>
        <div class="form-actions">
          <button type="button" class="button neutral" :disabled="changing" @click="dialog?.close()">取消</button>
          <button v-if="stale" type="button" class="button neutral" @click="reloadForReview">重新加载记录</button>
          <button class="button primary" type="submit" :disabled="changing || stale || commentTooLong">确认提交</button>
        </div>
      </form>
    </dialog>
  </section>
</template>

<style scoped>
.return-reason { white-space: pre-wrap; overflow-wrap: anywhere; }
.filing-section-nav { flex-wrap: wrap; }
</style>
