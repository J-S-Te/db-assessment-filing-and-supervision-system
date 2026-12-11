<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { Download, ListChecks, RefreshCw } from '@lucide/vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import { filingRuleCheckLabels as checkLabels, filingRuleExecutionLabels as executionLabels, filingRuleReviewLabels as reviewLabels, formatTime } from '../lib/domain'
import type { Attachment, FilingAuditCoverage, FilingAuditIssue, FilingIssueDecision, FilingMaterialReview, FilingReviewItem,
  FilingConclusionReview, FilingConclusionReviewItem, FilingConclusionReviewPage, FilingReviewStatus, FilingRuleCheck, FilingRuleEvidence, FilingRuleReview,
  PrecheckCallContent, PrecheckStageDetail } from '../lib/domain'
import { activateFilingEvidence, canPreviewWord, filingReviewRuleId, filingTopologyInventory, findFilingCitationIndex, groupTopologyCitations, hasFilingEvidenceAnchor, issueInReviewScope,
  issueReviewCitations, reviewRows, sameFilingCitationPosition, scopedFilingReviewCoverage, wordEvidenceTarget, wordParagraphKey, type WordEvidenceTarget } from '../lib/filingReviewEvidence'
import { createAuditBundleZip } from '../lib/auditBundle'
import { safeDownloadPart } from '../lib/download'
import { auditConclusionLabels, buildAuditConclusionDownload, buildFilingReviewDownload, filingAttentionRisk, filingAuditConclusions, filingIssueRisk, filingQualityCategoryLabels, filingReviewPublication,
  filingReviewRiskLabels, hasSavedFilingRuleReview, qualityFindingRepeatsAudit, auditBlockerLabels, auditFindingBlocker,
  attentionGradeLabels, auditAttentionGrade, buildAuditBenchmarkLabels, type AttentionGrade,
  type AuditConclusion, type FilingReviewRisk } from '../lib/filingReviewExport'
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
const topologyInventory = computed(() => filingTopologyInventory(
  checks.value.get('assets')?.topologyComparisons ?? [], activeScope.value)
  .filter(row => matchesSearch(row.subject, row.message, ...row.evidence.flatMap(evidenceSearchText))))
const topologyInventoryLabels = { matched: '已核对一致', different: '存在差异', pending: '待核实' } as const
const topologyFieldLabels: Record<string, string> = {
  topology_asset_identity: '设备名称',
  topology_asset_count: '设备数量',
  topology_asset_location: '部署位置',
}
const allRows = computed(() => reviewRows(form.value?.items ?? [], checks.value, undefined, undefined, auditIssues.value))
const allUnassignedIssues = computed(() => {
  if (!form.value) return []
  const rules = new Set(form.value.items.map(item => item.ruleId))
  return auditIssues.value.filter(issue => !rules.has(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) ?? ''))
})
const allPublication = computed(() => filingReviewPublication(allRows.value, allUnassignedIssues.value, props.coverage))
const allConclusions = computed(() =>
  filingAuditConclusions(allRows.value, allUnassignedIssues.value, props.coverage, allPublication.value.compact))
const attachmentScopes = computed(() => form.value ? props.attachments.map(file => {
  const coverage = scopedFilingReviewCoverage(props.coverage, file)
  const rows = reviewRows(form.value?.items ?? [], checks.value, file, undefined, auditIssues.value, coverage)
  const unassigned = allUnassignedIssues.value.filter(issue => issueInReviewScope(issue, file))
  const publication = filingReviewPublication(rows, unassigned, coverage, allPublication.value.compact)
  const conclusions = filingAuditConclusions(rows, unassigned, coverage, allPublication.value.compact)
  return { file, coverage, rows, unassigned, publication, conclusions }
}) : [])
const selectedScope = computed(() => attachmentScopes.value.find(scope => scope.file.id === scopeAttachmentId.value))
const publication = computed(() => selectedScope.value?.publication ?? allPublication.value)
const conclusions = computed(() => selectedScope.value?.conclusions ?? allConclusions.value)
// 资产数量核验范围是拓扑资产对照的汇总入口；有该结论时把对照表放进该卡片。
const topologyScopeFinding = computed(() => conclusions.value.conclusionList.find(finding =>
  finding.checkKey === 'topology_asset_count' && /核验范围/u.test(finding.title)))
const pendingBlocker = ref('')
const conclusionRiskFilter = ref<'' | 'defect' | 'pending' | 'attention'>('')
const attentionFilter = ref<AttentionGrade | ''>('')
const attentionGradeCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const finding of conclusions.value.conclusionList) {
    const grade = auditAttentionGrade(finding)
    if (grade) counts[grade] = (counts[grade] ?? 0) + 1
  }
  return counts
})

const showObjectChildren = ref(false)
const objectPendingFindings = computed(() => conclusions.value.conclusionList.filter(finding =>
  finding.conclusion === 'pending' && auditFindingBlocker(finding) === 'object'))
const objectPendingCount = computed(() => objectPendingFindings.value.reduce((total, finding) =>
  total + (finding.relatedCount ?? 1), 0))
const pendingBlockerCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const finding of conclusions.value.conclusionList) {
    if (finding.conclusion !== 'pending') continue
    const blocker = auditFindingBlocker(finding)
    counts[blocker] = (counts[blocker] ?? 0) + 1
  }
  return counts
})
const visibleConclusionGroups = computed(() => conclusions.value.conclusionGroups.flatMap(group => {

  const items = group.items.filter(finding =>
    (!conclusionRiskFilter.value || conclusionRisk(finding) === conclusionRiskFilter.value) &&
    (!pendingBlocker.value || finding.conclusion === 'pending' && auditFindingBlocker(finding) === pendingBlocker.value) &&
    (!attentionFilter.value || auditAttentionGrade(finding) === attentionFilter.value) &&
    (!objectPendingFindings.value.includes(finding) || showObjectChildren.value || pendingBlocker.value === 'object') &&
    matchesSearch(group.domainLabel, finding.title, finding.reason,
      finding.conflict, ...finding.sources, ...issueReviewCitations(finding).flatMap(({ evidence }) => evidenceSearchText(evidence))))
  return items.length ? [{ ...group, items }] : []
}))
const passedCount = computed(() => publication.value.riskCounts.passed)
const conclusionRiskLabels = { defect: '发现明确缺陷', pending: '待核实', attention: '建议关注', not_applicable: '不适用' } as const
const conclusionRiskOrder = ['defect', 'pending', 'attention', 'not_applicable'] as const
function conclusionRisk(finding: AuditConclusion): typeof conclusionRiskOrder[number] {
  if (conclusionEffective.value[finding.id] === 'defect' || finding.conclusion === 'defect' || finding.conclusion === 'conflict') return 'defect'
  if (finding.conclusion === 'pending') return 'pending'
  if (finding.conclusion === 'attention') return 'attention'
  return 'not_applicable'
}
const conclusionRiskGroups = computed(() => {
  const items = visibleConclusionGroups.value.flatMap(group => group.items.map(finding => ({
    finding, domainLabel: group.domainLabel,
    citations: issueReviewCitations(finding).filter(({ evidence, reviewRange }) =>
      canLocateConclusionEvidence(evidence, reviewRange)),
  })))
  return conclusionRiskOrder.flatMap(risk => {
    const matches = items.filter(item => conclusionRisk(item.finding) === risk)
    return matches.length ? [{ risk, label: conclusionRiskLabels[risk], items: matches }] : []
  })
})
function passedDetails(entry: { details: Set<string> }) { return [...entry.details] }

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
const qualitySources = computed(() => [...publication.value.visibleIssues, ...publication.value.attention])
const qualityFindings = computed(() => (publication.value.quality ?? []).filter(finding =>
  !qualityFindingRepeatsAudit(finding, qualitySources.value) &&
  matchesSearch(filingQualityCategoryLabels[finding.category], finding.message, finding.location,
    finding.wrong, finding.correct, ...(finding.evidence ?? []).flatMap(evidenceSearchText))))
const conclusionReviews = ref<Record<string, FilingConclusionReview>>({})
const conclusionEffective = ref<Record<string, string>>({})
const conclusionDrafts = ref<Record<string, { decision: 'confirmed' | 'dismissed' | 'checked'; remark: string; saving: boolean; failure: string }>>({})
const conclusionReviewFailure = ref('')
const conclusionReviewLabels = { confirmed: '确认缺陷', dismissed: '不采纳', checked: '已核对' } as const
const conclusionChangeLabels = { new: '新增', changed: '已变化', existing: '仍存在', fixed: '已修复' } as const
const conclusionKinds = ['defect', 'pending', 'attention', 'conflict'] as const
const qualityIncomplete = computed(() => props.coverage?.quality?.status === 'partial')
// 材料审阅导出入口当前开启。
const reviewExportsEnabled = true
const batchPendingSaving = ref(false)
const batchPendingFailure = ref('')
const batchPendingFindings = computed(() => visibleConclusionGroups.value.flatMap(group =>
  group.items.filter(finding => finding.conclusion === 'pending')))


function conclusionRate(rate?: number) { return Math.round((rate ?? 0) * 100) }

async function loadConclusionReviews() {
  const job = props.jobId
  if (!job) return
  try {
    const page = await api<FilingConclusionReviewPage>(props.path + '/prechecks/' + encodeURIComponent(job) + '/conclusions')
    const reviews: Record<string, FilingConclusionReview> = {}
    const drafts: Record<string, { decision: 'confirmed' | 'dismissed' | 'checked'; remark: string; saving: boolean; failure: string }> = {}
    const effective: Record<string, string> = {}
    for (const item of page.items) {
      if (item.review) reviews[item.id] = item.review
      if (item.effectiveConclusion) effective[item.id] = item.effectiveConclusion
      drafts[item.id] = { decision: item.review?.decision ?? 'confirmed', remark: item.review?.remark ?? '', saving: false, failure: '' }
    }
    conclusionReviews.value = reviews
    conclusionEffective.value = effective
    conclusionDrafts.value = { ...conclusionDrafts.value, ...drafts }
    conclusionReviewFailure.value = ''
  } catch (error) {
    if (isAbort(error) || error instanceof ApiError && error.status === 404) return
    conclusionReviewFailure.value = errorText(error)
  }
}

function conclusionReviewSummary(id: string) {
  const review = conclusionReviews.value[id]
  return review ? '已复核 · ' + conclusionReviewLabels[review.decision] + ' · ' + review.reviewer +
    ' · ' + formatTime(review.reviewedAt) : ''
}

function updateConclusionDraft(id: string, patch: Partial<{ decision: 'confirmed' | 'dismissed' | 'checked'; remark: string }>) {
  const draft = conclusionDrafts.value[id]
  if (draft) Object.assign(draft, patch)
}

async function saveConclusionReview(finding: AuditConclusion) {
  const job = props.jobId
  const current = form.value
  const draft = conclusionDrafts.value[finding.id]
  if (!job || !current || !draft || !props.canReviewIssues || draft.saving) return
  draft.saving = true
  draft.failure = ''
  try {
    const review = conclusionReviews.value[finding.id]
    const saved = await api<FilingConclusionReviewItem>(props.path + '/prechecks/' + encodeURIComponent(job) +
      '/conclusions/' + encodeURIComponent(finding.id) + '/review', {
      method: 'PUT',
      body: { materialRevision: current.materialRevision, expectedVersion: review?.version ?? 0,
        decision: draft.decision, remark: draft.remark },
    })
    if (saved.review) conclusionReviews.value = { ...conclusionReviews.value, [finding.id]: saved.review }
  } catch (error) {
    draft.failure = isAbort(error) ? '' : errorText(error)
  } finally {
    draft.saving = false
  }
}

async function batchMarkPendingChecked() {
  const job = props.jobId
  const current = form.value
  if (!job || !current || !props.canReviewIssues || batchPendingSaving.value) return
  const targets = batchPendingFindings.value.filter(finding => conclusionDrafts.value[finding.id])
  if (!targets.length || !window.confirm(`将 ${targets.length} 条当前筛选的待核标记为已核对？`)) return
  batchPendingSaving.value = true
  batchPendingFailure.value = ''
  try {
    for (const finding of targets) {
      const draft = conclusionDrafts.value[finding.id]
      if (!draft) continue
      const review = conclusionReviews.value[finding.id]
      const saved = await api<FilingConclusionReviewItem>(props.path + '/prechecks/' + encodeURIComponent(job) +
        '/conclusions/' + encodeURIComponent(finding.id) + '/review', {
        method: 'PUT',
        body: { materialRevision: current.materialRevision, expectedVersion: review?.version ?? 0,
          decision: 'checked', remark: '批量标记：同类待核已核对' },
      })
      if (saved.review) conclusionReviews.value = { ...conclusionReviews.value, [finding.id]: saved.review }
    }
  } catch (error) {
    batchPendingFailure.value = isAbort(error) ? '' : errorText(error)
  } finally {
    batchPendingSaving.value = false
  }
}

