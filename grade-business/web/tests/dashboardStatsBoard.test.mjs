import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  statsCompareOption, statsCompletionSlices, statsConclusion, statsDistrictInsight, statsDistrictOption,
  statsDistrictRows, statsHazardInsight, statsHazardSlices, statsVolumeChanges, statsVolumeInsight,
  statsVolumeRows, statsVolumeTotals,
} from '../src/lib/dashboardStatsBoard.ts'

/** 构造一项业务量的窗口对比数据。 */
const delta = (current, previous, yearAgo, change, worse, extra = {}) => ({
  current, previous, yearAgo, change, rate: null, worse, ...extra,
})

/** 构造区县风险统计行，字段顺序与真实接口一致。 */
const row = (district, systems, high, medium, low, pendingAlerts) => ({
  district, systems, high, medium, low, pendingAlerts,
})

/** 构造某一天的日趋势记录。 */
const day = (date, filingsCreated, reportsCreated, alertsTriggered, hazardsClosed) => ({
  date, filingsCreated, reportsCreated, alertsTriggered, hazardsClosed,
})

test('对比图业务量固定四项，顺序与趋势图一致，缺对比数据时不下发数值', () => {
  const rows = statsVolumeRows()
  assert.deepEqual(rows.map(item => item.label), ['新增备案', '新增测评报告', '触发预警', '隐患销项'])
  assert.deepEqual(rows.map(item => item.key),
    ['filingsCreated', 'reportsCreated', 'alertsTriggered', 'hazardsClosed'])
  rows.forEach(item => assert.equal(item.delta, undefined))
})

test('业务量变化按增减列出，全部持平时说明持平，无上期数据时为空', () => {
  const moved = statsVolumeChanges(statsVolumeRows({
    filingsCreated: delta(12, 10, 8, 2, false),
    reportsCreated: delta(5, 8, 4, -3, true),
    alertsTriggered: delta(7, 7, 3, 0, false),
    hazardsClosed: delta(1, 1, 0, 0, false),
  }))
  assert.equal(moved, '新增备案 +2、新增测评报告 -3')

  const flat = statsVolumeChanges(statsVolumeRows({
    filingsCreated: delta(4, 4, 0, 0, false),
    reportsCreated: delta(2, 2, 1, 0, false),
    alertsTriggered: delta(0, 0, 0, 0, false),
    hazardsClosed: delta(3, 3, 2, 0, false),
  }))
  assert.equal(flat, '各项业务量较上期持平')

  assert.equal(statsVolumeChanges(statsVolumeRows()), '')
})

test('业务量结论不重复“较上期”，恶化业务单独提示', () => {
  const flat = statsVolumeRows({
    filingsCreated: delta(4, 4, 2, 0, false),
    reportsCreated: delta(2, 2, 1, 0, false),
    alertsTriggered: delta(3, 3, 1, 0, false),
    hazardsClosed: delta(3, 3, 2, 0, false),
  })
  // 仓内统一按“各项业务量较上期持平”起句，不再叠加“较上期：”前缀。
  assert.equal(statsVolumeInsight(flat), '各项业务量较上期持平。')

  const insight = statsVolumeInsight(statsVolumeRows({
    filingsCreated: delta(12, 10, 8, 2, false),
    reportsCreated: delta(5, 8, 4, -3, true),
    alertsTriggered: delta(7, 7, 3, 0, false),
    hazardsClosed: delta(1, 1, 0, 0, false),
  }))
  assert.equal(insight, '较上期：新增备案 +2、新增测评报告 -3。新增测评报告动向需关注。')

  assert.equal(statsVolumeInsight(statsVolumeRows()), '暂无上期对比数据。')
})

test('同比环比图表含本期、上期、去年同期三组柱，缺数据的位置留空不补 0', () => {
  const rows = statsVolumeRows({
    filingsCreated: delta(12, 10, 8, 2, false),
    reportsCreated: delta(5, 0, 0, 0, false, { previousUnavailable: true }),
    alertsTriggered: delta(7, 9, 3, -2, false),
    hazardsClosed: delta(1, 1, 0, 0, false),
  })
  const option = statsCompareOption(rows, false)
  assert.deepEqual(option.xAxis.data, ['新增备案', '新增测评报告', '触发预警', '隐患销项'])
  assert.deepEqual(option.series[0].data, [12, 5, 7, 1])
  // 上期不可用的一行必须是空值，避免把“没有数据”画成 0。
  assert.deepEqual(option.series[1].data, [10, null, 9, 1])
  assert.deepEqual(option.series[2].data, [])
  assert.equal(option.series[2].type, 'bar')
})

test('去年同期可用时才下发同比数据', () => {
  const rows = statsVolumeRows({
    filingsCreated: delta(12, 10, 8, 2, false),
    reportsCreated: delta(5, 8, 4, -3, false),
    alertsTriggered: delta(7, 9, 3, -2, false),
    hazardsClosed: delta(1, 1, 0, 0, false),
  })
  const option = statsCompareOption(rows, true)
  assert.deepEqual(option.series[2].data, [8, 4, 3, 0])
})

test('区县对比行按未销项隐患、活跃预警降序，隐患数为三档之和', () => {
  const rows = statsDistrictRows({
    items: [
      row('开化县', 2, 0, 1, 0, 1),
      row('柯城区', 9, 3, 2, 1, 3),
      row('衢江区', 5, 3, 2, 1, 6),
      row('龙游县', 1, 0, 0, 0, 0),
    ],
  })
  // 柯城与衢江未销项隐患同为 6 项，按活跃预警降序，衢江 6 条排在柯城 3 条之前。
  assert.deepEqual(rows.map(item => item.district), ['衢江区', '柯城区', '开化县', '龙游县'])
  assert.equal(rows[0].open, 6)
  assert.equal(rows[0].alerts, 6)
  assert.equal(rows[1].alerts, 3)
  assert.deepEqual(statsDistrictRows(), [])
})

