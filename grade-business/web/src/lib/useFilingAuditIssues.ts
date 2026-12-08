import { computed, onScopeDispose, ref, watch } from 'vue'
import { ApiError, api, errorText, isAbort, params } from './api.ts'
import type { FilingAuditIssue, FilingAuditIssuePage, FilingIssueDecision } from './domain.ts'

interface IssueBatch {
  endpoint: string
  controller: AbortController
  refresh?: AbortController
  saves: Map<string, Promise<FilingAuditIssue>>
  materialRevision?: number
}

interface IssueReviewInput {
  decision: FilingIssueDecision
  remark: string
  materialRevision: number
  expectedVersion: number
}

/**
 * 用途 生成指定备案预审批次的逐条问题地址。
 * 参数 path 为备案接口路径，jobId 为预审批次标识。
 * 返回值 批次问题接口地址。
 */
export function filingIssuesPath(path: string, jobId: string): string {
  return `${path}/prechecks/${encodeURIComponent(jobId)}/issues`
}

/**
 * 用途 读取逐条问题及其最近一次人工复核意见。
 * 参数 endpoint 为批次问题地址，offset 为分页起点，signal 为请求取消信号。
 * 返回值 当前页及对应材料版本，接口失败时抛出业务错误。
 */
export function getFilingIssuePage(endpoint: string, offset: number, signal: AbortSignal) {
  return api<FilingAuditIssuePage>(endpoint + params({ offset }), { signal })
}

/**
 * 用途 通过版本化接口写入一条问题的人工复核意见。
 * 参数 endpoint 为批次问题地址，issueId 为问题标识，input 为意见与版本，signal 为取消信号。
 * 返回值 保存后的问题及意见，接口失败时抛出业务错误。
 */
export function putFilingIssueReview(
  endpoint: string, issueId: string, input: IssueReviewInput, signal: AbortSignal,
) {
  return api<FilingAuditIssue>(`${endpoint}/${encodeURIComponent(issueId)}/review`, {
    method: 'PUT', signal, body: input,
  })
}

/**
 * 用途 顺序读取同一材料版本的所有问题，供页面按规则分组。
 * 参数 endpoint 为批次问题地址，signal 为本次刷新取消信号。
 * 返回值 汇总后的问题及材料版本，分页状态冲突时抛出业务错误。
 */
async function loadIssuePages(endpoint: string, signal: AbortSignal): Promise<FilingAuditIssuePage> {
  const first = await getFilingIssuePage(endpoint, 0, signal)
  const items = [...first.items]
  const seen = new Set(items.map(issue => issue.issueId))
  let offset = 0
  let nextOffset = first.nextOffset

  while (nextOffset !== undefined) {
    signal.throwIfAborted()
    if (!Number.isSafeInteger(nextOffset) || nextOffset <= offset) {
      throw new ApiError(409, 'issue_page_changed', '问题列表已变化，请重新读取。')
    }
    offset = nextOffset
    const page = await getFilingIssuePage(endpoint, offset, signal)
    if (page.materialRevision !== first.materialRevision) {
      throw new ApiError(409, 'issue_page_changed', '问题列表的材料版本已变化，请重新读取。')
    }
    if (page.available !== first.available || page.items.some(issue => seen.has(issue.issueId))) {
      throw new ApiError(409, 'issue_page_changed', '问题列表已变化，请重新读取。')
    }
    for (const issue of page.items) seen.add(issue.issueId)
    items.push(...page.items)
    nextOffset = page.nextOffset
  }

  return { items, available: first.available, materialRevision: first.materialRevision }
}

/**
 * 用途 管理当前备案预审批次的逐条问题读取和意见保存。
 * 参数 path 为备案接口路径读取器，jobId 为当前预审批次标识读取器。
 * 返回值 问题列表、请求状态、可用标记及读取和保存入口。
 */
