<script setup lang="ts">
import { computed } from 'vue'
import { filingAuditScopeLabels } from '../lib/domain'
import type { FilingRuleEvidence } from '../lib/domain'

const props = defineProps<{
  evidence: FilingRuleEvidence
  paragraph?: string
  active?: boolean
  unavailable?: boolean
  accessible?: boolean
  label?: string
  reviewRange?: boolean
  showExcerpt?: boolean
}>()
const emit = defineEmits<{ select: [] }>()
const attachment = computed(() => props.evidence.fileName ||
  (props.evidence.scopeId && filingAuditScopeLabels[props.evidence.scopeId]) || props.label || '备案原件')
const position = computed(() => {
  const { location, kind, wordAnchor, pdfAnchor } = props.evidence
  if (kind && kind !== 'text') return location || '图像'
  const paragraph = wordAnchor?.paragraph ?? location.match(/^第\s*(\d+)\s*段/)?.[1]
  if (paragraph) return `第${paragraph}段`
  if (pdfAnchor?.page) return `第${pdfAnchor.page}页`
  return location || (props.reviewRange ? '打开原件' : '位置待确认')
})
const anchorRole = computed(() => props.evidence.anchorRole === 'source' ? '备案表依据' :
  props.evidence.anchorRole === 'target' ? '定级报告对照依据' : '')
const tooltip = computed(() => [...new Set([attachment.value, anchorRole.value, props.label, props.evidence.location || position.value,
  props.evidence.quote || props.evidence.previewText].filter(Boolean))].join('\n'))
</script>

<template>
  <button type="button" class="evidence-button" :data-review-citation="paragraph" :aria-pressed="Boolean(active)"
    :data-current-citation="active ? '' : undefined" :disabled="!evidence.attachmentId || accessible === false"
    :title="tooltip" @click="emit('select')">
    <span class="citation-label">{{ attachment }} · {{ position }}</span>
    <span v-if="anchorRole" class="citation-quote">{{ anchorRole }}</span>
    <span v-if="evidence.quote && !reviewRange" class="citation-quote">{{ evidence.quote }}</span>
  </button>
  <details v-if="showExcerpt && (evidence.quote || evidence.previewText)" class="citation-excerpt">
    <summary>{{ evidence.quote ? '原文摘录' : '查阅摘录' }}</summary>
    <blockquote>{{ evidence.quote || evidence.previewText }}</blockquote>
  </details>
  <small v-if="active && unavailable" class="muted" role="status">这处原文暂时无法定位，请核对预审记录。</small>
</template>

<style scoped>
.evidence-button {
  position: relative;
  display: inline-block;
  max-width: 100%;
  min-height: 28px;
  padding: .2rem .5rem;
  text-align: start;
  font-size: .83rem;
  color: var(--review-accent, #274b79);
  background: #f3f7fc;
  border: 1px solid #e0e9f3;
  border-radius: 5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: middle;
}
.citation-quote { position: absolute; inset: 0 auto auto 0; width: 1px; height: 1px;
  overflow: hidden; clip-path: inset(50%); }
.citation-excerpt { margin: .2rem 0 .35rem; font-size: .83rem; }
.citation-excerpt summary { cursor: pointer; color: var(--review-accent, #274b79); }
.citation-excerpt blockquote { margin: .2rem 0 0; padding: .3rem .5rem; border-inline-start: 2px solid #c8d9ec; }
.evidence-button:hover, .evidence-button[aria-pressed='true'] { background: #eaf2ff; border-color: #7fa9e8; }
</style>