watch([() => props.jobId, () => props.revision], () => { void loadConclusionReviews() }, { immediate: true })

const duplicateQualityCount = computed(() => (publication.value.quality ?? []).filter(finding =>
  qualityFindingRepeatsAudit(finding, qualitySources.value) &&
  matchesSearch(filingQualityCategoryLabels[finding.category], finding.message, finding.location,
    finding.wrong, finding.correct, ...(finding.evidence ?? []).flatMap(evidenceSearchText))).length)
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
const auditBundleBusy = ref(false)
const correctionDisabled = computed(() => loading.value || issuesLoading.value || saving.value ||
  Boolean(failure.value || issueFailure.value || pendingMaterial.value || hasUnsaved.value))
const canShowCorrection = computed(() => Boolean(props.currentJob && props.jobId && form.value && !pendingMaterial.value &&
  issueMaterialRevision.value === form.value.materialRevision))
const topologyComparisonLabels = { matched: '已核对', different: '不一致', pending: '待核实' }
const reviewedCount = computed(() => form.value?.items.filter(item => item.review && item.review.status !== 'pending').length ?? 0)
const selection = shallowRef<{ rule: string; index: number; issueId?: string; evidence: FilingRuleEvidence; unified?: boolean }>()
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
  return [evidence.fileName, evidence.location, evidence.quote, evidence.previewText]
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
      conclusionReviews: conclusionReviews.value,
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
function downloadBenchmarkLabels() {
  if (!conclusions.value.conclusionList.length ||
    !Object.values(conclusionReviews.value).some(review => review.decision === 'confirmed')) return
  const file = buildAuditBenchmarkLabels(conclusions.value.conclusionList,
    Object.fromEntries(Object.entries(conclusionReviews.value).map(([id, review]) => [id, {
      decision: review.decision, remark: review.remark, reviewer: review.reviewer, reviewedAt: review.reviewedAt,
    }])))
  const blob = new Blob([file.text], { type: 'application/json;charset=utf-8' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = file.fileName
  link.click()
  URL.revokeObjectURL(link.href)
}

async function downloadAuditBundle() {
  const current = form.value
  if (!current || auditBundleBusy.value) return
  auditBundleBusy.value = true
  downloadFailure.value = ''
  try {
    const scope = selectedScope.value
    const reviewSnapshot = Object.fromEntries(Object.entries(conclusionReviews.value).map(([id, review]) => [id, {
      decision: review.decision, remark: review.remark, reviewer: review.reviewer, reviewedAt: review.reviewedAt,
    }]))
    const annotations = buildFilingReviewDownload(scope?.rows ?? allRows.value, scope?.unassigned ?? allUnassignedIssues.value, {
      title: props.filingTitle, revision: current.materialRevision, source: props.source,
      scope: activeScope.value ? '当前附件（' + activeScope.value.fileName + '）' : '全部审核项',
      legacyReview: activeScope.value ? undefined : current.legacyIdentityReview,
      coverage: scope ? scope.coverage : props.coverage, compact: publication.value.compact,
      conclusionReviews: conclusionReviews.value,
    })
    const conclusionFile = buildAuditConclusionDownload(conclusions.value, {
      title: props.filingTitle, revision: current.materialRevision,
      scope: activeScope.value ? '当前附件（' + activeScope.value.fileName + '）' : '全部审核项',
    }, reviewSnapshot)
    const confirmedReviewCount = Object.values(conclusionReviews.value)
      .filter(review => review.decision === 'confirmed').length
    // 基准标注只包含人工确认的明确缺陷；没有确认项时不生成空数组文件。
    const benchmark = confirmedReviewCount
      ? buildAuditBenchmarkLabels(conclusions.value.conclusionList, reviewSnapshot)
      : undefined
    const trace = { stages: [] as unknown[], callContents: [] as unknown[], errors: [] as unknown[], job: null as unknown }
    const stages = ['materials', 'deepseek', 'deepseek_vision', 'deepseek_summary', 'deepseek_compare'] as const
    if (props.jobId) {
      try {
        trace.job = await api<unknown>(`${props.path}/prechecks/${encodeURIComponent(props.jobId)}`)
      } catch (error) {
        trace.errors.push({ stage: 'precheck-job', error: errorText(error) })
      }
      for (const stage of stages) {
        try {
          const detail = await api<PrecheckStageDetail>(
            `${props.path}/prechecks/${encodeURIComponent(props.jobId)}/stage-detail?stage=${encodeURIComponent(stage)}`)
          trace.stages.push({ stage, detail })
          for (const call of detail.requests ?? []) {
            if (!call.contentAvailable) continue
            try {
              const content = await api<PrecheckCallContent>(
                `${props.path}/prechecks/${encodeURIComponent(props.jobId)}/stage-detail/` +
                `${encodeURIComponent(call.id)}?stage=${encodeURIComponent(stage)}`)
              trace.callContents.push({ stage, callId: call.id, content })
            } catch (error) {
              trace.errors.push({ stage, callId: call.id, error: errorText(error) })
            }
          }
        } catch (error) {
          trace.errors.push({ stage, error: errorText(error) })
        }
      }
    }
    const frontendState = {
      schema: 'filing-audit-trace-v1',
      generatedAt: new Date().toISOString(),
      jobId: props.jobId ?? null,
      revision: props.revision,
      filingTitle: props.filingTitle,
      selectedScope: activeScope.value?.id ?? null,
      form: current,
      rows: allRows.value,
      unassignedIssues: allUnassignedIssues.value,
      conclusions: conclusions.value,
      publication: publication.value,
      conclusionReviews: conclusionReviews.value,
      issueRemarks: issueRemarks.value,
      checks: props.checks ?? [],
      coverage: props.coverage ?? null,
      issues: auditIssues.value,
    }
    const files = [
      { name: 'manifest.json', content: JSON.stringify({
        schema: 'filing-audit-trace-v1', generatedAt: frontendState.generatedAt,
        jobId: props.jobId ?? null, revision: props.revision, filingTitle: props.filingTitle,
        selectedScope: activeScope.value?.fileName ?? '全部审核项',
        files: ['frontend-state.json', 'annotations.csv', 'conclusions.csv', 'precheck-trace.json',
          ...(benchmark ? ['benchmark-labels.json'] : [])],
        benchmarkNote: benchmark ? undefined : '当前批次没有人工确认的明确缺陷，未生成基准标注。',
      }, null, 2) },
      { name: 'frontend-state.json', content: JSON.stringify(frontendState, null, 2) },
      { name: 'precheck-trace.json', content: JSON.stringify(trace, null, 2) },
    ]
    if (annotations) files.push({ name: 'annotations.csv', content: annotations.text })
    if (conclusionFile) files.push({ name: 'conclusions.csv', content: conclusionFile.text })
    if (benchmark) files.push({ name: 'benchmark-labels.json', content: benchmark.text })
    const blob = createAuditBundleZip(files)
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = `audit-trace-${safeDownloadPart(props.jobId ?? props.revision)}-${Date.now()}.zip`
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(link.href), 30000)
  } catch {
    downloadFailure.value = '审计溯源包下载失败，请重试。'
  } finally {
    auditBundleBusy.value = false
  }
}

function downloadConclusions() {
  const current = form.value
  if (!current || !canDownload.value) return
  downloadFailure.value = ''
  try {
    const scope = selectedScope.value
    const file = buildAuditConclusionDownload(conclusions.value, {
      title: props.filingTitle, revision: current.materialRevision,
      scope: activeScope.value ? '当前附件（' + activeScope.value.fileName + '）' : '全部审核项',
    }, Object.fromEntries(Object.entries(conclusionReviews.value).map(([id, review]) => [id, {
      decision: review.decision, remark: review.remark, reviewer: review.reviewer, reviewedAt: review.reviewedAt,
    }])))
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([file.text], { type: 'text/csv;charset=utf-8' }))
    link.href = url
    link.download = file.fileName
    window.setTimeout(() => URL.revokeObjectURL(url), 30000)
    link.click()
  } catch {
    downloadFailure.value = '结论清单下载失败，请重试。'
  }
}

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
 * 用途 激活某条审核依据并跳转原文，保留右侧批注当前的滚动位置。
 * 参数 rule、index、evidence、issueId 为规则、位置、出处和事项标识，reviewRange 表示查阅线索，unified 表示引用来自统一结论。
 * 返回值 无。
 */
