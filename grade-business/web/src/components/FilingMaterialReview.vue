<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { Download, ListChecks, RefreshCw } from '@lucide/vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import { filingRuleCheckLabels as checkLabels, filingRuleExecutionLabels as executionLabels, filingRuleReviewLabels as reviewLabels, formatTime } from '../lib/domain'
import type { Attachment, FilingAuditCoverage, FilingAuditIssue, FilingIssueDecision, FilingMaterialReview, FilingReviewItem,
  FilingReviewStatus, FilingRuleCheck, FilingRuleEvidence, FilingRuleReview } from '../lib/domain'
import { activateFilingEvidence, canPreviewWord, filingReviewRuleId, groupTopologyCitations, issueInReviewScope,
  issueReviewCitations, reviewRows, sameFilingCitationPosition, scopedFilingReviewCoverage, wordEvidenceTarget, wordParagraphKey, type WordEvidenceTarget } from '../lib/filingReviewEvidence'
import { buildFilingReviewDownload, filingAttentionRisk, filingIssueRisk, filingReviewPublication,
  filingReviewRiskLabels, hasSavedFilingRuleReview, type FilingReviewRisk } from '../lib/filingReviewExport'
import { useFilingAuditIssues } from '../lib/useFilingAuditIssues'
import FilingCorrectionNotice from './FilingCorrectionNotice.vue'
import FilingIssueCard from './FilingIssueCard.vue'
import FilingMaterialVersionComparison from './FilingMaterialVersionComparison.vue'
import FilingReviewCitation from './FilingReviewCitation.vue'
import FilingReviewDocument from './FilingReviewDocument.vue'
import FilingReviewMessage from './FilingReviewMessage.vue'

const props = defineProps<{
  path: string; revision: string; filingTitle: string; attachments: Attachment[]
  checks?: FilingRuleCheck[]; source?: 'deepseek' | 'local_rules'
  jobId?: string; canReviewIssues?: boolean; focusEvidence?: FilingRuleEvidence; focusReviewRange?: boolean
  coverage?: FilingAuditCoverage
  currentJob?: boolean; canPrepareCorrection?: boolean
}>()
const emit = defineEmits<{ refresh: []; prepareCorrection: [comment: string] }>()
type Draft = { status: FilingReviewStatus; remark: string; baseVersion: number; saving: boolean; failure: string }
type Row = FilingReviewItem & { draft: Draft }
type ReviewPosition = { ruleId?: string; offset: number; scrollTop: number }
const form = ref<Omit<FilingMaterialReview, 'items'> & { items: Row[] }>()
const pendingMaterial = shallowRef<FilingMaterialReview>()
const loading = ref(false)
const failure = ref('')
const previewRefresh = ref(0)
let requests = new AbortController()
const attachmentId = ref('')
const scopeAttachmentId = ref('')
const riskFilter = ref<FilingReviewRisk>()
const search = ref('')
const searchTerms = computed(() => search.value.normalize('NFKC').toLowerCase().trim().split(/\s+/u).filter(Boolean))
const passedOpen = ref(false)
const showPassedReview = ref(false)
const showNotApplicableReview = ref(false)
const target = shallowRef<WordEvidenceTarget>()
const focusedSource = computed(() => props.focusEvidence && wordEvidenceTarget(props.focusEvidence, props.attachments, props.focusReviewRange))
const activeAttachment = computed(() => props.attachments.find(file => file.id === attachmentId.value) ??
  props.attachments.find(file => canPreviewWord(file)) ?? props.attachments[0])
const checks = computed(() => new Map(props.checks?.map(check => [check.ruleId, check])))
const { items: auditIssues, loading: issuesLoading, available: issuesAvailable, failure: issueFailure,
  materialRevision: issueMaterialRevision, reload: reloadIssues, review: persistIssueReview,
} = useFilingAuditIssues(() => props.path, () => props.jobId)
const activeScope = computed(() => props.attachments.find(file => file.id === scopeAttachmentId.value))
const allRows = computed(() => reviewRows(form.value?.items ?? [], checks.value, undefined, undefined, auditIssues.value))
const allUnassignedIssues = computed(() => {
  if (!form.value) return []
  const rules = new Set(form.value.items.map(item => item.ruleId))
  return auditIssues.value.filter(issue => !rules.has(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) ?? ''))
})
const allPublication = computed(() => filingReviewPublication(allRows.value, allUnassignedIssues.value, props.coverage))
const attachmentScopes = computed(() => form.value ? props.attachments.map(file => {
  const coverage = scopedFilingReviewCoverage(props.coverage, file)
  const rows = reviewRows(form.value?.items ?? [], checks.value, file, undefined, auditIssues.value, coverage)
  const unassigned = allUnassignedIssues.value.filter(issue => issueInReviewScope(issue, file))
  const publication = filingReviewPublication(rows, unassigned, coverage, allPublication.value.compact)
  return { file, coverage, rows, unassigned, publication, count: countReviewRisks(publication) }
}) : [])
const selectedScope = computed(() => attachmentScopes.value.find(scope => scope.file.id === scopeAttachmentId.value))
const publication = computed(() => selectedScope.value?.publication ?? allPublication.value)
const passedCount = computed(() => publication.value.riskCounts.passed)
const unassignedKey = 'unassigned-issues'
const cards = computed(() => publication.value.cards.map(card => {
  const { row } = card
  const ruleId = card.ruleId ?? unassignedKey
  const summary = publication.value.summaries.get(ruleId)
  const showSummary = Boolean(summary?.show)
  const evidenceGroups = row ? groupTopologyCitations(row.scopeCitations, row.check?.topologyComparisons)
    .flatMap(group => {
      const references = group.citations.filter(citation => row.citations.includes(citation))
      if (!references.length || (!showSummary && !group.comparison)) return []
      return [group.comparison ? group : { citations: references }]
    }) : []
  const attention = card.attention.map((entry, index) => ({ ...entry, citationKey: 'attention:' + ruleId + ':' + index }))
  return {
    ...card, ruleId, item: row?.item, check: row?.check, evidenceGroups, showSummary, attention,
    summaryMessage: summary?.message ?? '',
  }
}))
type ReviewCard = typeof cards.value[number]
type ReviewGroup = FilingReviewRisk | 'records'
const riskOrder: readonly ReviewGroup[] = ['defect', 'pending', 'passed', 'not_applicable', 'records']
const passedGroups = computed(() => publication.value.passedGroups.flatMap(group => {
  const entries = group.entries.filter(entry => matchesSearch(group.title, entry.label, ...entry.details,
    ...entry.evidence.flatMap(evidenceSearchText)))
  return entries.length ? [{ ...group, entries }] : []
}))
const visiblePassedCount = computed(() => passedGroups.value.reduce((total, group) => total + group.entries.length, 0))
const hiddenPassedCount = computed(() => cards.value.filter(({ passedOnly }) => passedOnly).length)
const cardGroups = computed(() => {
  const editedRules = new Set<string>()
  return riskOrder.flatMap(risk => {
    if (riskFilter.value && riskFilter.value !== risk && risk !== 'records') return []
    const groupedCards = cards.value.flatMap(card => {
      const entry = filterReviewCard(card, risk, editedRules.has(card.ruleId))
      if (!entry) return []
      const editRule = Boolean(entry.item) && !editedRules.has(card.ruleId)
      if (editRule) editedRules.add(card.ruleId)
      return [{ ...entry, editRule }]
    })
    return groupedCards.length || risk === 'passed' && (visiblePassedCount.value || hiddenPassedCount.value)
      ? [{ risk, cards: groupedCards }] : []
  })
})
const notApplicableRows = computed(() => cardGroups.value.find(group => group.risk === 'not_applicable')?.cards ?? [])
const visibleRowCount = computed(() => new Set(cardGroups.value.flatMap(group =>
  group.risk === 'not_applicable' && riskFilter.value !== group.risk ? [] : group.cards.map(card => card.ruleId))).size)
