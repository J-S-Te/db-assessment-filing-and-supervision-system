<script setup lang="ts">
import { computed } from 'vue'
import { filingReviewMessage } from '../lib/filingReviewMessage'

const props = defineProps<{ message: string; status: Parameters<typeof filingReviewMessage>[1] }>()
const review = computed(() => filingReviewMessage(props.message, props.status))
</script>

<template>
  <div v-if="message.trim()" class="review-message">
    <ol v-if="review.numbered && review.points.length" class="message-points message-issues" aria-label="审核问题">
      <li v-for="point in review.points" :key="point">{{ point }}</li>
    </ol>
    <p v-else-if="review.points.length" class="message-conclusion">{{ review.points.join('。') }}</p>
    <div v-if="review.advice.length" class="message-advice">
      <strong>怎么处理</strong>
      <ul class="message-points">
        <li v-for="(point, index) in review.advice" :key="index">{{ point }}</li>
      </ul>
    </div>
    <details v-if="review.expandable" class="message-details">
      <summary>查看原审核说明</summary>
      <p>{{ message }}</p>
    </details>
  </div>
</template>

<style scoped>
.review-message { display: grid; gap: .45rem; margin-block-start: .45rem; line-height: 1.55; }
.message-points { display: grid; gap: .25rem; margin: 0; padding-inline-start: 1.15rem; }
.message-points li { overflow-wrap: anywhere; }
.message-points li::marker { color: #527ba9; }
.message-issues { padding-inline-start: 1.75rem; }
.message-issues li::marker { content: counter(list-item) "、"; font-weight: 600; }
.message-conclusion { margin: 0; overflow-wrap: anywhere; }
.message-advice { display: grid; gap: .2rem; padding: .45rem .6rem; border-radius: 6px; background: #f2f6fb; }
.message-advice > strong { font-size: .875rem; color: #264668; }
.message-details { font-size: .875rem; }
.message-details summary { width: fit-content; color: #254f92; cursor: pointer; }
.message-details p { margin-block: .35rem 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
