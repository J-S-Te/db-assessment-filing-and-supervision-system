<script setup lang="ts">
/**
 * 驾驶舱的实时预警页签。
 *
 * 左栏为预警概况与严重度分布，中栏为按活跃预警数隆起的三维预警沙盘，
 * 右栏为可按状态筛选的预警流。列表溢出时自动轮播，点击区县后整页切换为该区县范围。
 */
import { computed, onMounted, onScopeDispose, ref, shallowRef, watch, type Component } from 'vue'
import { RouterLink, useRouter, type RouteLocationRaw } from 'vue-router'
import { RefreshCw } from '@lucide/vue'
import DashboardRiskMap from './DashboardRiskMap.vue'
import { alertPath, alertStatuses, alertTypes, type AlertCounts } from '../lib/alerts'
import { canOpenDashboardScope, dashboardNumber, dashboardPercent, dashboardTime, type DashboardAlert } from '../lib/dashboard'
import { vDashboardScroll } from '../lib/dashboardAutoScroll'
import { newHighAlertIds } from '../lib/dashboardMetrics'
import { activeRiskAlertCount, riskAlertSegments } from '../lib/dashboardRiskAnalysis'
import type { DistrictResponse, ResponseSummary } from '../lib/districtResponse'
import { canVisit, session, type DashboardArea } from '../lib/session'

type Indicator = { label: string; value: string | number | undefined; path: RouteLocationRaw; icon: Component }
type StatusKey = keyof typeof alertStatuses
const severityLevels = [
  ['high', 'high', '高风险'], ['medium', 'mid', '中风险'], ['low', 'low', '低风险'],
] as const
const props = defineProps<{
  scope: string; selected: string | null; area?: DashboardArea; locked: boolean
  alerts?: readonly DashboardAlert[]; counts?: AlertCounts; summary?: ResponseSummary; detail?: DistrictResponse
  indicators: readonly Indicator[]; loading: boolean; failed: boolean
  detailLoading: boolean; detailFailed: boolean
  summaryLoading: boolean; summaryFailed: boolean; syncing: boolean; canSync: boolean; syncFailure: string; syncMessage: string
}>()
const emit = defineEmits<{ select: [district: string | null]; sync: []; retrySummary: []; retryDetail: [] }>()
const router = useRouter()
const filter = ref<'all' | StatusKey>('all')
const recentCount = computed(() => props.alerts?.length)
const recentCaption = computed(() =>
  recentCount.value === undefined ? '近期预警' : `最近 ${dashboardNumber(recentCount.value)} 条预警`)
const filters = computed(() => (['all', 'pending', 'processing', 'closed'] as const).map(key => ({
  key, label: key === 'all' ? '全部近期' : alertStatuses[key],
  count: key === 'all' ? recentCount.value : props.alerts?.filter(item => item.status === key).length,
})))
// 本页签里的“查看全部”等入口指向站内预警列表本身，而不是回到驾驶舱的预警页签。
const alertsListLocation: RouteLocationRaw = { path: alertPath }

const active = computed(() => activeRiskAlertCount(props.counts))
const segments = computed(() => riskAlertSegments(props.counts))
const conclusion = computed(() => {
  if (!props.counts?.total) return props.loading ? '正在读取预警…' : props.failed ? '暂时无法读取预警' : '当前范围暂无预警'
  const parts = [`待处理 ${dashboardNumber(props.counts.pending)}`, `处理中 ${dashboardNumber(props.counts.processing)}`]
  if (props.selected === null && worst.value) parts.push(`预警最集中在${worst.value.district}（${worst.value.pendingAlerts} 条），建议优先督办`)
  return parts.join('，') + '。'
})
const worst = computed(() => [...(props.summary?.items ?? [])]
  .filter(item => item.pendingAlerts > 0).sort((a, b) => b.pendingAlerts - a.pendingAlerts)[0])
const severityRows = computed(() => severityLevels.map(([severity, level, label]) => ({
  severity, level, label, count: (props.alerts ?? []).filter(item => item.severity === severity).length,
})))
const maxSeverity = computed(() => Math.max(1, ...severityRows.value.map(row => row.count)))
const typeRows = computed(() => {
  const totals = new Map<string, number>()
  for (const item of props.alerts ?? []) totals.set(item.type, (totals.get(item.type) ?? 0) + 1)
  return [...totals].map(([type, count]) => ({ type, count, label: alertTypes[type as keyof typeof alertTypes] ?? type }))
    .sort((a, b) => b.count - a.count)
})
const districtRows = computed(() => [...(props.summary?.items ?? [])]
  .filter(item => item.pendingAlerts > 0).sort((a, b) => b.pendingAlerts - a.pendingAlerts))
