<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { FileText, Search, Upload } from '@lucide/vue'
import DirectoryPicker from './DirectoryPicker.vue'
import { ApiError, errorText, isAbort } from '../lib/api'
import { implementationStatuses, type ImplementationStatus } from '../lib/implementations'
import { matchReportImports, reportImportLimit, reportImportMaxSize, uploadMatchedReport, type ReportImportMatch } from '../lib/reportImport'
import { createRequestId } from '../lib/requestId'
import { businessBadge } from '../lib/scopedBusiness'

interface ImportRow {
  id: string
  file: File
  match?: ReportImportMatch
  checked: boolean
  manual?: boolean
  reportId?: string
  error?: string
  replaceFile?: boolean
}

const props = defineProps<{ institution?: string; single?: boolean }>()
const emit = defineEmits<{ imported: [count: number]; submitted: [id: string] }>()
const rows = ref<ImportRow[]>([])
const fileInput = ref<HTMLInputElement>()
const assessmentPerson = ref('')
const replacement = ref('')
const editing = ref('')
const searchValue = ref('')
const candidate = ref<ReportImportMatch>()
const searchError = ref('')
const error = ref('')
const notice = ref('')
const matching = ref(false)
const searching = ref(false)
const importing = ref(false)
const uploadingId = ref('')
const busy = computed(() => matching.value || importing.value)
const target = computed(() => rows.value.find(row => row.id === editing.value))
const ready = computed(() => rows.value.filter(row => row.match?.state === 'matched' && !row.reportId && !row.replaceFile))
const chosen = computed(() => ready.value.filter(row => row.checked))
const regulatorUpload = computed(() => props.institution === undefined)
const targetLabel = computed(() => regulatorUpload.value ? '备案' : '实施报备')
const reportBase = computed(() => regulatorUpload.value ? '/reports' : '/institution/reports')
const reportScope = computed(() => regulatorUpload.value ? undefined : { institution: props.institution })
let matchingRequest: AbortController | undefined
let searchRequest: AbortController | undefined

/**
 * 用途 在文件选择或替换时打开原生文件选择器。
 * 参数 id 为待替换行，空值表示按当前入口添加报告。
 * 返回值 无。
 */
function openFiles(id = '') {
  if (!fileInput.value || busy.value) return
  replacement.value = id
  fileInput.value.multiple = !props.single && !id
  fileInput.value.click()
}

/**
 * 用途 读取选取的文件并开始匹配，替换时保留所在行顺序。
 * 参数 event 来自原生文件选择控件。
 * 返回值 无。
 */
function selectFiles(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  const id = replacement.value
  input.value = ''
  replacement.value = ''
  void addFiles(files, id)
}

/**
 * 用途 把选取或拖入的文件加入待处理队列，并对名称进行批量匹配。
 * 参数 files 是新增文件，replaceId 是可选的原队列行。
 * 返回值 匹配任务。
 */
async function addFiles(files: File[], replaceId = '') {
  if (busy.value || !files.length) return
  const limit = props.single ? 1 : reportImportLimit
  const rowId = replaceId || (props.single ? rows.value[0]?.id : undefined)
  const replaceIndex = rows.value.findIndex(row => row.id === rowId)
  if (rows.value.length + files.length - Number(replaceIndex >= 0) > limit) {
    error.value = props.single ? '请选择一份报告。' : '每批最多处理 ' + limit + ' 份报告，请移除部分文件后再添加。'
    return
  }
  const added = files.map(file => {
    const replaceFile = file.size === 0 || file.size > reportImportMaxSize
    return { id: createRequestId(), file, checked: false, replaceFile,
      error: replaceFile ? '文件为空或超过 200 MB，请替换。' : undefined }
  })
  if (replaceIndex >= 0) {
    if (editing.value === rowId) closeSearch()
    rows.value.splice(replaceIndex, 1, ...added)
  } else rows.value.push(...added)
  await matchRows(added.filter(row => !row.error))
}

/**
 * 用途 批量读回文件的精确匹配结果，并预选通过审批的备案或实施计划。
 * 参数 batch 为本次待匹配的队列条目。
 * 返回值 匹配任务，查询失败时可重新检索。
 */
