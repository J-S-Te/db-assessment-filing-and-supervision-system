<script setup lang="ts">
import { computed, ref } from 'vue'
import { Download } from '@lucide/vue'
import { buildFilingCorrectionNotice, filingCorrectionNoticeEntries } from '../lib/filingCorrectionNotice'
import type { filingReviewPublication } from '../lib/filingReviewExport'

const props = defineProps<{
  title: string
  revision: number
  publication: ReturnType<typeof filingReviewPublication>
  disabled: boolean
  canPrepare: boolean
}>()
const emit = defineEmits<{ prepare: [comment: string] }>()
const selected = ref(new Set<string>())
const generated = ref(false)
const feedback = ref('')
const failed = ref(false)
const entries = computed(() => filingCorrectionNoticeEntries(props.publication))
const selectedCount = computed(() => entries.value.pending.filter(item => selected.value.has(item.id)).length)
const notice = computed(() => buildFilingCorrectionNotice(props, entries.value, selected.value))

/**
 * 用途 下载或复制当前整案的材料补正通知。
 * 参数 destination 为下载 Markdown 或复制到剪贴板。
 * 返回值 执行完毕的异步任务及界面反馈。
 */
async function deliver(destination: 'download' | 'clipboard') {
  if (props.disabled || !notice.value) return
  const file = notice.value
  feedback.value = ''
  failed.value = false
  try {
    if (destination === 'clipboard') {
      await navigator.clipboard.writeText(file.text)
      feedback.value = '已复制补正通知。'
      return
    }
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([file.text], { type: 'text/markdown;charset=utf-8' }))
    link.href = url
    link.download = file.fileName
    window.setTimeout(() => URL.revokeObjectURL(url), 30000)
    link.click()
  } catch {
    failed.value = true
    feedback.value = destination === 'clipboard' ? '无法复制通知，可下载 Markdown。' : '下载补正通知失败，请重试。'
  }
}
</script>

<template>
  <details class="correction-notice">
    <summary>补正告知单 <span class="muted">{{ entries.defects.length }} 条明确缺陷 · {{ selectedCount }} 条已选待核</span></summary>
    <fieldset v-if="entries.pending.length" :disabled="disabled">
      <legend>选择需补充核实的事项</legend>
      <label v-for="item in entries.pending" :key="item.id">
        <input v-model="selected" type="checkbox" :value="item.id" />
        <span>{{ item.title }} · {{ item.message }}</span>
      </label>
    </fieldset>
    <p v-if="!notice" class="muted">暂无可编入通知的事项。</p>
    <textarea v-if="generated && notice" class="correction-preview" :value="notice.text" readonly rows="5"
      aria-label="补正告知单预览" />
    <div class="correction-actions">
      <button type="button" class="button neutral small" :disabled="disabled || !notice" @click="generated = true">
        生成补正告知单
      </button>
      <template v-if="generated">
        <button type="button" class="button neutral small" :disabled="disabled || !notice" @click="deliver('download')">
          <Download :size="15" aria-hidden="true" />下载 Markdown
        </button>
        <button type="button" class="button neutral small" :disabled="disabled || !notice" @click="deliver('clipboard')">
          复制补正告知单
        </button>
        <button v-if="canPrepare" type="button" class="button neutral small" :disabled="disabled || !notice"
          @click="notice && emit('prepare', notice.comment)">填入退回补正</button>
      </template>
    </div>
    <p v-if="feedback" :role="failed ? 'alert' : 'status'" class="form-message"
      :class="failed ? 'error-message' : 'success-message'">{{ feedback }}</p>
  </details>
</template>

<style scoped>
.correction-notice { min-width: 0; padding: .75rem 1rem; border: 1px solid var(--review-border);
  border-radius: 10px; background: var(--surface, #fff); overflow-wrap: anywhere; }
.correction-notice summary { cursor: pointer; font-weight: 600; }
.correction-notice summary .muted { margin-inline-start: .4rem; font-weight: 400; font-size: .85rem; }
.correction-notice fieldset { display: grid; gap: .45rem; min-width: 0; max-height: 14rem; overflow-y: auto;
  margin: .65rem 0 0; padding: .55rem .7rem; border: 1px solid var(--review-border); border-radius: 6px; }
.correction-notice label { display: flex; align-items: baseline; gap: .4rem; }
.correction-actions { display: flex; flex-wrap: wrap; gap: .4rem; margin-block-start: .65rem; }
.correction-preview { box-sizing: border-box; width: 100%; margin-block-start: .65rem; }
.correction-notice p { margin: .5rem 0 0; }
</style>