const feed = computed(() => (props.alerts ?? []).filter(item => filter.value === 'all' || item.status === filter.value))
const paneStatus = computed(() => props.loading ? '正在读取当前范围…' : props.failed ? '暂时无法读取数据' : '暂无数据')
const feedStatus = computed(() => {
  if (!props.alerts) return paneStatus.value
  return props.alerts.length ? '近期预警中暂无此状态的记录' : '当前范围暂无近期预警'
})

/**
 * 用途 检查业务跳转是否在当前会话允许的页面范围内。
 * 参数 to 为系统原有路由位置。
 * 返回值 当前账号可进入时为真。
 */
function canOpen(to: RouteLocationRaw) {
  return session.value ? canVisit(session.value, router.resolve(to).path) : false
}

/**
 * 用途 返回预警办理状态在原有列表中的过滤入口。
 * 参数 status 为待处理、处理中或已关闭。
 * 返回值 站内预警列表的真实状态筛选路由。
 */
function statusLocation(status: StatusKey): RouteLocationRaw {
  return { path: alertPath, query: { status } }
}

/**
 * 用途 返回严重度在原有列表中的过滤入口。
 * 参数 severity 为预警记录的真实严重度编码。
 * 返回值 站内预警列表的真实严重度筛选路由。
 */
function severityLocation(severity: string): RouteLocationRaw {
  return { path: alertPath, query: { severity } }
}

/**
 * 用途 返回预警记录在原有列表里的详情定位。
 * 参数 id 为真实的预警记录标识。
 * 返回值 预警详情链接。
 */
function alertLocation(id: string): RouteLocationRaw {
  return { path: alertPath, query: { alert: id } }
}

/**
 * 用途 在沙盘或排行中选择区县，重复选择同一区县时恢复完整范围。
 * 参数 district 为区县标准名称。
 * 返回值 无。
 */
