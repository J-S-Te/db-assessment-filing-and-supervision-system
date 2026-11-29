<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import DashboardSandboxMap from './DashboardSandboxMap.vue'
import { alertPath, alertTypes } from '../lib/alerts'
import { districtAsset, loadPublishedDistrictBoundaries } from '../lib/dashboardBoundary'
import { dashboardNumber, dashboardTime, type DashboardAlert } from '../lib/dashboard'
import { projectRiskSandbox, type DistrictOutline } from '../lib/dashboardGeo'
import type { DistrictResponse, ResponseSummary } from '../lib/districtResponse'
import { hazardPath } from '../lib/hazards'
import { riskLevels, riskColor, riskParts, summarizedPendingAlerts } from '../lib/dashboardRiskAnalysis'
import type { DashboardArea } from '../lib/session'

const props = defineProps<{
  summary?: ResponseSummary; detail?: DistrictResponse; selected: string | null; scope: string
  area?: DashboardArea; locked: boolean; startingRank: boolean
  summaryLoading: boolean; summaryFailed: boolean; loading: boolean; failed: boolean
  openTotal?: number; closedTotal?: number; activeAlerts?: number; scopedAlertsLocation?: RouteLocationRaw
  canOpen: (to: RouteLocationRaw) => boolean
  overview?: boolean
  presentation?: 'risk' | 'alerts'
}>()
const emit = defineEmits<{ select: [district: string | null]; retrySummary: []; retryDetail: [] }>()

const mode = ref<'heat' | 'rank'>(props.startingRank ? 'rank' : 'heat')
const map = ref<InstanceType<typeof DashboardSandboxMap>>()
const heatShown = ref(mode.value === 'heat')
watch(mode, value => { if (value === 'heat') heatShown.value = true })
const outlines = shallowRef<DistrictOutline[]>([])
const codes = shallowRef(new Map<string, string>())
const mapError = ref('')
const metersPerUnit = ref<number>()
const districts = computed(() => new Map(props.summary?.items.map(item => [item.district, item])))

/**
 * 用途 读取区县真实活跃预警数，汇总尚未覆盖时保留未知状态。
 * 参数 district 为地图或排行中的区县名称。
 * 返回值 已知预警数，尚未载入或未纳入排行时为空。
 */
function alertCount(district: string) {
  return summarizedPendingAlerts(districts.value.get(district), props.summary?.omittedDistricts)
}
type RiskRecord = ResponseSummary['items'][number]
const presentation = computed(() => props.presentation ?? 'risk')
const openOf = (record?: RiskRecord) => record ? record.high + record.medium + record.low : undefined
const alertColor = (count: number) => count >= 4 ? '#d9505e' : count >= 2 ? '#d9a441' : count > 0 ? '#4f9dd8' : '#7e93b6'
const rows = computed(() => outlines.value.map(outline => {
  const item = districts.value.get(outline.district)
  return { ...outline, code: codes.value.get(outline.district), value: item?.riskIndex, level: item?.riskLevel ?? 'none' as const, stats: item, pendingAlerts: alertCount(outline.district) }
}))
const ranking = computed(() => {
  const known = props.area?.districts.filter(name => props.locked || name !== props.area?.name)
    ?? outlines.value.map(outline => outline.district)
  const names = new Set([...districts.value.keys(), ...known])
  const items = [...names].map(name => {
    const record = districts.value.get(name)
    return { name, record, open: openOf(record), alerts: alertCount(name) }
  })
  if (presentation.value === 'alerts') return items.sort((a, b) => (b.alerts ?? -1) - (a.alerts ?? -1))
  return props.overview ? items.sort((a, b) => (b.record?.riskIndex ?? -1) - (a.record?.riskIndex ?? -1)) : items
})

/**
 * 用途 给出排名行的主数值：风险页为综合风险指数，预警页为活跃预警数。
 * 参数 row 为排行中的一行区县记录。
 * 返回值 用于排序和展示的数值，缺少统计时为空。
 */