export function useFilingAuditIssues(path: () => string, jobId: () => string | undefined) {
  const items = ref<FilingAuditIssue[]>([])
  const materialRevision = ref<number>()
  const available = ref(false)
  const loading = ref(false)
  const failure = ref('')
  const endpoint = computed(() => {
    const recordPath = path()
    const job = jobId()
    return recordPath && job ? filingIssuesPath(recordPath, job) : undefined
  })
  let active: IssueBatch | undefined

  /**
   * 用途 校验异步请求所属的批次仍对应当前备案和任务。
   * 参数 batch 为发起请求时使用的批次。
   * 返回值 允许该请求更新当前页面状态时为真。
   */
  function isCurrent(batch: IssueBatch): boolean {
    return batch === active && batch.endpoint === endpoint.value
  }

  /**
   * 用途 取消原批次的读写请求，防止晚到的结果进入新批次。
   * 参数 无。
   * 返回值 无。
   */
  function cancelBatch() {
    const previous = active
    active = undefined
    previous?.controller.abort()
    previous?.refresh?.abort()
  }

  /**
   * 用途 等待当前保存完成，再读取当前批次的完整问题列表。
   * 参数 无。
   * 返回值 刷新结束时完成，失败信息写入 failure。
   */
  async function reload(): Promise<void> {
    const batch = active
    if (!batch || !isCurrent(batch)) return
    batch.refresh?.abort()
    const request = new AbortController()
    batch.refresh = request
    loading.value = true
    failure.value = ''

    try {
      await Promise.allSettled(batch.saves.values())
      if (!isCurrent(batch) || request.signal.aborted) return
      const page = await loadIssuePages(batch.endpoint, request.signal)
      if (!isCurrent(batch) || request.signal.aborted) return
      batch.materialRevision = page.materialRevision
      materialRevision.value = page.materialRevision
      items.value = page.items
      available.value = page.available
    } catch (error) {
      if (isCurrent(batch) && batch.refresh === request && !isAbort(error)) {
        failure.value = errorText(error)
      }
    } finally {
      if (isCurrent(batch) && batch.refresh === request) {
        batch.refresh = undefined
        loading.value = false
      }
    }
  }

  /**
   * 用途 按当前材料和问题版本保存复核结论，保留服务端的版本冲突提示。
   * 参数 issue 为当前列表中的问题，decision 为复核结论，remark 为说明。
   * 返回值 保存并应用最新问题后完成，批次切换或保存失败时抛出错误。
   */
  async function review(
    issue: FilingAuditIssue, decision: FilingIssueDecision, remark: string,
  ): Promise<void> {
    const batch = active
    if (!batch || !isCurrent(batch) || loading.value || batch.materialRevision === undefined ||
        !items.value.includes(issue)) {
      throw new ApiError(409, 'issue_snapshot_changed', '问题列表已更新，请重新读取后再复核。')
    }
    if (batch.saves.has(issue.issueId)) {
      throw new ApiError(409, 'issue_review_pending', '该问题正在保存复核意见。')
    }
    const note = remark.trim()
    validateReview(issue, decision, note)
    const request = putFilingIssueReview(batch.endpoint, issue.issueId, {
      decision, remark: note, materialRevision: batch.materialRevision,
      expectedVersion: issue.review?.version ?? 0,
    }, batch.controller.signal)
    batch.saves.set(issue.issueId, request)

    try {
      const updated = await request
      batch.controller.signal.throwIfAborted()
      if (!isCurrent(batch)) throw new DOMException('预审批次已切换。', 'AbortError')
      items.value = items.value.map(item => item.issueId === issue.issueId ? updated : item)
    } finally {
      batch.saves.delete(issue.issueId)
    }
  }

  watch(endpoint, (next) => {
    cancelBatch()
    available.value = loading.value = false
    items.value = []
    materialRevision.value = undefined
    failure.value = ''
    if (!next) return
    active = { endpoint: next, controller: new AbortController(), saves: new Map() }
    void reload()
  }, { immediate: true })
  onScopeDispose(cancelBatch)

  return { items, loading, failure, available, materialRevision, reload, review }
}

/**
 * 用途 在提交前核对结论类型和覆盖范围的必填说明。
 * 参数 issue 为已读取的问题，decision 为复核结论，remark 为去除首尾空白后的说明。
 * 返回值 无，结论或说明无效时抛出可展示的业务错误。
 */
function validateReview(issue: FilingAuditIssue, decision: FilingIssueDecision, remark: string) {
  if (issue.kind === 'coverage') {
    if (decision === 'checked' && remark) return
    throw new ApiError(400, 'issue_review_invalid', '标记覆盖范围已核验时须填写复核说明。')
  }
  if (decision !== 'confirmed' && decision !== 'dismissed') {
    throw new ApiError(400, 'issue_review_invalid', '请选择确认缺陷或不采纳本条。')
  }
}
