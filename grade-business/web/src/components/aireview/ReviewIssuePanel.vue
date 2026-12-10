<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CheckCircle2, Download, FileSearch, ListChecks, Search } from '@lucide/vue'
import {
  correctionText, displayedDecision, formatDomain, priorityLabels, reviewState, reviewStateLabels, sourceLabels,
  type Decision, type Issue, type ReviewRun,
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
const stateFilter = ref('')
const location = ref('')
const limit = ref(40)
const notes = ref<Record<string, string>>(Object.create(null))
const selected = ref<Set<string>>(new Set())
const copyStatus = ref('')

const verdicts = ['CONFIRMED', 'DISMISSED'] as const
const items = computed(() => props.run?.items ?? [])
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
  let reviewed = 0
  let confirmed = 0
  for (const item of items.value) {
    if (item.category === 'REVIEW_QUEUE') queue++
    else issues++
    if (item.priority === 'P0') p0++
    else if (item.priority === 'P1') p1++
    else if (item.priority === 'P2') p2++
    if (!item.pages.length) unlocated++
    const st = reviewState(item)
    if (st !== 'UNREVIEWED') reviewed++
    if (st === 'CONFIRMED') confirmed++
  }
  return { p0, p1, p2, queue, issues, unlocated, reviewed, confirmed }
})

