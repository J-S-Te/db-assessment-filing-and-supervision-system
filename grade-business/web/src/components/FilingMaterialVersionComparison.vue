<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api, errorText, isAbort } from '../lib/api'
import type { Attachment, FilingAuditIssue } from '../lib/domain'
import { issueReviewCitations } from '../lib/filingReviewEvidence'
import { filingIssueStatusLabels } from '../lib/domain'
import { localizeAuditCheckpointText } from '../lib/filingAuditCheckpointLabels'

type MaterialComparison = {
  previousRevision?: number
  fixed: FilingAuditIssue[]
  open: FilingAuditIssue[]
  introduced: FilingAuditIssue[]
  unavailable?: string
}
const props = defineProps<{ path: string; jobId: string; attachments: Attachment[] }>()
const emit = defineEmits<{ locate: [issue: FilingAuditIssue] }>()
const comparison = shallowRef<MaterialComparison>()
const loading = ref(false)
const failure = ref('')
let request: AbortController | undefined
const groups = computed(() => [
  { id: 'fixed', label: '已修复', issues: comparison.value?.fixed ?? [], current: false },
  { id: 'open', label: '仍未修复', issues: comparison.value?.open ?? [], current: true },
  { id: 'introduced', label: '新增事项', issues: comparison.value?.introduced ?? [], current: true },
])

/**
 * 用途 读取本批与上一个材料版本的正式缺陷差异。
 * 参数 无，备案及批次取自当前审阅。
 * 返回值 读取任务；批次切换后不应用旧响应。
 */
async function load() {
  request?.abort()
  const current = new AbortController()
  request = current
  comparison.value = undefined
  loading.value = true
  failure.value = ''
  try {
    const result = await api<MaterialComparison>(
      props.path + '/prechecks/' + encodeURIComponent(props.jobId) + '/material-comparison', { signal: current.signal },
    )
    if (request === current && !current.signal.aborted) comparison.value = result
  } catch (error) {
    if (request === current && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (request === current) loading.value = false
  }
}

/**
 * 用途 判断差异项是否能跳到本版仍可打开的材料。
 * 参数 issue 为版本差异项。
 * 返回值 至少一个引用对应本版材料时为真。
 */
function canLocate(issue: FilingAuditIssue) {
  return issueReviewCitations(issue).some(item => props.attachments.some(file => file.id === item.evidence.attachmentId))
}

watch(() => [props.path, props.jobId], load, { immediate: true })
onBeforeUnmount(() => request?.abort())
</script>

<template>
  <details class="material-comparison">
    <summary>
      与上一材料版本对比
      <span v-if="comparison?.previousRevision && !comparison.unavailable" class="muted">
        第 {{ comparison.previousRevision }} 版 · {{ groups.map(group => group.label + ' ' + group.issues.length).join(' / ') }}
      </span>
    </summary>
    <p v-if="loading" class="muted" role="status">正在读取版本差异…</p>
    <p v-else-if="failure" class="form-message error-message" role="alert">
      {{ failure }} <button type="button" class="text-action" @click="load">重试</button>
    </p>
    <p v-else-if="comparison?.unavailable || !comparison?.previousRevision" class="muted">
      {{ comparison?.unavailable || '暂无上一材料版本的有效预审结果。' }}
    </p>
    <div v-else class="comparison-groups">
      <section v-for="group in groups" :key="group.id" :data-comparison-group="group.id">
        <h4>{{ group.label }} <span>{{ group.issues.length }}</span></h4>
        <ul v-if="group.issues.length">
          <li v-for="issue in group.issues" :key="issue.issueId">
            <button v-if="group.current && canLocate(issue)" type="button" class="text-action comparison-location"
              @click="emit('locate', issue)">{{ localizeAuditCheckpointText(issue.message) }}</button>
            <span v-else>{{ localizeAuditCheckpointText(issue.message) }}</span>
            <small v-if="group.current && issue.status === 'pending'">{{ filingIssueStatusLabels[issue.status] }}</small>
            <small v-for="(citation, index) in issueReviewCitations(issue)" :key="index">
              {{ [citation.evidence.fileName, citation.evidence.location].filter(Boolean).join(' · ') }}
            </small>
          </li>
        </ul>
        <p v-else class="muted">无</p>
      </section>
    </div>
  </details>
</template>

<style scoped>
.material-comparison { min-width: 0; padding: .75rem 1rem; border: 1px solid var(--review-border);
  border-radius: 10px; background: var(--surface, #fff); overflow-wrap: anywhere; }
.material-comparison > summary { cursor: pointer; font-weight: 600; }
.material-comparison > summary .muted { margin-inline-start: .4rem; font-weight: 400; font-size: .85rem; }
.material-comparison p, .material-comparison ul { margin: .5rem 0 0; }
.comparison-groups { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr)); gap: .85rem;
  padding-block-start: .75rem; }
.comparison-groups h4 { margin: 0; font-size: .9rem; }
.comparison-groups ul { padding-inline-start: 1rem; }
.comparison-groups li { margin-block-end: .35rem; }
.comparison-groups small { display: block; color: var(--muted); }
.comparison-location { text-align: start; }
</style>
