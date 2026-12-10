<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Download, ListChecks, Quote, Search } from '@lucide/vue'
import {
  correctionText, decisionLabels, formatDomain, priorityLabels, reportObservation, reviewSummary, reviewVerdict,
  sourceLabels, verdictLabels,
  type Decision, type Issue, type ReviewRun, type ReviewVerdict,
} from '../../lib/reportAiReview'

const props = defineProps<{
  run: ReviewRun | null
  page: number
  linked: boolean
  active: string
  busy: string
  writable: boolean
  markdownUrl?: string
}>()
const emit = defineEmits<{
  select: [item: Issue, targetPage?: number]
  decide: [item: Issue, decision: Decision, comment: string]
}>()

const keyword = ref('')
const category = ref('')
const priority = ref('')
const domain = ref('')
const verdictFilter = ref<'' | ReviewVerdict>('')
const location = ref('')
const limit = ref(40)
const notes = ref<Record<string, string>>(Object.create(null))
const selected = ref<Set<string>>(new Set())
const copyStatus = ref('')

const verdicts = ['CONFIRMED', 'DISMISSED'] as const
const items = computed(() => props.run?.items ?? [])
const summary = computed(() => reviewSummary(items.value))
const confirmedIds = computed(() => items.value
  .filter(item => reviewVerdict(item) === 'CONFIRMED')
  .map(item => item.item_id))
const selectedConfirmedCount = computed(() => confirmedIds.value.filter(id => selected.value.has(id)).length)
const draft = computed(() => correctionText(items.value, selected.value))

const domains = computed(() => {
  const seen = new Set<string>()
  const list: string[] = []
  for (const item of items.value) {
    if (item.domain && !seen.has(item.domain)) {
      seen.add(item.domain)
      list.push(item.domain)
    }
  }
  return list
})

const counts = computed(() => {
  let p0 = 0
  let p1 = 0
  let p2 = 0
  let queue = 0
  let issues = 0
  let unlocated = 0
  for (const item of items.value) {
    if (item.category === 'REVIEW_QUEUE') queue++
    else issues++
    if (item.priority === 'P0') p0++
    else if (item.priority === 'P1') p1++
    else if (item.priority === 'P2') p2++
    if (!item.pages.length) unlocated++
  }
  return { p0, p1, p2, queue, issues, unlocated }
})

const visible = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return items.value.filter(item => {
    if (category.value === 'REVIEW_QUEUE' && item.category !== 'REVIEW_QUEUE') return false
    if (category.value === 'ISSUE' && item.category === 'REVIEW_QUEUE') return false
    if (priority.value && item.priority !== priority.value) return false
    if (domain.value && item.domain !== domain.value) return false
    if (verdictFilter.value && reviewVerdict(item) !== verdictFilter.value) return false
    if (location.value === 'page' && !(props.linked && item.pages.includes(props.page))) return false
    if (location.value === 'document' && item.pages.length) return false
    if (q) {
      const hay = [
        item.title,
        item.reason ?? '',
        item.observed ?? '',
        item.expected ?? '',
        item.verification_note ?? '',
        item.numeric_summary?.printed_total ?? '',
        item.numeric_summary?.computed ?? '',
        item.numeric_summary?.difference ?? '',
        item.numeric_summary?.formula ?? '',
        item.suggested_action ?? '',
        item.code ?? '',
        formatDomain(item.domain),
        item.pages.map(p => `第${p}页 ${p}`).join(' '),
        item.page_quotes.map(x => x.quote).join(' '),
      ].join(' ').toLowerCase()
      if (!hay.includes(q)) return false
    }
    return true
  })
})

const visibleCards = computed(() => visible.value.slice(0, limit.value).map(item => {
  const observation = reportObservation(item)
  const quotes = props.active === item.item_id ? item.page_quotes : item.page_quotes.slice(0, 2)
  const recordQuotePages = new Set<number>()
  const otherQuotes: Issue['page_quotes'] = []
  for (const quote of quotes) {
    if (!item.numeric_summary && observation.text && quote.quote.trim() === observation.text) {
      recordQuotePages.add(quote.page_no)
    } else {
      otherQuotes.push(quote)
    }
  }
  return { item, observation, recordQuotePages, otherQuotes }
}))

const hasActiveFilter = computed(() =>
  Boolean(keyword.value.trim() || category.value || priority.value || domain.value || verdictFilter.value || location.value))