const scopeKey = computed(() => activeScope.value ? 'attachment:' + activeScope.value.id : 'all')
const positions = new Map<string, ReviewPosition>()
const issueRemarks = ref<Record<string, string>>({})
const issueSaves = ref(new Set<string>())
let issueDraftBatch = ''
const saving = computed(() => Boolean(form.value?.items.some(item => item.draft.saving)) || issueSaves.value.size > 0)
const issueDraftCount = computed(() => Object.values(issueRemarks.value).filter(remark => remark.trim()).length)
const unsavedCount = computed(() => (form.value?.items.filter(dirty).length ?? 0) + issueDraftCount.value)
const hasUnsaved = computed(() => unsavedCount.value > 0 || saving.value)
const canDownload = computed(() => !loading.value && !issuesLoading.value && !saving.value &&
  !failure.value && !issueFailure.value && !pendingMaterial.value && Boolean(
    publication.value.visibleIssues.length || publication.value.attention.length || passedCount.value ||
    publication.value.cards.some(({ row }) => hasSavedFilingRuleReview(row?.item.review)) ||
    [...publication.value.summaries.values()].some(summary => summary.show) ||
    !activeScope.value && form.value?.legacyIdentityReview,
  ))
const downloadFailure = ref('')
const correctionDisabled = computed(() => loading.value || issuesLoading.value || saving.value ||
  Boolean(failure.value || issueFailure.value || pendingMaterial.value || hasUnsaved.value))
const canShowCorrection = computed(() => Boolean(props.currentJob && props.jobId && form.value && !pendingMaterial.value &&
  issueMaterialRevision.value === form.value.materialRevision))
const topologyComparisonLabels = { matched: '已核对', different: '不一致', pending: '待核实' }
const reviewedCount = computed(() => form.value?.items.filter(item => item.review && item.review.status !== 'pending').length ?? 0)
const selection = shallowRef<{ rule: string; index: number; issueId?: string; evidence: FilingRuleEvidence }>()
const workspace = ref<HTMLElement>()
const commentPane = ref<HTMLElement>()
const commentList = ref<HTMLElement>()
const scopeTabs = ref<HTMLElement>()
const commentPanelId = useId()
const linkedAnchors = shallowRef<ReadonlySet<string>>(new Set())
const activeIndex = computed(() => form.value?.items.findIndex(item => item.ruleId === selection.value?.rule) ?? -1)
let frame = 0
let evidenceRevision = 0
let resize: ResizeObserver | undefined

/**
 * 用途 汇总当前材料范围内已发布的四类审核结论。
 * 参数 model 为该范围的已发布审核批注。
 * 返回值 标签页上显示的结论总数。
 */
function countReviewRisks(model: ReturnType<typeof filingReviewPublication>) {
  return Object.values(model.riskCounts).reduce((total, count) => total + count, 0)
}

/**
 * 用途 搜索审核事项、结论及可见的原件信息。
 * 参数 fields 为候选标题、说明及引文文字。
 * 返回值 所有搜索词都出现在候选信息时为真。
 */
function matchesSearch(...fields: (string | undefined)[]) {
  if (!searchTerms.value.length) return true
  const text = fields.filter(Boolean).join(' ').normalize('NFKC').toLowerCase()
  return searchTerms.value.every(term => text.includes(term))
}

/**
 * 用途 为审核批注搜索提供原件位置及当前引文。
 * 参数 evidence 为可导航的原件依据。
 * 返回值 原件名称、位置及实际引文。
 */
function evidenceSearchText(evidence: FilingRuleEvidence) {
  return [evidence.fileName, evidence.location, evidence.quote]
}

/**
 * 用途 将同一规则的独立结果放入各自的风险分区，并保留未保存的人审意见。
 * 参数 card 为发布卡片，risk 为分区，alreadyEdited 表示该规则已渲染人工意见输入。
 * 返回值 当前分区内容及匹配证据，无匹配时为空。
 */
function filterReviewCard(card: ReviewCard, risk: ReviewGroup, alreadyEdited: boolean) {
  const { title, item, check } = card
  const draft = item && hasRuleDraft(item)
  if (risk === 'passed') {
    const show = card.passedOnly && showPassedReview.value || check?.status === 'pass' && card.showSummary
    if (!show || !matchesSearch(title, card.summaryMessage)) return
    return { ...card, issues: [], attention: [] }
  }
  if (risk === 'not_applicable' && !showNotApplicableReview.value && draft) return
  const records = risk === 'records'
  const draftOnly = records && draft && !alreadyEdited
  if (records && riskFilter.value && !draftOnly) return
  const groupRisk = records ? undefined : risk
  const issues = card.issues.filter(issue => filingIssueRisk(issue) === groupRisk && matchesSearch(title,
    issue.message, issue.code, issue.place, issue.review?.remark,
    ...issueReviewCitations(issue).flatMap(citation => evidenceSearchText(citation.evidence))))
  const attention = card.attention.filter(entry => filingAttentionRisk(entry) === groupRisk &&
    matchesSearch(title, entry.label, entry.message, ...entry.evidence.flatMap(evidenceSearchText)))
  const evidenceGroups = card.evidenceGroups.filter(group => {
    const topology = group.comparison?.status === 'different' ? 'defect' : 'pending'
    if (group.comparison ? groupRisk !== topology && card.summaryRisk !== groupRisk : card.summaryRisk !== groupRisk) return false
    return matchesSearch(title, group.comparison?.message, ...group.citations.flatMap(citation => evidenceSearchText(citation.evidence)))
  })
  const summary = card.summaryRisk === groupRisk && matchesSearch(title, card.summaryMessage, item?.review?.remark)
  const neutral = records && !card.passedOnly && !card.notApplicableOnly && !card.summaryRisk && check?.status !== 'pass' &&
    !card.issues.length && !card.attention.length && summary
  if (!draftOnly && !neutral && !issues.length && !attention.length && !evidenceGroups.length && !(summary && groupRisk)) return
  const showSummary = summary && card.showSummary && check?.status !== 'pass'
  return { ...card, issues, attention, evidenceGroups, showSummary }
}

/**
 * 用途 下载当前附件或全部审核项的批注及已保存的人工意见。
 * 参数 无，使用当前材料版本和批注范围。
 * 返回值 无；无法创建文件时在批注区显示错误。
 */
function downloadComments() {
  const current = form.value
  if (!current || !canDownload.value) return
  downloadFailure.value = ''
  try {
    const scope = selectedScope.value
    const file = buildFilingReviewDownload(scope?.rows ?? allRows.value, scope?.unassigned ?? allUnassignedIssues.value, {
      title: props.filingTitle, revision: current.materialRevision, source: props.source,
      scope: activeScope.value ? '当前附件（' + activeScope.value.fileName + '）' : '全部审核项',
      legacyReview: activeScope.value ? undefined : current.legacyIdentityReview,
      coverage: scope ? scope.coverage : props.coverage, compact: publication.value.compact,
    })
    if (!file) return
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([file.text], { type: 'text/csv;charset=utf-8' }))
    link.href = url
    link.download = file.fileName
    window.setTimeout(() => URL.revokeObjectURL(url), 30000)
    link.click()
  } catch {
    downloadFailure.value = '批注下载失败，请重试。'
  }
}

/**
 * 用途 更新问题说明草稿，使其在切换附件和筛选范围时可恢复。
 * 参数 key、text 为当前批次的事项标识以及用户输入的说明。
 * 返回值 无。
 */
function editIssueRemark(key: string, text: string) {
  if (text) issueRemarks.value[key] = text
  else delete issueRemarks.value[key]
}

/**
 * 用途 在用户明确放弃过期草稿时清理该批次的逐条备注。
 * 参数 无。
 * 返回值 无。
 */
