<script setup lang="ts">
import { localizeAuditCheckpointText } from '../lib/filingAuditCheckpointLabels'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api, errorText, isAbort } from '../lib/api'
import { filingIssuesPath, getFilingIssuePage, putFilingIssueReview } from '../lib/useFilingAuditIssues'
import { filingAuditScopeLabels } from '../lib/domain'
import type { Attachment, FilingAuditIssue, FilingIssueDecision,
  FilingReviewItem, FilingRuleEvidence } from '../lib/domain'

const props = defineProps<{ path: string; jobId: string; attachments: Attachment[]; rules: FilingReviewItem[] }>()
const emit = defineEmits<{ evidence: [evidence: FilingRuleEvidence, control: HTMLElement] }>()
const endpoint = computed(() => filingIssuesPath(props.path, props.jobId))
const issues = ref<FilingAuditIssue[]>([])
const remarks = ref<Record<string, string>>({})
const available = ref(false)
const materialRevision = ref<number>()
const nextOffset = ref<number>()
const failure = ref('')
const loading = ref(false)
const saving = ref(false)
const adding = ref(false)
const draft = ref({ ruleId: '', attachmentId: '', location: '', subject: '', field: '', message: '' })
const decisionLabels = { confirmed: '已确认', dismissed: '已驳回', checked: '已核验范围' }
const sourceLabels = { local_rules: '本地规则', deepseek: 'AI', summary: '预审摘要', coverage: '覆盖缺口', human: '人工补录' }
const titles = computed(() => new Map(props.rules.map(rule => [rule.ruleId, rule.title])))
const busy = computed(() => loading.value || saving.value)
let requests = new AbortController()

/**
 * 用途 获取当前备案批次的逐条发现与人工意见。
 * 参数 offset 为后续分页起点，零表示刷新当前批次。
 * 返回值 读取和应用审核结果的异步任务。
 */