function choose(district: string) {
  if (!props.locked) emit('select', district === props.selected ? null : district)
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
const highlighted = shallowRef(new Set<string>())
let highlightTimer: ReturnType<typeof setTimeout> | undefined
watch(() => [props.selected, props.alerts] as const, ([district, current], [oldDistrict, previous]) => {
  if (district !== oldDistrict) {
    clearTimeout(highlightTimer)
    highlighted.value = new Set()
    return
  }
  if (!current) return
  const ids = newHighAlertIds(previous, current)
  if (!ids.length) return
  clearTimeout(highlightTimer)
  highlighted.value = new Set(ids)
  highlightTimer = setTimeout(() => { highlighted.value = new Set() }, 8_000)
})
onScopeDispose(() => {
  window.removeEventListener('keydown', escapeDistrict)
  clearTimeout(highlightTimer)
})
</script>

<template>
  <section class="risk-analysis alerts-pane" aria-label="实时预警">
    <div class="risk-conclusion">
      <div class="concl-left">
        <span class="concl-badge">◉ {{ scope }}活跃预警 <b>{{ dashboardNumber(active) }}</b><template v-if="active"> 条</template></span>
        <span class="concl-sep" :title="conclusion">{{ conclusion }}</span>
      </div>
      <div class="concl-right">预警关闭率 <b>{{ dashboardPercent(counts?.closed, counts?.total) }}</b></div>
    </div>

    <div class="risk-grid">
      <aside class="risk-left" aria-label="预警概况">
        <section class="card glass">
          <div class="card-head"><h3>预警概况</h3><span class="cap">{{ scope }} · 实时</span></div>
          <div class="donut-wrap">
            <div class="alert-donut">
              <svg viewBox="0 0 96 96" width="96" height="96" aria-hidden="true">
                <circle r="38" cx="48" cy="48" fill="none" stroke="rgba(18,36,70,.7)" stroke-width="12" />
                <circle v-for="item in segments.filter(segment => segment.count)" :key="item.status"
                  r="38" cx="48" cy="48" fill="none" :stroke="item.color" stroke-width="12" pathLength="100"
                  :stroke-dasharray="item.percent + ' ' + (100 - item.percent)" :stroke-dashoffset="-item.start"
                  transform="rotate(-90 48 48)" />
              </svg>
              <div class="donut-center"><b>{{ dashboardNumber(counts?.total || undefined) }}</b><span>预警总量</span></div>
            </div>
            <ul v-if="segments.length" class="fs-legend">
              <li v-for="item in segments" :key="item.status">
                <component :is="canOpenDashboardScope(router, statusLocation(item.status), selected) ? RouterLink : 'span'" class="legend-link"
                  :to="statusLocation(item.status)">
                  <i class="dot" :style="{ background: item.color }"></i><span class="label">{{ item.label }}</span>
                  <span class="val">{{ item.count }} · {{ Math.round(item.percent) }}%</span>
                </component>
              </li>
            </ul>
            <p v-else class="panel-status" role="status">{{ counts ? '暂无预警处置记录' : paneStatus }}</p>
          </div>
        </section>

        <section class="card glass">
          <div class="card-head"><h3>严重度分布</h3><span class="cap">{{ recentCaption }}</span></div>
          <ul v-if="alerts?.length" class="risk-rows">
            <li v-for="row in severityRows" :key="row.severity">
              <component :is="canOpenDashboardScope(router, severityLocation(row.severity), selected) ? RouterLink : 'span'" class="risk-row"
                :to="severityLocation(row.severity)">
                <span class="label">{{ row.label }}</span>
                <span class="bar" :class="'r-' + row.level">
                  <i :style="{ width: row.count * 100 / maxSeverity + '%' }"></i>
                </span>
                <span class="val">{{ dashboardNumber(row.count) }}
                  <small>项 · {{ Math.round(row.count * 100 / (alerts?.length || 1)) }}%</small>
                </span>
              </component>
            </li>
          </ul>
          <p v-else class="panel-status" role="status">{{ alerts ? '当前范围暂无近期预警' : paneStatus }}</p>
        </section>

        <section class="card glass grow">
          <div class="card-head"><h3>数据同步</h3><span class="cap">每 30 秒自动刷新</span></div>
          <p class="panel-status">预警由已登记隐患按预警规则生成；隐患登记、整改逾期等事件触发后即时产生新预警。</p>
          <button v-if="canSync" class="chip sync-button" type="button" title="同步全域预警" :disabled="syncing" @click="emit('sync')">
            <RefreshCw :class="{ spinning: syncing }" aria-hidden="true" />{{ syncing ? '同步中…' : '立即同步' }}
          </button>
          <p v-if="syncFailure" class="panel-status" role="alert">{{ syncFailure }}</p>
          <p v-else-if="syncMessage" class="panel-status" role="status">{{ syncMessage }}</p>
        </section>
      </aside>

      <section class="risk-center" aria-label="区县预警分布">
        <DashboardRiskMap presentation="alerts" :summary="summary" :detail="detail" :selected="selected" :scope="scope"
          :area="area" :locked="locked" :starting-rank="false" :summary-loading="summaryLoading"
          :summary-failed="summaryFailed" :loading="detailLoading" :failed="detailFailed" :active-alerts="active"
          :can-open="canOpen" @select="emit('select', $event)"
          @retry-summary="emit('retrySummary')" @retry-detail="emit('retryDetail')" />
        <div class="map-bottom">
          <section class="card glass">
            <div class="card-head"><h3>区县预警排行</h3><span class="cap">按活跃预警 · 点击定位</span></div>
            <div v-if="districtRows.length" v-dashboard-scroll class="roll-viewport" tabindex="0" aria-label="区县预警排行">
              <ul class="top-list" data-dashboard-loop-original>
                <li v-for="(item, index) in districtRows" :key="item.district">
                  <button class="top-row" type="button" :disabled="locked" :aria-pressed="selected === item.district"
                    @click="choose(item.district)">
                    <span class="top-head"><span class="no">{{ index + 1 }}</span><span class="label">{{ item.district }}</span>
                      <span class="val">{{ item.pendingAlerts }}<small> 条</small></span></span>
                    <span class="bar"><i :style="{ width: item.pendingAlerts * 100 / (districtRows[0]?.pendingAlerts || 1) + '%' }"></i></span>
                  </button>
                </li>
              </ul>
              <ul class="top-list roll-copy" data-dashboard-loop-copy aria-hidden="true" hidden></ul>
            </div>
            <p v-else class="panel-status" role="status">
              {{ summaryLoading && !summary ? '正在读取区县预警…' : summaryFailed && !summary ? '暂时无法读取区县预警'
                : summary ? '当前范围各区县暂无活跃预警' : paneStatus }}
            </p>
          </section>
          <section class="card glass">
            <div class="card-head"><h3>预警类型</h3><span class="cap">{{ recentCaption }}</span>
              <RouterLink v-if="canOpenDashboardScope(router, alertsListLocation, selected)" class="link" :to="alertsListLocation">预警列表 →</RouterLink>
            </div>
            <div v-if="typeRows.length" v-dashboard-scroll class="roll-viewport" tabindex="0" aria-label="预警类型分布">
              <ul class="top-list" data-dashboard-loop-original>
                <li v-for="item in typeRows" :key="item.type">
                  <span class="top-row">
                    <span class="top-head"><span class="label">{{ item.label }}</span><span class="val">{{ item.count }}<small> 条</small></span></span>
                    <span class="bar" :class="{ amber: item === typeRows[0] }">
                      <i :style="{ width: item.count * 100 / (typeRows[0]?.count || 1) + '%' }"></i>
                    </span>
                  </span>
                </li>
              </ul>
              <ul class="top-list roll-copy" data-dashboard-loop-copy aria-hidden="true" hidden></ul>
            </div>
            <p v-else class="panel-status" role="status">{{ alerts ? '当前范围暂无近期预警' : paneStatus }}</p>
          </section>
        </div>
      </section>

      <aside class="risk-right alerts-feed" aria-label="预警流">
        <section class="card glass feed-card">
          <div class="card-head"><h3>预警流</h3><span class="cap">{{ recentCaption }}</span>
            <RouterLink v-if="canOpenDashboardScope(router, alertsListLocation, selected)" class="link" :to="alertsListLocation">查看全部 →</RouterLink>
          </div>
          <div class="feed-filter" role="group" aria-label="近期预警状态筛选">
            <button v-for="option in filters" :key="option.key" class="chip mini" type="button"
              :class="{ active: filter === option.key }" :aria-pressed="filter === option.key" @click="filter = option.key">
              {{ option.label }}<template v-if="option.count !== undefined"> {{ dashboardNumber(option.count) }}</template>
            </button>
          </div>
          <div v-if="feed.length" v-dashboard-scroll class="roll-viewport" tabindex="0" aria-label="当前范围近期预警列表">
            <ul class="mini-list" data-dashboard-loop-original>
              <li v-for="item in feed" :key="item.id" :class="{ 'new-alert': highlighted.has(item.id) }">
                <component :is="canOpen(alertLocation(item.id)) ? RouterLink : 'span'" :to="alertLocation(item.id)">
                  <span class="alert-time">{{ dashboardTime(item.triggeredAt) }}</span>
                  <b v-if="highlighted.has(item.id)" class="alert-new-label">新增</b>
                  <span class="tag" :class="item.severity === 'medium' ? 'tag-mid' : 'tag-' + item.severity">
                    {{ item.severity === 'high' ? '高' : item.severity === 'medium' ? '中' : '低' }}
                  </span>{{ item.systemName }}<span class="when">{{ alertStatuses[item.status as StatusKey] }}</span>
                  <span class="sys-org">{{ alertTypes[item.type] ?? item.type }} · {{ item.organizationName }}</span>
                </component>
              </li>
            </ul>
            <ul class="mini-list roll-copy" data-dashboard-loop-copy aria-hidden="true" hidden></ul>
          </div>
          <p v-else class="panel-status" role="status">{{ feedStatus }}</p>
        </section>
      </aside>
    </div>

    <footer class="risk-bottom">
      <div class="strip-inner">
        <component v-for="item in indicators" :key="item.label" :is="canOpenDashboardScope(router, item.path, selected) ? RouterLink : 'div'" :to="item.path" class="strip-item">
          <component :is="item.icon" class="ico" aria-hidden="true" />
          <span class="label">{{ item.label }}</span><span class="val">{{ item.value ?? '暂无' }}</span>
        </component>
      </div>
    </footer>
  </section>
</template>

<style src="./dashboardAlertsPane.css"></style>
