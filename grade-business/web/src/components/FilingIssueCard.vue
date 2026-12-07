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

watch(() => props.issue.issueId, () => {
  attempt++
  failure.value = ''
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
    <details v-if="review" class="issue-review">
      <summary>复核本条</summary>
      <div class="issue-review-actions">
        <label class="issue-note">
          <span>复核说明{{ coverage ? '（必填）' : '（选填）' }}</span>
          <input v-model="remark" type="text" maxlength="2000" :disabled="busy" :required="coverage" />
        </label>
        <div class="issue-buttons">
          <button v-if="coverage" type="button" class="button neutral small"
            :disabled="busy || !remark.trim()" @click="save('checked')">标记已核验</button>
          <template v-else>
            <button type="button" class="button neutral small" :disabled="busy"
              @click="save('confirmed')">确认缺陷</button>
            <button type="button" class="button neutral small" :disabled="busy"
              @click="save('dismissed')">不采纳本条</button>
          </template>
          <span v-if="status !== 'idle'" class="muted" role="status">
            {{ status === 'saving' ? '正在保存…' : '已保存' }}
          </span>
        </div>
        <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
      </div>
    </details>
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
.issue-header, .issue-buttons { display: flex; align-items: center; flex-wrap: wrap; gap: .42rem .55rem; }
.issue-status { padding: .12rem .42rem; border-radius: 4px; font-size: .79rem; color: #795014; background: #fdf3da; }
.issue-status[data-status="confirmed"] { color: #9b2437; background: #fff0f0; }
.issue-message, .issue-review-record, .issue-review-actions .form-message { margin: 0; }
.issue-message { line-height: 1.55; }
.issue-origin { background: none; border: 0; padding: 0; text-align: start; color: inherit;
  font: inherit; cursor: pointer; overflow-wrap: anywhere; text-decoration: underline dotted; }
.issue-origin:hover, .issue-origin:focus-visible { color: var(--review-accent, #22519a); }
.issue-review-record { font-size: .84rem; color: var(--muted); }
.issue-review summary { cursor: pointer; width: fit-content; font-size: .84rem; font-weight: 600; }
.issue-review-actions { display: grid; gap: .4rem; padding-block-start: .42rem; }
.issue-note { display: grid; gap: .23rem; min-width: 0; font-size: .84rem; }
.issue-note input { display: block; width: 100%; min-width: 0; }
</style>
