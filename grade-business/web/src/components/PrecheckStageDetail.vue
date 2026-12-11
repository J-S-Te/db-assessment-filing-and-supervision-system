<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, useId, watch } from 'vue'
import { api, ApiError, errorText, isAbort, params } from '../lib/api'
import { downloadText, safeDownloadPart } from '../lib/download'
import { filingRuleExecutionLabels } from '../lib/domain'
import type { PrecheckCallContent as PrecheckCallContentData, PrecheckStageDetail, PrecheckStageItem, PrecheckTraceStage } from '../lib/domain'
import PrecheckCallContent from './PrecheckCallContent.vue'

const props = defineProps<{ path: string; jobId: string; stage: PrecheckTraceStage; label: string; active: boolean }>()
const detail = shallowRef<PrecheckStageDetail>()
const loading = ref(false)
const failure = ref('')
const titleId = useId()
const requestList = ref<HTMLUListElement>()
const selectedCall = ref<string>()
const itemDownloading = ref<string>()
const itemDownloadFailure = ref('')
const requestIds = computed(() => new Set(detail.value?.requests?.map(call => call.id)))
const itemSections = computed(() => detail.value ? [
  { title: '逐项核验', items: detail.value.items },
  ...(detail.value.publishedResults?.length ? [{ title: '已发布结论', items: detail.value.publishedResults }] : []),
] : [])
let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined

const executorLabels = { code: '代码', ai: 'AI', unknown: '来源未记录' }
const actionLabels: Record<string, string> = {
  field: '逐字段审核', cross_material: '跨材料审核', independent: '独立审核',
  comparison: '报告独审', summary: '汇总审核', reused_cross_material: '复用代码预核结果',
}
const statusLabels: Record<string, string> = {
  ...filingRuleExecutionLabels,
  pass: '通过', fail: '不通过', manual: '待人工核验', observed: '已观察', partial: '部分返回',
  unreadable: '无法读取', queued: '排队中', running: '执行中', pending: '待处理', waiting: '等待续审',
  complete: '已结束', cancelled: '已取消', reviewed: '已审核', skipped: '未执行', sent: '已发送',
  confirmed: '已确认', match: '一致', conflict: '不一致', unresolved: '待核',
}
const outcomeLabels: Record<string, string> = {
  success: '已获得响应', timeout: '请求超时', transport_error: '传输失败', http_error: 'HTTP 请求失败',
  invalid_response: '响应无效', incomplete_response: '响应不完整', content_truncated: '回执截断',
  empty_content: '回执为空',
  cancelled: '请求已取消',
}
const validationLabels: Record<string, string> = {
  valid: '校验通过', invalid: '校验未通过', incomplete: '回执不完整',
  evidence_needs_review: '证据待复核', absent: '未取得可校验回执',
}
const retryLabels: Record<string, string> = {
  timeout: '超时', format: '格式不符合要求', evidence: '证据需要补充', output_limit: '达到输出上限',
  output_checkpoint: '从检查点续审', reasoning_only_limit: '推理达到上限', visual_refocus: '重新定位图像',
  checkpoint: '从检查点续审', evidence_checkpoint: '修正已保存的证据回执', missing_rules: '补审缺少回执的规则',
  resume: '恢复审核', token_budget: '调整请求范围以满足容量限制', 'topology-asset-recheck': '复核拓扑资产',
}
const kindLabels: Record<string, string> = {
  defect: '缺陷', cross_defect: '跨材料缺陷', pending: '待核验', compare: '比对结果', checked: '已检查',
}
const seconds = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 3 })

/**
 * 用途 展示已知业务状态，保留服务端返回的其他状态标识。
 * 参数 labels 为当前状态词表，value 为回执实际值。
 * 返回值 标签文字，缺少回执时显示未记录。
 */
function traceLabel(labels: Record<string, string>, value?: string) {
  if (!value) return '未记录'
  return Object.hasOwn(labels, value) ? labels[value] ?? value : value
}