function discardIssueRemarks() {
  issueRemarks.value = {}
}

/**
 * 用途 提交逐条复核并在完成后清理此次保存的草稿。
 * 参数 issue、decision、remark 为对应事项、复核结论和说明。
 * 返回值 保存完成后的异步任务，保存失败时保留说明。
 */
async function reviewIssue(issue: FilingAuditIssue, decision: FilingIssueDecision, remark: string) {
  const { issueId } = issue
  if (issueSaves.value.has(issueId)) throw new ApiError(409, 'issue_review_pending', '该条复核正在保存。')
  const original = auditIssues.value.find(item => item.issueId === issueId && item.review?.version === issue.review?.version)
  if (!original) throw new ApiError(409, 'issue_snapshot_changed', '问题列表已更新，请重新读取后再复核。')
  const batch = issueDraftBatch
  const submittedDraft = issueRemarks.value[issueId]
  issueSaves.value.add(issueId)
  try {
    await persistIssueReview(original, decision, remark)
    if (issueDraftBatch === batch && issueRemarks.value[issueId] === submittedDraft) delete issueRemarks.value[issueId]
  } finally {
    issueSaves.value.delete(issueId)
  }
}

/**
 * 用途 激活某条审核依据，并将相应附件交给原文预览。
 * 参数 rule、index、evidence、issueId 为规则、位置、出处和事项标识，reviewRange 表示查阅线索。
 * 返回值 无。
 */
async function selectEvidence(rule: string, index: number, evidence: FilingRuleEvidence, issueId?: string, reviewRange = false) {
  selection.value = { rule, index, evidence, issueId }
  const chosen = selection.value
  await openEvidence(wordEvidenceTarget(evidence, props.attachments, reviewRange))
  await nextTick()
  if (selection.value !== chosen) return
  workspace.value?.querySelector<HTMLElement>('[data-current-citation]')?.scrollIntoView({ block: 'nearest' })
  queueHighlights()
}

/**
 * 用途 等附件状态生效后再给当前预览器交付引文。
 * 参数 source 为当前引用对应的附件、归档成员及物理位置。
 * 返回值 完成附件切换及视图更新的异步任务。
 */
async function openEvidence(source?: WordEvidenceTarget) {
  const revision = ++evidenceRevision
  if (!source || source.attachment.id !== activeAttachment.value?.id) target.value = undefined
  if (!source) return
  const next = await activateFilingEvidence(source, () => activeAttachment.value?.id,
    id => { attachmentId.value = id }, nextTick, () => revision === evidenceRevision)
  if (next) target.value = next
}

/**
 * 用途 点击问题正文时跳到该事项第一条可访问的实际出处。
 * 参数 rule、issue 分别为正式规则索引和要查看的问题。
 * 返回值 原件切换的异步任务。没有可访问出处时为空。
 */
function locateIssue(rule: string, issue: FilingAuditIssue) {
  const citations = issueReviewCitations(issue)
  const index = citations.findIndex(item => props.attachments.some(attachment => attachment.id === item.evidence.attachmentId))
  const citation = citations[index]
  if (citation) return selectEvidence(rule, index, citation.evidence, issue.issueId, citation.reviewRange)
}

/**
 * 用途 判断问题是否至少有一处当前允许打开的原件。
 * 参数 issue 为问题卡使用的审核结果。
 * 返回值 有证据或人工查阅位置属于当前材料时为真。
 */
function canLocateIssue(issue: FilingAuditIssue) {
  return issueReviewCitations(issue).some(item => props.attachments.some(attachment => attachment.id === item.evidence.attachmentId))
}

/**
 * 用途 从材料版本差异找到本版已发布事项，打开它的确切原件位置。
 * 参数 issue 为对比接口返回的本版未修复或新增事项。
 * 返回值 完成本版原件导航的异步任务。
 */
async function locateVersionIssue(issue: FilingAuditIssue) {
  changeRisk()
  search.value = ''
  await changeScope()
  const current = allPublication.value.visibleIssues.find(entry => entry.issueId === issue.issueId)
  if (current) {
    await locateIssue(filingReviewRuleId(current.ruleId, current.checkKey || current.field) ?? unassignedKey, current)
    return
  }
  const target = issueReviewCitations(issue).find(citation =>
    props.attachments.some(file => file.id === citation.evidence.attachmentId))
  if (target) {
    clearCitation()
    await openEvidence(wordEvidenceTarget(target.evidence, props.attachments, target.reviewRange))
  }
}

/**
 * 用途 清除此前的原文锚点和批注激活态。
 * 参数 无。
 * 返回值 无。
 */
function clearCitation() {
  evidenceRevision++
  selection.value = target.value = undefined
  linkedAnchors.value = new Set()
}

/**
 * 用途 为当前附件中可定位的审核依据生成段落标识。
 * 参数 evidence 为审核依据，包含附件标识和原始出处。
 * 返回值 当前预览可匹配的段落标识，其他附件或无段号时为空。
 */
function citationParagraph(evidence: FilingRuleEvidence) {
  const attachment = activeAttachment.value
  if (!attachment || attachment.id !== evidence.attachmentId) return
  const source = wordEvidenceTarget(evidence, [attachment])
  return wordParagraphKey(source?.member, source?.paragraph)
}

/**
 * 用途 从预览器选择需要阅读的原件，保留当前批注筛选。
 * 参数 id 为用户选择的备案附件标识。
 * 返回值 更新原件后的异步任务。
 */
async function chooseAttachment(id: string) {
  clearCitation()
  attachmentId.value = id
  await nextTick()
  queueHighlights()
}

/**
 * 用途 在附件批注与整份备案的审核表之间切换。
 * 参数 id 为附件标识，省略时回到整案。
 * 返回值 恢复批注滚动位置后的异步任务。
 */
async function changeScope(id = '') {
  if (scopeAttachmentId.value === id) return
  const previous = rememberPosition()
  clearCitation()
  scopeAttachmentId.value = id
  if (id) attachmentId.value = id
  const next = scopeKey.value
  await nextTick()
  if (next !== scopeKey.value) return
  restorePosition(previous, positions.get(next))
  queueHighlights()
}

/**
 * 用途 用方向键、Home 或 End 在整案和各份附件的标签页间移动。
 * 参数 event 为标签页收到的键盘事件。
 * 返回值 无；匹配的目标获得焦点并切换批注范围。
 */
function navigateAttachmentScopes(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  const tabs = Array.from(scopeTabs.value?.querySelectorAll<HTMLButtonElement>('[role=tab]') ?? [])
  if (!tabs.length) return
  const current = tabs.findIndex(tab => tab === event.target)
  const step = event.key === 'ArrowLeft' ? -1 : 1
  const index = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 :
    (current + step + tabs.length) % tabs.length
  const next = tabs[index]
  if (!next) return
  event.preventDefault()
  next.focus()
  void changeScope(next.dataset.attachmentScope)
}

/**
 * 用途 切换批注结论筛选并展开所选的已通过或不适用区域。
 * 参数 risk 为批注结论，省略时显示当前材料范围的全部批注。
 * 返回值 无。
 */
function changeRisk(risk?: FilingReviewRisk) {
  if (riskFilter.value !== risk && commentPane.value) commentPane.value.scrollTop = 0
  riskFilter.value = risk
  if (risk === 'passed') passedOpen.value = true
  if (risk === 'not_applicable') showNotApplicableReview.value = true
}

/**
 * 用途 记录当前阅读的审核项及其在滚动区内的位置。
 * 参数 无。
 * 返回值 当前作用域的位置，滚动区未挂载时为空。
 */