watch([keyword, category, priority, domain, verdictFilter, location], () => { limit.value = 40 })
watch(() => props.run?.run_id, () => {
  notes.value = Object.create(null)
  selected.value = new Set()
  copyStatus.value = ''
})

function currentNote(item: Issue): string {
  return notes.value[item.item_id] ?? item.human_decision?.comment ?? ''
}

function hasUnsavedNote(item: Issue): boolean {
  return currentNote(item).trim() !== (item.human_decision?.comment ?? '').trim()
}

function saveNote(item: Issue) {
  const verdict = reviewVerdict(item)
  const targetDecision: Decision = verdict === 'DISMISSED' ? 'DISMISSED' : 'CONFIRMED'
  emit('decide', item, targetDecision, currentNote(item))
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

function resetFilters() {
  keyword.value = ''
  category.value = ''
  priority.value = ''
  domain.value = ''
  verdictFilter.value = ''
  location.value = ''
}

async function copyDraft() {
  if (!draft.value) return
  try {
    await navigator.clipboard.writeText(draft.value)
    copyStatus.value = '已复制退回补正草稿。'
  } catch {
    copyStatus.value = '剪贴板不可用，可以手动复制下方草稿。'
  }
}
</script>

<template>
  <section class="review-issues" aria-labelledby="review-issues-heading">
    <header class="issue-panel-head">
      <h2 id="review-issues-heading"><ListChecks :size="17" aria-hidden="true" />审核发现</h2>
      <div class="head-right">
        <a v-if="run?.markdown_available && markdownUrl" :href="markdownUrl" class="export-md-link" download>
          <Download :size="14" aria-hidden="true" />导出审读件
        </a>
        <span v-if="run" class="issue-total">
          {{ hasActiveFilter ? `${visible.length} / ${items.length} 项` : `${items.length} 项` }}
        </span>
      </div>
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

    <div v-if="run && items.length" class="issue-overview" aria-label="审核概览">
      <button type="button" class="metric-pill p0" :aria-pressed="priority === 'P0'" @click="priority = priority === 'P0' ? '' : 'P0'">
        <span>实质性错误</span><strong>{{ counts.p0 }}</strong>
      </button>
      <button type="button" class="metric-pill p1" :aria-pressed="priority === 'P1'" @click="priority = priority === 'P1' ? '' : 'P1'">
        <span>编制缺陷</span><strong>{{ counts.p1 }}</strong>
      </button>
      <button v-if="counts.p2 > 0" type="button" class="metric-pill p2" :aria-pressed="priority === 'P2'" @click="priority = priority === 'P2' ? '' : 'P2'">
        <span>建议</span><strong>{{ counts.p2 }}</strong>
      </button>
      <button v-if="counts.queue > 0" type="button" class="metric-pill queue" :aria-pressed="category === 'REVIEW_QUEUE'"
        @click="category = category === 'REVIEW_QUEUE' ? '' : 'REVIEW_QUEUE'">
        <span>待人工核实</span><strong>{{ counts.queue }}</strong>
      </button>
    </div>

    <div v-if="run" class="issue-filters">
      <div class="issue-search">
        <Search :size="14" aria-hidden="true" />
        <input v-model="keyword" type="search" maxlength="120" placeholder="搜索问题标题、原因、页码、原文摘录或建议…" aria-label="搜索审核发现" />
        <button v-if="hasActiveFilter" type="button" class="clear-filters" @click="resetFilters">重置</button>
      </div>
      <div class="issue-selects">
        <label v-if="counts.queue > 0">分类
          <select v-model="category" aria-label="分类">
            <option value="">全部</option>
            <option value="ISSUE">正式问题 · {{ counts.issues }}</option>
            <option value="REVIEW_QUEUE">待核实 · {{ counts.queue }}</option>
          </select>
        </label>
        <label>级别
          <select v-model="priority" aria-label="级别">
            <option value="">全部</option>
            <option value="P0">P0 · {{ counts.p0 }}</option>
            <option value="P1">P1 · {{ counts.p1 }}</option>
            <option value="P2">P2 · {{ counts.p2 }}</option>
          </select>
        </label>
        <label v-if="domains.length > 1">章节
          <select v-model="domain" aria-label="章节">
            <option value="">全部章节</option>
            <option v-for="d in domains" :key="d" :value="d">{{ formatDomain(d) }}</option>
          </select>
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
          <select v-model="location" aria-label="物理页">
            <option value="">全部</option>
            <option value="page" :disabled="!linked">仅当前第 {{ page }} 页</option>
            <option value="document">整报级 / 未定位（{{ counts.unlocated }}）</option>
          </select>
        </label>
      </div>
    </div>

    <div class="issue-content">
      <p v-if="!run" class="issue-empty">审核完成后在这里查看问题、原件依据和复算对照。</p>
      <p v-else-if="!visible.length" class="issue-empty">
        {{ items.length ? '没有符合当前筛选条件的条目。' : '本次审核未发现需要处理的问题。' }}
      </p>
      <ol v-else class="issue-list">
        <li v-for="{ item, observation, recordQuotePages, otherQuotes } in visibleCards" :key="item.item_id" class="issue-card"
          :class="{ selected: active === item.item_id }"
          :data-verdict="reviewVerdict(item)"
          :data-priority="item.priority || 'P1'">

          <div class="card-header">
            <div class="card-title-row">
              <h3 class="issue-title-heading">
                <button class="issue-title" type="button" :aria-pressed="active === item.item_id" @click="emit('select', item)">
                  {{ item.title }}
                </button>
              </h3>
              <span class="issue-verdict-tag" :data-verdict="reviewVerdict(item)">
                {{ verdictLabels[reviewVerdict(item)] }}
              </span>
            </div>
            <div v-if="item.priority || item.category === 'REVIEW_QUEUE' || item.source || item.domain" class="card-meta">
              <span v-if="item.priority" class="badge" :class="'badge-' + item.priority.toLowerCase()">
                {{ priorityLabels[item.priority] }}
              </span>
              <span v-if="item.category === 'REVIEW_QUEUE'" class="badge badge-queue">待核实</span>
              <span v-if="item.source && sourceLabels[item.source]">{{ sourceLabels[item.source] }}</span>
              <span v-if="item.domain">{{ formatDomain(item.domain) }}</span>
            </div>
          </div>

          <div v-if="item.pages.length" class="card-pages" role="group" aria-label="原件页定位">
            <button v-for="p in item.pages.slice(0, 8)" :key="p" type="button" class="page-chip"
              :class="{ primary: p === item.primary_page, current: linked && p === page }"
              :disabled="!linked"
              @click="emit('select', item, p)">
              第 {{ p }} 页<template v-if="p === item.primary_page && item.pages.length > 1"> · 主</template>
            </button>
            <span v-if="item.pages.length > 8" class="page-more">+{{ item.pages.length - 8 }} 页</span>
          </div>

          <p v-if="item.reason && item.reason !== item.title" class="issue-reason">{{ item.reason }}</p>

          <div v-if="item.numeric_summary" class="numeric-compare" aria-label="数值复算对照">
            <div class="num-cell">
              <span class="num-label">原报告实印</span>
              <strong class="num-val reported">{{ item.numeric_summary.printed_total || '—' }}</strong>
            </div>
            <div class="num-cell">
              <span class="num-label">系统精确复算</span>
              <strong class="num-val computed">{{ item.numeric_summary.computed || '—' }}</strong>
            </div>
            <div v-if="item.numeric_summary.difference" class="num-cell">
              <span class="num-label">偏差</span>
              <strong class="num-val diff">{{ item.numeric_summary.difference }}</strong>
            </div>
            <p v-if="item.numeric_summary.formula" class="num-formula">核对口径：{{ item.numeric_summary.formula }}</p>
          </div>

          <dl v-else-if="observation.text || item.expected" class="issue-comparison">
            <div v-if="observation.text">
              <dt>原报告记录 <span v-if="observation.reportedStatus" class="reported-status">报载：{{ observation.reportedStatus }}</span></dt>
              <dd>
                <span class="report-record-text">{{ observation.text }}</span>
                <div v-if="recordQuotePages.size" class="record-quote-links" role="group" aria-label="原报告记录出处">
                  <button v-for="p in recordQuotePages" :key="p"
                    type="button" class="quote-page-btn" :disabled="!linked" @click="emit('select', item, p)">
                    <Quote :size="12" aria-hidden="true" />第 {{ p }} 页
                  </button>
                </div>
              </dd>
            </div>
            <div v-if="item.expected">
              <dt>核对预期</dt>
              <dd>{{ item.expected }}</dd>
            </div>
          </dl>

          <ul v-if="otherQuotes.length" class="issue-quotes" aria-label="原文摘录">
            <li v-for="(quote, index) in otherQuotes" :key="`${quote.page_no}-${index}`">
              <button type="button" class="quote-page-btn" :disabled="!linked"
                @click="emit('select', item, quote.page_no)">
                <Quote :size="12" aria-hidden="true" />第 {{ quote.page_no }} 页
              </button>
              <span class="quote-text">{{ quote.quote }}</span>
            </li>
          </ul>

          <details v-if="item.verification_note || (item.numeric_summary && (item.observed || item.expected))"
            class="issue-check-details">
            <summary>核对细节</summary>
            <dl>
              <div v-if="item.numeric_summary && item.observed">
                <dt>原报告记录</dt>
                <dd>{{ item.observed }}</dd>
              </div>
              <div v-if="item.numeric_summary && item.expected">
                <dt>核对预期</dt>
                <dd>{{ item.expected }}</dd>
              </div>
              <div v-if="item.verification_note">
                <dt>核证说明</dt>
                <dd>{{ item.verification_note }}</dd>
              </div>
            </dl>
          </details>

          <p v-if="item.suggested_action" class="issue-suggestion"><strong>整改建议</strong> {{ item.suggested_action }}</p>

          <div class="issue-decisions" role="group" :aria-label="'复核结果 · ' + item.title" :aria-busy="busy === item.item_id">
            <button v-for="value in verdicts" :key="value" type="button" :data-verdict="value"
              :aria-pressed="reviewVerdict(item) === value" :disabled="!writable || Boolean(busy)"
              @click="emit('decide', item, value, currentNote(item))">
              {{ decisionLabels[value] }}
            </button>
            <span v-if="item.human_decision?.comment && active !== item.item_id" class="issue-note-hint" :title="item.human_decision.comment">
              已写备注
            </span>
            <button v-if="active !== item.item_id && (writable || item.page_quotes.length > 2)"
              type="button" class="detail-toggle" @click="emit('select', item)">
              {{ writable ? '填写备注' : '全部摘录' }}
            </button>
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

      <button v-if="visible.length > limit" type="button" class="button neutral more-issues" @click="limit += 40">
        查看更多问题（剩余 {{ visible.length - limit }} 项）
      </button>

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
.issue-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: var(--review-heading-height);
  padding: 0 14px;
  border-bottom: 1px solid #e9eef4;
}
.issue-panel-head h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 15px; line-height: 1.25; }
.issue-panel-head svg { color: var(--review-accent); flex: none; }
.head-right { display: flex; align-items: center; gap: 10px; }
.export-md-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border: 1px solid #c7d7ea;
  border-radius: 6px;
  background: #f4f8fd;
  color: #154e88;
  font-size: 12px;
  font-weight: 600;
  text-decoration: none;
}
.export-md-link:hover { background: #e6f0fb; border-color: #93b8de; }
.issue-total { color: var(--review-muted); font-size: 13px; font-variant-numeric: tabular-nums; }

.issue-progress { padding: 8px 14px; border-bottom: 1px solid #e9eef4; background: #f8fafd; }
.issue-progress-text { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px 10px; font-size: 12px; font-variant-numeric: tabular-nums; }
.issue-progress-counts { display: flex; flex-wrap: wrap; gap: 8px; color: var(--review-muted); }
.issue-progress-counts [data-tone="confirmed"] { color: #9a2825; }
.issue-progress-counts [data-tone="dismissed"] { color: #1b623b; }
.issue-progress-track { height: 4px; margin-top: 6px; overflow: hidden; border-radius: 999px; background: #dde6f0; }
.issue-progress-fill { display: block; height: 100%; background: var(--review-accent); transition: width .2s ease; }

.issue-overview {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  padding: 8px 14px;
  border-bottom: 1px solid #e9eef4;
  background: #fafcff;
}
.metric-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 9px;
  border: 1px solid #dce4ee;
  border-radius: 999px;
  background: #fff;
  color: var(--review-text);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.metric-pill strong { font-variant-numeric: tabular-nums; }
.metric-pill.p0 { border-color: #f0b8b5; background: #fff5f5; color: #9a2825; }
.metric-pill.p1 { border-color: #f2cf9e; background: #fff9f0; color: #9a5410; }
.metric-pill.p2 { border-color: #bfd7f2; background: #f2f8ff; color: #19548f; }
.metric-pill.queue { border-color: #e6d59c; background: #fffdf0; color: #7a5d07; }
.metric-pill[aria-pressed="true"] { box-shadow: 0 0 0 2px currentColor; font-weight: 700; }

.issue-filters { display: grid; gap: 8px; padding: 10px 14px; border-bottom: 1px solid #e9eef4; }
.issue-search {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 9px;
  border: 1px solid #cdd9e6;
  border-radius: 7px;
  background: #fff;
  color: var(--review-muted);
}
.issue-search input {
  flex: 1;
  min-width: 0;
  min-height: 32px;
  border: 0;
  background: transparent;
  color: var(--review-text);
  font: inherit;
  font-size: 13px;
  outline: none;
}
.issue-search:focus-within { border-color: var(--review-accent); box-shadow: 0 0 0 2px #185fa520; }
.clear-filters {
  border: 0;
  background: transparent;
  color: var(--review-accent);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.issue-selects { display: flex; flex-wrap: wrap; gap: 8px; }
.issue-selects label, .issue-comment { display: grid; min-width: 0; gap: 3px; color: var(--review-muted); font-size: 12px; }
.issue-selects label { flex: 1 1 92px; }
.issue-selects select {
  width: 100%;
  min-width: 0;
  min-height: 32px;
  padding: 3px 7px;
  border: 1px solid #cdd9e6;
  border-radius: 7px;
  background: #fff;
  color: var(--review-text);
  font: inherit;
  font-size: 13px;
}

.issue-content { flex: 1; min-height: 0; overflow: auto; padding: 10px 12px; background: #f6f9fc; }
.issue-empty { margin: 0; padding: 26px 8px; color: var(--review-muted); font-size: 13px; text-align: center; }
.issue-list { display: grid; gap: 10px; padding: 0; margin: 0; list-style: none; }

.issue-card {
  --card-accent: #d9822b;
  border: 1px solid var(--review-border);
  border-inline-start: 3.5px solid var(--card-accent);
  border-radius: 10px;
  background: #fff;
  overflow-wrap: anywhere;
  transition: border-color .15s, box-shadow .15s;
}
.issue-card[data-priority="P0"] { --card-accent: #cb4b46; }
.issue-card[data-priority="P1"] { --card-accent: #d9822b; }
.issue-card[data-priority="P2"] { --card-accent: #2b74c2; }
.issue-card[data-verdict="DISMISSED"] { --card-accent: #3d9964; opacity: .88; }
.issue-card:hover { border-color: #a3bcd4; }
.issue-card.selected { border-color: #5b91c9; box-shadow: 0 2px 10px #185fa51f; }
.issue-card:is(:hover, .selected) { border-inline-start-color: var(--card-accent); }

.card-header { display: grid; gap: 6px; padding: 11px 12px 5px; }
.card-title-row { display: flex; align-items: flex-start; justify-content: space-between; gap: 8px; }
.card-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; color: var(--review-muted); font-size: 11px; }
.badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 5px;
  font-size: 11px;
  font-weight: 650;
  line-height: 1.4;
}
.badge-p0 { background: #fdecec; color: #a12622; }
.badge-p1 { background: #fff4e5; color: #9c520d; }
.badge-p2 { background: #eaf3fd; color: #19548f; }
.badge-queue { background: #fff9db; color: #7c5c00; border: 1px solid #edd98a; }
.issue-verdict-tag { flex: none; padding: 2px 7px; border-radius: 999px; font-size: 11px; font-weight: 600; }
.issue-verdict-tag[data-verdict="PENDING"] { background: #fff4df; color: #875511; }
.issue-verdict-tag[data-verdict="CONFIRMED"] { background: #fbe9e8; color: #9a2825; }
.issue-verdict-tag[data-verdict="DISMISSED"] { background: #e6f6eb; color: #1b623b; }

.issue-title-heading { min-width: 0; margin: 0; font-size: inherit; }
.issue-title {
  display: block;
  padding: 0;
  border: 0;
  background: transparent;
  color: #133c66;
  font: inherit;
  font-size: 14px;
  font-weight: 650;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.issue-title:hover { color: var(--review-accent); }

.card-pages { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; padding: 2px 12px 6px; }
.page-chip {
  padding: 2px 8px;
  border: 1px solid #d0deec;
  border-radius: 999px;
  background: #f5f9fe;
  color: #18568f;
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}
.page-chip.primary { border-color: #93bce3; background: #e8f2fc; font-weight: 650; }
.page-chip.current { border-color: #185fa5; background: #185fa5; color: #fff; }
.page-chip:disabled { opacity: .6; cursor: default; }
.page-more { color: var(--review-muted); font-size: 11.5px; }

.numeric-compare {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
  gap: 6px 10px;
  margin: 4px 12px 8px;
  padding: 8px 10px;
  border: 1px solid #e5ecf4;
  border-radius: 8px;
  background: #f8fbff;
}
.num-cell { display: grid; gap: 2px; min-width: 0; }
.num-label { color: var(--review-muted); font-size: 11px; }
.num-val { font-size: 13px; font-variant-numeric: tabular-nums; }
.num-val.reported { color: #9a2825; }
.num-val.computed { color: #16568e; }
.num-val.diff { color: #9c520d; }
.num-formula { grid-column: 1 / -1; margin: 2px 0 0; color: var(--review-muted); font-size: 11.5px; }

.issue-reason, .issue-suggestion {
  margin: 0;
  padding: 4px 12px 9px;
  color: var(--review-text);
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-line;
}
.issue-suggestion { color: #2d5575; }
.issue-suggestion strong { margin-right: 5px; font-size: 12px; }

.issue-comparison {
  margin: 4px 12px 8px;
  padding: 8px 10px;
  border: 1px solid #e5ecf4;
  border-radius: 8px;
  background: #f8fbff;
}
.issue-comparison > div + div { margin-top: 7px; padding-top: 7px; border-top: 1px solid #e5ecf4; }
.issue-comparison dt, .issue-check-details dt { color: #364b63; font-size: 12px; font-weight: 650; }
.issue-comparison dd, .issue-check-details dd {
  margin: 3px 0 0;
  color: var(--review-text);
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-line;
}
.reported-status {
  display: inline-block;
  margin-left: 4px;
  padding: 1px 6px;
  border-radius: 4px;
  background: #eaf2fb;
  color: #19548f;
  font-size: 11px;
}
.issue-check-details { margin: 0 12px 8px; }
.issue-check-details summary { width: fit-content; color: var(--review-accent); font-size: 12px; cursor: pointer; }
.issue-check-details dl { display: grid; gap: 8px; margin: 6px 0 0; padding: 0 0 0 10px; border-left: 2px solid #dce8f4; }

.record-quote-links { display: flex; flex-wrap: wrap; gap: 5px; margin-top: 4px; }
.issue-quotes { display: grid; gap: 5px; margin: 0 12px 8px; padding: 7px 9px; list-style: none; border-radius: 7px; background: #f4f8fc; border: 1px solid #e3ecf5; }
.issue-quotes li { display: flex; align-items: baseline; gap: 7px; font-size: 12px; line-height: 1.5; }
.quote-page-btn { display: inline-flex; align-items: center; gap: 3px; flex: none; padding: 1px 6px; border: 1px solid #c6d8ea; border-radius: 4px; background: #fff; color: #1a548a; font: inherit; font-size: 11px; font-variant-numeric: tabular-nums; cursor: pointer; }
.quote-page-btn:enabled:hover { background: #e6f1fb; }
.quote-page-btn:disabled { opacity: .6; cursor: default; }
.quote-text { color: #364b63; }

.issue-decisions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 0 12px 10px; }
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
.detail-toggle { margin-left: auto; border-color: transparent !important; background: transparent !important; color: var(--review-accent) !important; font-size: 12px !important; }
.issue-note-hint + .detail-toggle { margin-left: 0; }

.issue-inline-review { padding: 10px 12px; border-top: 1px solid #e9eef4; background: #fafcff; border-radius: 0 0 9px 9px; }
.issue-comment textarea, .issue-draft textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 7px 9px;
  border: 1px solid #cdd9e6;
  border-radius: 6px;
  font: inherit;
  font-size: 13px;
  resize: vertical;
}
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

.review-issues :is(button, select, textarea, a, summary):focus-visible { outline: 2px solid var(--review-accent); outline-offset: 2px; }
@container review (max-width: 810px) {
  .issue-content { min-height: 100px; overflow: visible; }
}
</style>
