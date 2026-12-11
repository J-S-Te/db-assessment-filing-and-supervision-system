<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ListChecks } from '@lucide/vue'
import { correctionText, decisionLabels, displayedDecision, type Decision, type Issue, type ReviewRun } from '../../lib/reportAiReview'

const props = defineProps<{
  run: ReviewRun | null
  page: number
  linked: boolean
  active: string
  busy: string
  writable: boolean
}>()
const emit = defineEmits<{
  select: [item: Issue]
  decide: [item: Issue, decision: Decision, comment: string]
}>()

const priority = ref('')
const decision = ref('')
const verdicts = ['CONFIRMED', 'DISMISSED'] as const
const location = ref('')
const limit = ref(40)
const notes = ref<Record<string, string>>(Object.create(null))
const selected = ref<Set<string>>(new Set())
const copyStatus = ref('')
const draft = computed(() => correctionText(props.run?.items ?? [], selected.value))
const items = computed(() => props.run?.items ?? [])
const activeIssue = computed(() => items.value.find(item => item.item_id === props.active))
const counts = computed(() => ({
  p0: items.value.filter(item => item.priority === 'P0').length,
  p1: items.value.filter(item => item.priority === 'P1').length,
  p2: items.value.filter(item => item.priority === 'P2').length,
  unlocated: items.value.filter(item => !item.pages.length).length,
}))
const visible = computed(() => items.value.filter(item => {
  if (priority.value && item.priority !== priority.value) return false
  if (decision.value && displayedDecision(item) !== decision.value) return false
  if (location.value === 'page') return props.linked && item.pages.includes(props.page)
  return location.value !== 'document' || !item.pages.length
}))
watch([priority, decision, location], () => { limit.value = 40 })
watch(() => props.run?.run_id, () => {
  notes.value = Object.create(null)
  selected.value = new Set()
  copyStatus.value = ''
})

function toggleDraft(id: string, checked: boolean) {
  const next = new Set(selected.value)
  if (checked) next.add(id)
  else next.delete(id)
  selected.value = next
  copyStatus.value = ''
}

async function copyDraft() {
  if (!draft.value) return
  try {
    await navigator.clipboard.writeText(draft.value)
    copyStatus.value = '已复制补正意见草稿。'
  } catch {
    copyStatus.value = '剪贴板不可用，可以手动复制下方草稿。'
  }
}
</script>

<template>
  <section class="review-issues" aria-labelledby="review-issues-heading">
    <header class="issue-panel-head">
      <h2 id="review-issues-heading"><ListChecks :size="17" aria-hidden="true" />审核发现</h2>
      <span v-if="run" class="issue-total">{{ items.length }} 项</span>
    </header>
    <div v-if="run" class="issue-filters">
      <div class="issue-selects">
        <label>级别
          <select v-model="priority" aria-label="级别"><option value="">全部</option><option value="P0">P0 · {{ counts.p0 }}</option>
            <option value="P1">P1 · {{ counts.p1 }}</option><option value="P2">P2 · {{ counts.p2 }}</option></select>
        </label>
        <label>复核结果
          <select v-model="decision" aria-label="复核结果"><option value="">全部</option>
            <option v-for="value in verdicts" :key="value" :value="value">{{ decisionLabels[value] }}</option></select>
        </label>
        <label>物理页
          <select v-model="location" aria-label="物理页"><option value="">全部</option><option value="page" :disabled="!linked">仅当前第 {{ page }} 页</option>
            <option value="document">整报级 / 未定位（{{ counts.unlocated }}）</option></select>
        </label>
      </div>
    </div>

    <div class="issue-content">
      <p v-if="!run" class="issue-empty">审核完成后在这里查看问题和原因。</p>
      <p v-else-if="!visible.length" class="issue-empty">没有符合当前筛选条件的条目。</p>
      <ol v-else class="issue-list">
        <li v-for="item in visible.slice(0, limit)" :key="item.item_id" class="issue-card"
          :class="{ selected: active === item.item_id }" :data-verdict="displayedDecision(item)">
          <button class="issue-title" type="button" :aria-pressed="active === item.item_id" @click="emit('select', item)">{{ item.title }}</button>
          <p class="issue-reason"><strong>原因</strong> {{ item.reason || '审核结果未提供原因。' }}</p>
          <div class="issue-decisions" role="group" :aria-label="'复核结果 · ' + item.title" :aria-busy="busy === item.item_id">
            <button v-for="value in verdicts" :key="value" type="button" :data-verdict="value"
              :aria-pressed="displayedDecision(item) === value" :disabled="!writable || Boolean(busy)"
              @click="emit('decide', item, value, notes[item.item_id] ?? item.human_decision?.comment ?? '')">
              {{ decisionLabels[value] }}
            </button>
          </div>
        </li>
      </ol>
      <button v-if="visible.length > limit" type="button" class="button neutral more-issues" @click="limit += 40">查看更多问题</button>
      <details v-if="writable && activeIssue" :key="activeIssue.item_id" class="issue-review-actions">
        <summary>人工复核操作</summary>
        <label class="issue-comment">复核备注
          <textarea :value="notes[activeIssue.item_id] ?? activeIssue.human_decision?.comment ?? ''" :disabled="!linked"
            rows="2" maxlength="1000" @input="notes[activeIssue.item_id] = ($event.target as HTMLTextAreaElement).value" />
        </label>
        <label v-if="activeIssue.human_decision?.decision === 'CONFIRMED'" class="issue-draft-option">
          <input type="checkbox" :disabled="!linked" :checked="selected.has(activeIssue.item_id)"
            @change="toggleDraft(activeIssue.item_id, ($event.target as HTMLInputElement).checked)" />纳入退回补正草稿
        </label>
      </details>
      <div v-if="draft && linked" class="issue-draft">
        <button type="button" class="button neutral" @click="copyDraft">复制退回补正草稿</button>
        <p v-if="copyStatus" role="status">{{ copyStatus }}</p>
        <textarea readonly rows="5" :value="draft" aria-label="退回补正草稿" />
      </div>
    </div>
  </section>
