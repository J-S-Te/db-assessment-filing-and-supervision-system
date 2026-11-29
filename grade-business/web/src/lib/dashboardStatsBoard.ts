import type { DashboardCompletionDelta, DashboardComparison, DashboardMetricDelta } from './dashboard'
import { metricPercent, type DashboardDay, type MetricSlice } from './dashboardMetrics.ts'
import type { ResponseSummary } from './districtResponse'

/** 统计分析对比图使用的四项业务量，顺序与趋势图一致。 */
export const statsVolumeMetrics = [
  { key: 'filingsCreated', label: '新增备案' },
  { key: 'reportsCreated', label: '新增测评报告' },
  { key: 'alertsTriggered', label: '触发预警' },
  { key: 'hazardsClosed', label: '隐患销项' },
] as const
type VolumeMetric = typeof statsVolumeMetrics[number]

export type StatsVolumeRow = VolumeMetric & { delta?: DashboardMetricDelta }
export type StatsDistrictRow = { district: string; systems: number; open: number; alerts: number }

/** 区县对比图最多展示的区县数，避免区县较多时条形过密。 */
export const statsDistrictLimit = 8

/**
 * 用途 把同比环比结果整理成对比图的业务量行。
 * 参数 comparison 为当前范围的窗口对比，缺少时各行没有对比数据。
 * 返回值 四项业务量及其对应的变化量。
 */
export function statsVolumeRows(comparison?: DashboardComparison): StatsVolumeRow[] {
  return statsVolumeMetrics.map(metric => ({ ...metric, delta: comparison?.[metric.key] }))
}

/**
 * 用途 判断一项业务量是否有可用的上期对比。
 * 参数 row 为对比图的一行。
 * 返回值 上期窗口可以参与比较时为真。
 */
function hasPrevious(row: StatsVolumeRow) {
  return Boolean(row.delta && !row.delta.previousUnavailable)
}

/**
 * 用途 给出业务量较上期的变化文字。
 * 参数 rows 为对比图的业务量行。
 * 返回值 依次列出有增减的业务；全部持平时说明持平。
 */
export function statsVolumeChanges(rows: readonly StatsVolumeRow[]): string {
  const moved = rows.filter(row => hasPrevious(row) && row.delta!.change !== 0)
  if (!moved.length) return rows.some(hasPrevious) ? '各项业务量较上期持平' : ''
  return moved.map(row => `${row.label} ${row.delta!.change > 0 ? '+' : ''}${row.delta!.change}`).join('、')
}

/**
 * 用途 生成业务量环比的分析结论。
 * 参数 rows 为对比图的业务量行。
 * 返回值 列出增减业务并提示动向不利的业务。
 */
export function statsVolumeInsight(rows: readonly StatsVolumeRow[]): string {
  if (!rows.some(hasPrevious)) return '暂无上期对比数据。'
  const changes = statsVolumeChanges(rows)
  const worse = rows.filter(row => hasPrevious(row) && row.delta!.change !== 0 && row.delta!.worse).map(row => row.label)
  const text = changes.startsWith('各项') ? `${changes}。` : `较上期：${changes}。`
  return worse.length ? `${text}${worse.join('、')}动向需关注。` : text
}

/**
 * 用途 按口径生成业务量同比环比的分组柱状图配置。
 * 参数 rows 为对比图的业务量行，hasYearAgo 表示去年同期窗口是否有可用数据。
 * 返回值 本期、上期、去年同期三组柱及其坐标轴和提示。
 */
export function statsCompareOption(rows: readonly StatsVolumeRow[], hasYearAgo: boolean) {
  const pick = (read: (delta: DashboardMetricDelta) => number | undefined) =>
    rows.map(row => row.delta && !row.delta.previousUnavailable ? read(row.delta) ?? 0 : null)
  const series = [
    { id: 'current', name: '本期', color: '#35d6ff', data: rows.map(row => row.delta?.current ?? null) },
    { id: 'previous', name: '上期', color: '#839bbb', data: pick(delta => delta.previous) },
    { id: 'yearAgo', name: '去年同期', color: '#af9bff',
      data: hasYearAgo ? rows.map(row => row.delta?.yearAgo ?? null) : [] },
  ]
  return {
    animation: false,
    grid: { top: 24, right: 12, bottom: 4, left: 4, outerBoundsMode: 'same' as const },
    xAxis: {
      type: 'category' as const, data: rows.map(row => row.label),
      axisLabel: { color: '#9bb5ca', fontSize: 11, interval: 0 },
      axisTick: { show: false }, axisLine: { lineStyle: { color: '#2a4864' } },
    },
    yAxis: {
      type: 'value' as const, min: 0, minInterval: 1,
      axisLabel: { color: '#9bb5ca', fontSize: 10 },
      splitLine: { lineStyle: { color: '#294560', type: 'dashed' as const } },
    },
    tooltip: { trigger: 'axis' as const, renderMode: 'richText' as const, confine: true,
      textStyle: { color: '#e7f4fb', fontSize: 11 }, backgroundColor: '#0a2035', borderColor: '#35678d' },
    series: series.map(item => ({
      id: item.id, name: item.name, type: 'bar' as const, data: item.data, barMaxWidth: 20,
      itemStyle: { color: item.color, borderRadius: [3, 3, 0, 0] },
      label: { show: true, position: 'top' as const, color: '#c8edff', fontSize: 10 },
    })),
  }
}

