<script setup lang="ts">
/**
 * 驾驶舱的统计分析页签。
 *
 * 左栏为核心指标的同比环比、备案覆盖与备案状态分布，中栏为不依赖地图的分析看板，
 * 右栏为高风险系统与测评资产明细。列表溢出时自动轮播，点击区县后整页切换为该区县范围。
 */
import { computed, onMounted, onScopeDispose, type Component } from 'vue'
import { RouterLink, useRouter, type RouteLocationRaw } from 'vue-router'
import DashboardStatsBoard from './DashboardStatsBoard.vue'
import {
  canOpenDashboardScope, dashboardNumber, dashboardPercent, type DashboardComparison, type DashboardStatistics,
  type DashboardSystemRisk,
} from '../lib/dashboard'
import type { DeltaChip, DeltaTone } from '../lib/dashboardComparison'
import { vDashboardScroll } from '../lib/dashboardAutoScroll'
import { archivePaths } from '../lib/archives'
import { dashboardColors, metricPercent, type MetricSlice } from '../lib/dashboardMetrics'
import { statsConclusion } from '../lib/dashboardStatsBoard'
import type { DistrictResponse, ResponseSummary } from '../lib/districtResponse'
import { canVisit, session, type DashboardArea } from '../lib/session'

type Indicator = { label: string; value: string | number | undefined; path: RouteLocationRaw; icon: Component }
type MetricRow = {
  label: string; value: string; period: DeltaChip; year: DeltaChip; scope?: DeltaChip; path: RouteLocationRaw
}
const props = defineProps<{
  scope: string; selected: string | null; area?: DashboardArea; locked: boolean
  summary?: ResponseSummary; detail?: DistrictResponse; statistics?: Omit<DashboardStatistics, 'highRiskSystems'>
  overview?: { hazardTotal: number; hazardClosed: number }; comparison?: DashboardComparison
  metrics: readonly MetricRow[]; filingSlices: MetricSlice[]; systems: readonly DashboardSystemRisk[]
  indicators: readonly Indicator[]; loading: boolean; failed: boolean
}>()
const emit = defineEmits<{ select: [district: string | null] }>()
const router = useRouter()
const assetLabels = {
  ip: 'IP 资产', domain: '域名', topology: '拓扑', supplier: '供应商',
  securityEvent: '安全事件', cloud: '云资产', bigData: '大数据',
} as const

const paneStatus = computed(() => props.loading ? '正在读取当前范围…' : props.failed ? '暂时无法读取数据' : '暂无数据')
/** 结论条下拉可选的范围：优先用账号辖区，其次用区县汇总名单。 */
const districtOptions = computed(() => props.area?.districts
  ?? props.summary?.items.map(item => item.district) ?? [])
const conclusion = computed(() => statsConclusion({
  days: props.comparison?.windowDays ?? 30, trend: props.statistics?.trend, comparison: props.comparison,
  closed: props.overview?.hazardClosed, total: props.overview?.hazardTotal,
  overdue: props.detail?.counts?.systems ? props.detail.counts.overdue : undefined,
  districts: props.selected === null ? props.summary?.items.map(item => ({
    district: item.district, systems: item.systems, open: item.high + item.medium + item.low, alerts: item.pendingAlerts,
  })) : undefined,
}))
const coverage = computed(() => props.statistics?.filingCoverage)
const coverageRows = computed(() => {
  const current = coverage.value
  return current?.eligible ? [
    { level: 'low', label: '已覆盖', count: current.covered },
    { level: 'none', label: '未覆盖', count: current.eligible - current.covered },
  ] : []
})
const coverageLocation: RouteLocationRaw = { path: archivePaths.systems, query: { tab: 'coverage' } }
const filingTotal = computed(() => props.filingSlices.reduce((total, slice) => total + slice.count, 0))
const filingSegments = computed(() => {
  let start = 0
  return props.filingSlices.map(slice => {
    const percent = filingTotal.value ? slice.count * 100 / filingTotal.value : 0
    const segment = { ...slice, percent, start }
    start += percent
    return segment
  })
})
const maxSystem = computed(() => Math.max(1, ...props.systems.map(item => item.count)))
const reportReview = computed(() => props.statistics?.reportFirstReview)
const assetRows = computed(() => {
  const assets = props.statistics?.registeredAssets
  return assets ? (Object.keys(assetLabels) as (keyof typeof assetLabels)[])
    .map(key => ({ key, label: assetLabels[key], count: assets[key] })) : []
})
const maxAsset = computed(() => Math.max(1, ...assetRows.value.map(row => row.count)))