/**
 * 用途 定位编号对应的请求与回执，并展开本次调用正文。
 * 参数 id 为同一节点内已展示的物理请求编号。
 * 返回值 无，浏览器将目标回执滚动到可见位置。
 */
/**
 * 用途 下载当前节点的完整明细 JSON，包含逐项结果和请求元数据。
 * 参数 无。
 * 返回值 无。
 */
function downloadDetail() {
  if (!detail.value) return
  const payload = { ...detail.value, jobId: props.jobId, label: props.label }
  downloadText(
    `precheck-${safeDownloadPart(props.jobId)}-${safeDownloadPart(props.stage)}-detail.json`,
    JSON.stringify(payload, null, 2),
  )
}

/**
 * 用途 下载一条逐项核验记录及其关联的全部 AI 调用正文。
 * 参数 item 为当前逐项记录。
 * 返回值 无；读取调用正文失败时显示错误。
 */
async function downloadItem(item: PrecheckStageItem) {
  if (!detail.value || itemDownloading.value) return
  itemDownloading.value = item.id
  itemDownloadFailure.value = ''
  try {
    const ids = new Set(item.callIds ?? [])
    const calls = (detail.value.requests ?? []).filter(call => ids.has(call.id))
    const contents = await Promise.all(calls.map(async call => {
      if (!call.contentAvailable) return { ...call, content: null }
      const endpoint = `${props.path}/prechecks/${encodeURIComponent(props.jobId)}/stage-detail/` +
        `${encodeURIComponent(call.id)}` + params({ stage: props.stage })
      const content = await api<PrecheckCallContentData>(endpoint)
      return { ...call, content }
    }))
    const payload = {
      jobId: props.jobId, stage: props.stage, label: props.label,
      item, calls: contents,
    }
    downloadText(
      `precheck-${safeDownloadPart(props.jobId)}-${safeDownloadPart(props.stage)}-item-${safeDownloadPart(item.id)}.json`,
      JSON.stringify(payload, null, 2),
    )
  } catch (error) {
    itemDownloadFailure.value = errorText(error)
  } finally {
    itemDownloading.value = undefined
  }
}

function focusRequest(id: string) {
  const anchor = `${titleId}-request-${id}`
  const row = Array.from(requestList.value?.children ?? [])
    .find(item => item.id === anchor) as HTMLLIElement | undefined
  row?.focus()
  selectedCall.value = id
}

/**
 * 用途 查询当前节点，丢弃关闭或切换节点前发出的请求。
 * 参数 无。
 * 返回值 异步查询任务，更新明细或提示，并按任务状态安排刷新。
 */
async function read() {
  clearTimeout(timer)
  request?.abort()
  const current = new AbortController()
  request = current
  const stage = props.stage
  const endpoint = `${props.path}/prechecks/${encodeURIComponent(props.jobId)}/stage-detail` + params({ stage })
  let retry = true
  loading.value = true
  try {
    const result = await api<PrecheckStageDetail>(endpoint, { signal: current.signal })
    if (current.signal.aborted) return
    if (result.stage !== stage) throw new Error('Unexpected precheck stage')
    detail.value = result
    failure.value = ''
  } catch (error) {
    if (current.signal.aborted || isAbort(error)) return
    failure.value = errorText(error)
    retry = !(error instanceof ApiError) || error.status === 408 || error.status === 429 || error.status >= 500
  } finally {
    if (!current.signal.aborted) {
      loading.value = false
      if (props.active && retry) timer = setTimeout(() => void read(), 2500)
    }
  }
}

watch(() => props.active, () => void read(), { immediate: true })
onBeforeUnmount(() => {
  clearTimeout(timer)
  request?.abort()
})
</script>

