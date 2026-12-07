<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ListChecks, Quote, Search } from '@lucide/vue'
import {
  correctionText, decisionLabels, reviewSummary, reviewVerdict, verdictLabels,
  type Decision, type Issue, type ReviewRun, type ReviewVerdict,
} from '../../lib/reportAiReview'

const props = defineProps<{
  run: ReviewRun | null
  page: number
  linked: boolean
  active: string
  busy: string
  writable: boolean
}>()
const emit = defineEmits<{
  select: [item: Issue, target?: number]
  decide: [item: Issue, decision: Decision, comment: string]
}>()

const keyword = ref('')
const priority = ref('')
const verdictFilter = ref<'' | ReviewVerdict>('')
const verdicts = ['CONFIRMED', 'DISMISSED'] as const
const location = ref('')
const limit = ref(40)
const notes = ref<Record<string, string>>(Object.create(null))
const selected = ref<Set<string>>(new Set())
const copyStatus = ref('')

const items = computed(() => props.run?.items ?? [])
const summary = computed(() => reviewSummary(items.value))
const confirmedIds = computed(() => items.value
  .filter(item => reviewVerdict(item) === 'CONFIRMED')
  .map(item => item.item_id))
const selectedConfirmedCount = computed(() => confirmedIds.value.filter(id => selected.value.has(id)).length)
const draft = computed(() => correctionText(items.value, selected.value))
const counts = computed(() => ({
  p0: items.value.filter(item => item.priority === 'P0').length,
  p1: items.value.filter(item => item.priority === 'P1').length,
  p2: items.value.filter(item => item.priority === 'P2').length,
  unlocated: items.value.filter(item => !item.pages.length).length,
}))
const visible = computed(() => {
  const needle = keyword.value.trim().toLowerCase()
  return items.value.filter(item => {
    if (priority.value && item.priority !== priority.value) return false
    if (verdictFilter.value && reviewVerdict(item) !== verdictFilter.value) return false
    if (location.value === 'page' && (!props.linked || !item.pages.includes(props.page))) return false
    if (location.value === 'document' && item.pages.length) return false
    if (needle) {
      const hay = [
        item.title, item.reason ?? '', item.suggested_action ?? '',
        ...item.page_quotes.map(quote => quote.quote),
      ].join('\n').toLowerCase()
      if (!hay.includes(needle)) return false
    }
    return true
  })
})
const hasActiveFilter = computed(() => Boolean(keyword.value.trim() || priority.value || verdictFilter.value || location.value))

watch([keyword, priority, verdictFilter, location], () => { limit.value = 40 })
watch(() => props.run?.run_id, () => {
  notes.value = Object.create(null)
  selected.value = new Set()
  copyStatus.value = ''
})

function currentNote(item: Issue) {
  return notes.value[item.item_id] ?? item.human_decision?.comment ?? ''
}

function hasUnsavedNote(item: Issue) {
  return currentNote(item).trim() !== (item.human_decision?.comment ?? '').trim()
}

function saveNote(item: Issue) {
  const verdict = reviewVerdict(item)
  const targetDecision: Decision = verdict === 'DISMISSED' ? 'DISMISSED' : 'CONFIRMED'
  emit('decide', item, targetDecision, currentNote(item))
}

function pageSummary(item: Issue) {
  if (!item.pages.length) return '整报级'
  if (item.pages.length <= 3) return '第 ' + item.pages.join('、') + ' 页'
  return '第 ' + item.pages.slice(0, 3).join('、') + ` 等 ${item.pages.length} 页`
}

function visibleQuotes(item: Issue) {
  return props.active === item.item_id ? item.page_quotes : item.page_quotes.slice(0, 2)
}

function toggleDraft(id: string, checked: boolean) {
  const next = new Set(selected.value)
  if (checked) next.add(id)
  else next.delete(id)
  selected.value = next
  copyStatus.value = ''
}