test('区县对比条形图按区县名做类目轴并输出三条指标', () => {
  const option = statsDistrictOption([
    { district: '柯城区', systems: 9, open: 6, alerts: 3 },
    { district: '衢江区', systems: 5, open: 6, alerts: 6 },
  ])
  assert.deepEqual(option.yAxis.data, ['柯城区', '衢江区'])
  assert.deepEqual(option.series.map(item => item.name), ['涉及系统', '未销项隐患', '活跃预警'])
  assert.deepEqual(option.series[0].data, [9, 5])
  assert.deepEqual(option.series[1].data, [6, 6])
  assert.deepEqual(option.series[2].data, [3, 6])
})

test('区县结论点出并列最多、预警集中与未展示的区县数', () => {
  const rows = [
    { district: '柯城区', systems: 9, open: 6, alerts: 3 },
    { district: '衢江区', systems: 5, open: 6, alerts: 6 },
    { district: '龙游县', systems: 1, open: 0, alerts: 0 },
  ]
  assert.equal(statsDistrictInsight(rows, 2),
    '柯城区、衢江区未销项隐患最多（并列），各 6 项；活跃预警集中在衢江区，各 6 条；另有 2 个区县未在图中展示。')
  assert.equal(statsDistrictInsight([], 0), '暂无区县统计数据。')
  assert.equal(statsDistrictInsight([{ district: '开化县', systems: 2, open: 0, alerts: 0 }], 0),
    '各区县暂无未销项隐患和活跃预警。')
})

test('隐患结构环图按高、中、低三档拆分，缺统计时为空', () => {
  assert.deepEqual(statsHazardSlices(), [])
  assert.deepEqual(statsHazardSlices({ high: 3, medium: 2, low: 5 }),
    [{ label: '高风险', count: 3, tone: 'red' }, { label: '中风险', count: 2, tone: 'amber' },
      { label: '低风险', count: 5, tone: 'blue' }])
})

test('整改完成环图在无隐患记录时为空，超出总数的已销项不产生负数', () => {
  assert.deepEqual(statsCompletionSlices(3, 0), [])
  assert.deepEqual(statsCompletionSlices(undefined, 10), [])
  assert.deepEqual(statsCompletionSlices(3, 10),
    [{ label: '已销项', count: 3, tone: 'teal' }, { label: '未销项', count: 7, tone: 'slate' }])
  assert.deepEqual(statsCompletionSlices(12, 10),
    [{ label: '已销项', count: 12, tone: 'teal' }, { label: '未销项', count: 0, tone: 'slate' }])
})

test('隐患整改结论给出完成率、逾期与待复测提示', () => {
  assert.equal(statsHazardInsight({}), '暂无隐患记录。')
  assert.equal(statsHazardInsight({ closed: 6, total: 10 }),
    '未销项 4 项，暂无逾期，整改完成率 60%。')
  assert.equal(statsHazardInsight({
    closed: 6, total: 10, overdue: 2, pendingRetest: 1,
    completion: { current: 60, previous: 55, yearAgo: 50, change: 5, hasCurrent: true, hasPrevious: true, hasYearAgo: true },
  }), '未销项 4 项，其中 2 项已逾期，整改完成率 60%，较上期上升 5 个百分点。建议优先督办逾期隐患，1 项待复测。')
  assert.equal(statsHazardInsight({ closed: 6, total: 10, completion: { change: 0, hasPrevious: true } }),
    '未销项 4 项，暂无逾期，整改完成率 60%，较上期持平。')
})

test('窗口业务量只汇总最近若干天', () => {
  const trend = [
    day('2026-11-26', 50, 50, 50, 50),
    day('2026-11-27', 2, 1, 3, 0),
    day('2026-11-28', 4, 2, 1, 3),
  ]
  assert.deepEqual(statsVolumeTotals(trend, 2),
    { filingsCreated: 6, reportsCreated: 3, alertsTriggered: 4, hazardsClosed: 3 })
  assert.deepEqual(statsVolumeTotals(undefined, 7),
    { filingsCreated: 0, reportsCreated: 0, alertsTriggered: 0, hazardsClosed: 0 })
})

test('顶部结论依次覆盖窗口业务量、环比、整改进度与隐患居前区县', () => {
  const conclusion = statsConclusion({
    days: 7,
    trend: [day('2026-11-28', 12, 5, 7, 3)],
    comparison: {
      filingsCreated: delta(12, 10, 0, 2, false),
      reportsCreated: delta(5, 5, 0, 0, false),
      alertsTriggered: delta(7, 7, 0, 0, false),
      hazardsClosed: delta(3, 1, 0, 2, false),
    },
    closed: 6, total: 10, overdue: 2,
    districts: [
      { district: '柯城区', systems: 9, open: 6, alerts: 3 },
      { district: '开化县', systems: 1, open: 1, alerts: 0 },
    ],
  })
  assert.equal(conclusion, '近 7 日新增备案 12、测评报告 5、触发预警 7、隐患销项 3；'
    + '较上期：新增备案 +2、隐患销项 +2；未销项隐患 4 项中 2 项已逾期，整改完成率 60%；柯城区隐患居前。')
  assert.equal(statsConclusion({ days: 7 }), '暂无业务统计。')
})
