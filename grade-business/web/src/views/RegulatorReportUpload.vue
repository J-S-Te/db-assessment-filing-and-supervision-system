<script setup lang="ts">
import ReportBatchUpload from '../components/ReportBatchUpload.vue'
</script>

<template>
  <section class="v2-list" aria-labelledby="report-import-title">
    <RouterLink class="back-link" to="/reports">‹ 返回测评管理</RouterLink>
    <header class="v2-page-head"><h1 id="report-import-title">批量上传测评报告</h1></header>
    <ReportBatchUpload />
  </section>
</template>