function rankValue(row: { record?: RiskRecord; open?: number; alerts?: number }) {
  if (presentation.value === 'alerts') return row.alerts
  return row.record?.riskIndex
}

/**
 * 用途 给出排名行主数值的语义色。
 * 参数 row 为排行中的一行区县记录。
 * 返回值 与沙盘配色一致的颜色值。
 */
function rankColor(row: { record?: RiskRecord; open?: number; alerts?: number }) {
  if (presentation.value === 'alerts') return row.alerts ? alertColor(row.alerts) : '#7e93b6'
  return riskColor(row.record?.riskLevel)
}

/**
 * 用途 给出排名行名称后的补充说明。
 * 参数 row 为排行中的一行区县记录。
 * 返回值 风险页沿用系统与隐患数，预警页为空。
 */
function rankNote(row: { record?: RiskRecord; open?: number; alerts?: number }) {
  if (!row.record) return ''
  if (presentation.value === 'risk') return props.overview ? '' : `${row.record.systems} 个系统 · 未销项 ${row.open ?? 0}`
  return ''
}
const mapTitle = computed(() => presentation.value === 'alerts' ? '区县预警分布'
  : props.overview ? '区县处置态势' : '区县风险热力')
const heatLabel = computed(() => presentation.value === 'risk' && !props.overview ? '热力' : '地图')
const headCaption = computed(() => presentation.value === 'alerts' ? '活跃预警 · 按隐患所属区县统计未关闭预警'
  : '综合风险指数 · 逾期 40% / 高风险 40% / 待复测 20%')
const hintTail = computed(() => presentation.value === 'alerts' && !props.locked ? ' · 点击区县查看该区县预警'
  : presentation.value === 'risk' && !props.overview && !props.locked ? ' · 点击区县查看详情' : '')
const rankTitle = computed(() => presentation.value === 'alerts' ? '预警排行' : '风险排行')

/** 预警呈现下右上角浮层的统计行，风险呈现沿用原有模板。 */
const statRows = computed(() => {
  if (presentation.value === 'alerts') {
    if (props.selected !== null) {
      const value = props.detail?.counts.pendingAlerts
        ?? (props.selected ? alertCount(props.selected) : undefined)
      return [{ label: '活跃预警', value, red: true }]
    }
    const complete = props.summary?.omittedDistricts === 0 && rows.value.length > 0
      && rows.value.every(row => row.pendingAlerts !== undefined)
    const active = rows.value.filter(row => (row.pendingAlerts ?? 0) > 0)
    const top = [...active].sort((a, b) => (b.pendingAlerts ?? 0) - (a.pendingAlerts ?? 0))[0]
    return [
      { label: '涉及区县', value: complete ? active.length : undefined },
      { label: '活跃预警', value: complete ? active.reduce((sum, row) => sum + (row.pendingAlerts ?? 0), 0) : undefined, red: true },
      { label: '预警最多', text: complete && top ? `${top.district} ${top.pendingAlerts}` : '暂无' },
    ]
  }
  return undefined
})
const detailsOpen = computed(() => props.selected !== null && !props.locked && mode.value === 'heat')
const detailCount = computed(() => props.detail?.counts)
const status = computed(() => props.loading ? '正在读取区县统计…'
  : props.failed ? '暂时无法读取区县统计' : '当前区县暂无记录')
const legend = computed(() => {
  if (props.presentation === 'alerts') {
    return [
      { level: 'high', label: '≥ 4 条', range: '', color: '#d9505e' },
      { level: 'mid', label: '2 – 3 条', range: '', color: '#d9a441' },
      { level: 'low', label: '1 条', range: '', color: '#4f9dd8' },
      { level: 'none', label: '0 条', range: '', color: '#35507a' },
    ]
  }
  return [
    { level: 'high', label: '高', range: '66-100', color: '#e0685a' },
    { level: 'mid', label: '中', range: '34-65', color: '#d99b3a' },
    { level: 'low', label: '低', range: '1-33', color: '#3b8fc0' },
    { level: 'none', label: '无', range: '0', color: '#22455f' },
  ]
})
const captionText = computed(() => {
  if (props.presentation === 'alerts') {
    return '块高与颜色对应各区县的活跃预警数（高度按最高区县等比）。点击区县块后，整页切换为该区县的预警与处置数据。'
  }
  return '风险指数 = 逾期 40% / 高风险 40% / 待复测 20%，满分 100。\n区域隆起高度即该区县的综合风险指数' + (props.overview ? '' : '，点击可下钻') + '。'
})
const legendTitle = computed(() => props.presentation === 'alerts' ? '活跃预警分布' : '综合风险指数')