async function load(offset = 0) {
  const operation = requests
  loading.value = true
  failure.value = ''
  try {
    const page = await getFilingIssuePage(endpoint.value, offset, operation.signal)
    if (requests !== operation) return
    available.value = page.available
    materialRevision.value = page.materialRevision
    issues.value = offset ? [...issues.value, ...page.items] : page.items
    nextOffset.value = page.nextOffset
  } catch (error) {
    if (requests === operation && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (requests === operation) loading.value = false
  }
}

/**
 * 用途 保存一条机器发现或覆盖缺口的监管复核结论。
 * 参数 item 为当前审核问题，decision 为用户选择的复核结论。
 * 返回值 意见保存后的异步任务。
 */
async function save(item: FilingAuditIssue, decision: FilingIssueDecision) {
  if (busy.value || materialRevision.value === undefined) return
  const operation = requests
  failure.value = ''
  saving.value = true
  try {
    const updated = await putFilingIssueReview(endpoint.value, item.issueId, {
      decision, remark: remarks.value[item.issueId] ?? '', materialRevision: materialRevision.value,
      expectedVersion: item.review?.version ?? 0,
    }, operation.signal)
    if (operation === requests) {
      issues.value = issues.value.map(issue => issue.issueId === updated.issueId ? updated : issue)
      delete remarks.value[item.issueId]
    }
  } catch (error) {
    if (operation === requests && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (operation === requests) saving.value = false
  }
}

/**
 * 用途 保存人工发现的独立缺陷并刷新当前批次。
 * 参数 无，读取补录表单和当前材料版本。
 * 返回值 补录后的异步任务。
 */
async function add() {
  if (busy.value || materialRevision.value === undefined) return
  const operation = requests
  failure.value = ''
  saving.value = true
  try {
    await api<FilingAuditIssue>(endpoint.value, { method: 'POST', signal: operation.signal,
      body: { ...draft.value, materialRevision: materialRevision.value } })
    if (operation === requests) {
      adding.value = false
      draft.value = { ruleId: '', attachmentId: '', location: '', subject: '', field: '', message: '' }
      await load()
    }
  } catch (error) {
    if (operation === requests && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (operation === requests) saving.value = false
  }
}

watch(endpoint, () => {
  requests.abort()
  requests = new AbortController()
  issues.value = []
  remarks.value = {}
  available.value = false
  materialRevision.value = nextOffset.value = undefined
  saving.value = adding.value = false
  draft.value = { ruleId: '', attachmentId: '', location: '', subject: '', field: '', message: '' }
  void load()
}, { immediate: true })
onBeforeUnmount(() => requests.abort())
</script>

<template>
  <section class="filing-issues" aria-label="逐条问题复核">
    <header>
      <h4>逐条问题复核</h4>
      <button type="button" class="button neutral small" :disabled="busy" @click="load()">重新读取</button>
      <button v-if="available" type="button" class="button neutral small" :disabled="busy || !rules.length"
        @click="adding = !adding">{{ adding ? '收起补录' : '补录缺陷' }}</button>
    </header>
    <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
    <p v-if="loading && !issues.length" class="muted" role="status">正在读取问题…</p>
    <p v-else-if="!available && !failure" class="muted">此批次没有逐条详情。</p>
    <p v-else-if="available && !issues.length" class="muted">此批次暂无待复核问题。</p>
    <form v-if="adding" class="issue-form" @submit.prevent="add">
      <label>审核项 <select v-model="draft.ruleId" required>
        <option value="" disabled>选择审核项</option>
        <option v-for="rule in rules" :key="rule.ruleId" :value="rule.ruleId">{{ rule.title }}</option>
      </select></label>
      <label>原件 <select v-model="draft.attachmentId" required>
        <option value="" disabled>选择原件</option>
        <option v-for="file in attachments" :key="file.id" :value="file.id">{{ file.fileName }}</option>
      </select></label>
      <label>原件位置 <input v-model.trim="draft.location" maxlength="300" required /></label>
      <label>备案对象 <input v-model.trim="draft.subject" maxlength="240" /></label>
      <label>问题字段 <input v-model.trim="draft.field" maxlength="100" /></label>
      <label>问题说明 <textarea v-model.trim="draft.message" rows="2" maxlength="2000" required /></label>
      <button class="button neutral small" type="submit" :disabled="busy">保存缺陷</button>
    </form>
    <ol v-if="issues.length" class="issue-list">
      <li v-for="item in issues" :key="item.issueId">
        <strong>{{ [titles.get(item.ruleId ?? ''), item.code, sourceLabels[item.source]].filter(Boolean).join(' · ') }}</strong>
        <small class="muted"> · {{ item.status === 'confirmed' ? '发现明确缺陷' : '待核实' }}</small>
        <p>{{ item.message }}</p>
        <template v-for="(evidence, index) in item.evidence" :key="index">
          <button v-if="evidence.attachmentId" type="button" class="text-action"
            @click="emit('evidence', evidence, $event.currentTarget as HTMLElement)">
            {{ [evidence.fileName, evidence.scopeId && filingAuditScopeLabels[evidence.scopeId], evidence.location]
              .filter(Boolean).join(' · ') || '查看原件' }}
          </button>
          <small v-else-if="evidence.location" class="muted">{{ evidence.location }}</small>
        </template>
        <p v-if="item.review" class="muted">{{ decisionLabels[item.review.decision] }} · {{ item.review.reviewer }}
          <span v-if="item.review.remark"> · {{ item.review.remark }}</span>
        </p>
        <label>复核说明 <input v-model.trim="remarks[item.issueId]" maxlength="2000" :disabled="busy" /></label>
        <div class="issue-actions">
          <button v-if="item.kind === 'coverage'" type="button" class="button neutral small"
            :disabled="busy || !remarks[item.issueId]" @click="save(item, 'checked')">标记已核验</button>
          <template v-else>
            <button type="button" class="button neutral small" :disabled="busy"
              @click="save(item, 'confirmed')">确认缺陷</button>
            <button type="button" class="button neutral small" :disabled="busy"
              @click="save(item, 'dismissed')">驳回</button>
          </template>
        </div>
      </li>
    </ol>
    <button v-if="nextOffset !== undefined" type="button" class="button neutral small" :disabled="busy"
      @click="load(nextOffset)">查看更多问题</button>
  </section>
</template>

<style scoped>
.filing-issues { margin-top: 1rem; min-width: 0; }
.filing-issues header, .issue-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .5rem; }
.filing-issues h4 { margin: 0 .25rem 0 0; }
.issue-form { display: grid; gap: .5rem; margin: .75rem 0; }
.issue-form label, .issue-list label { display: grid; gap: .25rem; }
.issue-list { margin: .75rem 0; padding-left: 1.5rem; display: grid; gap: .75rem; }
.issue-list li { display: list-item; overflow-wrap: anywhere; }
.issue-list p { margin: .25rem 0; }
.issue-actions { margin-top: .5rem; }
</style>
