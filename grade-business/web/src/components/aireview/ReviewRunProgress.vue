<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Activity, Check, ChevronDown, Circle, CircleAlert } from '@lucide/vue'
import { reviewStages, runLabels, type ReviewRun } from '../../lib/reportAiReview'

const props = defineProps<{ run: ReviewRun; retrying: boolean }>()
const stages = computed(() => reviewStages(props.run))
const liveSeconds = ref<number>()
const completed = computed(() => ['COMPLETED', 'COMPLETED_WITH_GAPS'].includes(props.run.status))
const batch = computed(() => props.run.status === 'PARSING' ? props.run.progress?.parserBatch : undefined)
const detail = computed(() => !completed.value ? props.run.progress?.detail : undefined)
const pendingBatch = computed(() => batch.value && batch.value.done < batch.value.total ? batch.value : undefined)
const stageLabels = { done: '已完成', running: '进行中', stopped: '已停止', waiting: '未开始', unknown: '未记录' } as const
const stageIcons = { done: Check, running: Activity, stopped: CircleAlert, waiting: Circle, unknown: Circle }

watch(() => [props.run, props.retrying] as const, ([run, retrying], previous, onCleanup) => {
  const previousRun = previous?.[0]
  if (previousRun?.run_id !== run.run_id || previousRun.status !== run.status) liveSeconds.value = undefined

  const active = stages.value.find(stage => stage.state === 'running')
  const progress = run.progress
  const start = progress?.events.find(event => event.stage === active?.key)
  if (!progress || !start) {
    liveSeconds.value = undefined
    return
  }
  if (retrying) return

  const receivedAt = performance.now()
  const elapsedAtReceipt = progress.observedAt - start.at
  let timer: ReturnType<typeof setTimeout>
  const tick = () => {
    const elapsed = elapsedAtReceipt + performance.now() - receivedAt
    const seconds = Math.max(liveSeconds.value ?? 0, Math.floor(elapsed / 1000))
    liveSeconds.value = seconds
    timer = setTimeout(tick, Math.max(1, (seconds + 1) * 1000 - elapsed))
  }
  tick()
  onCleanup(() => clearTimeout(timer))
}, { immediate: true })

function duration(seconds: number) {
  if (seconds < 60) return `${seconds} 秒`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes} 分 ${seconds % 60} 秒`
  return `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分 ${seconds % 60} 秒`
}
</script>

<template>
  <details class="run-progress" :open="!completed">
    <summary>
      <Activity :size="17" aria-hidden="true" />
      <span>审核进度</span>
      <span class="progress-summary" role="status">
        {{ retrying ? '进度读取失败，正在重试' : runLabels[run.status] }}
      </span>
      <ChevronDown class="progress-chevron" :size="16" aria-hidden="true" />
    </summary>
    <ol class="progress-stages">
      <li v-for="stage in stages" :key="stage.key" :data-state="stage.state"
        :aria-current="stage.state === 'running' ? 'step' : undefined">
        <div class="phase-heading">
          <component :is="stageIcons[stage.state]" :size="15" aria-hidden="true" />
          <strong>{{ stage.label }}</strong>
          <span>{{ stageLabels[stage.state] }}</span>
        </div>
        <p v-if="stage.state === 'running' && detail" class="phase-detail">{{ detail }}</p>
        <p v-if="stage.seconds !== undefined || (stage.key === 'PARSING' && batch)" class="phase-detail">
          <span v-if="stage.key === 'PARSING' && batch">
            {{ pendingBatch ? '当前补全批次' : '最近一组补全完成' }} {{ batch.done }} / {{ batch.total }}
          </span>
          <span v-if="stage.seconds !== undefined">
            用时 {{ duration(stage.state === 'running' ? liveSeconds ?? stage.seconds : stage.seconds) }}
          </span>
        </p>
        <progress v-if="stage.state === 'running'" :aria-label="stage.key === 'PARSING' && pendingBatch ? '当前补全批次' : stage.label"
          :max="stage.key === 'PARSING' ? pendingBatch?.total : undefined"
          :value="stage.key === 'PARSING' ? pendingBatch?.done : undefined" />
      </li>
    </ol>
  </details>
</template>

<style scoped>
.run-progress {
  margin-bottom: 16px;
  border: 1px solid var(--review-border);
  border-radius: var(--review-radius);
  background: var(--review-surface);
  box-shadow: var(--review-shadow);
}
.run-progress summary {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  padding: 8px 16px;
  color: var(--review-text);
  font-weight: 650;
  list-style: none;
  cursor: pointer;
}
.run-progress summary::-webkit-details-marker { display: none; }
.run-progress summary svg:first-child { color: var(--review-accent); flex: none; }
.progress-summary { margin-left: auto; color: var(--review-muted); font-size: 13px; font-weight: 450; text-align: end; }
.progress-chevron { flex: none; color: var(--review-muted); }
.run-progress[open] .progress-chevron { transform: rotate(180deg); }
.progress-stages {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 1px;
  margin: 0;
  padding: 0;
  overflow: hidden;
  border-top: 1px solid var(--review-border);
  border-radius: 0 0 var(--review-radius) var(--review-radius);
  background: var(--review-border);
  list-style: none;
}
.progress-stages li { min-width: 0; padding: 12px 16px; background: #f8fafd; }
.progress-stages li[data-state="running"] { background: #edf5fd; }
.phase-heading { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 7px; }
.phase-heading svg { flex: none; color: var(--review-muted); }
.phase-heading strong { font-size: 14px; }
.phase-heading span { margin-left: auto; color: var(--review-muted); font-size: 12px; }
[data-state="done"] .phase-heading svg { color: #287248; }
[data-state="running"] .phase-heading :is(svg, span) { color: #15568e; }
[data-state="stopped"] .phase-heading svg { color: #a44526; }
.phase-detail { display: flex; flex-wrap: wrap; gap: 3px 10px; margin: 5px 0 0; color: var(--review-muted); font-size: 12px; font-variant-numeric: tabular-nums; }
progress { display: block; width: 100%; height: 6px; margin-top: 9px; accent-color: var(--review-accent); }
@container review (max-width: 640px) {
  .progress-stages { grid-template-columns: minmax(0, 1fr); }
}
</style>
