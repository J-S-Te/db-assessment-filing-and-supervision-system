<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { errorText, isAbort } from '../lib/api'
import { localizeAuditCheckpointText } from '../lib/filingAuditCheckpointLabels'
import { filingIssueDecisionLabels as decisionLabels, filingIssueSourceLabels as sourceLabels,
  filingIssueStatusLabels } from '../lib/domain'
import type { FilingAuditIssue, FilingIssueDecision } from '../lib/domain'

const props = defineProps<{
  issue: FilingAuditIssue
  disabled?: boolean
  locate?: () => void
  review?: (issue: FilingAuditIssue, decision: FilingIssueDecision, remark: string) => Promise<void>
}>()
const coverage = computed(() => props.issue.kind === 'coverage')
const position = computed(() => {
  const { code, place } = props.issue
  return [...new Set([code, place].flatMap(value => value ? [localizeAuditCheckpointText(value)] : []))].join(' · ')
})
const remark = defineModel<string>('remark', { default: '' })
const status = ref<'idle' | 'saving' | 'saved'>('idle')
const failure = ref('')
const attemptedDecision = ref<FilingIssueDecision>()
const remarkDecision = computed(() => attemptedDecision.value ?? props.issue.review?.decision ??
  (coverage.value ? 'checked' : undefined))
const busy = computed(() => props.disabled || status.value === 'saving')
let attempt = 0

/**
 * 用途 提交本卡片的复核意见，单独展示保存进度和失败原因。
 * 参数 decision 为用户选择的复核结论。
 * 返回值 保存结束时完成，失败时保留用户已填写的说明。
 */
async function save(decision: FilingIssueDecision) {
  const review = props.review
  const note = remark.value.trim()
  if (!review || busy.value || (coverage.value && !note)) return
  attemptedDecision.value = decision
  const request = ++attempt
  failure.value = ''
  status.value = 'saving'

  try {
    await review(props.issue, decision, note)
    if (request !== attempt) return
    status.value = 'saved'
  } catch (error) {
    if (request !== attempt) return
    status.value = 'idle'
    if (!isAbort(error)) failure.value = errorText(error)
  }
}

/**
 * 用途 使用用户已选择或保存的结论更新同条说明。
 * 参数 event 为说明输入框收到的键盘事件。
 * 返回值 无，输入法组字期间及尚未选择缺陷结论时保持原内容。
 */
function saveRemark(event: KeyboardEvent) {
  if (event.key !== 'Enter' || event.isComposing || !remarkDecision.value) return
  event.preventDefault()
  void save(remarkDecision.value)
}

watch(() => props.issue.issueId, () => {
  attempt++
  failure.value = ''
  attemptedDecision.value = undefined
  status.value = 'idle'
})
onScopeDispose(() => { attempt++ })
</script>

<template>
  <article class="filing-issue-card">
    <header class="issue-header">
      <strong class="issue-status" :data-status="issue.status">
        {{ filingIssueStatusLabels[issue.status] }}
      </strong>
      <small class="muted">{{ sourceLabels[issue.source] }}</small>
      <small v-if="position" class="muted">{{ position }}</small>
    </header>
    <button v-if="locate" type="button" class="issue-message issue-origin" title="查看原件出处"
      @click="locate">{{ localizeAuditCheckpointText(issue.message) }}</button>
    <p v-else class="issue-message">{{ localizeAuditCheckpointText(issue.message) }}</p>
    <slot name="evidence" />
    <p v-if="issue.review" class="issue-review-record">
      <strong>{{ decisionLabels[issue.review.decision] }}</strong>
      <span v-if="issue.review.reviewer"> · {{ issue.review.reviewer }}</span>
      <span v-if="issue.review.remark"> · {{ issue.review.remark }}</span>
    </p>
    <div v-if="review" class="issue-review-actions" aria-label="复核本条">
      <button v-if="coverage" type="button" class="button neutral small issue-decision"
        :disabled="busy || !remark.trim()" @click="save('checked')">标记已核验</button>
      <template v-else>
        <button type="button" class="button neutral small issue-decision" :disabled="busy"
          @click="save('confirmed')">确认缺陷</button>
        <button type="button" class="button neutral small issue-decision" :disabled="busy"
          @click="save('dismissed')">不采纳本条</button>
      </template>
      <input v-model="remark" type="text" class="issue-note" maxlength="2000" :disabled="busy"
        :required="coverage" :aria-label="coverage ? '复核说明（必填）' : '复核说明（选填）'"
        :placeholder="remarkDecision ? '复核说明，回车保存' : '复核说明，选择结论保存'" @keydown="saveRemark" />
      <span v-if="status !== 'idle'" class="muted" role="status">
        {{ status === 'saving' ? '正在保存…' : '已保存' }}
      </span>
    </div>
    <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
  </article>
</template>

<style scoped>
.filing-issue-card {
  min-width: 0;
  display: grid;
  gap: .42rem;
  padding: .72rem .8rem;
  border: 1px solid var(--review-border, var(--line));
  border-radius: 8px;
  background: var(--review-panel, var(--paper));
  overflow-wrap: anywhere;
}
.issue-header, .issue-review-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .42rem .55rem; }
.issue-status { padding: .12rem .42rem; border-radius: 4px; font-size: .79rem; color: #795014; background: #fdf3da; }
.issue-status[data-status="confirmed"] { color: #9b2437; background: #fff0f0; }
.issue-message, .issue-review-record, .form-message { margin: 0; }
.issue-message { line-height: 1.55; }
.issue-origin { background: none; border: 0; padding: 0; text-align: start; color: inherit;
  font: inherit; cursor: pointer; overflow-wrap: anywhere; text-decoration: underline dotted; }
.issue-origin:hover, .issue-origin:focus-visible { color: var(--review-accent, #22519a); }
.issue-review-record { font-size: .84rem; color: var(--muted); }
.issue-review-actions { font-size: .84rem; }
.issue-review-actions .issue-decision, .issue-review-actions .issue-note {
  box-sizing: border-box;
  height: 28px;
  min-height: 28px;
  padding: 0 .5rem;
}
.issue-note { flex: 1 1 9rem; min-width: 0; font-size: inherit; }
</style>