function rememberPosition(): ReviewPosition | undefined {
  const pane = commentPane.value
  if (!pane) return
  const bounds = pane.getBoundingClientRect()
  const visible = [...pane.querySelectorAll<HTMLElement>('[data-review-item]')]
    .filter(card => isVerticallyVisible(card.getBoundingClientRect(), bounds))
  const anchor = visible.find(card => card.dataset.reviewItem === selection.value?.rule) ?? visible[0]
  const position = {
    ruleId: anchor?.dataset.reviewItem, offset: anchor ? anchor.getBoundingClientRect().top - bounds.top : 0,
    scrollTop: pane.scrollTop,
  }
  positions.set(scopeKey.value, position)
  return position
}

/**
 * 用途 尽量把相同审核项保留在原位置，找不到时恢复目标范围的阅读位置。
 * 参数 preferred、fallback 为优先和备用的滚动锚点。
 * 返回值 无。
 */
function restorePosition(preferred?: ReviewPosition, fallback?: ReviewPosition) {
  const pane = commentPane.value
  if (!pane) return
  const cards = [...pane.querySelectorAll<HTMLElement>('[data-review-item]')]
  for (const position of [preferred, fallback]) {
    if (!position?.ruleId) continue
    const card = cards.find(item => item.dataset.reviewItem === position.ruleId)
    if (!card) continue
    pane.scrollTop += card.getBoundingClientRect().top - pane.getBoundingClientRect().top - position.offset
    return
  }
  pane.scrollTop = fallback?.scrollTop ?? 0
}

/**
 * 用途 在窄屏上从文档回到正在核对的审核项依据。
 * 参数 无。
 * 返回值 必要时展开折叠区域后定位引文的异步任务。
 */
async function returnToCitation() {
  const rule = selection.value?.rule
  if (riskFilter.value && !workspace.value?.querySelector('[data-current-citation]')) {
    changeRisk()
    await nextTick()
  }
  if (search.value && !workspace.value?.querySelector('[data-current-citation]')) search.value = ''
  if (selection.value?.issueId?.startsWith('passed:')) passedOpen.value = true
  if (!showNotApplicableReview.value && notApplicableRows.value.some(card => card.ruleId === rule)) {
    showNotApplicableReview.value = true
  }
  await nextTick()
  const button = workspace.value?.querySelector<HTMLElement>('[data-current-citation]')
  button?.focus({ preventScroll: true })
  button?.scrollIntoView({ block: 'center' })
}

/**
 * 用途 合并预览和批注的滚动及尺寸变化，在下一帧更新原文高亮。
 * 参数 无。
 * 返回值 无。
 */
function queueHighlights() {
  if (!frame) frame = requestAnimationFrame(updateHighlights)
}

/**
 * 用途 判断内容是否至少有一部分位于滚动面板的垂直可见范围。
 * 参数 bounds、pane 分别为内容和面板的边界。
 * 返回值 两个垂直范围相交时为真。
 */
function isVerticallyVisible(bounds: DOMRect, pane: DOMRect) {
  return Math.min(bounds.bottom, pane.bottom) > Math.max(bounds.top, pane.top)
}

/**
 * 用途 收集两侧都可见的审核依据对应的原文段落标识。
 * 参数 preview、comments 为原文与批注的滚动区，pane、column 为各自边界。
 * 返回值 当前需要高亮的段落标识集合。
 */
function visibleAnchors(preview: HTMLElement, comments: HTMLElement, pane: DOMRect, column: DOMRect) {
  const origins = new Map(Array.from(preview.querySelectorAll<HTMLElement>('[data-review-paragraph]'),
    paragraph => [paragraph.dataset.reviewParagraph, paragraph]))
  const anchors = new Set<string>()
  for (const button of comments.querySelectorAll<HTMLElement>('[data-review-citation]')) {
    const anchor = button.dataset.reviewCitation
    if (!anchor || !isVerticallyVisible(button.getBoundingClientRect(), column)) continue
    const origin = origins.get(anchor)
    if (origin && isVerticallyVisible(origin.getBoundingClientRect(), pane)) anchors.add(anchor)
  }
  return anchors
}

/**
 * 用途 在原文和批注的可见范围变化时同步段落高亮。
 * 参数 无。
 * 返回值 无。
 */
function updateHighlights() {
  frame = 0
  const root = workspace.value
  const preview = root?.querySelector<HTMLElement>('[data-review-preview]')
  const comments = commentPane.value
  if (!root || !preview || !comments) return
  const pane = preview.getBoundingClientRect()
  const right = comments.getBoundingClientRect()
  const anchors = visibleAnchors(preview, comments, pane, right)
  if (linkedAnchors.value.size !== anchors.size || [...anchors].some(key => !linkedAnchors.value.has(key))) {
    linkedAnchors.value = anchors
  }
}

/**
 * 用途 重新读取人工审核、材料预览及所属备案的预审状态。
 * 参数 无。
 * 返回值 无。
 */
function refresh() {
  if (issueDraftCount.value && !window.confirm('还有未保存的逐条复核说明。若读取到新批次，旧批次草稿会被清除。是否继续？')) return
  previewRefresh.value++
  emit('refresh')
  void load()
  void reloadIssues()
}

/**
 * 用途 从业务接口读取当前材料版本的审核规则和已保存的人审意见。
 * 参数 无。
 * 返回值 读取完成后的异步任务。
 */