async function matchRows(batch: ImportRow[]) {
  error.value = notice.value = ''
  if (!batch.length) return
  const current = new AbortController()
  matchingRequest = current
  matching.value = true
  try {
    const matches = await matchReportImports(props.institution, batch.map(row => row.file.name), undefined, current.signal)
    if (matchingRequest !== current || current.signal.aborted) return
    batch.forEach((row, index) => {
      const live = rows.value.find(item => item.id === row.id)
      if (live) {
        live.match = matches[index]
        live.checked = matches[index]?.state === 'matched'
      }
    })
  } catch (failure) {
    if (!isAbort(failure) && matchingRequest === current) error.value = errorText(failure)
  } finally {
    if (matchingRequest === current) matching.value = false
  }
}

/**
 * 用途 打开该文件的备案或实施计划检索，以原匹配信息作为查询起点。
 * 参数 row 为当前待确认的文件。
 * 返回值 该文件的检索任务。
 */
function openSearch(row: ImportRow) {
  editing.value = row.id
  searchValue.value = row.match?.filingNumber ?? ''
  return search()
}

/**
 * 用途 在文件名限定的项目内按条件重新查询匹配结果。
 * 参数 无，词和文件来自当前检索区。
 * 返回值 检索任务及错误提示。
 */
async function search() {
  const row = target.value
  if (!row) return
  searchRequest?.abort()
  const current = new AbortController()
  searchRequest = current
  candidate.value = undefined
  searching.value = true
  searchError.value = ''
  try {
    const result = await matchReportImports(props.institution, [row.file.name], searchValue.value.trim(), current.signal)
    if (searchRequest !== current || current.signal.aborted) return
    candidate.value = result[0]
    if (candidate.value?.state === 'not_approved' || candidate.value?.state === 'ambiguous') {
      row.match = candidate.value
      row.checked = false
    }
  } catch (failure) {
    if (searchRequest === current && !isAbort(failure)) searchError.value = errorText(failure)
  } finally {
    if (searchRequest === current) searching.value = false
  }
}

/**
 * 用途 采纳重新检索得到的备案或计划，只有通过的记录可以重新勾选。
 * 参数 无，文件与结果由检索面板提供。
 * 返回值 无。
 */
function useCandidate() {
  const row = target.value
  if (!row || !candidate.value) return
  row.match = candidate.value
  row.manual = true
  row.checked = row.match.state === 'matched'
  row.error = undefined
  closeSearch()
}

/**
 * 用途 关闭并取消当前手工检索。
 * 参数 无。
 * 返回值 无。
 */
function closeSearch() {
  searchRequest?.abort()
  searchRequest = undefined
  editing.value = ''
  searching.value = false
  candidate.value = undefined
  searchError.value = ''
}

/**
 * 用途 从客户端队列移除文件，或从当前批次收起已生成的结果。
 * 参数 row 为待移除的队列项。
 * 返回值 无，成功报送的记录可通过报告列表查看。
 */
function remove(row: ImportRow) {
  if (editing.value === row.id) closeSearch()
  rows.value = rows.value.filter(item => item.id !== row.id)
}

/**
 * 用途 逐份上传已匹配的报告，监管保存草稿，机构送审，失败行可单独重试。
 * 参数 无，使用勾选条目、当前入口及单份新报可选的测评人员。
 * 返回值 批次处理及成功上传数量的通知。
 */
async function importSelected() {
  if (busy.value || !chosen.value.length) return
  const institution = props.institution
  const batch = [...chosen.value]
  const person = props.single ? assessmentPerson.value : undefined
  importing.value = true
  error.value = notice.value = ''
  closeSearch()
  let imported = 0
  try {
    for (const row of batch) {
      if (props.institution !== institution) break
      const targetId = institution === undefined ? row.match?.filingId : row.match?.implementationId
      if (!targetId) continue
      uploadingId.value = row.id
      row.error = undefined
      try {
        const result = await uploadMatchedReport(institution, row.file, targetId, row.id, person)
        row.reportId = result.id
        row.checked = false
        imported++
      } catch (failure) {
        row.error = errorText(failure)
        if (!(failure instanceof ApiError)) continue
        if (['implementation_changed', 'filing_inactive', 'report_filing_changed'].includes(failure.code)) {
          row.match = undefined
          row.checked = false
        }
        if (['attachment_type', 'attachment_size', 'report_import_name'].includes(failure.code)) {
          row.replaceFile = true
          row.checked = false
        }
      }
    }
    if (props.institution === institution) {
      if (imported) {
        const success = regulatorUpload.value ? '已上传并保存为草稿 ' : '已上传并提交初审 '
        notice.value = success + imported + ' 份报告' +
          (imported < batch.length ? '，' + (batch.length - imported) + ' 份待处理。' : '。')
        if (regulatorUpload.value) notice.value += '编辑草稿补齐报告信息后可提交审核。'
        emit('imported', imported)
      } else {
        notice.value = ''
        error.value = '本次未能上传报告，请查看各文件的处理结果。'
      }
    }
  } finally {
    uploadingId.value = ''
    importing.value = false
  }
  const saved = batch[0]?.reportId
  if (props.single && props.institution === institution && saved) emit('submitted', saved)
}

