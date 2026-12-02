<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { ArrowLeft, Upload } from '@lucide/vue'
import { useRoute, useRouter } from 'vue-router'
import { api, ApiError, errorText, params } from '../lib/api'
import { levels, type CaseMutation } from '../lib/domain'
import {
  filingSubmissionBody, filingSubmissionMaterials, prepareFilingSubmission, saveOperatorFilingDraft,
  selectFilingSubmissionFile,
  type FilingSubmissionFiles, type FilingSubmissionMaterial,
} from '../lib/filingSubmission'
import { queryValue } from '../lib/paging'
import { createRequestId } from '../lib/requestId'
import { businessScopes, type BusinessAudience } from '../lib/scopedBusiness'

const props = defineProps<{ audience: BusinessAudience }>()
const route = useRoute()
const router = useRouter()
const institutional = computed(() => props.audience === 'institution')
const scopeKey = computed(() => businessScopes[props.audience].key)
const scope = computed(() => queryValue(route.query[scopeKey.value]).trim())
const scopeQuery = computed(() => ({ [scopeKey.value]: scope.value || undefined }))
const listPath = computed(() => '/' + props.audience + '/filings')
const backLink = computed(() => ({ path: listPath.value, query: scopeQuery.value }))
const draftLink = computed(() => ({ path: '/institution/filings/new/draft', query: scopeQuery.value }))
const systemName = ref('')
const level = ref('')
const organizationName = ref('')
const materialKind = ref<FilingSubmissionMaterial>('filingForm')
const files = shallowRef<FilingSubmissionFiles>({})
const operation = ref<'upload' | 'draft'>()
const busy = computed(() => operation.value !== undefined)
const fileError = ref('')
const submitError = ref('')
const showDraftFallback = ref(false)
let requestId = ''

const ready = computed(() => prepareFilingSubmission({
  systemName: systemName.value,
  level: level.value,
  organizationName: institutional.value ? organizationName.value : undefined,
}, files.value))

watch([() => systemName.value.trim(), level, () => organizationName.value.trim(), files], () => {
  requestId = ''
  submitError.value = ''
  showDraftFallback.value = false
}, { flush: 'sync' })

watch([() => props.audience, scope], () => {
  systemName.value = ''
  level.value = ''
  organizationName.value = ''
  materialKind.value = 'filingForm'
  files.value = {}
  fileError.value = ''
}, { flush: 'sync' })

/**
 * 用途 记录当前类别的有效原件，并允许下次重新选择同一个本地文件。
 * 参数 event 为文件控件的选择事件。
 * 返回值 无，取消或选择无效文件时保留前一次选择。
 */
function selectDocument(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const selected = input.files?.[0]
  input.value = ''
  if (busy.value || !selected) return
  const result = selectFilingSubmissionFile(files.value, materialKind.value, selected)
  const existing = files.value[materialKind.value]
  files.value = result.files
  fileError.value = result.error ? result.error + (existing ? '此前所选文件仍保留。' : '') : ''
}

/**
 * 用途 一次上传两份备案原件并送审，成功后打开相同办理范围内的详情。
 * 参数 无，使用当前表单、材料及办理端范围。
 * 返回值 本次提交及跳转任务，接口失败时保留当前输入供重试。
 */
async function submit() {
  const submission = ready.value
  if (busy.value || !scope.value || !submission) return
  const sourceRoute = route.fullPath
  const list = listPath.value
  const query = scopeQuery.value
  requestId ||= createRequestId()
  operation.value = 'upload'
  submitError.value = ''
  showDraftFallback.value = false
  try {
    const item = await api<CaseMutation>(list + '/submissions' + params(query), {
      method: 'POST',
      body: filingSubmissionBody(submission, requestId),
    })
    if (route.fullPath === sourceRoute) {
      await router.replace({ path: list + '/' + encodeURIComponent(item.id), query })
    }
  } catch (failure) {
    if (route.fullPath === sourceRoute) {
      submitError.value = errorText(failure)
      showDraftFallback.value = failure instanceof ApiError &&
        failure.code === 'configured_material_required'
    }
  } finally {
    operation.value = undefined
  }
}

/**
 * 用途 在确认需要补件时保存运营者草稿，并进入当前单位的备案详情。
 * 参数 无，使用当前系统名称、拟定级及运营单位范围。
 * 返回值 保存草稿及跳转任务，失败时保留原件和草稿办理入口。
 */