/**
 * 用途 从实际发布的同源边界计算监管会话可见的三维形状和比例尺。
 * 参数 无。
 * 返回值 本轮地图加载任务。
 */
async function loadMap() {
  if (!districtAsset) {
    mapError.value = '暂无辖区地图'
    return
  }
  mapError.value = ''
  try {
    const boundary = await loadPublishedDistrictBoundaries()
    const allowed = props.area ? boundary.filter(item => props.area?.districts.includes(item.district)) : boundary
    const { outlines: projected, metersPerUnit: scale } = projectRiskSandbox(boundary, props.area?.districts)
    metersPerUnit.value = scale
    outlines.value = projected
    codes.value = new Map(allowed.flatMap(item => item.code ? [[item.district, item.code] as const] : []))
    if (!projected.length) mapError.value = '暂无辖区地图'
  } catch {
    mapError.value = '暂时无法加载区县边界'
  }
}

/**
 * 用途 在热力图展示所选范围，重复选择同一辖区时恢复完整可见范围。
 * 参数 name 为地图或排行中的实际区县标准名称。
 * 返回值 无。
 */
function choose(name: string) {
  if (props.locked) return
  mode.value = 'heat'
  emit('select', name === props.selected ? null : name)
}

/**
 * 用途 关闭区县浮层并复位沙盘和整页统计。
 * 参数 无。
 * 返回值 无。
 */
function reset() {
  if (props.locked) return
  if (props.overview) mode.value = 'heat'
  if (props.selected === null) map.value?.resetView()
  else emit('select', null)
}

/**
 * 用途 在态势总览的地图或排名内用 Esc 返回完整可见范围。
 * 参数 event 是当前页面的键盘事件。
 * 返回值 无。
 */
function leaveSelection(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented || props.locked ||
    (mode.value !== 'rank' && props.selected === null)) return
  event.preventDefault()
  mode.value = 'heat'
  reset()
}

/**
 * 用途 返回与预警记录关联的详情入口。
 * 参数 item 为当前区县中的预警记录。
 * 返回值 站内预警详情定位。
 */
function alertLocation(item: DashboardAlert) {
  return { path: alertPath, query: { alert: item.id } }
}
onMounted(() => {
  void loadMap()
  if (props.overview) document.addEventListener('keydown', leaveSelection)
})
onScopeDispose(() => document.removeEventListener('keydown', leaveSelection))
</script>

