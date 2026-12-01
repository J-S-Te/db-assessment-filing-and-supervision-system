<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft } from '@lucide/vue'
import ReportBatchUpload from '../components/ReportBatchUpload.vue'
import { queryValue } from '../lib/paging'

const route = useRoute()
const router = useRouter()
const institution = computed(() => queryValue(route.query.institution).trim())
const scopeQuery = computed(() => ({ institution: institution.value || undefined }))

/**
 * 用途 打开刚提交初审的单份报告。
 * 参数 id 为服务端确认的新报告标识。
 * 返回值 跳转至报告详情的任务。
 */
function openReport(id: string) {
  return router.push({ path: '/institution/reports/' + encodeURIComponent(id), query: scopeQuery.value })
}
</script>

<template>
  <section class="form-page" aria-labelledby="new-report-title">
    <RouterLink class="back-link" :to="{ path: '/institution/reports', query: scopeQuery }">
      <ArrowLeft :size="16" aria-hidden="true" />返回报告列表
    </RouterLink>
    <header class="page-header">
      <div>
        <h1 id="new-report-title">新建测评报告</h1>
        <p>实施计划匹配通过后，上传报告原件并提交初审。</p>
      </div>
    </header>
    <ReportBatchUpload v-if="institution" :key="institution" :institution="institution" single
      @submitted="openReport" />
    <p v-else class="form-message warning-message" role="alert">请先在机构报送页选择测评机构。</p>
  </section>
</template>