async function saveDraft() {
  const submission = ready.value
  const organization = scope.value
  if (busy.value || institutional.value || !showDraftFallback.value || !submission || !organization) return
  const sourceRoute = route.fullPath
  const list = listPath.value
  operation.value = 'draft'
  submitError.value = ''
  try {
    const item = await saveOperatorFilingDraft(organization, submission)
    if (route.fullPath === sourceRoute) {
      await router.replace({ path: list + '/' + encodeURIComponent(item.id), query: { organization } })
    }
  } catch (failure) {
    if (route.fullPath === sourceRoute) submitError.value = errorText(failure)
  } finally {
    operation.value = undefined
  }
}
</script>

<template>
  <section class="form-page" aria-labelledby="new-filing-title">
    <RouterLink class="back-link" :to="backLink">
      <ArrowLeft :size="16" aria-hidden="true" />返回列表
    </RouterLink>
    <header class="page-header"><div><h1 id="new-filing-title">新建备案</h1></div></header>
    <p v-if="!scope" class="form-message warning-message">
      {{ institutional ? '请先在机构报送页选择测评机构。' : '请先在我的备案办理中选择所属单位。' }}
    </p>
    <form v-else class="panel form-panel" :aria-busy="busy" @submit.prevent="submit">
      <h2>基本信息</h2>
      <fieldset class="form-grid" :disabled="busy">
        <label class="field">
          <span>系统名称 <span aria-hidden="true">*</span></span>
          <input v-model="systemName" maxlength="200" required placeholder="请输入系统名称">
        </label>
        <label class="field">
          <span>拟定级 <span aria-hidden="true">*</span></span>
          <select v-model="level" required>
            <option value="" disabled>请选择拟定等级</option>
            <option v-for="(label, value) in levels" :key="value" :value="value">{{ label }}</option>
          </select>
        </label>
        <label v-if="institutional" class="field wide">
          <span>所属单位 <span aria-hidden="true">*</span></span>
          <input v-model="organizationName" maxlength="200" required placeholder="请输入备案单位全称">
        </label>
      </fieldset>

      <div class="material-fields">
        <h2 id="filing-materials-title">备案材料</h2>
        <fieldset class="form-grid" aria-labelledby="filing-materials-title" :disabled="busy">
          <label class="field">
            <span>材料类型</span>
            <select v-model="materialKind" @change="fileError = ''">
              <option v-for="(label, value) in filingSubmissionMaterials" :key="value" :value="value">{{ label }}</option>
            </select>
          </label>
          <label class="field">
            <span>选择文件</span>
            <input type="file" accept=".pdf,.doc,.docx" aria-describedby="filing-material-hint" @change="selectDocument">
          </label>
        </fieldset>
        <p id="filing-material-hint" class="muted">
          两类材料各需一份。支持 PDF、DOC、DOCX，每份最多 20 MiB。同类重新选择可替换已选文件。
        </p>
        <dl class="selected-materials" aria-live="polite">
          <div v-for="(label, value) in filingSubmissionMaterials" :key="value">
            <dt>{{ label }}</dt>
            <dd v-if="files[value]">{{ files[value]?.name }} <small class="muted">待上传</small></dd>
            <dd v-else class="muted">未选择</dd>
          </div>
        </dl>
      </div>

      <p v-if="fileError" role="alert" class="form-message error-message">{{ fileError }}</p>
      <p v-if="submitError" role="alert" class="form-message error-message">{{ submitError }}</p>
      <p v-if="showDraftFallback" class="form-message warning-message">
        可先保存草稿，再在详情重新添加备案表、定级报告，并按提示补齐所需材料后提交审核。
      </p>
      <div class="form-actions">
        <RouterLink v-if="institutional && !busy" class="text-action" :to="draftLink">草稿办理</RouterLink>
        <button v-if="!institutional && showDraftFallback" class="button neutral" type="button"
          :disabled="busy" @click="saveDraft">{{ operation === 'draft' ? '保存中…' : '保存草稿，前往补件' }}</button>
        <RouterLink v-if="!busy" class="button neutral" :to="backLink">取消</RouterLink>
        <button class="button primary" type="submit" :disabled="busy || !ready">
          <Upload :size="16" aria-hidden="true" />{{ operation === 'upload' ? '上传中…' : '直接上传' }}
        </button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.material-fields { margin-block-start: 22px; }
.material-fields > p { margin-block: 10px; }
.selected-materials { display: grid; gap: 7px; margin: 0; }
.selected-materials > div { display: grid; grid-template-columns: 6em minmax(0, 1fr); gap: 8px; }
.selected-materials dt { font-weight: 600; }
.selected-materials dd { margin: 0; overflow-wrap: anywhere; }
.selected-materials small { margin-inline-start: 6px; }
</style>