/**
 * 用途 把队列匹配、审批及处理进度转换成界面状态文案。
 * 参数 row 为当前行。
 * 返回值 与颜色标记配套的状态说明。
 */
function rowStatus(row: ImportRow) {
  if (row.reportId) return regulatorUpload.value ? '已保存草稿' : '已提交初审'
  if (uploadingId.value === row.id) return '正在上传'
  switch (row.match?.state) {
    case 'matched': {
      const status = regulatorUpload.value ? '备案已通过' : '实施已通过'
      if (!row.checked) return status
      return status + (row.manual ? ' · 已确认' : ' · 已预选')
    }
    case 'not_approved': return implementationStatuses[row.match.planStatus as ImplementationStatus] ?? '实施未通过'
    case 'unmatched': return regulatorUpload.value ? '未匹配已通过备案' : '未匹配实施报备'
    case 'ambiguous': return '存在多条同名有效备案'
    case 'invalid_name': return '文件名格式不符'
    default: return matching.value ? '正在匹配' : '待检索'
  }
}

watch(() => props.institution, () => {
  matchingRequest?.abort()
  matchingRequest = undefined
  matching.value = false
  closeSearch()
  rows.value = []
  assessmentPerson.value = ''
  notice.value = error.value = ''
})
</script>

<template>
  <div class="report-import">
    <section v-if="single && institution" class="panel import-person" aria-label="基本信息">
      <p class="field"><span>测评机构</span><strong>{{ institution }}</strong></p>
      <DirectoryPicker v-model="assessmentPerson" kind="person" label="测评人员（选填）" select-id="new-report-assessment-person"
        :institution="institution"
        :disabled="busy" />
    </section>
    <section class="panel import-upload" aria-label="上传测评报告" @dragover.prevent
      @drop.prevent="addFiles(Array.from($event.dataTransfer?.files ?? []))">
      <Upload :size="23" aria-hidden="true" />
      <div>
        <h2>{{ regulatorUpload ? '报告文件' : single ? '上传报告文件' : '批量上传报告' }}</h2>
        <p class="muted">选择或拖入 PDF、DOCX 文件，按「单位名称+系统名称」命名，使用半角 +。</p>
      </div>
      <input ref="fileInput" type="file" accept=".pdf,.docx" :multiple="!single"
        hidden @change="selectFiles" />
      <button type="button" class="button primary" :disabled="busy" @click="openFiles()">选择报告</button>
    </section>
    <p v-if="error" class="form-message error-message" role="alert">{{ error }}</p>
    <p v-if="notice" class="form-message success-message" role="status">{{ notice }}</p>
    <template v-if="rows.length">
      <div class="import-heading"><h2>{{ regulatorUpload ? '备案' : '实施' }}匹配结果</h2><span class="muted">{{ rows.length }} 份文件 · {{ ready.length }} 份可上传</span></div>
      <div class="table-wrap v2-list-table">
        <table class="data-table">
          <thead><tr><th scope="col">选择</th><th scope="col">报告文件</th>
            <th scope="col">{{ regulatorUpload ? '已通过备案' : '最新实施计划' }}</th><th scope="col">操作</th></tr></thead>
          <tbody>
            <tr v-for="row in rows" :key="row.id" :class="{ 'import-ready': row.checked && row.match?.state === 'matched' }">
              <td><input v-model="row.checked" type="checkbox" :aria-label="'选择 ' + row.file.name"
                :disabled="busy || Boolean(row.reportId) || row.replaceFile || row.match?.state !== 'matched'" /></td>
              <td class="import-file"><FileText :size="15" aria-hidden="true" /> <strong>{{ row.file.name }}</strong>
                <small v-if="row.error" class="import-error" role="alert">{{ row.error }}</small></td>
              <td><span class="status-badge" :class="businessBadge(row.reportId || row.match?.state === 'matched' ? 'approved' : row.match?.planStatus ?? 'draft')">
                <span aria-hidden="true"></span>{{ rowStatus(row) }}</span>
                <small v-if="row.match?.filingNumber" class="muted import-plan">
                  {{ row.match.filingNumber }}
                  <template v-if="row.match.implementationId"> · {{ row.match.plannedStart }} 至 {{ row.match.plannedEnd }}</template>
                  <template v-else-if="row.match.assessmentOrg"> · {{ row.match.assessmentOrg }}</template>
                </small></td>
              <td class="import-row-actions">
                <RouterLink v-if="row.reportId" class="text-action"
                  :to="{ path: reportBase + '/' + row.reportId + (regulatorUpload ? '/edit' : ''), query: reportScope }">
                  {{ regulatorUpload ? '编辑草稿' : '查看报告' }}
                </RouterLink>
                <button v-else-if="row.match?.state === 'invalid_name' || row.replaceFile"
                  type="button" class="text-action" :disabled="busy" @click="openFiles(row.id)">替换文件</button>
                <button v-else type="button" class="text-action" :disabled="busy" @click="openSearch(row)">重新检索</button>
                <button type="button" class="text-action" :disabled="busy" @click="remove(row)">移除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div class="import-heading import-footer">
        <span class="muted" role="status">已选 {{ chosen.length }} 份</span>
        <button type="button" class="button primary" :disabled="busy || !chosen.length" @click="importSelected">
          {{ importing ? '正在上传…' : regulatorUpload ? '上传并保存草稿' : '上传并提交初审' }}
        </button>
      </div>
    </template>
    <section v-if="target" class="panel import-lookup" aria-labelledby="report-import-search-title">
      <div class="import-heading"><div><h2 id="report-import-search-title">重新检索{{ targetLabel }}</h2>
        <p class="muted">{{ target.file.name }}</p></div>
        <button type="button" class="button neutral" @click="closeSearch">关闭</button>
      </div>
      <form class="v2-toolbar-row" @submit.prevent="search">
        <label class="field filter-keyword"><span>单位名称、系统名称、备案编号或{{ regulatorUpload ? '备案' : '实施记录' }} ID</span>
          <input v-model="searchValue" type="search" maxlength="200" /></label>
        <button type="submit" class="button primary" :disabled="searching"><Search :size="16" aria-hidden="true" /> 检索</button>
      </form>
      <p v-if="searching" class="muted" role="status">正在检索…</p>
      <p v-else-if="searchError" class="form-message error-message" role="alert">{{ searchError }}</p>
      <template v-else-if="candidate">
        <div v-if="candidate.filingId || candidate.implementationId" class="import-heading">
          <div><strong>{{ candidate.filingNumber }}</strong>
            <p v-if="candidate.implementationId" class="muted">{{ candidate.plannedStart }} 至 {{ candidate.plannedEnd }} · {{ implementationStatuses[candidate.planStatus as ImplementationStatus] }}</p>
            <p v-else-if="candidate.assessmentOrg" class="muted">{{ candidate.assessmentOrg }}</p>
          </div>
          <button type="button" class="button primary" :disabled="candidate.state !== 'matched'" @click="useCandidate">确认关联</button>
        </div>
        <p v-else-if="candidate.state === 'ambiguous'" class="muted">存在多条同名有效备案，无法确认关联。</p>
        <p v-else class="muted">未找到符合文件名和检索条件的{{ regulatorUpload ? '已通过备案' : '实施计划' }}。</p>
      </template>
    </section>
  </div>
</template>

<style scoped>
.report-import { display: grid; gap: 12px; }
.import-person { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 14rem), 1fr)); gap: 16px; padding: 16px; }
.import-person > p { margin: 0; align-content: start; }
.import-upload { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; padding: 16px; border-style: dashed; }
.import-upload div { flex: 1 1 260px; }
.import-heading { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px 16px; }
.import-heading h2, .import-upload h2 { margin: 0; font-size: 1rem; }
.import-upload p, .import-heading p { margin: 4px 0 0; }
.import-file { overflow-wrap: anywhere; }
.import-file svg { vertical-align: text-bottom; }
.import-plan, .import-error { display: block; margin-top: 4px; }
.import-error { color: #953f41; }
.import-ready { background: #e3f3e94d; }
.import-row-actions { white-space: nowrap; }
.import-row-actions > * + * { margin-inline-start: 10px; }
.import-lookup { display: grid; gap: 12px; padding: 16px; }
.data-table input[type='checkbox'] { width: 16px; min-height: 0; height: 16px; padding: 0; }
</style>