async function load() {
  if (loading.value) return
  const operation = requests
  const path = props.path
  loading.value = true
  failure.value = ''
  try {
    const result = await api<FilingMaterialReview>(path + '/prechecks/review', { signal: operation.signal })
    if (requests !== operation) return
    applyReviews(result)
  } catch (error) {
    if (requests === operation && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (requests === operation) loading.value = false
  }
}

/**
 * 用途 应用服务端审核记录，同时保留需要继续核对的草稿。
 * 参数 result 为当前材料及其最新审核意见。
 * 返回值 无。
 */
function applyReviews(result: FilingMaterialReview) {
  const previous = form.value
  const sameMaterial = previous?.materialRevision === result.materialRevision
  if (previous && !sameMaterial && hasUnsaved.value) {
    pendingMaterial.value = result
    return
  }
  pendingMaterial.value = undefined
  const items = result.items.map(item => {
    const old = sameMaterial ? previous?.items.find(entry => entry.ruleId === item.ruleId) : undefined
    if (old && dirty(old) && !matchesReview(old.draft, item.review)) {
      return { ...item, draft: { ...old.draft, saving: false, failure: '' } }
    }
    const draft: Draft = {
      status: item.review?.status ?? 'pending', remark: item.review?.remark ?? '',
      baseVersion: item.review?.version ?? 0, saving: false, failure: '',
    }
    return { ...item, draft }
  })
  form.value = { ...result, items }
}

/**
 * 用途 在用户确认放弃旧草稿后应用新材料的审核记录。
 * 参数 无。
 * 返回值 无。
 */
function acceptNewMaterial() {
  const next = pendingMaterial.value
  if (!next) return
  discardIssueRemarks()
  form.value = undefined
  applyReviews(next)
}

/**
 * 用途 判断草稿内容是否已经与保存记录一致。
 * 参数 draft、review 为当前草稿和最新保存的意见。
 * 返回值 审核结论和备注均一致时为真。
 */
function matchesReview(draft: Draft, review?: FilingRuleReview) {
  return draft.status === (review?.status ?? 'pending') &&
    draft.remark.trim() === (review?.remark ?? '')
}

/**
 * 用途 保持正在编辑、保存或需重试的人工意见可见。
 * 参数 item 为绑定人工审核草稿的规则。
 * 返回值 当前项还有需继续处理的人工修改时为真。
 */
function hasRuleDraft(item: Row) {
  return Boolean(dirty(item) || item.draft.saving || item.draft.failure)
}

/**
 * 用途 同步不适用项折叠状态，收起时把尚未办结的人工草稿留在主列表。
 * 参数 event 为不适用项原生折叠区域发出的切换事件。
 * 返回值 无。
 */
function toggleNotApplicable(event: Event) {
  const details = event.currentTarget as HTMLDetailsElement
  showNotApplicableReview.value = details.open
}

/**
 * 用途 判断当前项是否有待保存的审核修改。
 * 参数 item 是服务端当前保存的审核。
 * 返回值 结论或备注与保存值不同时为真。
 */
function dirty(item: Row) {
  return !matchesReview(item.draft, item.review)
}

/**
 * 用途 检查同一条草稿是否基于过期的人工审核意见。
 * 参数 item 为当前审核项及其草稿。
 * 返回值 有未保存修改且审核意见版本已变化时为真。
 */
function reviewConflict(item: Row) {
  return dirty(item) && item.draft.baseVersion !== (item.review?.version ?? 0)
}

/**
 * 用途 人工核对并发变更后，按所选意见解除冲突。
 * 参数 item 为冲突项，keepDraft 表示是否继续保留自己的草稿。
 * 返回值 无，后续由用户主动保存。
 */
function resolveReviewConflict(item: Row, keepDraft: boolean) {
  const latest = item.review
  if (!keepDraft) {
    item.draft.status = latest?.status ?? 'pending'
    item.draft.remark = latest?.remark ?? ''
  }
  item.draft.baseVersion = latest?.version ?? 0
  item.draft.failure = ''
}

/**
 * 用途 保存单项人工审核，同时核对材料版本和意见版本。
 * 参数 item 为当前编辑的规则行。
 * 返回值 保存完成后的异步任务。
 */
async function save(item: Row) {
  const draft = item.draft
  const current = form.value
  if (!current || loading.value || pendingMaterial.value || draft.saving ||
    !dirty(item) || reviewConflict(item)) return
  const operation = requests
  draft.saving = true
  draft.failure = ''
  try {
    const result = await api<FilingRuleReview>(props.path + '/prechecks/review/' + encodeURIComponent(item.ruleId), {
      method: 'PUT', signal: operation.signal,
      body: { status: draft.status, remark: draft.remark, materialRevision: current.materialRevision,
        expectedVersion: draft.baseVersion },
    })
    if (requests !== operation || form.value !== current) return
    item.review = result
    draft.status = result.status
    draft.remark = result.remark
    draft.baseVersion = result.version
  } catch (error) {
    if (requests !== operation || isAbort(error)) return
    draft.failure = error instanceof ApiError && error.status === 409
      ? '材料或审核意见已更新。请重新读取后核对再保存。'
      : errorText(error)
  } finally {
    draft.saving = false
  }
}

/**
 * 用途 在离开审阅页面前保护尚未保存的人工审核。
 * 参数 无。
 * 返回值 允许离开时为真。
 */
function confirmLeaving() {
  return !hasUnsaved.value || window.confirm('有未保存的人工审核修改。确定离开材料审阅？')
}

/**
 * 用途 在浏览器刷新、关闭或离开站点时请求原生确认。
 * 参数 event 为浏览器准备离开当前页面的事件。
 * 返回值 无。
 */
function protectBeforeUnload(event: BeforeUnloadEvent) {
  if (!hasUnsaved.value) return
  event.preventDefault()
  event.returnValue = ''
}

onBeforeRouteLeave(confirmLeaving)
onBeforeRouteUpdate((to, from) => to.params.id === from.params.id || confirmLeaving())
watch(hasUnsaved, enabled => {
  if (enabled) window.addEventListener('beforeunload', protectBeforeUnload)
  else window.removeEventListener('beforeunload', protectBeforeUnload)
})

watch(() => [props.path, props.revision] as const, ([path], before) => {
  clearCitation()
  downloadFailure.value = ''
  requests.abort()
  requests = new AbortController()
  if (path !== before?.[0]) {
    form.value = pendingMaterial.value = undefined
    attachmentId.value = ''
    scopeAttachmentId.value = ''
    search.value = ''
    riskFilter.value = undefined
    passedOpen.value = showPassedReview.value = showNotApplicableReview.value = false
    positions.clear()
    if (commentPane.value) commentPane.value.scrollTop = 0
  }
  loading.value = false
  void load()
}, { immediate: true })
watch(() => [props.path, props.jobId] as const, ([path, job], previous) => {
  const batch = job ? `${path}:${job}` : ''
  if (path !== previous?.[0] || batch && batch !== issueDraftBatch) {
    issueRemarks.value = {}
    issueDraftBatch = batch
  }
}, { immediate: true })
watch(focusedSource, (source, previous) => {
  if (!source) {
    if (previous && !selection.value) clearCitation()
    return
  }
  clearCitation()
  void openEvidence(source)
}, { immediate: true })
watch(cardGroups, queueHighlights, { flush: 'post' })
watch(commentList, (list, previous) => {
  if (previous) resize?.unobserve(previous)
  if (list) resize?.observe(list)
})
watch([() => props.checks, () => props.coverage, auditIssues], () => {
  const chosen = selection.value
  if (!chosen) return
  if (chosen.issueId?.startsWith('passed:') || chosen.issueId?.startsWith('attention:')) {
    const { passedGroups, attention } = allPublication.value
    const entries = chosen.issueId.startsWith('passed:')
      ? passedGroups.find(group => group.ruleId === chosen.rule)?.entries ?? []
      : attention.filter(entry => (entry.ruleId ?? unassignedKey) === chosen.rule)
    if (!entries.some(entry => entry.evidence.some(evidence =>
      evidence.quote === chosen.evidence.quote && sameFilingCitationPosition(evidence, chosen.evidence)))) {
      clearCitation()
    }
    return
  }
  const issue = chosen.issueId ? allPublication.value.visibleIssues.find(item => item.issueId === chosen.issueId) : undefined
  const current = chosen.issueId
    ? issue && issueReviewCitations(issue)[chosen.index]?.evidence
    : checks.value.get(chosen.rule)?.evidence?.[chosen.index]
  const { attachmentId, fileName, scopeId, location, quote, kind, visualRegionId } = chosen.evidence
  if (current?.attachmentId !== attachmentId || current.fileName !== fileName ||
    current.scopeId !== scopeId || current.location !== location || current.quote !== quote ||
    current.kind !== kind || current.visualRegionId !== visualRegionId) clearCitation()
})
onMounted(() => {
  resize = new ResizeObserver(queueHighlights)
  if (workspace.value) resize.observe(workspace.value)
  if (commentList.value) resize.observe(commentList.value)
})
onBeforeUnmount(() => {
  requests.abort()
  resize?.disconnect()
  cancelAnimationFrame(frame)
  window.removeEventListener('beforeunload', protectBeforeUnload)
})
</script>

<template>
  <div class="material-review">
    <div class="review-heading">
      <h3>逐项审核</h3>
      <template v-if="form">
        <span class="muted">已保存审核 {{ reviewedCount }} / {{ form.items.length }} 项</span>
        <div class="review-progress" aria-hidden="true">
          <span v-for="item in form.items" :key="item.ruleId" :data-status="item.review?.status"
            :class="{ 'progress-current': item.ruleId === selection?.rule }" />
        </div>
        <span v-if="activeIndex >= 0" class="muted">当前第 {{ activeIndex + 1 }} 项</span>
        <span v-if="unsavedCount" class="review-unsaved" role="status">{{ unsavedCount }} 项未保存</span>
      </template>
      <button type="button" class="button neutral small" :disabled="loading || saving"
        @click="refresh"><RefreshCw :size="15" aria-hidden="true" />重新读取</button>
    </div>
    <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
    <p v-if="focusEvidence && !focusedSource?.paragraph && !focusedSource?.page && !focusedSource?.quote"
      class="form-message warning-message" role="status">
      这处证据暂时无法定位原文，请从材料列表查看原件。
    </p>
    <p v-if="loading && !form" class="hint-row" role="status">正在读取逐项审核…</p>
    <div v-if="pendingMaterial" class="form-message warning-message review-material-update" role="alert">
      <p>材料已更新。以下草稿属于上一个材料版本，请先核对或复制需要保留的内容。</p>
      <button type="button" class="button neutral small" :disabled="loading || saving"
        @click="acceptNewMaterial">放弃旧草稿并读取新材料</button>
    </div>
    <div v-else-if="!jobId && issueDraftCount" class="form-message warning-message review-material-update" role="alert">
      <p>旧预审批次还有 {{ issueDraftCount }} 条未保存的复核说明。</p>
      <button type="button" class="button neutral small" :disabled="saving" @click="discardIssueRemarks">
        放弃旧批次的逐条草稿
      </button>
    </div>
    <details v-if="form?.legacyIdentityReview" class="legacy-identity-review">
      <summary>历史人工审核 · 系统信息和单位信息</summary>
      <p class="review-record">
        <strong>{{ reviewLabels[form.legacyIdentityReview.status] }}</strong>
        <span>{{ form.legacyIdentityReview.reviewer }} · {{ formatTime(form.legacyIdentityReview.reviewedAt) }}</span>
      </p>
      <p v-if="form.legacyIdentityReview.remark">{{ form.legacyIdentityReview.remark }}</p>
    </details>
    <div v-if="canShowCorrection && jobId && form" class="review-correction-tools">
      <FilingMaterialVersionComparison :key="`${path}:${jobId}:${previewRefresh}`" :path="path" :job-id="jobId"
        :attachments="attachments" @locate="locateVersionIssue" />
      <FilingCorrectionNotice :key="`${path}:${jobId}`" :title="filingTitle" :revision="form.materialRevision"
        :publication="allPublication" :disabled="correctionDisabled" :can-prepare="Boolean(canPrepareCorrection)"
        @prepare="emit('prepareCorrection', $event)" />
    </div>
    <div ref="workspace" class="review-workspace" @scroll.capture="queueHighlights">
      <FilingReviewDocument :key="`${path}:${revision}:${previewRefresh}`" :path="path" :attachments="attachments"
        :attachment="activeAttachment" :target="target" :linked-anchors="linkedAnchors"
        @select-attachment="chooseAttachment" @return-to-citation="returnToCitation" @geometry="queueHighlights" />
      <section class="review-comments" aria-labelledby="review-comments-title">
        <header class="review-toolbar">
          <div class="review-toolbar-title">
            <ListChecks :size="19" aria-hidden="true" />
            <div>
              <h3 id="review-comments-title">审核批注</h3>
              <p v-if="form" class="muted" aria-live="polite">
                显示 {{ visibleRowCount }} 项
              </p>
            </div>
          </div>
          <div class="review-toolbar-actions">
            <button type="button" class="button neutral small" :disabled="!canDownload"
              title="下载当前范围的批注和已保存的意见" @click="downloadComments">
              <Download :size="15" aria-hidden="true" />下载批注
            </button>
          </div>
        </header>
        <div v-if="form" ref="scopeTabs" class="review-scope review-scope-tabs" role="tablist"
          aria-label="按材料筛选审核批注" @keydown="navigateAttachmentScopes">
          <button type="button" role="tab" :aria-controls="commentPanelId" :aria-selected="!activeScope"
            :tabindex="activeScope ? -1 : 0" :data-count="countReviewRisks(allPublication)"
            :aria-label="'全部审核项 · ' + countReviewRisks(allPublication) + ' 项'" @click="changeScope()">
            <span>全部审核项</span>
          </button>
          <button v-for="scope in attachmentScopes" :key="scope.file.id" type="button" role="tab"
            :data-attachment-scope="scope.file.id" :aria-controls="commentPanelId" :aria-selected="activeScope?.id === scope.file.id"
            :tabindex="activeScope?.id === scope.file.id ? 0 : -1" :data-count="scope.count"
            :aria-label="scope.file.fileName + ' · ' + scope.count + ' 项'" :title="scope.file.fileName"
            @click="changeScope(scope.file.id)"><span>{{ scope.file.fileName }}</span></button>
        </div>
        <div v-if="form" class="review-scope review-risk-filters" role="group" aria-label="按审核结论筛选">
          <button type="button" :aria-pressed="!riskFilter" @click="changeRisk()">全部结论</button>
          <button v-for="(label, risk) in filingReviewRiskLabels" :key="risk" type="button"
            :data-review-risk="risk" :aria-pressed="riskFilter === risk" @click="changeRisk(risk)">
            {{ label }} <span>{{ publication.riskCounts[risk] }}</span>
          </button>
        </div>
        <div v-if="form" class="review-search">
          <input v-model="search" type="search" aria-label="搜索审核批注" placeholder="搜索问题、原文或材料名称" />
        </div>
        <p v-if="downloadFailure" class="review-empty form-message error-message" role="alert">
          {{ downloadFailure }}
        </p>
        <div :id="commentPanelId" ref="commentPane" class="review-scroll" data-review-scroll
          tabindex="0" role="tabpanel" aria-label="逐项审核批注">
          <p v-if="issuesLoading && !auditIssues.length" class="review-empty muted" role="status">正在读取逐条问题与原件定位…</p>
          <p v-if="issueFailure" class="review-empty muted" role="status">
            逐条问题暂未载入，当前保留规则级原文。
            <button type="button" class="text-action" :disabled="issuesLoading" @click="reloadIssues">重试</button>
          </p>
          <p v-else-if="form && jobId && cardGroups.length && !issuesLoading && !issuesAvailable && !auditIssues.length"
            class="review-empty muted" role="status">该历史批次仅有规则级结论与参考原文。</p>
          <p v-if="form && !cardGroups.length && !issuesLoading"
            class="review-empty muted" role="status">当前筛选暂无审核批注。</p>
          <div v-if="cardGroups.length" ref="commentList">
            <template v-for="group in cardGroups" :key="group.risk">
              <details v-if="group.risk === 'passed'" data-review-group="passed"
                class="review-item review-passed" :open="passedOpen"
                @toggle.self="passedOpen = ($event.currentTarget as HTMLDetailsElement).open">
                <summary>{{ visiblePassedCount ? '已通过项 · ' + visiblePassedCount + ' 项' : '补充规则人工审核' }}</summary>
                <details v-for="group in passedGroups" :key="group.ruleId" class="review-rule-details">
                  <summary>{{ group.title }} · {{ group.entries.length }} 项</summary>
                  <ul class="review-evidence">
                    <li v-for="entry in group.entries" :key="entry.label">
                      <strong>{{ entry.label }}</strong>
                      <p v-if="entry.details.size">{{ [...entry.details].join(' · ') }}</p>
                      <ul v-if="entry.evidence.length" class="review-evidence">
                        <li v-for="(evidence, index) in entry.evidence" :key="index">
                          <FilingReviewCitation :evidence="evidence" :paragraph="citationParagraph(evidence)"
                            :accessible="attachments.some(file => file.id === evidence.attachmentId)"
                            :active="selection?.issueId === 'passed:' + group.ruleId + ':' + entry.label && selection?.index === index"
                            :unavailable="!target"
                            @select="selectEvidence(group.ruleId, index, evidence, 'passed:' + group.ruleId + ':' + entry.label)" />
                        </li>
                      </ul>
                    </li>
                  </ul>
                </details>
                <button v-if="hiddenPassedCount" type="button" class="text-action review-passed-action"
                  :aria-pressed="showPassedReview" @click="showPassedReview = !showPassedReview">
                  {{ showPassedReview ? '隐藏已通过项的人工审核' : '补充已通过项的人工审核' }}
                </button>
              </details>
            <component v-if="group.cards.length" :is="group.risk === 'not_applicable' ? 'details' : 'section'"
              :data-review-group="group.risk === 'passed' ? undefined : group.risk"
              :class="{ 'review-item review-not-applicable': group.risk === 'not_applicable' }"
              :open="group.risk === 'not_applicable' ? showNotApplicableReview : undefined" @toggle.self="toggleNotApplicable">
              <summary v-if="group.risk === 'not_applicable'">不适用项 · {{ group.cards.length }} 项</summary>
              <h4 v-else-if="group.risk !== 'passed'" class="review-risk-title">
                {{ group.risk === 'records' ? '其他审核记录' : filingReviewRiskLabels[group.risk] }}
              </h4>
              <ol class="review-items">
                <li v-for="{
                  ruleId, title, item, check, evidenceGroups, issues, attention, showSummary, summaryMessage, notApplicableOnly, editRule,
                } in group.cards" :key="ruleId" class="review-item" :data-review-item="ruleId">
                  <div class="review-row">
                    <div class="review-main">
                      <div class="review-rule">
                        <div class="review-card-heading">
                          <h4>{{ title }}</h4>
                          <span v-if="item && dirty(item)" class="review-unsaved">{{ item.draft.saving ? '保存中' : '未保存' }}</span>
                        </div>
                        <div v-if="item?.review && hasSavedFilingRuleReview(item.review)" class="review-record">
                          <strong>已保存 · {{ reviewLabels[item.review.status] }}</strong>
                          <span>{{ item.review.reviewer }} · {{ formatTime(item.review.reviewedAt) }}</span>
                        </div>
                        <details v-if="item" class="review-rule-details">
                          <summary>查看审核规则</summary>
                          <p class="muted">{{ item.method }}</p>
                        </details>
                      </div>
                      <div class="review-rule-result">
                        <strong v-if="check && (showSummary || notApplicableOnly && !attention.length)"
                          class="review-status" :data-status="check.status">
                          {{ source === 'deepseek' ? 'AI 规则级预审' : '规则预审' }} · {{ checkLabels[check.status] }}
                        </strong>
                        <strong v-else-if="!check && !issues.length && !attention.length" class="review-status muted">待预审</strong>
                        <ol v-if="issues.length" class="review-issue-cards" aria-label="本规则逐条复核事项">
                          <li v-for="issue in issues" :key="issue.issueId">
                            <FilingIssueCard :issue="issue" :review="reviewIssue" :remark="issueRemarks[issue.issueId] ?? ''"
                              :locate="canLocateIssue(issue) ? () => locateIssue(ruleId, issue) : undefined"
                              :disabled="!canReviewIssues || loading || issuesLoading || Boolean(pendingMaterial) || issueSaves.has(issue.issueId)"
                              @update:remark="editIssueRemark(issue.issueId, $event)">
                              <template #evidence>
                                <ul v-if="issue.evidence?.length || issue.reviewLocations?.length"
                                  class="review-evidence review-citations" aria-label="本条原文定位">
                                  <li v-for="({ evidence, label, reviewRange }, index) in issueReviewCitations(issue)" :key="index">
                                    <FilingReviewCitation :evidence="evidence" :paragraph="citationParagraph(evidence)"
                                      :label="label" :review-range="reviewRange"
                                      :accessible="attachments.some(file => file.id === evidence.attachmentId)"
                                      :active="selection?.issueId === issue.issueId && selection?.index === index"
                                      :unavailable="!target" @select="selectEvidence(ruleId, index, evidence, issue.issueId, reviewRange)" />
                                  </li>
                                </ul>
                                <p v-else class="review-no-anchor muted">
                                  {{ evidenceGroups.length ? '原件位置待确认，可查看本规则参考原文。' : '原件位置待确认。' }}
                                </p>
                              </template>
                            </FilingIssueCard>
                          </li>
                        </ol>
                        <ul v-if="attention.length" class="review-evidence" aria-label="待核及其他子项回执">
                          <li v-for="entry in attention" :key="entry.citationKey">
                            <strong>{{ [entry.label, entry.status ? executionLabels[entry.status] : '待核实'].filter(Boolean).join(' · ') }}</strong>
                            <p v-if="entry.message">{{ entry.message }}</p>
                            <ul v-if="entry.evidence.length" class="review-evidence">
                              <li v-for="(evidence, index) in entry.evidence" :key="index">
                                <FilingReviewCitation :evidence="evidence" :paragraph="citationParagraph(evidence)"
                                  :accessible="attachments.some(file => file.id === evidence.attachmentId)"
                                  :active="selection?.issueId === entry.citationKey && selection?.index === index"
                                  :unavailable="!target" :review-range="!evidence.quote"
                                  @select="selectEvidence(ruleId, index, evidence, entry.citationKey, !evidence.quote)" />
                              </li>
                            </ul>
                          </li>
                        </ul>
                        <details v-if="check && showSummary && issues.length" class="review-rule-details">
                          <summary>查看原审核说明</summary>
                          <p class="review-original-message">{{ summaryMessage }}</p>
                        </details>
                        <FilingReviewMessage v-else-if="check && showSummary" :message="summaryMessage" :status="check.status" />
                        <details v-if="evidenceGroups.length" class="review-rule-details" :open="!issues.length">
                          <summary>本规则参考原文</summary>
                          <div v-for="({ comparison, citations }, groupIndex) in evidenceGroups" :key="groupIndex">
                            <p v-if="comparison">
                              <strong>{{ topologyComparisonLabels[comparison.status] }} · {{ comparison.subject }}</strong>
                              <span> {{ comparison.message }}</span>
                            </p>
                            <ul class="review-evidence" :aria-label="comparison ? comparison.subject + '图文依据' : '规则参考原文'">
                              <li v-for="{ evidence, index } in citations" :key="index">
                                <FilingReviewCitation :evidence="evidence" :paragraph="citationParagraph(evidence)"
                                  :label="comparison && (evidence.kind === 'image' ? '拓扑图' : '报告正文')"
                                  :accessible="attachments.some(file => file.id === evidence.attachmentId)"
                                  :active="!selection?.issueId && selection?.rule === ruleId && selection?.index === index"
                                  :unavailable="!target" @select="selectEvidence(ruleId, index, evidence)" />
                              </li>
                            </ul>
                          </div>
                        </details>
                      </div>
                    </div>
                    <div v-if="item && editRule" class="review-input">
                      <div v-if="reviewConflict(item) && !pendingMaterial" class="review-conflict">
                        <p role="alert">该项审核意见已更新。请核对最新意见与你的草稿。</p>
                        <div class="review-conflict-comparison">
                          <div>
                            <strong>最新已保存 · {{ reviewLabels[item.review?.status ?? 'pending'] }}</strong>
                            <p>{{ item.review?.remark || '无备注' }}</p>
                          </div>
                          <div>
                            <strong>我的草稿 · {{ reviewLabels[item.draft.status] }}</strong>
                            <p>{{ item.draft.remark || '无备注' }}</p>
                          </div>
                        </div>
                        <div class="review-save">
                          <button type="button" class="button neutral small" :disabled="loading"
                            @click="resolveReviewConflict(item, false)">采用已保存意见</button>
                          <button type="button" class="button neutral small" :disabled="loading"
                            @click="resolveReviewConflict(item, true)">保留我的草稿</button>
                        </div>
                      </div>
                      <label>
                        <span>人工审核</span>
                        <select v-model="item.draft.status" :disabled="item.draft.saving || !!pendingMaterial">
                          <option value="pending">未审核</option>
                          <option value="pass">通过</option>
                          <option value="fail">不通过</option>
                        </select>
                      </label>
                      <label>
                        <span>人工备注</span>
                        <textarea v-model="item.draft.remark" rows="2" maxlength="2000"
                          :disabled="item.draft.saving" :readonly="!!pendingMaterial" />
                      </label>
                      <div class="review-save">
                        <button type="button" class="button neutral small"
                          :disabled="loading || !!pendingMaterial || item.draft.saving || !dirty(item) || reviewConflict(item)"
                          @click="save(item)">{{ item.draft.saving ? '保存中' : '保存本项' }}</button>
                      </div>
                      <p v-if="item.draft.failure" class="form-message error-message" role="alert">{{ item.draft.failure }}</p>
                    </div>
                  </div>
                </li>
              </ol>
            </component>
            </template>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.material-review { margin-block-start: 1rem; --review-toolbar-height: 4rem;
  --review-pane-height: clamp(27rem, 68dvh, 56rem); --review-accent: #285bb5;
  --review-border: #cfdeec; --review-panel: #f8fbff; }
.review-heading, .review-save { display: flex; flex-wrap: wrap; align-items: center; gap: .65rem; }
.review-heading { min-height: 2.5rem; margin-block-end: .65rem; }
.review-heading h3, .review-rule h4, .review-item p { margin: 0; }
.review-heading button { margin-inline-start: auto; }
.review-progress { display: flex; gap: 3px; }
.review-progress span { width: .65rem; height: .35rem; border-radius: 2px; background: #b6c3d2; }
.review-progress [data-status="pass"] { background: #22853d; }
.review-progress [data-status="fail"] { background: #b52239; }
.review-progress .progress-current { outline: 1px solid var(--review-accent); outline-offset: 1px; }
.review-unsaved { color: #795014; background: #fff3d9; padding: .1rem .45rem; border-radius: 4px;
  font-size: .82rem; font-weight: 600; }
.review-material-update { display: flex; align-items: center; flex-wrap: wrap; gap: .6rem; }
.review-material-update p { margin: 0; }
.legacy-identity-review { margin-block-end: .65rem; overflow-wrap: anywhere; }
.legacy-identity-review summary { cursor: pointer; }
.review-correction-tools { display: grid; gap: .55rem; margin-block-end: .85rem; }
.review-workspace { position: relative; display: grid; align-items: start; gap: 1.35rem; }
.review-comments { min-width: 0; border: 1px solid var(--review-border); border-radius: 14px;
  background: #eef4fb; overflow: clip; box-shadow: 0 6px 18px #1734590d; }
.review-toolbar, .review-toolbar-title { display: flex; align-items: center; gap: .65rem; }
.review-toolbar { justify-content: space-between; flex-wrap: wrap; min-height: var(--review-toolbar-height);
  padding: .6rem .9rem; background: var(--review-panel); border-bottom: 1px solid var(--review-border); }
.review-toolbar-title > svg { color: var(--review-accent); flex: none; }
.review-toolbar h3, .review-toolbar p { margin: 0; }
.review-toolbar h3 { font-size: 1rem; }
.review-toolbar p { margin-block-start: .1rem; font-size: .8rem; }
.review-toolbar-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .4rem .65rem; }
.review-scope { display: inline-flex; padding: 2px; background: #ecf2fa;
  border: 1px solid var(--review-border); border-radius: 8px; }
.review-scope button { padding: .32rem .55rem; color: #314a69; border: 0; border-radius: 5px;
  background: transparent; white-space: nowrap; font-size: .84rem; cursor: pointer; }
.review-scope button:is([aria-pressed="true"], [aria-selected="true"]) { color: #214f9f; background: #fff; font-weight: 600;
  box-shadow: 0 1px 3px #17345926; }
.review-scope-tabs { position: sticky; inset-block-start: 0; z-index: 1;
  display: flex; gap: .2rem; margin: .5rem .9rem; overflow-x: auto; }
.review-scope-tabs button { display: inline-flex; align-items: center; flex: none; max-width: 15rem; }
.review-scope-tabs button > span { overflow: hidden; text-overflow: ellipsis; }
.review-scope-tabs button::after { content: attr(data-count); margin-inline-start: .35rem;
  flex: none; padding: 0 .3rem; border-radius: 6px; background: #dce8f7; font-variant-numeric: tabular-nums; }
.review-risk-filters { display: flex; flex-wrap: wrap; gap: .2rem; margin: .5rem .9rem; }
.review-risk-filters span { margin-inline-start: .2rem; font-variant-numeric: tabular-nums; font-weight: 700; }
.review-risk-filters [data-review-risk="defect"] span { color: #9b2437; }
.review-risk-filters [data-review-risk="pending"] span { color: #7f5319; }
.review-risk-filters [data-review-risk="passed"] span { color: #176346; }
.review-search { margin: .5rem .9rem; }
.review-search input { box-sizing: border-box; width: 100%; min-height: 2rem; }
.review-scroll { height: var(--review-pane-height); overflow: auto; scrollbar-gutter: stable; }
.review-empty { margin: .85rem; padding: 1rem; border: 1px dashed var(--review-border); border-radius: 9px; }
.review-risk-title { margin: .65rem .8rem 0; font-size: .95rem; }
.review-items { display: grid; gap: .7rem; list-style: none; margin: 0; padding: .8rem; }
.review-item { min-width: 0; padding: .9rem 1rem; background: var(--surface, #fff);
  border: 1px solid var(--review-border); border-radius: 11px; box-shadow: 0 2px 7px #1734590b; }
.review-passed > summary, .review-not-applicable > summary { padding: .65rem .8rem; font-weight: 600; cursor: pointer; }
.review-passed > details, .review-passed-action { margin: .45rem .8rem; }
.review-item:has([data-current-citation]) { border-color: #80a7e4; box-shadow: inset 3px 0 #3771cd, 0 3px 12px #254b8720; }
.review-row { display: grid; gap: .8rem; }
.review-rule, .review-rule-result { min-width: 0; overflow-wrap: anywhere; }
.review-rule h4 { font-size: 1rem; }
.review-card-heading, .review-record { display: flex; flex-wrap: wrap; align-items: baseline; gap: .45rem; }
.review-record { margin-block-start: .35rem; color: #344d6b; font-size: .87rem; line-height: 1.45; }
.review-rule p { margin-block-start: .25rem; font-size: .88rem; line-height: 1.55; }
.review-rule-result { margin-block-start: .65rem; }
.review-status { display: inline-block; padding: .16rem .45rem; border-radius: 5px;
  font-size: .8rem; background: #edf2f8; }
.review-status[data-status="fail"] { color: #9b2437; background: #fff0f0; }
.review-status[data-status="pass"] { color: #176346; background: #eaf7f1; }
.review-status[data-status="manual"] { color: #7f5319; background: #fdf3da; }
.review-input { display: grid; gap: .45rem; padding-block-start: .65rem; border-top: 1px solid #e2eaf3; }
.review-input label { display: grid; gap: .24rem; min-width: 0; }
.review-input label span { font-size: .86rem; font-weight: 600; }
.review-input select { max-width: 14rem; }
.review-input textarea { width: 100%; }
.review-conflict { display: grid; gap: .55rem; padding: .65rem; border: 1px solid #e9cb8e;
  border-radius: 7px; background: #fff9eb; overflow-wrap: anywhere; }
.review-conflict-comparison { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
  gap: .5rem; }
.review-conflict-comparison > div { padding: .5rem; background: #fff; border-radius: 5px; }
.review-conflict-comparison p { white-space: pre-wrap; }
.review-evidence, .review-issue-cards {
  display: grid; list-style: none; gap: .45rem; margin: .55rem 0 0; padding: 0;
}
.review-citations { display: flex; flex-wrap: wrap; }
.review-citations li { min-width: 0; max-width: 100%; }
.review-rule-details { margin-block-start: .55rem; font-size: .875rem; }
.review-rule-details summary { cursor: pointer; color: #274b79; }
.review-rule-details p { margin-block: .35rem; }
.review-original-message { white-space: pre-wrap; overflow-wrap: anywhere; }
.review-no-anchor { font-size: .8rem; margin-block-start: .4rem; }
@media (min-width: 861px) {
  .review-workspace { grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); }
}
@media (max-width: 860px) {
  .material-review { --review-pane-height: 55dvh; }
}
</style>