const visible = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return items.value.filter(item => {
    if (category.value === 'REVIEW_QUEUE' && item.category !== 'REVIEW_QUEUE') return false
    if (category.value === 'ISSUE' && item.category === 'REVIEW_QUEUE') return false
    if (priority.value && item.priority !== priority.value) return false
    if (domain.value && item.domain !== domain.value) return false
    if (stateFilter.value && reviewState(item) !== stateFilter.value) return false
    if (location.value === 'page' && !(props.linked && item.pages.includes(props.page))) return false
    if (location.value === 'document' && item.pages.length) return false
    if (q) {
      const hay = [
        item.title,
        item.reason ?? '',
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

watch([keyword, category, priority, domain, stateFilter, location], () => { limit.value = 40 })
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

function selectAllConfirmed() {
  const next = new Set<string>()
  for (const item of items.value) {
    if (item.human_decision?.decision === 'CONFIRMED') next.add(item.item_id)
  }
  selected.value = next
  copyStatus.value = ''
}

function resetFilters() {
  keyword.value = ''
  category.value = ''
  priority.value = ''
  domain.value = ''
  stateFilter.value = ''
  location.value = ''
}

const hasActiveFilters = computed(() =>
  Boolean(keyword.value.trim() || category.value || priority.value || domain.value || stateFilter.value || location.value))

async function copyDraft() {
  if (!draft.value) return
  try {
    await navigator.clipboard.writeText(draft.value)
    copyStatus.value = '已复制退回补正草稿。'
  } catch {
    copyStatus.value = '剪贴板不可用，可以手动复制下方草稿。'
  }
}

function itemNote(item: Issue): string {
  return notes.value[item.item_id] ?? item.human_decision?.comment ?? ''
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
        <span v-if="run" class="issue-total">{{ visible.length }} / {{ items.length }} 项</span>
      </div>
    </header>

    <div v-if="run" class="issue-overview" aria-label="审核概览">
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
        <span>待复核</span><strong>{{ counts.queue }}</strong>
      </button>
      <span class="review-progress-pill" title="已人工确认或通过的条目数">
        <CheckCircle2 :size="13" aria-hidden="true" />已复核 {{ counts.reviewed }} / {{ items.length }}
      </span>
    </div>

    <div v-if="run" class="issue-filters">
      <div class="issue-search">
        <Search :size="15" aria-hidden="true" />
        <input v-model="keyword" type="search" placeholder="搜索问题标题、原因、页码或原文摘录…" aria-label="搜索审核发现" />
        <button v-if="hasActiveFilters" type="button" class="clear-filters" @click="resetFilters">重置</button>
      </div>
      <div class="issue-selects">
        <label v-if="counts.queue > 0">分类
          <select v-model="category" aria-label="分类">
            <option value="">全部</option>
            <option value="ISSUE">正式问题 · {{ counts.issues }}</option>
            <option value="REVIEW_QUEUE">待复核 · {{ counts.queue }}</option>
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
          <select v-model="stateFilter" aria-label="复核状态">
            <option value="">全部</option>
            <option value="UNREVIEWED">待确认</option>
            <option value="CONFIRMED">已确认不通过</option>
            <option value="DISMISSED">已核实通过</option>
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
        <li v-for="item in visible.slice(0, limit)" :key="item.item_id" class="issue-card"
          :class="{ selected: active === item.item_id }"
          :data-verdict="displayedDecision(item)"
          :data-review-state="reviewState(item)"
          :data-priority="item.priority || 'P1'">

          <div class="card-badges">
            <span v-if="item.priority" class="badge" :class="'badge-' + item.priority.toLowerCase()">
              {{ priorityLabels[item.priority] }}
            </span>
            <span v-if="item.category === 'REVIEW_QUEUE'" class="badge badge-queue">待复核</span>
            <span v-if="item.source && sourceLabels[item.source]" class="badge badge-source">
              {{ sourceLabels[item.source] }}
            </span>
            <span v-if="item.domain" class="badge badge-domain">{{ formatDomain(item.domain) }}</span>
            <span class="badge badge-state" :data-state="reviewState(item)">
              {{ reviewStateLabels[reviewState(item)] }}
            </span>
          </div>

          <button class="issue-title" type="button" :aria-pressed="active === item.item_id" @click="emit('select', item)">
            {{ item.title }}
          </button>

          <div v-if="item.pages.length" class="card-pages" role="group" aria-label="原件页定位">
            <button v-for="p in item.pages.slice(0, 8)" :key="p" type="button" class="page-chip"
              :class="{ primary: p === item.primary_page, current: linked && p === page }"
              :disabled="!linked"
              @click="emit('select', item, p)">
              第 {{ p }} 页<template v-if="p === item.primary_page && item.pages.length > 1"> · 主</template>
            </button>
            <span v-if="item.pages.length > 8" class="page-more">+{{ item.pages.length - 8 }} 页</span>
          </div>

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

          <p class="issue-reason"><strong>原因</strong> {{ item.reason || '审核结果未提供原因。' }}</p>

          <div v-if="active === item.item_id" class="card-detail">
            <div v-if="item.page_quotes.length" class="detail-block">
              <div class="detail-label"><FileSearch :size="13" aria-hidden="true" />原件证据摘录</div>
              <ul class="quote-list">
                <li v-for="(q, idx) in item.page_quotes" :key="idx">
                  <button type="button" class="quote-page" :disabled="!linked" @click="emit('select', item, q.page_no)">
                    第 {{ q.page_no }} 页
                  </button>
                  <span class="quote-text">{{ q.quote }}</span>
                </li>
              </ul>
            </div>

            <div v-if="item.suggested_action" class="detail-block action-block">
              <div class="detail-label">整改建议</div>
              <p class="detail-text">{{ item.suggested_action }}</p>
            </div>

            <div v-if="writable" class="detail-block review-note-block">
              <label class="issue-comment">复核备注
                <textarea :value="itemNote(item)" :disabled="!linked" rows="2" maxlength="1000"
                  placeholder="可选填写核实意见，点击下方不通过/通过一并保存"
                  @input="notes[item.item_id] = ($event.target as HTMLTextAreaElement).value" />
              </label>
              <label v-if="item.human_decision?.decision === 'CONFIRMED'" class="issue-draft-option">
                <input type="checkbox" :disabled="!linked" :checked="selected.has(item.item_id)"
                  @change="toggleDraft(item.item_id, ($event.target as HTMLInputElement).checked)" />
                纳入退回补正草稿
              </label>
            </div>
          </div>

          <div class="issue-decisions" role="group" :aria-label="'复核结果 · ' + item.title" :aria-busy="busy === item.item_id">
            <button v-for="value in verdicts" :key="value" type="button" :data-verdict="value"
              :aria-pressed="item.human_decision ? item.human_decision.decision === value : false"
              :disabled="!writable || Boolean(busy)"
              @click="emit('decide', item, value, itemNote(item))">
              {{ value === 'CONFIRMED' ? '确认不通过' : '核实通过' }}
            </button>
            <button v-if="active !== item.item_id && (item.page_quotes.length || item.suggested_action || writable)"
              type="button" class="detail-toggle" @click="emit('select', item)">
              展开详情
            </button>
          </div>
        </li>
      </ol>

      <button v-if="visible.length > limit" type="button" class="button neutral more-issues" @click="limit += 40">
        查看更多问题（剩余 {{ visible.length - limit }} 项）
      </button>

      <div v-if="writable && linked && counts.confirmed > 0" class="draft-toolbar">
        <button type="button" class="button neutral" @click="selectAllConfirmed">
          勾选全部已确认不通过（{{ counts.confirmed }}）生成补正草稿
        </button>
      </div>
      <div v-if="draft && linked" class="issue-draft">
        <div class="draft-head">
          <strong>退回补正意见草稿</strong>
          <button type="button" class="button neutral" @click="copyDraft">复制草稿</button>
        </div>
        <p v-if="copyStatus" class="copy-status" role="status">{{ copyStatus }}</p>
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
.issue-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: var(--review-heading-height);
  padding: 0 16px;
  border-bottom: 1px solid #e9eef4;
}
.issue-panel-head h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 16px; line-height: 1.25; }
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

.issue-overview {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  padding: 10px 14px;
  border-bottom: 1px solid #e9eef4;
  background: #fafcff;
}
.metric-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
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
.review-progress-pill {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--review-muted);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.issue-filters { display: grid; gap: 8px; padding: 10px 14px; border-bottom: 1px solid #e9eef4; }
.issue-search {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 10px;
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
.clear-filters {
  border: 0;
  background: transparent;
  color: var(--review-accent);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.issue-selects { display: flex; flex-wrap: wrap; gap: 8px; }
.issue-selects label { display: grid; flex: 1 1 92px; min-width: 0; gap: 3px; color: var(--review-muted); font-size: 12px; }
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

.issue-content { flex: 1; min-height: 0; overflow: auto; padding: 12px 14px; background: #f6f9fc; }
.issue-empty { margin: 0; padding: 28px 8px; color: var(--review-muted); font-size: 13px; text-align: center; }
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
.issue-card[data-review-state="DISMISSED"] { --card-accent: #3d9964; opacity: .88; }
.issue-card:hover { border-color: #a3bcd4; }
.issue-card.selected { border-color: #5b91c9; box-shadow: 0 2px 10px #185fa51f; }
.issue-card:is(:hover, .selected) { border-inline-start-color: var(--card-accent); }

.card-badges { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; padding: 10px 13px 0; }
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
.badge-source { background: #eef3f8; color: #445a74; font-weight: 550; }
.badge-domain { background: #eef6f6; color: #1d5d63; font-weight: 550; }
.badge-state { margin-left: auto; font-weight: 600; }
.badge-state[data-state="UNREVIEWED"] { background: #f1f4f8; color: #5c6e84; }
.badge-state[data-state="CONFIRMED"] { background: #fbe9e8; color: #9a2825; }
.badge-state[data-state="DISMISSED"] { background: #e6f6eb; color: #1b623b; }

.issue-title {
  width: 100%;
  padding: 7px 13px 4px;
  border: 0;
  background: transparent;
  color: #133c66;
  font: inherit;
  font-size: 14.5px;
  font-weight: 650;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.issue-title:hover { color: var(--review-accent); }

.card-pages { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; padding: 2px 13px 6px; }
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
  margin: 4px 13px 8px;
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

.issue-reason { margin: 0; padding: 4px 13px 10px; color: var(--review-muted); font-size: 13.5px; line-height: 1.55; white-space: pre-line; }
.issue-reason strong { margin-right: 5px; color: var(--review-text); font-size: 12px; }

.card-detail {
  display: grid;
  gap: 10px;
  margin: 0 13px 10px;
  padding: 10px 11px;
  border-top: 1px dashed #dde6f0;
  border-radius: 8px;
  background: #fafcff;
}
.detail-block { display: grid; gap: 5px; }
.detail-label { display: flex; align-items: center; gap: 5px; color: var(--review-text); font-size: 12px; font-weight: 650; }
.detail-text { margin: 0; color: #2b445e; font-size: 13px; line-height: 1.5; }
.action-block { padding: 7px 9px; border-radius: 6px; background: #eef6ff; }
.quote-list { display: grid; gap: 6px; margin: 0; padding: 0; list-style: none; }
.quote-list li { display: flex; align-items: flex-start; gap: 7px; font-size: 12.5px; line-height: 1.45; }
.quote-page {
  flex: none;
  padding: 1px 6px;
  border: 1px solid #c9daec;
  border-radius: 4px;
  background: #fff;
  color: #18568f;
  font: inherit;
  font-size: 11px;
  cursor: pointer;
}
.quote-text { color: #3d5168; }

.issue-comment { display: grid; gap: 4px; color: var(--review-muted); font-size: 12px; }
.issue-comment textarea, .issue-draft textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 6px 8px;
  border: 1px solid #cdd9e6;
  border-radius: 6px;
  font: inherit;
  font-size: 13px;
  resize: vertical;
}
.issue-draft-option { display: inline-flex; align-items: center; gap: 6px; margin-top: 6px; color: var(--review-text); font-size: 12.5px; cursor: pointer; }

.issue-decisions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 0 13px 11px; }
.issue-decisions button {
  min-height: 32px;
  padding: 4px 11px;
  border: 1px solid var(--review-border);
  border-radius: 6px;
  background: #fff;
  color: var(--review-muted);
  font: inherit;
  font-size: 12.5px;
  cursor: pointer;
}
.issue-decisions button[aria-pressed="true"] { font-weight: 700; }
.issue-decisions button[aria-pressed="true"][data-verdict="CONFIRMED"] { border-color: #e6aaaa; background: #fbe9e8; color: #9a2825; }
.issue-decisions button[aria-pressed="true"][data-verdict="DISMISSED"] { border-color: #95cfac; background: #e6f6eb; color: #1b623b; }
.issue-decisions button:disabled { cursor: default; opacity: .65; }
.detail-toggle { margin-left: auto; border-color: transparent !important; background: transparent !important; color: var(--review-accent) !important; font-size: 12px !important; }

.draft-toolbar { margin-top: 12px; }
.issue-draft { margin-top: 10px; padding: 10px 12px; border: 1px solid var(--review-border); border-radius: 9px; background: #fff; }
.draft-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; font-size: 13px; }
.copy-status { margin: 0 0 6px; color: #1b623b; font-size: 12px; }
.more-issues { margin-top: 12px; width: 100%; }

.review-issues :is(button, select, textarea, a):focus-visible { outline: 2px solid var(--review-accent); outline-offset: 2px; }
@container review (max-width: 810px) {
  .issue-content { min-height: 100px; overflow: visible; }
}
</style>