<template>
  <section class="map-card glass" :aria-label="mapTitle">
    <header class="map-head">
      <h3>{{ mapTitle }}</h3>
      <div class="tabs" role="group" aria-label="区县展示方式">
        <button class="tab-btn" type="button" :class="{ active: mode === 'rank' }"
          :aria-pressed="mode === 'rank'" @click="mode = 'rank'">排名</button>
        <button class="tab-btn" type="button" :class="{ active: mode === 'heat' }"
          :aria-pressed="mode === 'heat'" @click="mode = 'heat'">{{ heatLabel }}</button>
      </div>
      <span class="cap grow">{{ headCaption }}</span>
      <button v-if="presentation === 'risk' && !locked && !area && (summary?.withoutDistrict.systems ?? 0) > 0"
        class="chip mini" type="button" :aria-pressed="selected === ''" @click="choose('')">未归区</button>
      <button v-if="!locked" class="chip mini" type="button" @click="reset">{{ area ? '市域' : '全域' }}</button>
    </header>

    <div class="map-wrap" :class="{ 'map-stage': overview }">
      <DashboardSandboxMap v-if="rows.length && heatShown && !mapError" ref="map" v-show="mode === 'heat'"
        :rows="rows" :meters-per-unit="metersPerUnit" :selected="selected" :locked="locked"
        :active="mode === 'heat'" :overview-presentation="overview"
        :presentation="presentation" risk-presentation @select="choose"
        @unavailable="mapError = '当前浏览器无法加载三维地图'" />
      <div v-if="mode === 'heat' && mapError" class="map-empty" role="status">
        {{ mapError }}
        <button class="chip mini" type="button" @click="loadMap">重试地图</button>
        <button class="chip mini" type="button" @click="mode = 'rank'">查看排名</button>
      </div>
      <div v-else-if="mode === 'heat' && !rows.length" class="map-empty" role="status">正在加载区县边界…</div>

      <template v-if="mode === 'heat' && rows.length && !mapError">
        <div class="map-legend">
          <div class="legend-title">{{ legendTitle }}</div>
          <div v-for="item in legend" :key="item.level" class="legend-row">
            <i class="swatch" :style="{ background: item.color }"></i>{{ item.label }}<span>{{ item.range }}</span>
          </div>
        </div>
        <div v-if="statRows" class="map-stats">
          <div class="stats-head">{{ selected === null ? scope + '概览' : scope }}</div>
          <div v-for="row in statRows" :key="row.label" class="stats-row">
            <span>{{ row.label }}</span><b :class="{ red: row.red }">{{ row.text ?? dashboardNumber(row.value) }}</b>
          </div>
        </div>
        <div v-else class="map-stats">
          <div class="stats-head">{{ selected === null && !overview ? scope + '概览' : scope }}</div>
          <div v-if="selected === null" class="stats-row"><span>{{ overview ? '涉及区县' : '区县' }}</span><b>{{ rows.length }}</b></div>
          <div v-else class="stats-row"><span>{{ overview ? '综合风险指数' : '风险指数' }}</span>
            <b>{{ dashboardNumber(detailCount?.systems ? detail?.risk.index : undefined) }}</b>
          </div>
          <div class="stats-row"><span>未销项隐患</span><b :class="{ red: !overview }">{{ dashboardNumber(openTotal) }}</b></div>
          <div v-if="overview" class="stats-row"><span>已办结</span><b class="red">{{ dashboardNumber(closedTotal) }}</b></div>
          <div v-else-if="selected === null" class="stats-row"><span>其中高风险</span>
            <b class="red">{{ dashboardNumber(openTotal ? detailCount?.high : undefined) }}</b>
          </div>
          <div class="stats-row"><span>活跃预警</span><b :class="{ red: overview }">{{ dashboardNumber(activeAlerts) }}</b></div>
        </div>
        <div v-if="summaryFailed" class="map-summary-status panel-status" role="status">
          区县数据更新失败 <button class="chip mini" type="button" @click="emit('retrySummary')">重试</button>
        </div>
        <div class="map-caption">{{ captionText }}</div>
        <div class="rotate-hint">北向上 · 拖动旋转 · 滚轮缩放{{ hintTail }}</div>
      </template>

      <div v-if="mode === 'rank'" class="rank-overlay">
        <div class="rank-head">{{ area ? area.name : '全域' }}{{ rankTitle }}</div>
        <p v-if="summaryFailed" class="panel-status" role="status">
          暂时无法更新区县排名 <button class="chip mini" type="button" @click="emit('retrySummary')">重试</button>
        </p>
        <p v-else-if="summaryLoading && !summary" class="panel-status" role="status">正在读取区县排名…</p>
        <ul class="rank-list">
          <li v-for="(row, index) in ranking" :key="row.name">
            <button class="rank-row" type="button" :disabled="locked"
              :aria-pressed="selected === row.name" @click="choose(row.name)">
              <span class="no">{{ row.record ? index + 1 : '—' }}</span>
              <span class="nm">{{ row.name }}<span v-if="rankNote(row)" class="sys">· {{ rankNote(row) }}</span></span>
              <span class="idx" :style="{ color: rankColor(row) }">{{ dashboardNumber(rankValue(row)) }}</span>
              <span v-if="row.record && presentation === 'risk'" class="lv-pill" :class="row.record.riskLevel">{{ riskLevels[row.record.riskLevel] }}</span>
            </button>
          </li>
          <li v-if="!ranking.length && !summaryLoading && !summaryFailed" class="panel-status">
            {{ presentation === 'risk' ? '暂无区县风险数据' : '暂无区县数据' }}
          </li>
        </ul>
      </div>

      <aside v-if="detailsOpen" class="detail-panel" :aria-label="scope + '详情'">
        <div class="detail-head">
          <span class="dname">{{ scope }}</span>
          <span v-if="detailCount?.systems && detail" class="lv-pill" :class="detail.risk.level">{{ riskLevels[detail.risk.level] }}</span>
          <button type="button" class="close" aria-label="关闭区县详情" @click="reset">×</button>
        </div>
        <p v-if="failed || !detail" class="panel-status" role="status">{{ status }}
          <button v-if="failed" class="chip mini" type="button" @click="emit('retryDetail')">重试</button>
        </p>
        <template v-if="detail">
          <div class="idx-line">
            <span class="big" :style="{ color: riskColor(detail.risk.level) }">
              {{ dashboardNumber(detailCount?.systems ? detail.risk.index : undefined) }}
            </span>
            <span class="cap">综合风险指数<br>涉及系统 {{ dashboardNumber(detailCount?.systems || undefined) }}</span>
          </div>
          <div class="comp">
            <div v-for="part in riskParts(detailCount?.systems ? detailCount : undefined)" :key="part.key" class="row">
              <span class="label">{{ part.name }} <i class="w">×{{ part.weight }}%</i></span>
              <span class="bar" :class="part.key"><i :style="{ width: Math.min(100, part.points ?? 0) + '%' }"></i></span>
              <span class="pct">{{ dashboardNumber(part.count) }}</span>
            </div>
          </div>

          <div class="sec-title">重点隐患（{{ detail.tasks.length }}）</div>
          <ul class="mini-list">
            <li v-for="item in detail.tasks" :key="item.id" :class="{ clickable: canOpen(hazardPath(item.id)) }">
              <component :is="canOpen(hazardPath(item.id)) ? RouterLink : 'span'" :to="hazardPath(item.id)">
                <span class="tag" :class="item.severity === 'medium' ? 'tag-mid' : 'tag-' + item.severity">
                  {{ item.severity === 'high' ? '高' : item.severity === 'medium' ? '中' : '低' }}
                </span>{{ item.title }}<span class="when">截止 {{ item.deadline }}</span>
              </component>
            </li>
            <li v-if="!detail.tasks.length" class="panel-status">暂无重点隐患</li>
          </ul>
          <div class="sec-title">最新预警（{{ detail.alerts.length }}）</div>
          <ul class="mini-list">
            <li v-for="item in detail.alerts" :key="item.id" :class="{ clickable: canOpen(alertLocation(item)) }">
              <component :is="canOpen(alertLocation(item)) ? RouterLink : 'span'" :to="alertLocation(item)">
                {{ alertTypes[item.type] ?? item.type }} · {{ item.systemName }}
                <span class="when">{{ dashboardTime(item.triggeredAt) }}</span>
              </component>
            </li>
            <li v-if="!detail.alerts.length" class="panel-status">暂无预警</li>
          </ul>
          <div class="sec-title">处置建议</div>
          <ul class="mini-list">
            <li v-if="detail.duty.total">{{ detail.duty.conclusion }}</li>
            <li v-else class="panel-status">当前范围暂无待办事项</li>
            <li v-if="detail.alerts.length && scopedAlertsLocation && canOpen(scopedAlertsLocation)" class="clickable">
              <RouterLink :to="scopedAlertsLocation">查看{{ scope }}预警 →</RouterLink>
            </li>
          </ul>
        </template>
      </aside>
    </div>
  </section>
</template>

<style src="./dashboardRiskAnalysis.css"></style>