/** 态势与风险页的底部指标里有两项指向统计分析页签，进入本页后改指向对应的业务页面。 */
const stripIndicators = computed(() => props.indicators.map(item => {
  if (item.label === '测评首轮通过率') return { ...item, path: { path: '/reports' } as RouteLocationRaw }
  if (item.label === '审核已逾期') return { ...item, path: { path: '/' } as RouteLocationRaw }
  return item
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
 * 用途 把环比或同比的色调映射为面板现有的标记样式。
 * 参数 tone 为对比结果的色调。
 * 返回值 恶化、好转或中性对应的样式类。
 */
function toneClass(tone: DeltaTone) {
  return tone === 'bad' || tone === 'good' ? tone : ''
}

/**
 * 用途 返回未销项系统对应的实际备案隐患入口。
 * 参数 filingId 为系统备案记录标识。
 * 返回值 带备案范围的隐患台账路由。
 */
function systemLocation(filingId: string): RouteLocationRaw {
  return { path: '/hazards', query: { filingId } }
}

/**
 * 用途 切换统计范围，下拉选“全域”时恢复完整范围。
 * 参数 event 为统计范围下拉的选择事件。
 * 返回值 无。
 */
function changeScope(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  emit('select', value || null)
}

/**
 * 用途 Esc 退出区县范围，恢复整页的完整可见范围。
 * 参数 event 为浏览器键盘事件。
 * 返回值 无。
 */
function escapeDistrict(event: KeyboardEvent) {
  if (event.key === 'Escape' && !event.defaultPrevented && props.selected !== null && !props.locked) emit('select', null)
}
onMounted(() => window.addEventListener('keydown', escapeDistrict))
onScopeDispose(() => window.removeEventListener('keydown', escapeDistrict))
</script>

<template>
  <section class="risk-analysis stats-pane" aria-label="统计分析">
    <div class="risk-conclusion">
      <div class="concl-left">
        <span v-if="locked || !districtOptions.length" class="concl-badge">◉ {{ scope }}业务统计</span>
        <label v-else class="concl-scope">
          <span class="scope-mark" aria-hidden="true">◉</span>
          <span class="scope-field">
            <select :value="selected ?? ''" aria-label="统计范围" @change="changeScope">
              <option value="">全域</option>
              <option v-for="item in districtOptions" :key="item" :value="item">{{ item }}</option>
            </select>
            <i class="scope-caret" aria-hidden="true"></i>
          </span>
          <span class="scope-tail">业务统计</span>
        </label>
        <span class="concl-sep" :title="conclusion">{{ conclusion }}</span>
      </div>
      <div class="concl-right">有效备案 <b>{{ dashboardNumber(statistics?.filings.active) }}</b></div>
    </div>

    <div class="risk-grid">
      <aside class="risk-left" aria-label="核心指标与备案结构">
        <section class="card glass">
          <div class="card-head"><h3>核心指标</h3><span class="cap">{{ scope }} · 同比环比</span></div>
          <ul v-if="metrics.length" class="metric-list">
            <li v-for="item in metrics" :key="item.label">
              <component :is="canOpenDashboardScope(router, item.path, selected) ? RouterLink : 'div'" class="metric-row" :to="item.path">
                <span class="metric-name" :title="item.label">{{ item.label }}</span>
                <b class="metric-value">{{ item.value }}</b>
                <span class="metric-chips">
                  <span class="cmp" :class="toneClass(item.period.tone)" :title="item.period.title">{{ item.period.text }}</span>
                  <span class="cmp" :class="toneClass(item.year.tone)" :title="item.year.title">{{ item.year.text }}</span>
                  <span v-if="item.scope" class="cmp scope" :class="toneClass(item.scope.tone)"
                    :title="item.scope.title">{{ item.scope.text }}</span>
                </span>
              </component>
            </li>
          </ul>
          <p v-else class="panel-status" role="status">{{ paneStatus }}</p>
        </section>

        <section class="card glass">
          <div class="card-head"><h3>备案覆盖</h3>
            <RouterLink v-if="canOpenDashboardScope(router, coverageLocation, selected)" class="link" :to="coverageLocation">覆盖清册 →</RouterLink>
          </div>
          <template v-if="coverageRows.length">
            <ul class="risk-rows">
              <li v-for="row in coverageRows" :key="row.level">
                <component :is="canOpenDashboardScope(router, coverageLocation, selected) ? RouterLink : 'span'" class="risk-row" :to="coverageLocation">
                  <span class="label">{{ row.label }}</span>
                  <span class="bar" :class="'r-' + row.level">
                    <i :style="{ width: row.count * 100 / (coverage?.eligible || 1) + '%' }"></i>
                  </span>
                  <span class="val">{{ dashboardNumber(row.count) }}
                    <small>个 · {{ Math.round(row.count * 100 / (coverage?.eligible || 1)) }}%</small>
                  </span>
                </component>
              </li>
            </ul>
            <p class="panel-status">覆盖率 {{ dashboardPercent(coverage?.covered, coverage?.eligible) }} ·
              未覆盖单位已纳入督办</p>
          </template>
          <p v-else class="panel-status" role="status">{{ statistics ? '暂无覆盖清册' : paneStatus }}</p>
        </section>

        <section class="card glass grow">
          <div class="card-head"><h3>备案状态分布</h3>
            <RouterLink v-if="canOpenDashboardScope(router, '/filings', selected)" class="link" to="/filings">备案台账 →</RouterLink>
          </div>
          <div v-if="filingSegments.length" class="donut-wrap">
            <div class="alert-donut">
              <svg viewBox="0 0 96 96" width="96" height="96" aria-hidden="true">
                <circle r="38" cx="48" cy="48" fill="none" stroke="rgba(18,36,70,.7)" stroke-width="12" />
                <circle v-for="item in filingSegments.filter(segment => segment.count)" :key="item.label"
                  r="38" cx="48" cy="48" fill="none" :stroke="item.color ?? dashboardColors[item.tone]" stroke-width="12" pathLength="100"
                  :stroke-dasharray="item.percent + ' ' + (100 - item.percent)" :stroke-dashoffset="-item.start"
                  transform="rotate(-90 48 48)" />
              </svg>
              <div class="donut-center"><b>{{ dashboardNumber(filingTotal || undefined) }}</b><span>备案记录</span></div>
            </div>
            <ul class="fs-legend">
              <li v-for="item in filingSegments" :key="item.label">
                <component :is="canOpenDashboardScope(router, '/filings', selected) ? RouterLink : 'span'"
                  class="legend-link" to="/filings">
                  <i class="dot" :style="{ background: item.color ?? dashboardColors[item.tone] }"></i>
                  <span class="label">{{ item.label }}</span><span class="val">{{ item.count }}</span>
                </component>
              </li>
            </ul>
          </div>
          <p v-else class="panel-status" role="status">{{ statistics ? '暂无备案记录' : paneStatus }}</p>
        </section>
      </aside>

      <section class="risk-center" aria-label="统计分析图表">
        <DashboardStatsBoard :selected="selected" :locked="locked" :summary="summary" :detail="detail"
          :statistics="statistics" :overview="overview" :comparison="comparison" :loading="loading" :failed="failed"
          @select="emit('select', $event)" />
      </section>

      <aside class="risk-right" aria-label="高风险系统与测评资产">
        <section class="card glass grow systems-card">
          <div class="card-head"><h3>高风险系统</h3>
            <RouterLink v-if="canOpenDashboardScope(router, '/hazards', selected)" class="link" to="/hazards">隐患台账 →</RouterLink>
          </div>
          <div v-if="systems.length" v-dashboard-scroll class="roll-viewport" tabindex="0" aria-label="高风险隐患系统">
            <ul class="top-list" data-dashboard-loop-original>
              <li v-for="item in systems" :key="item.filingId">
                <component :is="canOpen(systemLocation(item.filingId)) ? RouterLink : 'span'" class="top-row"
                  :to="systemLocation(item.filingId)">
                  <span class="top-head"><span class="label" :title="item.systemName">{{ item.systemName }}</span>
                    <span class="val">{{ item.count }}<small> 项</small></span></span>
                  <span class="sys-org">{{ item.organizationName }}</span>
                  <span class="bar"><i :style="{ width: item.count * 100 / maxSystem + '%' }"></i></span>
                </component>
              </li>
            </ul>
            <ul class="top-list roll-copy" data-dashboard-loop-copy aria-hidden="true" hidden></ul>
          </div>
          <p v-else class="panel-status" role="status">{{ systems ? '当前范围暂无未销项的高风险隐患系统' : paneStatus }}</p>
        </section>

        <section class="card glass asset-card">
          <div class="card-head"><h3>测评与资产</h3>
            <RouterLink v-if="canOpenDashboardScope(router, archivePaths.systems, selected)" class="link" :to="archivePaths.systems">系统档案 →</RouterLink>
          </div>
          <div v-if="reportReview || assetRows.length" v-dashboard-scroll class="roll-viewport" tabindex="0" aria-label="测评与资产登记">
            <ul class="top-list" data-dashboard-loop-original>
              <li v-if="reportReview">
                <component :is="canOpenDashboardScope(router, '/reports', selected) ? RouterLink : 'span'" class="top-row" to="/reports">
                  <span class="top-head"><span class="label">测评报告首轮通过</span>
                    <span class="val">{{ dashboardPercent(reportReview.approved, reportReview.decided) }}</span></span>
                  <span class="bar"><i :style="{ width: (metricPercent(reportReview.approved, reportReview.decided) ?? 0) + '%' }"></i></span>
                </component>
              </li>
              <li v-for="row in assetRows" :key="row.key">
                <component :is="canOpenDashboardScope(router, archivePaths.systems, selected) ? RouterLink : 'span'" class="top-row" :to="archivePaths.systems">
                  <span class="top-head"><span class="label">{{ row.label }}</span><span class="val">{{ dashboardNumber(row.count) }}</span></span>
                  <span class="bar" :class="{ amber: row === assetRows[0] }">
                    <i :style="{ width: row.count * 100 / maxAsset + '%' }"></i>
                  </span>
                </component>
              </li>
            </ul>
            <ul class="top-list roll-copy" data-dashboard-loop-copy aria-hidden="true" hidden></ul>
          </div>
          <p v-else class="panel-status" role="status">{{ statistics ? '暂无测评与资产登记' : paneStatus }}</p>
        </section>
      </aside>
    </div>

    <footer class="risk-bottom">
      <div class="strip-inner">
        <component v-for="item in stripIndicators" :key="item.label" :is="canOpenDashboardScope(router, item.path, selected) ? RouterLink : 'div'" :to="item.path" class="strip-item">
          <component :is="item.icon" class="ico" aria-hidden="true" />
          <span class="label">{{ item.label }}</span><span class="val">{{ item.value ?? '暂无' }}</span>
        </component>
      </div>
    </footer>
  </section>
</template>

<style src="./dashboardStatsPane.css"></style>