<template>
  <section class="stage-detail" :aria-labelledby="titleId">
    <div class="stage-detail-heading">
      <h3 :id="titleId">{{ label }}明细</h3>
      <!-- 暂时关闭下载节点明细
      <button v-if="detail" type="button" class="text-action" @click="downloadDetail">下载节点明细</button>
      -->
    </div>
    <p v-if="failure" class="stage-notice" role="alert">
      {{ failure }}
      <button type="button" class="text-action" :disabled="loading" @click="read">重新查询明细</button>
    </p>
    <p v-else-if="loading && !detail" class="stage-notice" role="status">正在读取节点明细…</p>
    <template v-if="detail">
      <div v-for="section in itemSections" :key="section.title" class="stage-detail-group">
        <h4>{{ section.title }}</h4>
        <ul v-if="section.items?.length" class="stage-detail-list" role="list">
          <li v-for="item in section.items" :key="item.id">
            <div class="stage-item-heading">
              <strong>{{ item.title }}</strong>
              <span v-if="item.action">{{ traceLabel(actionLabels, item.action) }}</span>
              <span class="stage-executor" :data-executor="item.executor">{{ executorLabels[item.executor] }}</span>
              <span>{{ traceLabel(statusLabels, item.status) }}</span>
              <span v-if="item.requestCount != null">关联 AI 请求 {{ item.requestCount }} 次</span>
              <span v-else>AI 请求次数未记录</span>
            </div>
            <p v-if="item.ruleId || item.field" class="stage-identifiers">
              {{ [item.ruleId, item.field].filter(Boolean).join(' · ') }}
            </p>
            <p v-if="item.message">{{ item.message }}</p>
            <!-- 暂时关闭下载节点逐条记录
            <div class="stage-item-actions">
              <button type="button" class="text-action" :disabled="itemDownloading === item.id"
                @click="downloadItem(item)">
                {{ itemDownloading === item.id ? '正在整理…' : '下载该条记录' }}
              </button>
              <span v-if="itemDownloadFailure" role="alert">{{ itemDownloadFailure }}</span>
            </div>
            -->
            <p v-if="item.callIds?.length" class="stage-identifiers">
              请求编号
              <template v-for="id in item.callIds" :key="id">
                <button v-if="requestIds.has(id)" type="button" class="text-action stage-request-jump"
                  :aria-label="`查看 AI 请求 ${id}`" :aria-controls="`${titleId}-request-${id}`"
                  @click="focusRequest(id)"><code>{{ id }}</code></button>
                <code v-else>{{ id }}</code>
              </template>
            </p>
          </li>
        </ul>
        <p v-else class="stage-notice">暂无逐项核验记录。</p>
      </div>
      <div class="stage-detail-group">
        <h4>AI 请求记录 · {{ detail.requestCount }} 次</h4>
        <ul v-if="detail.requests?.length" ref="requestList" class="stage-detail-list" role="list">
          <li v-for="call in detail.requests" :id="`${titleId}-request-${call.id}`" :key="call.id"
            tabindex="-1" :aria-label="`AI 请求 ${call.id}`">
            <p class="stage-identifiers">请求编号 <code>{{ call.id }}</code></p>
            <div class="stage-request-meta">
              <span v-if="call.kind === 'quality'" class="stage-executor">语义质量</span>
              <span>{{ traceLabel(outcomeLabels, call.outcome) }}</span>
              <span>{{ call.attempt != null ? `第 ${call.attempt} 次` : '尝试序号未记录' }}</span>
              <span v-if="call.durationMs != null">{{ seconds.format(call.durationMs / 1000) }} 秒</span>
              <span v-else>耗时未记录</span>
              <span v-if="call.retryReason || (call.attempt ?? 0) > 1">
                重试或续审原因 · {{ traceLabel(retryLabels, call.retryReason) }}
              </span>
              <span>回执校验 · {{ traceLabel(validationLabels, call.validation) }}</span>
            </div>
            <p v-if="call.ruleIds?.length" class="stage-identifiers">送审规则 · {{ call.ruleIds.join('、') }}</p>
            <ul v-if="call.returned?.length" class="stage-request-result" aria-label="实际返回的核验结果">
              <li v-for="(result, index) in call.returned" :key="index">
                {{ [result.ruleId, result.field].filter(Boolean).join(' · ') }}
                <template v-if="result.action"> · {{ traceLabel(actionLabels, result.action) }}</template>
                · {{ traceLabel(statusLabels, result.status) }}
                <template v-if="result.kind"> · {{ traceLabel(kindLabels, result.kind) }}</template>
                <template v-if="result.findingCount != null"> · 结构化发现 {{ result.findingCount }} 条</template>
              </li>
            </ul>
            <p v-else class="stage-notice">暂无已记录的逐项回执。</p>
            <p v-if="!call.contentAvailable" class="stage-notice">
              正文未留存；请求结果：{{ traceLabel(outcomeLabels, call.outcome) }}。
              <template v-if="stage === 'deepseek_vision'">图像原图不进入调用台账，避免实填信息泄露。</template>
            </p>
            <button v-else type="button" class="text-action call-content-toggle"
              :aria-expanded="selectedCall === call.id"
              @click="selectedCall = selectedCall === call.id ? undefined : call.id">
              {{ selectedCall === call.id ? '收起调用正文' : '查看调用正文' }}
            </button>
            <PrecheckCallContent v-if="call.contentAvailable && selectedCall === call.id" :key="call.id"
              :call-id="call.id" :stage="stage"
              :endpoint="call.contentAvailable
                ? path + '/prechecks/' + encodeURIComponent(jobId) + '/stage-detail/' +
                  encodeURIComponent(call.id) + params({ stage })
                : undefined" />
          </li>
        </ul>
        <p v-else class="stage-notice">暂无已记录的 AI 请求。</p>
      </div>
    </template>
  </section>