function toggleAllConfirmed() {
  if (selectedConfirmedCount.value === confirmedIds.value.length) {
    selected.value = new Set()
  } else {
    selected.value = new Set(confirmedIds.value)
  }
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
      <span v-if="run" class="issue-total">
        {{ hasActiveFilter ? `${visible.length} / ${items.length} 项` : `${items.length} 项` }}
      </span>
    </header>
    <div v-if="run && items.length" class="issue-progress" aria-label="人工复核进度">
      <div class="issue-progress-text">
        <strong>已复核 {{ summary.reviewed }} / {{ summary.total }}</strong>
        <span class="issue-progress-counts">
          <span data-tone="pending">待复核 {{ summary.pending }}</span>
          <span data-tone="confirmed">不通过 {{ summary.confirmed }}</span>
          <span data-tone="dismissed">通过 {{ summary.dismissed }}</span>
        </span>
      </div>
      <div class="issue-progress-track" aria-hidden="true">
        <span class="issue-progress-fill" :style="{ width: (summary.reviewed / summary.total * 100) + '%' }"></span>
      </div>
    </div>
    <div v-if="run" class="issue-filters">
      <label class="issue-search">
        <Search :size="14" aria-hidden="true" />
        <input v-model="keyword" type="search" maxlength="120" placeholder="搜索问题、原因、原文摘录或建议" aria-label="搜索审核发现" />
      </label>
      <div class="issue-selects">
        <label>级别
          <select v-model="priority" aria-label="级别"><option value="">全部</option><option value="P0">P0 · {{ counts.p0 }}</option>
            <option value="P1">P1 · {{ counts.p1 }}</option><option value="P2">P2 · {{ counts.p2 }}</option></select>
        </label>
        <label>复核状态
          <select v-model="verdictFilter" aria-label="复核状态">
            <option value="">全部</option>
            <option value="PENDING">待复核 · {{ summary.pending }}</option>
            <option value="CONFIRMED">不通过 · {{ summary.confirmed }}</option>
            <option value="DISMISSED">通过 · {{ summary.dismissed }}</option>
          </select>
        </label>
        <label>物理页
          <select v-model="location" aria-label="物理页"><option value="">全部</option><option value="page" :disabled="!linked">仅当前第 {{ page }} 页</option>
            <option value="document">整报级 / 未定位（{{ counts.unlocated }}）</option></select>
        </label>
      </div>
    </div>

    <div class="issue-content">
      <p v-if="!run" class="issue-empty">审核完成后在这里查看问题、原文摘录并进行人工复核。</p>
      <p v-else-if="!visible.length" class="issue-empty">没有符合当前筛选条件的条目。</p>
      <ol v-else class="issue-list">
        <li v-for="item in visible.slice(0, limit)" :key="item.item_id" class="issue-card"
          :class="{ selected: active === item.item_id }" :data-verdict="reviewVerdict(item)">
          <div class="issue-meta">
            <span v-if="item.priority" class="issue-priority" :data-priority="item.priority">{{ item.priority }}</span>
            <span class="issue-page-tag">{{ pageSummary(item) }}</span>
            <span class="issue-verdict-tag" :data-verdict="reviewVerdict(item)">{{ verdictLabels[reviewVerdict(item)] }}</span>
          </div>
          <button class="issue-title" type="button" :aria-pressed="active === item.item_id" @click="emit('select', item)">{{ item.title }}</button>
          <p class="issue-reason"><strong>原因</strong> {{ item.reason || '审核结果未提供原因。' }}</p>
          <ul v-if="item.page_quotes.length" class="issue-quotes" aria-label="原文摘录">
            <li v-for="(quote, index) in visibleQuotes(item)" :key="`${quote.page_no}-${index}`">
              <button type="button" class="quote-page-btn" :disabled="!linked"
                @click="emit('select', item, quote.page_no)">
                <Quote :size="12" aria-hidden="true" />第 {{ quote.page_no }} 页
              </button>
              <span class="quote-text">{{ quote.quote }}</span>
            </li>
          </ul>
          <p v-if="item.suggested_action" class="issue-suggestion"><strong>建议</strong> {{ item.suggested_action }}</p>
          <div class="issue-decisions" role="group" :aria-label="'复核结果 · ' + item.title" :aria-busy="busy === item.item_id">
            <button v-for="value in verdicts" :key="value" type="button" :data-verdict="value"
              :aria-pressed="reviewVerdict(item) === value" :disabled="!writable || Boolean(busy)"
              @click="emit('decide', item, value, currentNote(item))">
              {{ decisionLabels[value] }}
            </button>
            <span v-if="item.human_decision?.comment && active !== item.item_id" class="issue-note-hint" :title="item.human_decision.comment">
              已写备注
            </span>
          </div>
          <div v-if="writable && active === item.item_id" class="issue-inline-review">
            <label class="issue-comment">复核备注
              <textarea :value="currentNote(item)" :disabled="!linked || Boolean(busy)"
                rows="2" maxlength="1000" placeholder="填写复核说明或补正要求（最多 1000 字）"
                @input="notes[item.item_id] = ($event.target as HTMLTextAreaElement).value" />
            </label>
            <div class="issue-inline-footer">
              <label v-if="reviewVerdict(item) === 'CONFIRMED'" class="issue-draft-option">
                <input type="checkbox" :disabled="!linked" :checked="selected.has(item.item_id)"
                  @change="toggleDraft(item.item_id, ($event.target as HTMLInputElement).checked)" />纳入退回补正草稿
              </label>
              <span v-else class="issue-inline-tip">判为「不通过」后可纳入退回补正草稿</span>
              <button type="button" class="inline-save-btn"
                :disabled="!linked || Boolean(busy) || !hasUnsavedNote(item)"
                @click="saveNote(item)">保存备注</button>
            </div>
          </div>
        </li>
      </ol>
      <button v-if="visible.length > limit" type="button" class="button neutral more-issues" @click="limit += 40">查看更多问题</button>
      <div v-if="summary.confirmed > 0 && linked" class="issue-draft">
        <div class="issue-draft-bar">
          <span class="issue-draft-count">退回补正草稿：已选 {{ selectedConfirmedCount }} / {{ summary.confirmed }} 条确认问题</span>
          <div class="issue-draft-actions">
            <button type="button" class="inline-save-btn" @click="toggleAllConfirmed">
              {{ selectedConfirmedCount === summary.confirmed ? '清空已选' : '全选已确认问题' }}
            </button>
            <button v-if="draft" type="button" class="inline-save-btn primary" @click="copyDraft">复制补正草稿</button>
          </div>
        </div>
        <p v-if="copyStatus" class="issue-copy-status" role="status">{{ copyStatus }}</p>
        <textarea v-if="draft" readonly rows="5" :value="draft" aria-label="退回补正草稿" />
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
.issue-panel-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: var(--review-heading-height); padding: 0 14px; border-bottom: 1px solid #e9eef4; }
.issue-panel-head h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 15px; line-height: 1.25; }
.issue-panel-head svg { color: var(--review-accent); flex: none; }
.issue-total { color: var(--review-muted); font-size: 13px; font-variant-numeric: tabular-nums; }
.issue-progress { padding: 8px 14px; border-bottom: 1px solid #e9eef4; background: #f8fafd; }
.issue-progress-text { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px 10px; font-size: 12px; font-variant-numeric: tabular-nums; }
.issue-progress-counts { display: flex; flex-wrap: wrap; gap: 8px; color: var(--review-muted); }
.issue-progress-counts [data-tone="confirmed"] { color: #9a2825; }
.issue-progress-counts [data-tone="dismissed"] { color: #1b623b; }
.issue-progress-track { height: 4px; margin-top: 6px; overflow: hidden; border-radius: 999px; background: #dde6f0; }
.issue-progress-fill { display: block; height: 100%; background: var(--review-accent); transition: width .2s ease; }
.issue-filters { display: grid; gap: 8px; padding: 10px 14px; border-bottom: 1px solid #e9eef4; }
.issue-search { display: flex; align-items: center; gap: 7px; padding: 0 9px; border: 1px solid #cdd9e6; border-radius: 7px; background: #fff; color: var(--review-muted); }
.issue-search input { width: 100%; min-height: 32px; border: 0; background: transparent; color: var(--review-text); font: inherit; font-size: 13px; }
.issue-search input:focus { outline: none; }
.issue-search:focus-within { border-color: var(--review-accent); box-shadow: 0 0 0 2px #185fa520; }
.issue-selects, .issue-decisions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.issue-selects label, .issue-comment { display: grid; min-width: 0; gap: 4px; color: var(--review-muted); font-size: 12px; }
.issue-selects label { flex: 1 1 95px; }
.issue-selects select { width: 100%; min-width: 0; min-height: 32px; padding: 4px 8px; border: 1px solid #cdd9e6; border-radius: 7px; background: #fff; color: var(--review-text); font: inherit; font-size: 13px; }
.review-issues :is(button, select, textarea):focus-visible { outline: 2px solid var(--review-accent); outline-offset: 2px; }
.issue-content { flex: 1; min-height: 0; overflow: auto; padding: 10px 12px; background: #f8fafd; }
.issue-empty { margin: 0; padding: 24px 8px; color: var(--review-muted); font-size: 13px; text-align: center; }
.issue-list { display: grid; gap: 10px; padding: 0; margin: 0; list-style: none; }
.issue-card { --verdict-border: #c5963e; border: 1px solid var(--review-border); border-inline-start: 3px solid var(--verdict-border); border-radius: 9px; background: white; overflow-wrap: anywhere; }
.issue-card[data-verdict="CONFIRMED"] { --verdict-border: #cb625d; }
.issue-card[data-verdict="DISMISSED"] { --verdict-border: #409765; }
.issue-card:hover { border-color: #a3bcd4; }
.issue-card.selected { border-color: #729dc9; box-shadow: 0 0 0 1px #729dc94d; }
.issue-card:is(:hover, .selected) { border-inline-start-color: var(--verdict-border); }
.issue-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; padding: 10px 12px 2px; font-size: 11px; }
.issue-priority { padding: 1px 6px; border-radius: 4px; font-weight: 700; font-variant-numeric: tabular-nums; }
.issue-priority[data-priority="P0"] { background: #fbe9e8; color: #9a2825; }
.issue-priority[data-priority="P1"] { background: #fff3dd; color: #8c520e; }
.issue-priority[data-priority="P2"] { background: #edf2f7; color: #465b73; }
.issue-page-tag { padding: 1px 6px; border-radius: 4px; background: #eef4fa; color: #2b547e; font-variant-numeric: tabular-nums; }
.issue-verdict-tag { margin-left: auto; padding: 1px 7px; border-radius: 999px; font-weight: 600; }
.issue-verdict-tag[data-verdict="PENDING"] { background: #fff4df; color: #875511; }
.issue-verdict-tag[data-verdict="CONFIRMED"] { background: #fbe9e8; color: #9a2825; }
.issue-verdict-tag[data-verdict="DISMISSED"] { background: #e6f6eb; color: #1b623b; }
.issue-title { width: 100%; padding: 6px 12px 4px; border: 0; background: transparent; color: #143f6a; font: inherit; font-size: 14px; font-weight: 650; text-align: left; cursor: pointer; overflow-wrap: anywhere; }
.issue-title:hover { color: var(--review-accent); }
.issue-reason, .issue-suggestion { margin: 0; padding: 4px 12px 8px; color: var(--review-muted); font-size: 13px; line-height: 1.55; white-space: pre-line; }
.issue-reason strong, .issue-suggestion strong { margin-right: 5px; color: var(--review-text); font-size: 12px; }
.issue-suggestion { padding-top: 0; color: #2d5575; }
.issue-quotes { display: grid; gap: 5px; margin: 0 12px 8px; padding: 7px 9px; list-style: none; border-radius: 7px; background: #f4f8fc; border: 1px solid #e3ecf5; }
.issue-quotes li { display: flex; align-items: baseline; gap: 7px; font-size: 12px; line-height: 1.5; }
.quote-page-btn { display: inline-flex; align-items: center; gap: 3px; flex: none; padding: 1px 6px; border: 1px solid #c6d8ea; border-radius: 4px; background: #fff; color: #1a548a; font: inherit; font-size: 11px; font-variant-numeric: tabular-nums; cursor: pointer; }
.quote-page-btn:enabled:hover { background: #e6f1fb; }
.quote-page-btn:disabled { opacity: .6; cursor: default; }
.quote-text { color: #364b63; }
.issue-decisions { padding: 0 12px 10px; }
.issue-decisions button {
  min-height: 32px;
  padding: 4px 11px;
  border: 1px solid var(--review-border);
  border-radius: 6px;
  background: #fff;
  color: var(--review-muted);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.issue-decisions button[aria-pressed="true"] { font-weight: 700; }
.issue-decisions button[aria-pressed="true"][data-verdict="CONFIRMED"] { border-color: #e6aaaa; background: #fbe9e8; color: #9a2825; }
.issue-decisions button[aria-pressed="true"][data-verdict="DISMISSED"] { border-color: #95cfac; background: #e6f6eb; color: #1b623b; }
.issue-decisions button:disabled { cursor: default; }
.issue-decisions button[aria-pressed="false"]:disabled { opacity: .65; }
.issue-note-hint { margin-left: auto; color: var(--review-muted); font-size: 11px; }
.issue-inline-review { padding: 10px 12px; border-top: 1px solid #e9eef4; background: #fafcff; border-radius: 0 0 8px 8px; }
.issue-comment textarea, .issue-draft textarea { width: 100%; box-sizing: border-box; padding: 7px 9px; border: 1px solid #cdd9e6; border-radius: 6px; font: inherit; font-size: 13px; resize: vertical; }
.issue-inline-footer { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; margin-top: 8px; }
.issue-draft-option { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--review-text); white-space: nowrap; cursor: pointer; }
.issue-draft-option input { width: 15px; height: 15px; min-height: 0; margin: 0; flex: none; accent-color: var(--review-accent); }
.issue-inline-tip { font-size: 12px; color: var(--review-muted); }
.inline-save-btn { min-height: 30px; padding: 3px 10px; border: 1px solid #c6d6e6; border-radius: 6px; background: #fff; color: var(--review-text); font: inherit; font-size: 12px; cursor: pointer; }
.inline-save-btn:enabled:hover { background: #eff5fb; border-color: #9eb6cd; }
.inline-save-btn.primary { border-color: transparent; background: var(--review-accent); color: #fff; }
.inline-save-btn.primary:enabled:hover { background: var(--c-primary-hover, #104c86); }
.inline-save-btn:disabled { opacity: .5; cursor: default; }
.issue-draft { margin-top: 12px; padding: 10px 12px; border: 1px solid var(--review-border); border-radius: 9px; background: #fff; }
.issue-draft-bar { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; margin-bottom: 8px; }
.issue-draft-count { font-size: 12px; font-weight: 600; color: var(--review-text); font-variant-numeric: tabular-nums; }
.issue-draft-actions { display: flex; flex-wrap: wrap; gap: 6px; }
.issue-copy-status { margin: 0 0 8px; font-size: 12px; color: #1b623b; }
.more-issues { margin-top: 12px; width: 100%; }
@container review (max-width: 810px) {
  .issue-content { min-height: 100px; overflow: visible; }
}
</style>
