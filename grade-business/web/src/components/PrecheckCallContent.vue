<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { api, errorText, isAbort } from '../lib/api'
import { downloadText, safeDownloadPart } from '../lib/download'
import type { PrecheckCallContent } from '../lib/domain'

const props = defineProps<{ endpoint?: string; callId?: string; stage?: string }>()
const detail = ref<PrecheckCallContent>()
const failure = ref('')
const controller = new AbortController()
const labels: Record<string, string> = {
  system: '系统提示词',
  user: '送审指令与材料片段',
  assistant: '随请求发送的历史回复',
}

/**
 * 用途 展开单次调用时读取实际收发文本。
 * 参数 无。
 * 返回值 完成异步读取后更新当前正文或读取失败提示。
 */
async function read() {
  if (!props.endpoint) return
  failure.value = ''
  try {
    const result = await api<PrecheckCallContent>(props.endpoint, { signal: controller.signal })
    if (!controller.signal.aborted) detail.value = result
  } catch (error) {
    if (!controller.signal.aborted && !isAbort(error)) failure.value = errorText(error)
  }
}

/**
 * 用途 下载本次 AI 调用的脱敏请求、回执和校验信息。
 * 参数 无。
 * 返回值 无。
 */
function downloadContent() {
  if (!detail.value) return
  const payload = { callId: props.callId, stage: props.stage, ...detail.value }
  downloadText(
    `precheck-call-${safeDownloadPart(props.callId ?? 'call')}.json`,
    JSON.stringify(payload, null, 2),
  )
}

void read()
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <section class="call-content" aria-label="本次调用正文">
    <p v-if="!endpoint">该次调用未留存正文。</p>
    <p v-else-if="failure" role="alert">
      {{ failure }}
      <button type="button" class="text-action" @click="read">重新读取正文</button>
    </p>
    <p v-else-if="!detail" role="status">正在读取该次调用正文…</p>
    <template v-else>
      <div class="call-content-heading">
        <h5>调用正文</h5>
        <!-- 暂时关闭下载调用正文
        <button type="button" class="text-action" @click="downloadContent">下载调用正文</button>
        -->
      </div>
      <h5>发给 AI 的脱敏文本</h5>
      <div v-for="(message, index) in detail.content.request" :key="index">
        <p>{{ labels[message.role] ?? message.role }}</p>
        <pre tabindex="0">{{ message.text }}</pre>
      </div>
      <p v-if="detail.content.imagesOmitted">图像已省略。</p>
      <p v-if="detail.content.requestTruncated">请求正文超过留存上限，已截取。</p>
      <h5>AI 返回的正文</h5>
      <pre v-if="detail.content.response" tabindex="0">{{ detail.content.response }}</pre>
      <p v-else>本次未取得可展示的模型正文。</p>
      <p v-if="detail.content.responseTruncated">返回正文超过留存上限，已截取。</p>
      <p v-if="detail.validationReason">校验原因 {{ detail.validationReason }}</p>
    </template>
  </section>
</template>

<style scoped>
.call-content { display: grid; gap: .35rem; min-inline-size: 0; }
.call-content :is(h5, p) { margin: 0; }
.call-content h5 { font-size: .875rem; }
.call-content-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
.call-content pre {
  margin: .25rem 0;
  max-block-size: 18rem;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  border: 1px solid var(--line, #d8e3ed);
  border-radius: 6px;
  padding: .5rem;
  background: var(--surface-secondary, #f6f8fa);
}
</style>
