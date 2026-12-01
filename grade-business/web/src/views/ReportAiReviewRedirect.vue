<script setup lang="ts">
import { onMounted } from 'vue'

const props = defineProps<{ id: string }>()

/**
 * 用途 把旧的 Vue 审阅入口转到审核工作台的「问题与证据」，该页由平台会话网关独立提供。
 * 参数 无，报告标识来自路由参数。
 * 返回值 无。
 */
onMounted(() => {
  window.location.replace('/review/#issues?report=' + encodeURIComponent(props.id))
})
</script>

<template>
  <p class="hint-row" role="status">正在进入问题与证据…</p>
</template>