/**
 * 用途 把区县风险统计整理成区县对比行。
 * 参数 summary 为当前范围的区县风险统计。
 * 返回值 按未销项隐患、活跃预警降序排列的区县行，名称升序兜底。
 */
export function statsDistrictRows(summary?: ResponseSummary): StatsDistrictRow[] {
  return [...(summary?.items ?? [])]
    .map(item => ({ district: item.district, systems: item.systems,
      open: item.high + item.medium + item.low, alerts: item.pendingAlerts }))
    .sort((a, b) => b.open - a.open || b.alerts - a.alerts || a.district.localeCompare(b.district, 'zh'))
}

/**
 * 用途 生成区县业务对比的横向分组条形图配置。
 * 参数 rows 为已排序的区县对比行。
 * 返回值 涉及系统、未销项隐患、活跃预警三组条及其坐标轴和提示。
 */
export function statsDistrictOption(rows: readonly StatsDistrictRow[]) {
  const metrics = [
    { key: 'systems', name: '涉及系统', color: '#58afff' },
    { key: 'open', name: '未销项隐患', color: '#ff7878' },
    { key: 'alerts', name: '活跃预警', color: '#f2b347' },
  ] as const
  return {
    animation: false,
    grid: { top: 10, right: 30, bottom: 4, left: 4, outerBoundsMode: 'same' as const },
    xAxis: {
      type: 'value' as const, min: 0, minInterval: 1,
      axisLabel: { color: '#9bb5ca', fontSize: 10 },
      splitLine: { lineStyle: { color: '#294560', type: 'dashed' as const } },
    },
    yAxis: {
      type: 'category' as const, inverse: true, data: rows.map(row => row.district),
      axisLabel: { color: '#c8edff', fontSize: 11 },
      axisTick: { show: false }, axisLine: { lineStyle: { color: '#2a4864' } },
    },
    tooltip: { trigger: 'axis' as const, axisPointer: { type: 'shadow' as const },
      renderMode: 'richText' as const, confine: true,
      textStyle: { color: '#e7f4fb', fontSize: 11 }, backgroundColor: '#0a2035', borderColor: '#35678d' },
    series: metrics.map(metric => ({
      id: metric.key, name: metric.name, type: 'bar' as const, barMaxWidth: 12,
      data: rows.map(row => row[metric.key]),
      itemStyle: { color: metric.color, borderRadius: [0, 3, 3, 0] },
      label: { show: true, position: 'right' as const, color: '#c8edff', fontSize: 10 },
    })),
  }
}

/**
 * 用途 生成区县对比的分析结论。
 * 参数 rows 为已排序的区县对比行，omitted 为图表未展示的区县数。
 * 返回值 隐患和预警集中的区县，以及未展示区县的提示。
 */
export function statsDistrictInsight(rows: readonly StatsDistrictRow[], omitted: number): string {
  if (!rows.length) return '暂无区县统计数据。'
  const top = rows[0]!.open
  const leaders = top > 0 ? rows.filter(row => row.open === top).map(row => row.district) : []
  const mostAlerts = Math.max(...rows.map(row => row.alerts))
  const alertLeaders = rows.filter(row => row.alerts > 0 && row.alerts === mostAlerts).map(row => row.district)
  const parts: string[] = []
  if (leaders.length) parts.push(`${leaders.join('、')}未销项隐患最多${leaders.length > 1 ? '（并列）' : ''}，各 ${top} 项`)
  if (alertLeaders.length) parts.push(`活跃预警集中在${alertLeaders.join('、')}，各 ${mostAlerts} 条`)
  if (omitted > 0) parts.push(`另有 ${omitted} 个区县未在图中展示`)
  return parts.length ? parts.join('；') + '。' : '各区县暂无未销项隐患和活跃预警。'
}

/**
 * 用途 把未销项隐患按严重度拆成环图扇区。
 * 参数 open 为当前范围各严重度的未销项隐患数。
 * 返回值 高、中、低风险三个扇区，缺少统计时为空。
 */