</template>

<style scoped>
.stage-detail {
  display: grid;
  gap: .7rem;
  padding: .75rem .85rem;
  border: 1px solid var(--line, #d8e3ed);
  border-radius: 8px;
  background: var(--surface, white);
  color: var(--text, #243445);
  font-size: .875rem;
  overflow-wrap: anywhere;
}
.stage-detail :is(h3, h4, p) { margin: 0; }
.stage-detail-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
.stage-detail h3 { color: var(--primary, #155f9e); font-size: 1rem; }
.stage-detail h4 { margin-block-end: .35rem; font-size: .9rem; }
.stage-detail-group { min-inline-size: 0; }
.stage-detail-list { margin: 0; padding: 0; list-style: none; }
.stage-detail-list > li {
  display: grid;
  gap: .25rem;
  padding: .45rem 0;
  border-block-start: 1px solid var(--line, #d8e3ed);
}
.call-content-toggle, .stage-item-actions { justify-self: start; }
.stage-item-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; }
.stage-item-actions [role='alert'] { color: var(--danger, #a02b2b); }
.stage-item-heading, .stage-request-meta { display: flex; flex-wrap: wrap; align-items: center; gap: .25rem .65rem; }
.stage-request-meta { font-variant-numeric: tabular-nums; }
.stage-executor {
  border-radius: .25rem;
  padding-inline: .3em;
  background: color-mix(in srgb, var(--line, #d8e3ed) 50%, transparent);
  color: var(--muted, #526476);
}
.stage-executor[data-executor='ai'] { color: var(--primary, #155f9e); }
.stage-notice, .stage-identifiers { color: var(--muted, #526476); }
.stage-identifiers { font-size: .8125rem; }
.stage-identifiers code { margin-inline-start: .35rem; }
.stage-request-jump { min-block-size: 1.5rem; text-decoration: underline; text-underline-offset: .15em; }
.stage-detail-list > li[tabindex]:focus { outline: 2px solid var(--focus, #155f9e); outline-offset: 2px; }
.stage-request-result { margin: 0; padding-inline-start: 1.15rem; }
</style>
