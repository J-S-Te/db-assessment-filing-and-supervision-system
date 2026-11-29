<script setup lang="ts">
/**
 * 统计分析页签的中栏分析看板。
 *
 * 由业务趋势、业务量同比环比、区县业务对比、隐患结构与整改四张分析图组成，
 * 全部按当前范围的真实统计计算，不依赖地图。
 */
import { computed, defineAsyncComponent, ref } from 'vue'
import { RouterLink, useRouter, type RouteLocationRaw } from 'vue-router'
import DashboardDistribution from './DashboardDistribution.vue'
import { dashboardNumber, type DashboardComparison, type DashboardStatistics } from '../lib/dashboard'
import { metricPercent, type DashboardTrendRange } from '../lib/dashboardMetrics'
import {
  statsCompareOption, statsCompletionSlices, statsDistrictInsight, statsDistrictLimit, statsDistrictOption,
  statsDistrictRows, statsHazardInsight, statsHazardSlices, statsVolumeInsight, statsVolumeRows,
} from '../lib/dashboardStatsBoard'
import type { DistrictResponse, ResponseSummary } from '../lib/districtResponse'
import { canVisit, session } from '../lib/session'

const DashboardChart = defineAsyncComponent(() => import('./DashboardChart.vue'))
const DashboardTrend = defineAsyncComponent(() => import('./DashboardTrend.vue'))
const props = defineProps<{
  selected: string | null; locked: boolean
  summary?: ResponseSummary; detail?: DistrictResponse; statistics?: Omit<DashboardStatistics, 'highRiskSystems'>
  overview?: { hazardTotal: number; hazardClosed: number }; comparison?: DashboardComparison
  loading: boolean; failed: boolean
}>()
const emit = defineEmits<{ select: [district: string | null] }>()
const router = useRouter()
const range = ref<DashboardTrendRange>(7)

const windowDays = computed(() => props.comparison?.windowDays ?? 30)
const volumeRows = computed(() => statsVolumeRows(props.comparison))
const compareOption = computed(() => statsCompareOption(volumeRows.value, Boolean(props.comparison?.hasYearAgo)))
const volumeInsight = computed(() => statsVolumeInsight(volumeRows.value))
const allDistricts = computed(() => statsDistrictRows(props.summary))
const districtRows = computed(() => allDistricts.value.slice(0, statsDistrictLimit))
const districtOption = computed(() => statsDistrictOption(districtRows.value))
const districtInsight = computed(() => statsDistrictInsight(allDistricts.value,
  Math.max(0, allDistricts.value.length - districtRows.value.length)))
const hazardSlices = computed(() => statsHazardSlices(props.statistics?.openHazards))
const completionSlices = computed(() =>
  statsCompletionSlices(props.overview?.hazardClosed, props.overview?.hazardTotal))
const completionRate = computed(() => {
  const rate = metricPercent(props.overview?.hazardClosed, props.overview?.hazardTotal)
  return rate === undefined ? '暂无' : `${rate}%`
})
// 当前范围的隐患计数只在存在涉及系统时可用，与风险分析页的口径一致。
const counts = computed(() => props.detail?.counts?.systems ? props.detail.counts : undefined)
const hazardInsight = computed(() => statsHazardInsight({
  closed: props.overview?.hazardClosed, total: props.overview?.hazardTotal,
  completion: props.comparison?.completionRate,
  overdue: counts.value?.overdue, pendingRetest: counts.value?.pendingRetest,
}))

/**
 * 用途 检查业务跳转是否在当前会话允许的页面范围内。
 * 参数 to 为系统原有路由位置。
 * 返回值 当前账号可进入时为真。
 */
function canOpen(to: RouteLocationRaw) {
  return session.value ? canVisit(session.value, router.resolve(to).path) : false
}

/**
 * 用途 在对比图中选择区县，重复选择同一区县时恢复完整范围。
 * 参数 district 为图表类目轴上的区县标准名称。
 * 返回值 无。
 */
function choose(district: string) {
  if (!props.locked) emit('select', district === props.selected ? null : district)
}
</script>

<template>
  <div class="stats-board">
    <section class="card glass board-trend" aria-label="业务趋势">
      <DashboardTrend v-model="range" :history="statistics?.trend" :loading="loading" :failed="failed" />
    </section>

    <section class="card glass" aria-label="业务量同比环比">
      <div class="card-head"><h3>业务量同比环比</h3>
        <span class="cap">{{ windowDays }} 日窗口 · 本期与上期、去年同期</span>
      </div>
      <div class="board-legend" aria-hidden="true">
        <span><i :style="{ background: '#35d6ff' }"></i>本期</span>
        <span><i :style="{ background: '#839bbb' }"></i>上期</span>
        <span :class="{ muted: !comparison?.hasYearAgo }"><i :style="{ background: '#af9bff' }"></i>去年同期
          <template v-if="comparison && !comparison.hasYearAgo">（暂无）</template>
        </span>
      </div>
      <div class="board-chart">
        <DashboardChart v-if="comparison" :option="compareOption" />
        <p v-else class="board-empty" role="status">
          {{ loading ? '正在读取对比数据…' : failed ? '暂时无法读取对比数据' : '暂无对比数据' }}
        </p>
      </div>
      <p class="board-insight" role="status">{{ volumeInsight }}</p>
    </section>

    <section class="card glass" aria-label="区县业务对比">
      <div class="card-head"><h3>区县业务对比</h3>
        <span class="cap">按未销项隐患排序<template v-if="selected"> · 当前：{{ selected }}</template>
          <template v-else-if="!locked"> · 点击条形选择区县</template>
        </span>
      </div>
      <div class="board-legend" aria-hidden="true">
        <span><i :style="{ background: '#58afff' }"></i>涉及系统</span>
        <span><i :style="{ background: '#ff7878' }"></i>未销项隐患</span>
        <span><i :style="{ background: '#f2b347' }"></i>活跃预警</span>
      </div>
      <div class="board-chart">
        <DashboardChart v-if="districtRows.length" :option="districtOption" @bar-click="choose" />
        <p v-else class="board-empty" role="status">
          {{ loading ? '正在读取区县统计…' : failed ? '暂时无法读取区县统计' : '当前范围暂无区县统计' }}
        </p>
      </div>
      <p class="board-insight" role="status">{{ districtInsight }}</p>
    </section>

    <section class="card glass" aria-label="隐患结构与整改">
      <div class="card-head"><h3>隐患结构与整改</h3>
        <RouterLink v-if="selected === null && canOpen('/hazards')" class="link" to="/hazards">隐患台账 →</RouterLink>
      </div>
      <div class="board-rings">
        <DashboardDistribution :slices="hazardSlices" label="未销项隐患" :loading="loading" :failed="failed" />
        <DashboardDistribution :slices="completionSlices" label="整改完成" :center="completionRate"
          :loading="loading" :failed="failed" />
      </div>
      <ul class="board-facts">
        <li><span>高风险隐患</span><b>{{ dashboardNumber(counts?.high) }}</b></li>
        <li><span>已逾期</span><b :class="{ hot: counts?.overdue }">{{ dashboardNumber(counts?.overdue) }}</b></li>
        <li><span>待复测</span><b>{{ dashboardNumber(counts?.pendingRetest) }}</b></li>
      </ul>
      <p class="board-insight" role="status">{{ hazardInsight }}</p>
    </section>
  </div>
</template>