export function statsHazardSlices(open?: { high: number; medium: number; low: number }): MetricSlice[] {
  if (!open) return []
  return [
    { label: '高风险', count: open.high, tone: 'red' },
    { label: '中风险', count: open.medium, tone: 'amber' },
    { label: '低风险', count: open.low, tone: 'blue' },
  ]
}

/**
 * 用途 生成整改完成环图的扇区。
 * 参数 closed、total 为同一范围的已销项数和隐患总数。
 * 返回值 已销项与未销项两个扇区，没有隐患记录时为空。
 */
export function statsCompletionSlices(closed?: number, total?: number): MetricSlice[] {
  if (closed === undefined || total === undefined || total <= 0) return []
  return [
    { label: '已销项', count: closed, tone: 'teal' },
    { label: '未销项', count: Math.max(0, total - closed), tone: 'slate' },
  ]
}

/**
 * 用途 生成隐患整改的分析结论。
 * 参数 input 含销项与总数、完成率对比、逾期和待复测数量。
 * 返回值 完成率及其较上期变化，加上需要关注的逾期与待复测隐患。
 */
export function statsHazardInsight(input: {
  closed?: number; total?: number; completion?: DashboardCompletionDelta; overdue?: number; pendingRetest?: number
}): string {
  const rate = metricPercent(input.closed, input.total)
  if (rate === undefined) return '暂无隐患记录。'
  const change = input.completion?.hasPrevious ? input.completion.change : 0
  const trend = !input.completion?.hasPrevious ? ''
    : change === 0 ? '，较上期持平' : `，较上期${change > 0 ? '上升' : '下降'} ${Math.abs(change)} 个百分点`
  const open = Math.max(0, (input.total ?? 0) - (input.closed ?? 0))
  const notes: string[] = []
  if (input.overdue) notes.push('建议优先督办逾期隐患')
  if (input.pendingRetest) notes.push(`${input.pendingRetest} 项待复测`)
  const overdueNote = input.overdue ? `，其中 ${input.overdue} 项已逾期` : '，暂无逾期'
  return `未销项 ${open} 项${overdueNote}，整改完成率 ${rate}%${trend}。${notes.length ? notes.join('，') + '。' : ''}`
}

/**
 * 用途 汇总近若干日的业务量。
 * 参数 trend 为按日升序的业务记录，days 为包含当天的天数。
 * 返回值 四项业务量在窗口内的合计。
 */
export function statsVolumeTotals(trend: readonly DashboardDay[] | undefined, days: number) {
  const daysInRange = trend?.slice(-days) ?? []
  return {
    filingsCreated: daysInRange.reduce((total, day) => total + day.filingsCreated, 0),
    reportsCreated: daysInRange.reduce((total, day) => total + day.reportsCreated, 0),
    alertsTriggered: daysInRange.reduce((total, day) => total + day.alertsTriggered, 0),
    hazardsClosed: daysInRange.reduce((total, day) => total + day.hazardsClosed, 0),
  }
}

/**
 * 用途 生成统计分析页顶部的态势结论。
 * 参数 input 含趋势窗口天数、业务趋势、窗口对比、销项与总数、逾期数和区县对比行。
 * 返回值 依次说明窗口业务量、环比变化、整改进度和隐患集中的区县。
 */
export function statsConclusion(input: {
  days: number; trend?: readonly DashboardDay[]; comparison?: DashboardComparison
  closed?: number; total?: number; overdue?: number; districts?: readonly StatsDistrictRow[]
}): string {
  const totals = statsVolumeTotals(input.trend, input.days)
  const parts: string[] = []
  if (input.trend?.length) {
    parts.push(`近 ${input.days} 日新增备案 ${totals.filingsCreated}、测评报告 ${totals.reportsCreated}`
      + `、触发预警 ${totals.alertsTriggered}、隐患销项 ${totals.hazardsClosed}`)
  }
  const changes = statsVolumeChanges(statsVolumeRows(input.comparison))
  if (changes) parts.push(changes.startsWith('各项') ? changes : `较上期：${changes}`)
  if (input.total) {
    const rate = metricPercent(input.closed, input.total) ?? 0
    parts.push(`未销项隐患 ${Math.max(0, input.total - (input.closed ?? 0))} 项中 ${input.overdue ?? 0} 项已逾期，整改完成率 ${rate}%`)
  }
  const leaders = input.districts?.filter(row => row.open > 0 && row.open === input.districts![0]!.open) ?? []
  if (leaders.length) parts.push(`${leaders.map(row => row.district).join('、')}隐患居前`)
  return parts.length ? parts.join('；') + '。' : '暂无业务统计。'
}