async function selectEvidence(rule: string, index: number, evidence: FilingRuleEvidence, issueId?: string,
  reviewRange = false, unified = false) {
  selection.value = { rule, index, evidence, issueId, unified }
  await openEvidence(wordEvidenceTarget(evidence, props.attachments, reviewRange))
  queueHighlights()
}

/**
 * 用途 通过逐设备清单打开原图或 R02 段落，沿用原有的预览和高亮逻辑。
 * 参数 evidence 为相应一侧的实际原件出处。
 * 返回值 完成预览切换的异步任务。
 */
function selectTopologyEvidence(evidence: FilingRuleEvidence) {
  const index = findFilingCitationIndex(checks.value.get('assets')?.evidence ?? [], evidence)
  return selectEvidence('assets', index, evidence)
}

/**
 * 用途 判断某一侧证据是否为用户当前选中的原件位置。
 * 参数 evidence 为设备清单中的候选出处。
 * 返回值 位置和摘录均与当前点击一致时为真。
 */
function isSelectedTopologyEvidence(evidence: FilingRuleEvidence) {
  const current = selection.value?.evidence
  return Boolean(current && findFilingCitationIndex([evidence], current) === 0)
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
 * 用途 判断统一结论的原件出处是否能定位。
 * 参数 evidence 为结论的附件与原文位置，reviewRange 表示允许打开原件查阅。
 * 返回值 出处可作为定位操作时为真。
 */
function canLocateConclusionEvidence(evidence: FilingRuleEvidence, reviewRange = false) {
  const anchor = wordEvidenceTarget(evidence, props.attachments, reviewRange)
  return hasFilingEvidenceAnchor(anchor) || Boolean(reviewRange && anchor)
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
  if (chosen.unified) {
    const finding = allConclusions.value.conclusionList.find(item => item.id === chosen.issueId)
    const refs = finding ? issueReviewCitations(finding).filter(({ evidence, reviewRange }) =>
      canLocateConclusionEvidence(evidence, reviewRange)).map(citation => citation.evidence) : []
    const index = findFilingCitationIndex(refs, chosen.evidence)
    if (index < 0) clearCitation()
    else if (chosen.index !== index) selection.value = { ...chosen, index }
    return
  }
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
              <h3 id="review-comments-title">审核结论</h3>
              <p v-if="form" class="muted" aria-live="polite">
                显示 {{ conclusions.conclusionList.length }} 项结论
              </p>
            </div>
          </div>
          <!-- 暂时关闭全部审核导出/下载入口
          <div class="review-toolbar-actions">
            <button v-if="reviewExportsEnabled" type="button" class="button neutral small" :disabled="!canDownload"
              title="下载当前范围的批注和已保存的意见" @click="downloadComments">
              <Download :size="15" aria-hidden="true" />下载批注
            </button>
            <button v-if="reviewExportsEnabled" type="button" class="button neutral small" :disabled="!canDownload"
              title="按统一结论下载一行一个事项" @click="downloadConclusions">
              <Download :size="15" aria-hidden="true" />下载结论清单
            </button>
            <button v-if="reviewExportsEnabled" type="button" class="button neutral small"
              :disabled="!Object.values(conclusionReviews).some(review => review.decision === 'confirmed')"
              title="仅导出人工确认的结论作为绝对召回基准" @click="downloadBenchmarkLabels">
              <Download :size="15" aria-hidden="true" />下载基准标注
            </button>
            <button type="button" class="button neutral small" :disabled="auditBundleBusy"
              title="一键下载全部审核记录、节点明细、调用正文、批注、结论及前端真实结论数据" @click="downloadAuditBundle">
              <Download :size="15" aria-hidden="true" />{{ auditBundleBusy ? '正在打包…' : '下载审计溯源包' }}
            </button>
          </div>
          -->
        </header>
        <div v-if="form" ref="scopeTabs" class="review-scope review-scope-tabs" role="tablist"
          aria-label="按材料筛选审核批注" @keydown="navigateAttachmentScopes">
          <button type="button" role="tab" :aria-controls="commentPanelId" :aria-selected="!activeScope"
            :tabindex="activeScope ? -1 : 0" :data-count="allConclusions.conclusionList.length"
            :aria-label="'全部审核项 · ' + allConclusions.conclusionList.length + ' 项'" @click="changeScope()">
            <span>全部审核项</span>
            <span class="review-scope-count" aria-hidden="true"><b class="is-defect">{{ allConclusions.conclusionCounts.defect + allConclusions.conclusionCounts.conflict }}</b> · <b class="is-pending">{{ allConclusions.conclusionCounts.pending }}</b></span>
          </button>
          <button v-for="scope in attachmentScopes" :key="scope.file.id" type="button" role="tab"
            :data-attachment-scope="scope.file.id" :aria-controls="commentPanelId" :aria-selected="activeScope?.id === scope.file.id"
            :tabindex="activeScope?.id === scope.file.id ? 0 : -1" :data-count="scope.conclusions.conclusionList.length"
            :aria-label="scope.file.fileName + ' · ' + scope.conclusions.conclusionList.length + ' 项'" :title="scope.file.fileName"
            @click="changeScope(scope.file.id)"><span>{{ scope.file.fileName }}</span>
            <span class="review-scope-count" aria-hidden="true"><b class="is-defect">{{ scope.conclusions.conclusionCounts.defect + scope.conclusions.conclusionCounts.conflict }}</b> · <b class="is-pending">{{ scope.conclusions.conclusionCounts.pending }}</b></span></button>
        </div>
        <div v-if="form" class="review-search review-conclusion-search">
          <input v-model="search" type="search" aria-label="搜索审核结论" placeholder="搜索结论、原文或材料名称" />
        </div>
        <section v-if="form" class="review-conclusions" aria-labelledby="audit-conclusions-title">
          <header class="review-conclusions-heading">
            <div>
              <h4 id="audit-conclusions-title">审核结论</h4>
              <p class="muted">按审核域归并规则、子项、覆盖缺口和语义质量；已通过项默认收起。</p>
            </div>
            <span class="muted">已通过 {{ conclusions.passedCount }} 项<template v-if="conclusions.diff"> · 新增 {{ conclusions.diff.new }} · 变化 {{ conclusions.diff.changed }} · 修复 {{ conclusions.diff.fixed }}<template v-if="conclusions.diff.recalls?.all"> · 历史结论召回 {{ conclusionRate(conclusions.diff.recalls.all.rate) }}%（{{ conclusions.diff.recalls.all.matched }}/{{ conclusions.diff.recalls.all.expected }}）</template><template v-else> · 召回基准不足</template></template></span>
          </header>
          <p v-if="qualityIncomplete" class="form-message warning-message" role="status">
            语义质量本次未完整完成；已保留历史审核发现供复查，当前召回率仅供参考。
          </p>
          <div class="review-conclusion-counts" aria-label="审核结论统计与筛选">
            <button type="button" :aria-pressed="!conclusionRiskFilter" @click="conclusionRiskFilter = ''">全部 {{ conclusions.conclusionList.length }}</button>
            <button type="button" data-conclusion="defect" :aria-pressed="conclusionRiskFilter === 'defect'"
              @click="conclusionRiskFilter = conclusionRiskFilter === 'defect' ? '' : 'defect'">明确缺陷 {{ conclusions.conclusionCounts.defect }}</button>
            <button type="button" data-conclusion="pending" :aria-pressed="conclusionRiskFilter === 'pending'"
              @click="conclusionRiskFilter = conclusionRiskFilter === 'pending' ? '' : 'pending'">待核实 {{ conclusions.conclusionCounts.pending }}</button>
            <button type="button" data-conclusion="attention" :aria-pressed="conclusionRiskFilter === 'attention'"
              @click="conclusionRiskFilter = conclusionRiskFilter === 'attention' ? '' : 'attention'">建议关注 {{ conclusions.conclusionCounts.attention }}</button>
            <button v-if="conclusions.conclusionCounts.conflict" type="button" data-conclusion="conflict"
              :aria-pressed="conclusionRiskFilter === 'defect'" @click="conclusionRiskFilter = 'defect'">结论冲突 {{ conclusions.conclusionCounts.conflict }}</button>
          </div>
          <div v-if="pendingBlockerCounts.material || pendingBlockerCounts.evidence || pendingBlockerCounts.manual || pendingBlockerCounts.execution || pendingBlockerCounts.other"
            class="review-blocker-filters" role="group" aria-label="待核原因筛选">
            <button type="button" :aria-pressed="!pendingBlocker" @click="pendingBlocker = ''">全部待核</button>
            <button v-for="(label, blocker) in auditBlockerLabels" :key="blocker" type="button"
              :aria-pressed="pendingBlocker === blocker" @click="pendingBlocker = pendingBlocker === blocker ? '' : blocker">
              {{ label }} <span>{{ pendingBlockerCounts[blocker] ?? 0 }}</span>
            </button>
          </div>
          <div v-if="batchPendingFindings.length" class="review-batch-actions">
            <button type="button" class="button neutral small" :disabled="batchPendingSaving" @click="batchMarkPendingChecked">
              {{ batchPendingSaving ? '正在批量标记…' : `批量标记已核对（${batchPendingFindings.length}）` }}
            </button>
            <span v-if="batchPendingFailure" class="form-message error-message" role="alert">{{ batchPendingFailure }}</span>
          </div>
          <div v-if="attentionGradeCounts.check || attentionGradeCounts.text || attentionGradeCounts.hint"
            class="review-grade-filters" role="group" aria-label="建议关注分级筛选">
            <button type="button" :aria-pressed="!attentionFilter" @click="attentionFilter = ''">全部关注</button>
            <button v-for="(label, grade) in attentionGradeLabels" :key="grade" type="button"
              :aria-pressed="attentionFilter === grade" @click="attentionFilter = attentionFilter === grade ? '' : grade">
              {{ label }} <span>{{ attentionGradeCounts[grade] ?? 0 }}</span>
            </button>
          </div>
          <details v-if="objectPendingFindings.length && pendingBlocker !== 'object'" class="review-object-parent">
            <summary>对象未确认 · {{ objectPendingCount }} 项</summary>
            <p class="muted">备案表与报告的对象名称/归属尚未确认，相关跨材料核对被上游阻断。</p>
            <p v-if="objectPendingFindings[0]?.blockedChecks?.length" class="muted">
              涉及：{{ objectPendingFindings[0].blockedChecks.join('、') }}
            </p>
            <button type="button" class="text-action" @click="showObjectChildren = true; pendingBlocker = 'object'">查看关联待核</button>
          </details>
          <details v-if="conclusions.diff?.previousTotal" class="review-diff">
            <summary class="review-diff-heading">
              <strong>批次对比</strong>
              <span>上次 {{ conclusions.diff.previousTotal }} 项 → 本次 {{ conclusions.diff.currentTotal }} 项</span>
              <span>保留 {{ conclusions.diff.matched }} 项（{{ conclusionRate(conclusions.diff.consistencyRate) }}%）</span>
            </summary>
            <ul class="review-diff-list">
              <li v-for="kind in conclusionKinds" :key="kind">
                <span>{{ auditConclusionLabels[kind] }}</span>
                <span>{{ conclusions.diff.previousCounts?.[kind] ?? 0 }} → {{ conclusions.diff.currentCounts?.[kind] ?? 0 }}</span>
                <span v-if="conclusions.diff.recalls?.[kind]">召回 {{ conclusionRate(conclusions.diff.recalls[kind].rate) }}%（{{ conclusions.diff.recalls[kind].matched }}/{{ conclusions.diff.recalls[kind].expected }}）</span>
                <span v-else class="muted">无基准</span>
              </li>
            </ul>
          </details>
          <p v-if="!conclusions.conclusionList.length" class="review-empty muted">当前范围没有需要处理的审核结论。</p>
          <p v-if="conclusionReviewFailure" class="form-message error-message" role="status">{{ conclusionReviewFailure }}</p>
          <details v-if="topologyInventory.length && !topologyScopeFinding" class="review-passed-summary review-topology-inventory">
            <summary>拓扑资产与 R02 对照 · {{ topologyInventory.length }} 项</summary>
            <table aria-label="拓扑资产与报告 R02 对照">
              <thead>
                <tr><th scope="col">设备 / 核验项</th><th scope="col">图中记录</th><th scope="col">R02 正文</th></tr>
              </thead>
              <tbody>
                <tr v-for="row in topologyInventory" :key="row.index">
                  <th scope="row">
                    <strong>{{ row.subject }}</strong>
                    <small>{{ topologyFieldLabels[row.field ?? ''] || '图文对照' }} · {{ topologyInventoryLabels[row.status] }}</small>
                    <small>{{ row.message }}</small>
                  </th>
                  <td v-for="(sources, side) in [row.diagram, row.report]" :key="side">
                    <span v-if="!sources.length" class="muted">暂无对应引文</span>
                    <div v-for="(evidence, index) in sources" :key="index" class="review-topology-source">
                      <span v-if="evidence.quote">{{ evidence.quote }}</span>
                      <FilingReviewCitation v-if="canLocateConclusionEvidence(evidence)" :evidence="evidence"
                        :paragraph="citationParagraph(evidence)" :accessible="true"
                        :active="isSelectedTopologyEvidence(evidence)" :unavailable="!target"
                        @select="selectTopologyEvidence(evidence)" />
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </details>
          <section v-for="risk in conclusionRiskGroups" :key="risk.risk" class="review-conclusion-group"
            :data-conclusion-risk="risk.risk">
            <h5><span class="review-risk-mark" :class="`is-${risk.risk}`">{{ risk.label }}</span>
              <span class="muted">{{ risk.items.length }}</span></h5>
            <ol class="review-conclusion-list">
              <li v-for="{ finding, domainLabel, citations } in risk.items" :key="finding.id" class="review-conclusion"
                :data-audit-conclusion="finding.id" :data-audit-rule="finding.ruleIds[0] ?? finding.domain">
                <div class="review-conclusion-title">
                  <span class="review-status" :data-status="finding.conclusion === 'defect' || finding.conclusion === 'conflict' ? 'fail' : 'manual'">
                    {{ auditConclusionLabels[finding.conclusion] }}
                  </span>
                  <strong>{{ finding.title }}</strong>
                  <span class="review-domain-chip">{{ domainLabel }}</span>
                  <span v-if="finding.change" class="review-change-chip">{{ conclusionChangeLabels[finding.change] }}</span>
                  <span v-if="finding.conclusion === 'pending'" class="review-blocker-chip">{{ auditBlockerLabels[auditFindingBlocker(finding)] }}</span>
                  <span v-if="auditAttentionGrade(finding)" class="review-grade-chip" :class="`is-${auditAttentionGrade(finding)}`">
                    {{ attentionGradeLabels[auditAttentionGrade(finding) as AttentionGrade] }}
                  </span>
                  <span v-if="conclusionEffective[finding.id] === 'defect' && finding.conclusion !== 'defect'" class="review-change-chip">人工确认缺陷</span>
                  <span v-if="finding.carriedOver" class="review-change-chip">历史待复查</span>
                  <span v-if="finding.quality" class="review-source-chip">语义质量</span>
                  <span v-for="source in finding.sources.filter(source => source !== '语义质量')" :key="source"
                    class="review-source-chip">{{ source }}</span>
                </div>
                <p>{{ finding.reason }}</p>
                <details v-if="topologyInventory.length && finding.id === topologyScopeFinding?.id"
                  class="review-passed-summary review-topology-inventory review-topology-inventory-inline">
                  <summary>拓扑资产与 R02 对照 · {{ topologyInventory.length }} 项</summary>
                  <table aria-label="拓扑资产与报告 R02 对照">
                    <thead>
                      <tr><th scope="col">设备 / 核验项</th><th scope="col">图中记录</th><th scope="col">R02 正文</th></tr>
                    </thead>
                    <tbody>
                      <tr v-for="row in topologyInventory" :key="row.index">
                        <th scope="row">
                          <strong>{{ row.subject }}</strong>
                          <small>{{ topologyFieldLabels[row.field ?? ''] || '图文对照' }} · {{ topologyInventoryLabels[row.status] }}</small>
                          <small>{{ row.message }}</small>
                        </th>
                        <td v-for="(sources, side) in [row.diagram, row.report]" :key="side">
                          <span v-if="!sources.length" class="muted">暂无对应引文</span>
                          <div v-for="(evidence, index) in sources" :key="index" class="review-topology-source">
                            <span v-if="evidence.quote">{{ evidence.quote }}</span>
                            <FilingReviewCitation v-if="canLocateConclusionEvidence(evidence)" :evidence="evidence"
                              :paragraph="citationParagraph(evidence)" :accessible="true"
                              :active="isSelectedTopologyEvidence(evidence)" :unavailable="!target"
                              @select="selectTopologyEvidence(evidence)" />
                          </div>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </details>
                <p v-if="finding.conflict" class="review-conclusion-conflict">结论冲突：{{ finding.conflict }}</p>
                <ul v-if="citations.length" class="review-evidence review-conclusion-evidence">
                  <li v-for="({ evidence, label, reviewRange }, index) in citations" :key="index">
                    <FilingReviewCitation :evidence="evidence" :paragraph="citationParagraph(evidence)"
                      :accessible="true" :label="label" :review-range="reviewRange" show-excerpt
                      :active="selection?.issueId === finding.id && selection?.index === index"
                      :unavailable="!target"
                      @select="selectEvidence(finding.ruleIds[0] ?? '', index, evidence, finding.id, reviewRange, true)" />
                  </li>
                </ul>
                <p v-else class="muted">暂无可定位的原件出处。</p>
                <div v-if="canReviewIssues && jobId && conclusionDrafts[finding.id]" class="review-conclusion-review">
                  <p v-if="conclusionReviews[finding.id]" class="review-conclusion-review-record">
                    {{ conclusionReviewSummary(finding.id) }}
                  </p>
                  <select :value="conclusionDrafts[finding.id]?.decision ?? 'confirmed'"
                    aria-label="统一结论复核决定"
                    @change="updateConclusionDraft(finding.id, { decision: ($event.target as HTMLSelectElement).value as 'confirmed' | 'dismissed' | 'checked' })">
                    <option value="confirmed">确认缺陷</option>
                    <option value="dismissed">不采纳</option>
                    <option value="checked">已核对</option>
                  </select>
                  <textarea :value="conclusionDrafts[finding.id]?.remark ?? ''" rows="2" maxlength="2000"
                    aria-label="统一结论复核备注" placeholder="复核说明，选择结论保存"
                    @input="updateConclusionDraft(finding.id, { remark: ($event.target as HTMLTextAreaElement).value })" />
                  <button type="button" class="button neutral small" :disabled="conclusionDrafts[finding.id]?.saving"
                    @click="saveConclusionReview(finding)">{{ conclusionDrafts[finding.id]?.saving ? '保存中' : '保存复核' }}</button>
                  <p v-if="conclusionDrafts[finding.id]?.failure" class="form-message error-message" role="alert">
                    {{ conclusionDrafts[finding.id]?.failure }}
                  </p>
                </div>
              </li>
            </ol>
          </section>
          <details v-if="conclusions.passedCount" class="review-passed-summary">
            <summary>已通过汇总 · {{ conclusions.passedCount }} 项（默认收起，点击展开）</summary>
            <p v-if="!passedGroups.length" class="muted">已通过项已纳入汇总，无单独逐项明细。</p>
            <section v-for="group in passedGroups" :key="group.ruleId" class="review-passed-group">
              <h6>{{ group.title }}</h6>
              <ul>
                <li v-for="entry in group.entries" :key="entry.label">
                  <span>{{ entry.label }}</span>
                  <small v-if="passedDetails(entry).length">{{ passedDetails(entry).join('；') }}</small>
                </li>
              </ul>
            </section>
          </details>
        </section>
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
.review-comments { min-width: 0; align-self: start; border: 1px solid var(--review-border); border-radius: 14px;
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
.review-scroll { max-height: var(--review-pane-height); min-height: 12rem; overflow: auto; scrollbar-gutter: stable; }
.review-empty { margin: .85rem; padding: 1rem; border: 1px dashed var(--review-border); border-radius: 9px; }
.review-risk-title { margin: .65rem .8rem 0; font-size: .95rem; }
.review-items { display: grid; gap: .7rem; list-style: none; margin: 0; padding: .8rem; }
.review-item { min-width: 0; padding: .9rem 1rem; background: var(--surface, #fff);
  border: 1px solid var(--review-border); border-radius: 11px; box-shadow: 0 2px 7px #1734590b; }
.review-passed > summary, .review-not-applicable > summary { padding: .65rem .8rem; font-weight: 600; cursor: pointer; }
.review-passed > details, .review-passed-action { margin: .45rem .8rem; }
.review-passed-body { display: grid; gap: .5rem; margin: .45rem .8rem .8rem; }
.review-passed-body .review-rule-details { margin: 0; }
.review-passed-list { display: grid; gap: .5rem; margin: .45rem 0 0; padding: 0; list-style: none; }
.review-passed-entry { padding: .65rem .75rem; border: 1px solid #d7eadf; border-radius: 8px; background: #f7fcf9; }
.review-passed-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
.review-passed-reason { margin: .4rem 0 0; font-size: .87rem; line-height: 1.55; }
.review-passed-reason-label { margin-inline-end: .4rem; color: #176346; font-weight: 600; }
.review-passed-evidence { margin-block-start: .5rem; }
.review-conclusions { max-height: calc(var(--review-pane-height) - 8rem); overflow: auto; padding: .8rem; border-bottom: 1px solid var(--review-border); background: #f8fbff; }
.review-conclusions-heading { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: .5rem; }
.review-conclusions-heading h4 { margin: 0; font-size: 1rem; }
.review-conclusions-heading p { margin: .2rem 0 0; font-size: .8rem; }
.review-conclusion-counts { display: flex; flex-wrap: wrap; gap: .4rem; margin-block: .55rem; }
.review-conclusion-counts button { padding: .22rem .55rem; border: 1px solid transparent; border-radius: 5px; background: #edf2f8; color: #314a69; font-size: .8rem; cursor: pointer; }
.review-conclusion-counts button[aria-pressed="true"] { border-color: #285bb5; background: #fff; font-weight: 700; box-shadow: 0 1px 3px #17345926; }
.review-conclusion-counts [data-conclusion="defect"] { color: #9b2437; background: #fff0f0; }
.review-conclusion-counts [data-conclusion="pending"] { color: #7f5319; background: #fdf3da; }
.review-conclusion-counts [data-conclusion="attention"] { color: #315b86; background: #eaf2fb; }
.review-diff { margin-block: .55rem; padding: .55rem .65rem; border: 1px solid #dbe7f3; border-radius: 8px; background: #fff; }
.review-diff-heading { display: flex; flex-wrap: wrap; gap: .4rem .8rem; font-size: .82rem; }
.review-diff-list { display: grid; gap: .25rem; margin: .4rem 0 0; padding: 0; list-style: none; font-size: .8rem; }
.review-diff-list li { display: grid; grid-template-columns: 5rem 4rem 1fr; gap: .5rem; align-items: baseline; }
.review-conclusion-group { margin-block-start: .65rem; }
.review-conclusion-group h5 { margin: 0 0 .4rem; font-size: .86rem; color: #315b86; }
.review-conclusion-list { display: grid; gap: .45rem; margin: 0; padding: 0; list-style: none; }
.review-conclusion { padding: .6rem .7rem; border: 1px solid #dbe7f3; border-radius: 8px; background: #fff; }
.review-conclusion-title { display: flex; flex-wrap: wrap; align-items: center; gap: .4rem; }
.review-conclusion > p { margin: .35rem 0 0; font-size: .87rem; line-height: 1.5; }
.review-conclusion-conflict { padding: .4rem .5rem; border-left: 3px solid #b42318; border-radius: 4px; color: #7a1d16; background: #fff1ef; }
.review-conclusion-review { display: flex; flex-wrap: wrap; align-items: center; gap: .4rem; margin-block-start: .55rem; padding-block-start: .55rem; border-top: 1px solid #e2eaf3; }
.review-conclusion-review select { min-height: 2rem; }
.review-conclusion-review textarea { flex: 1 1 16rem; min-height: 2.5rem; }
.review-conclusion-review-record { flex-basis: 100%; margin: 0; color: #315b86; font-size: .8rem; }
.review-conclusion-evidence { margin-block-start: .4rem; }
.review-source-chip { padding: .1rem .38rem; border-radius: 4px; color: #315b86; background: #edf4fb; font-size: .75rem; }
.review-change-chip { padding: .1rem .38rem; border-radius: 4px; color: #7f5319; background: #fdf3da; font-size: .75rem; }
.review-blocker-chip { padding: .1rem .38rem; border-radius: 4px; color: #5b4a1b; background: #f4eedc; font-size: .75rem; }
.review-grade-chip { padding: .1rem .38rem; border-radius: 4px; font-size: .75rem; }
.review-grade-chip.is-check { color: #8a3a1b; background: #fdeae2; }
.review-grade-chip.is-text { color: #5b4a1b; background: #f4eedc; }
.review-grade-chip.is-hint { color: #47627d; background: #eef4fa; }
.review-blocker-filters, .review-grade-filters { display: flex; flex-wrap: wrap; gap: .3rem; margin-block: .5rem; }
.review-grade-filters button { padding: .22rem .5rem; border: 1px solid #e2e8ef; border-radius: 5px; background: #fff; color: #47627d; font-size: .78rem; cursor: pointer; }
.review-grade-filters button[aria-pressed="true"] { background: #eef4fa; border-color: #9bb9d8; font-weight: 600; }
.review-batch-actions { display: flex; align-items: center; gap: .5rem; margin-block: .4rem; flex-wrap: wrap; }
.review-blocker-filters button { padding: .22rem .5rem; border: 1px solid #dbe7f3; border-radius: 5px; background: #fff; color: #315b86; font-size: .78rem; cursor: pointer; }
.review-blocker-filters button[aria-pressed="true"] { background: #e8f1fb; border-color: #9bb9d8; font-weight: 600; }
.review-object-parent { margin-block: .5rem; padding: .55rem .65rem; border: 1px solid #d8c9a8; border-radius: 8px; background: #fffbf1; }
.review-object-parent > summary { cursor: pointer; color: #6b4f1b; font-weight: 600; }
.review-object-parent > p { margin: .35rem 0; font-size: .82rem; }
.review-object-parent .text-action { font-size: .8rem; }
.review-source-details { margin: .65rem .8rem; }
.review-source-details > summary { cursor: pointer; color: #315b86; font-weight: 600; }
.review-quality-list { display: grid; gap: .55rem; margin: .65rem .8rem .8rem; padding: 0; list-style: none; }
.review-quality-entry { padding: .7rem .8rem; border: 1px solid #e4d9c5; border-radius: 8px; background: #fffbf3; }
.review-quality-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
.review-quality-entry > p { margin: .4rem 0 0; font-size: .88rem; line-height: 1.55; }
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
.review-topology-inventory table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: .82rem; }
.review-topology-inventory th, .review-topology-inventory td {
  padding: .45rem; border-block-start: 1px solid var(--review-border); text-align: start; vertical-align: top;
  overflow-wrap: anywhere;
}
.review-topology-inventory th[scope='row'] { font-weight: normal; }
.review-topology-inventory small, .review-topology-source > span { display: block; margin-block-end: .2rem; }
.review-topology-inventory-inline { margin-block: .6rem .8rem; background: #fff; }
.review-topology-source + .review-topology-source { margin-block-start: .35rem; }
.review-scope-count { display: inline-flex; gap: .15rem; margin-inline-start: .35rem; font-size: .78rem; }
.review-scope-count b { font-weight: 700; }
.review-scope-count .is-defect { color: #a52336; }
.review-scope-count .is-pending { color: #8a5a16; }
.review-risk-mark { display: inline-block; padding: .05rem .4rem; border-radius: 999px; font-size: .8rem; }
.review-risk-mark.is-defect { color: #8d1f32; background: #fdecef; }
.review-risk-mark.is-pending { color: #7b5118; background: #fff4dc; }
.review-risk-mark.is-attention { color: #285b86; background: #eaf3fb; }
.review-risk-mark.is-not_applicable { color: #526273; background: #eef1f5; }
.review-domain-chip { color: #526273; background: #f0f4f8; border-radius: 999px; padding: .05rem .38rem; font-size: .76rem; }
.review-passed-summary { margin-block-start: .8rem; border: 1px solid #cfe6d9; border-radius: 10px; background: #f7fcf9; }
.review-passed-summary > summary { padding: .55rem .75rem; cursor: pointer; color: #176346; font-weight: 600; }
.review-passed-group { padding: .2rem .75rem .55rem; }
.review-passed-group h6 { margin: .25rem 0; font-size: .84rem; }
.review-passed-group ul { margin: .2rem 0; padding-inline-start: 1.2rem; }
.review-passed-group li { font-size: .82rem; line-height: 1.5; }
.review-passed-group small { display: block; color: #526273; }
</style>
