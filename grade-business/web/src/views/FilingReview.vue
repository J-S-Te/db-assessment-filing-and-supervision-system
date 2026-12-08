<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText, isAbort } from '../lib/api'
import type { Attachment, CaseAttachmentPage, CaseDetail } from '../lib/domain'
import { precheckFocusEvidence } from '../lib/precheckFocus'
import { stageFilingCorrectionDraft } from '../lib/filingCorrectionDraft'
import { hasPermission } from '../lib/session'
import FilingMaterialReview from '../components/FilingMaterialReview.vue'
import PrecheckPanel from '../components/PrecheckPanel.vue'

const props = defineProps<{ id: string }>()
const route = useRoute()
const router = useRouter()
const path = computed(() => '/filings/' + encodeURIComponent(props.id))
const record = shallowRef<CaseDetail>()
const attachments = shallowRef<Attachment[]>([])
const revision = computed(() => `${record.value?.version ?? ''}:${attachments.value.map(item => item.id).join(',')}`)
const failure = ref('')
const correctionFailure = ref('')
const canPrepareCorrection = computed(() => hasPermission('admin.grade.filing.audit') &&
  Boolean(record.value?.allowedActions.includes('return_for_correction')))
let request: AbortController | undefined

/**
 * 用途 加载当前监管范围内的备案信息与材料清单。
 * 参数 无，备案标识来自独立审阅页面的路由。
 * 返回值 详情加载任务。
 */
async function load() {
  request?.abort()
  const current = new AbortController()
  request = current
  const scope = path.value
  failure.value = ''
  try {
    const [detail, page] = await Promise.all([
      api<CaseDetail>(scope, { signal: current.signal }),
      api<CaseAttachmentPage>(scope + '/attachments', { signal: current.signal }),
    ])
    if (request !== current) return
    record.value = detail
    attachments.value = page.items
  } catch (error) {
    if (request === current && !isAbort(error)) failure.value = errorText(error)
  }
}

/**
 * 用途 将本案补正通知草稿带到备案详情的原有退回补正窗口。
 * 参数 comment 为审核人选定的补正原因，不会自动提交。
 * 返回值 完成导航的异步任务，取消或失败时清理暂存草稿。
 */
async function prepareCorrection(comment: string) {
  const snapshot = record.value
  if (!snapshot || !canPrepareCorrection.value) return
  const destination = path.value
  const cancel = stageFilingCorrectionDraft({ filingId: snapshot.id, version: snapshot.version, comment })
  correctionFailure.value = ''
  try {
    const result = await router.push(destination)
    if (result || router.currentRoute.value.path !== destination) cancel()
  } catch {
    cancel()
    correctionFailure.value = '暂时无法打开退回补正，请重试。'
  }
}

watch(path, () => {
  record.value = undefined
  attachments.value = []
  correctionFailure.value = ''
  void load()
}, { immediate: true })
onBeforeUnmount(() => request?.abort())
</script>

<template>
  <header class="review-page-heading">
    <div>
      <h1>材料审阅</h1>
      <p v-if="record" class="muted">{{ record.systemName }} · {{ record.organizationName }}</p>
    </div>
    <RouterLink :to="path" class="button neutral">返回备案详情</RouterLink>
  </header>
  <p v-if="failure" class="form-message error-message" role="alert">
    {{ failure }} <button type="button" class="text-action" @click="load">重试</button>
  </p>
  <p v-else-if="!record" class="hint-row" role="status">正在读取备案材料…</p>
  <p v-if="correctionFailure" class="form-message error-message" role="alert">{{ correctionFailure }}</p>
  <PrecheckPanel v-if="record" :path="path" :revision="revision" v-slot="precheck">
    <p v-if="precheck.failure" class="form-message error-message" role="alert">
      {{ precheck.failure }} <button type="button" class="text-action" @click="precheck.refresh">重试</button>
    </p>
    <p v-else-if="precheck.job?.stale" class="form-message warning-message" role="status">
      该批次按当时规则冻结；材料未变化时仍可继续保存逐条人工意见，新规则下的结论请重新预审。
    </p>
    <p v-else-if="precheck.loading || precheck.job?.status === 'queued' || precheck.job?.status === 'running'"
      class="hint-row" role="status">正在读取或等待预审结果…</p>
    <p v-else-if="!precheck.checks?.length" class="hint-row">暂无预审结果，可返回备案详情发起或重试预审。</p>
    <p v-else-if="route.query.focus && !precheckFocusEvidence(precheck.job, route.query.focus)" class="form-message warning-message" role="status">
      这处证据链接已失效，请从当前预审结果重新打开原文。
    </p>
    <FilingMaterialReview :path="path" :revision="revision" :filing-title="record.systemName" :attachments="attachments"
      :checks="precheck.checks" :source="precheck.job?.checkSource" :coverage="precheck.coverage"
      :focus-evidence="precheckFocusEvidence(precheck.job, route.query.focus)?.evidence"
      :focus-review-range="precheckFocusEvidence(precheck.job, route.query.focus)?.reviewRange"
      :job-id="precheck.job?.status === 'succeeded' ? precheck.job?.id : undefined"
      :can-review-issues="precheck.job?.status === 'succeeded'"
      :current-job="precheck.job?.status === 'succeeded' && !precheck.job.stale"
      :can-prepare-correction="canPrepareCorrection"
      @refresh="precheck.refresh(); load()" @prepare-correction="prepareCorrection" />
  </PrecheckPanel>
</template>

<style scoped>
.review-page-heading { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: .8rem; }
.review-page-heading h1 { margin: 0; }
.review-page-heading p { margin: .35rem 0 0; overflow-wrap: anywhere; }
</style>
