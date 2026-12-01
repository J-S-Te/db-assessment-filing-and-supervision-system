<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ArrowLeft, Upload } from '@lucide/vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText, params } from '../lib/api'
import { levels, type CaseMutation } from '../lib/domain'
import { filingDocumentLabel } from '../lib/materialIssues'
import { queryValue } from '../lib/paging'
import { createRequestId } from '../lib/requestId'

const route = useRoute()
const router = useRouter()
const organization = computed(() => queryValue(route.query.organization).trim())
const listPath = '/operator/filings'
const backLink = computed(() => ({ path: listPath, query: { organization: organization.value || undefined } }))
const systemName = ref('')
const level = ref('')
const filingDocument = ref<File>()
const uploading = ref(false)
const error = ref('')
let requestId = ''

watch([systemName, level, filingDocument, organization], () => {
  requestId = ''
  error.value = ''
})

/**
 * 用途 保存本次选择的原件，使修改文件后的上传获得新的请求标识。
 * 参数 event 为文件选择控件触发的 change 事件。
 * 返回值 无。
 */
function selectDocument(event: Event) {
  filingDocument.value = (event.currentTarget as HTMLInputElement).files?.[0]
}

/**
 * 用途 将系统名称、拟定级与备案文档一次送审，并打开办件详情。
 * 参数 无，使用当前运营单位及表单输入。
 * 返回值 送审与页面跳转任务。
 */
async function submit() {
  if (uploading.value || !organization.value) return
  const file = filingDocument.value
  if (!systemName.value.trim() || !Object.hasOwn(levels, level.value)) {
    error.value = '请填写系统名称并选择拟定级。'
    return
  }
  if (!file || !file.size || !/\.(pdf|docx?)$/i.test(file.name)) {
    error.value = '请选择非空的 PDF、DOC 或 DOCX 文件。'
    return
  }
  if (file.size > 20 * 1024 * 1024) {
    error.value = '备案文档不能超过 20 MB。'
    return
  }
  const scope = organization.value
  requestId ||= createRequestId()
  const body = new FormData()
  body.append('requestId', requestId)
  body.append('systemName', systemName.value.trim())
  body.append('level', level.value)
  body.append('file', file)
  uploading.value = true
  error.value = ''
  try {
    const item = await api<CaseMutation>(listPath + '/submissions' + params({ organization: scope }), {
      method: 'POST',
      body,
    })
    if (route.path === listPath + '/new' && organization.value === scope) {
      await router.replace({
        path: listPath + '/' + encodeURIComponent(item.id),
        query: { organization: scope },
      })
    }
  } catch (failure) {
    if (organization.value === scope) error.value = errorText(failure)
  } finally {
    uploading.value = false
  }
}
</script>

<template>
  <section class="form-page" aria-labelledby="new-operator-filing-title">
    <RouterLink class="back-link" :to="backLink">
      <ArrowLeft :size="16" aria-hidden="true" />返回列表
    </RouterLink>
    <header class="page-header"><div><h1 id="new-operator-filing-title">新建备案</h1></div></header>
    <p v-if="!organization" class="form-message warning-message">请先在我的备案办理中选择所属单位。</p>
    <form v-else class="panel form-panel" @submit.prevent="submit">
      <h2>基本信息</h2>
      <fieldset class="form-grid" :disabled="uploading">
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
      </fieldset>
      <label class="field document-field">
        <span>{{ filingDocumentLabel }} <span aria-hidden="true">*</span></span>
        <input type="file" accept=".pdf,.doc,.docx" aria-describedby="operator-filing-document-hint"
          required :disabled="uploading" @change="selectDocument">
        <small id="operator-filing-document-hint" class="muted">支持 PDF、DOC、DOCX，最多 20 MB。</small>
      </label>
      <p v-if="error" role="alert" class="form-message error-message">{{ error }}</p>
      <div class="form-actions">
        <RouterLink v-if="!uploading" class="button neutral" :to="backLink">取消</RouterLink>
        <button class="button primary" type="submit" :disabled="uploading">
          <Upload :size="16" aria-hidden="true" />{{ uploading ? '上传中…' : '直接上传' }}
        </button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.document-field {
  margin-block-start: 16px;
}
</style>