</template>

<style scoped>
.review-issues {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  border: 1px solid var(--review-border);
  border-radius: var(--review-radius);
  background: var(--review-surface);
  box-shadow: var(--review-shadow);
}
.issue-panel-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: var(--review-heading-height); padding: 0 16px; border-bottom: 1px solid #e9eef4; }
.issue-panel-head h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 16px; line-height: 1.25; }
.issue-panel-head svg { color: var(--review-accent); flex: none; }
.issue-total { color: var(--review-muted); font-size: 13px; font-variant-numeric: tabular-nums; }
.issue-filters { padding: 12px 14px; border-bottom: 1px solid #e9eef4; }
.issue-decisions button {
  min-height: 36px;
  padding: 5px 12px;
  border: 1px solid var(--review-border);
  border-radius: 6px;
  background: #fff;
  color: var(--review-muted);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.issue-decisions { padding: 0 13px 12px; }
.issue-decisions button[aria-pressed="true"] { font-weight: 700; }
.issue-decisions button[aria-pressed="true"][data-verdict="CONFIRMED"] { border-color: #e6aaaa; background: #fbe9e8; color: #9a2825; }
.issue-decisions button[aria-pressed="true"][data-verdict="DISMISSED"] { border-color: #95cfac; background: #e6f6eb; color: #1b623b; }
.issue-decisions button:disabled { cursor: default; }
.issue-decisions button[aria-pressed="false"]:disabled { opacity: .65; }
.issue-selects, .issue-decisions { display: flex; flex-wrap: wrap; gap: 8px; }
.issue-selects label, .issue-comment { display: grid; min-width: 0; gap: 4px; color: var(--review-muted); font-size: 13px; }
.issue-selects label { flex: 1 1 100px; }
.issue-selects select { width: 100%; min-width: 0; min-height: 34px; padding: 4px 8px; border: 1px solid #cdd9e6; border-radius: 7px; background: #fff; color: var(--review-text); font: inherit; }
.review-issues :is(button, select, textarea, summary):focus-visible { outline: 2px solid var(--review-accent); outline-offset: 2px; }
.issue-content { flex: 1; min-height: 0; overflow: auto; padding: 12px 14px; background: #f8fafd; }
.issue-empty { margin: 0; padding: 24px 8px; color: var(--review-muted); font-size: 13px; text-align: center; }
.issue-list { display: grid; gap: 10px; padding: 0; margin: 0; list-style: none; }
.issue-card { --verdict-border: #cb625d; border: 1px solid var(--review-border); border-inline-start: 3px solid var(--verdict-border); border-radius: 9px; background: white; overflow-wrap: anywhere; }
.issue-card[data-verdict="DISMISSED"] { --verdict-border: #409765; }
.issue-card:hover { border-color: #a3bcd4; }
.issue-card.selected { border-color: #729dc9; box-shadow: 0 0 0 1px #729dc94d; }
.issue-card:is(:hover, .selected) { border-inline-start-color: var(--verdict-border); }
.issue-title { width: 100%; padding: 12px 13px 4px; border: 0; border-radius: 8px 8px 0 0; background: transparent; color: #143f6a; font: inherit; font-weight: 650; text-align: left; cursor: pointer; overflow-wrap: anywhere; }
.issue-title:hover { color: var(--review-accent); }
.issue-reason { margin: 0; padding: 4px 13px 12px; color: var(--review-muted); font-size: 14px; line-height: 1.55; white-space: pre-line; }
.issue-reason strong { margin-right: 5px; color: var(--review-text); font-size: 12px; }
.issue-comment textarea, .issue-draft textarea { width: 100%; box-sizing: border-box; resize: vertical; }
.issue-comment, .issue-draft-option { display: block; margin: 10px 0; }
.issue-draft, .more-issues, .issue-review-actions { margin-top: 12px; }
@container review (max-width: 810px) {
  .issue-content { min-height: 100px; overflow: visible; }
}
</style>
