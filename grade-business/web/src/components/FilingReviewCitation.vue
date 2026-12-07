<script setup lang="ts">
import { Quote } from '@lucide/vue'
import { filingAuditScopeLabels } from '../lib/domain'
import type { FilingRuleEvidence } from '../lib/domain'

defineProps<{
  evidence: FilingRuleEvidence
  paragraph?: string
  active?: boolean
  unavailable?: boolean
  accessible?: boolean
  label?: string
  reviewRange?: boolean
}>()
const emit = defineEmits<{ select: [] }>()
</script>

<template>
  <button type="button" class="evidence-button" :data-review-citation="paragraph" :aria-pressed="Boolean(active)"
    :data-current-citation="active ? '' : undefined" :disabled="!evidence.attachmentId || accessible === false" @click="emit('select')">
    <strong><Quote :size="14" aria-hidden="true" />{{ [reviewRange && '复核范围', label,
      evidence.scopeId && filingAuditScopeLabels[evidence.scopeId],
      evidence.location || (reviewRange ? '打开原件' : '原件位置待确认')].filter(Boolean).join(' · ') }}</strong>
    <span v-if="evidence.fileName" class="citation-file">{{ evidence.fileName }}</span>
    <span v-if="evidence.quote && !reviewRange">{{ evidence.quote }}</span>
  </button>
  <small v-if="active && unavailable" class="muted" role="status">这处原文暂时无法定位，请核对预审记录。</small>
</template>

<style scoped>
.evidence-button {
  display: grid;
  width: 100%;
  gap: .2rem;
  padding: .45rem .6rem;
  text-align: start;
  color: #274b79;
  background: #f3f7fc;
  border: 1px solid #e0e9f3;
  border-radius: 7px;
  overflow-wrap: anywhere;
}
.evidence-button strong { font-size: .86rem; }
.evidence-button svg { vertical-align: -.16em; margin-inline-end: .3rem; }
.evidence-button span { color: var(--muted, #41576a); }
.citation-file { font-size: .8rem; }
.evidence-button:hover, .evidence-button[aria-pressed='true'] { background: #eaf2ff; border-color: #7fa9e8; }
</style>
