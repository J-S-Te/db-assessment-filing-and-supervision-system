/* 演示数据：口径与线上驾驶舱 / 真实接口字段一致，数值为脱敏演示值 */

export const META = { province: '浙江省', city: '衢州市', mode: 'demo' };

/*
 * 综合风险指数 = 0.4*逾期 + 0.4*高风险 + 0.2*待复测（各分量 0-100），封顶 100。
 * 分级阈值与线上图例一致：高 66-100 / 中 34-65 / 低 1-33 / 无 0。
 * 各字段对应真实接口：districtResponse 的 counts（systems/high/medium/low）+ overdue/pendingRetest。
 */
export const DISTRICTS = [
  {
    name: '柯城区', code: '330802', systems: 34, high: 78, mid: 42, low: 20, overdue: 90, retest: 35, hazards: 8, alerts: 6,
    open: { high: 4, mid: 3, low: 1 },
    duty: { overdue: 1, pendingReview: 2, pendingAlerts: 4, pendingPlanReview: 2 },
    alertStatus: { pending: 4, processing: 2, closed: 18 },
  },
  {
    name: '衢江区', code: '330803', systems: 28, high: 48, mid: 30, low: 18, overdue: 55, retest: 36, hazards: 6, alerts: 4,
    open: { high: 2, mid: 3, low: 1 },
    duty: { overdue: 1, pendingReview: 1, pendingAlerts: 3, pendingPlanReview: 1 },
    alertStatus: { pending: 3, processing: 1, closed: 14 },
  },
  {
    name: '常山县', code: '330822', systems: 19, high: 38, mid: 26, low: 14, overdue: 40, retest: 30, hazards: 4, alerts: 3,
    open: { high: 1, mid: 2, low: 1 },
    duty: { overdue: 0, pendingReview: 1, pendingAlerts: 2, pendingPlanReview: 1 },
    alertStatus: { pending: 2, processing: 1, closed: 9 },
  },
  {
    name: '龙游县', code: '330825', systems: 16, high: 15, mid: 12, low: 9, overdue: 25, retest: 10, hazards: 2, alerts: 2,
    open: { high: 1, mid: 1, low: 0 },
    duty: { overdue: 0, pendingReview: 0, pendingAlerts: 1, pendingPlanReview: 1 },
    alertStatus: { pending: 1, processing: 1, closed: 6 },
  },
  {
    name: '开化县', code: '330824', systems: 12, high: 10, mid: 8, low: 6, overdue: 15, retest: 8, hazards: 1, alerts: 1,
    open: { high: 0, mid: 0, low: 1 },
    duty: { overdue: 0, pendingReview: 0, pendingAlerts: 1, pendingPlanReview: 0 },
    alertStatus: { pending: 1, processing: 0, closed: 4 },
  },
  {
    name: '江山市', code: '330881', systems: 11, high: 8, mid: 6, low: 4, overdue: 10, retest: 5, hazards: 0, alerts: 1,
    open: { high: 0, mid: 0, low: 0 },
    duty: { overdue: 0, pendingReview: 0, pendingAlerts: 0, pendingPlanReview: 0 },
    alertStatus: { pending: 0, processing: 1, closed: 3 },
  },
].map((d) => {
  const index = Math.min(100, Math.round(0.4 * d.overdue + 0.4 * d.high + 0.2 * d.retest));
  const level = index >= 66 ? 'high' : index >= 34 ? 'mid' : index > 0 ? 'low' : 'none';
  const levelText = { high: '高风险', mid: '中风险', low: '低风险', none: '无风险' }[level];
  return { ...d, index, level, levelText };
});

/* 区县数量合计，供区县范围按占比缩放趋势/行业/共性数据 */
export const TOTAL_SYSTEMS = DISTRICTS.reduce((s, d) => s + d.systems, 0);

/* 区县下钻内容（隐患 / 预警） */
export const DETAIL = {
  '柯城区': {
    hazards: [
      { tag: '高', text: '示例单位A 智慧园区系统 · 高危漏洞未整改（第3轮）', when: '剩 3 日' },
      { tag: '中', text: '示例单位A 门禁子系统 · 整改佐证待复核', when: '剩 7 日' },
      { tag: '中', text: '示例单位B 官网系统 · 本轮复测待安排', when: '剩 9 日' }
    ],
    alerts: [
      { text: '等保测评到期临期（30 日内）', when: '今天 01:12' },
      { text: '整改单退回补正提醒', when: '昨天 18:40' },
      { text: '备案材料有效期到期提醒', when: '昨天 09:15' }
    ]
  },
  '衢江区': {
    hazards: [
      { tag: '中', text: '示例单位C 业务系统 · 整改佐证待复核', when: '剩 5 日' },
      { tag: '低', text: '示例单位D 内网系统 · 弱口令已复测通过', when: '已办结' }
    ],
    alerts: [
      { text: '等保测评到期提醒', when: '今天 00:47' },
      { text: '公告签收超时提醒', when: '昨天 16:02' }
    ]
  },
  '常山县': {
    hazards: [{ tag: '中', text: '示例单位E 门户系统 · 整改规划审核中', when: '剩 6 日' }],
    alerts: [{ text: '整改规划逾期提醒（2 个工作日）', when: '昨天 23:21' }]
  },
  '龙游县': {
    hazards: [{ tag: '低', text: '示例单位F 办公系统 · 佐证补传中', when: '剩 12 日' }],
    alerts: [{ text: '实施报备变更额度提醒', when: '昨天 22:36' }]
  },
  '开化县': {
    hazards: [{ tag: '低', text: '示例单位G 监控系统 · 待复测安排', when: '剩 15 日' }],
    alerts: [{ text: '隐患复测报告送达提醒', when: '昨天 21:44' }]
  },
  '江山市': {
    hazards: [],
    alerts: [{ text: '备案终审通过通知', when: '昨天 15:30' }]
  }
};

/* 结论条（对应真实 duty 汇总） */
export const CONCLUSION = { total: 14, overdue: 2, alerts: 17, worst: '柯城区' };

/* 全域综合风险指数（对应 snapshot.risk：index/score/level/weights） */
export const RISK_INDEX = {
  index: 42,
  level: 'mid',
  weights: '逾期 40% / 高风险 40% / 待复测 20%',
  compare: { period: '30日 +4.2 ↑', periodTone: 'up', year: '同比 —', yearTone: '' },
  /* 三项分量的原始分（0-100），用于贡献拆解 */
  parts: { overdue: 39, highRisk: 33, retest: 17 }
};

/* 未销项风险构成（对应 statistics.openHazards：high/medium/low） */
export const OPEN_RISK = {
  total: 21, high: 8, mid: 9, low: 4,
  compare: '30日 +1 ↑'
};

/* 风险趋势（对应 statistics.trend 三序列 × 三窗口） */
export const TREND = {
  7: {
    filings: [4, 6, 3, 8, 5, 9, 7],
    alerts: [2, 3, 1, 4, 2, 3, 2],
    closed: [1, 2, 2, 1, 3, 2, 4]
  },
  14: {
    filings: [3, 5, 4, 6, 2, 7, 5, 8, 4, 6, 3, 9, 6, 7],
    alerts: [1, 2, 2, 3, 1, 4, 2, 3, 2, 4, 1, 3, 2, 3],
    closed: [1, 1, 2, 2, 1, 3, 2, 2, 3, 1, 2, 4, 2, 3]
  },
  30: {
    filings: [4, 2, 6, 3, 5, 8, 4, 2, 7, 5, 6, 3, 8, 5, 4, 9, 6, 3, 7, 5, 8, 4, 6, 2, 9, 5, 7, 3, 6, 8],
    alerts: [2, 1, 3, 1, 2, 4, 2, 1, 3, 2, 3, 1, 4, 2, 1, 3, 2, 1, 3, 2, 4, 1, 2, 1, 3, 2, 3, 1, 2, 4],
    closed: [1, 2, 1, 2, 3, 1, 2, 2, 1, 3, 2, 1, 2, 3, 1, 2, 4, 1, 2, 2, 3, 1, 2, 1, 3, 2, 1, 2, 3, 2]
  }
};

/* 地图右上统计盒（全域口径） */
export const MAP_STATS = { districts: 6, hazards: 21, high: 8, alerts: 17 };

/* 高风险隐患系统（对应 statistics.highRiskSystems：filingId/systemName/organizationName/count） */
export const HIGH_RISK_SYSTEMS = [
  { name: '智慧园区管理系统', org: '示例单位A（柯城区）', count: 6, note: '高危漏洞未整改（第3轮）', when: '剩 3 日' },
  { name: '政务服务平台', org: '示例单位C（衢江区）', count: 5, note: '整改佐证待复核', when: '剩 5 日' },
  { name: '门户网站群系统', org: '示例单位B（柯城区）', count: 4, note: '本轮复测待安排', when: '剩 9 日' },
  { name: '一体化办公系统', org: '示例单位E（常山县）', count: 3, note: '整改规划审核中', when: '剩 6 日' },
  { name: '视频监控联网系统', org: '示例单位G（开化县）', count: 2, note: '待复测安排', when: '剩 15 日' },
  { name: '内部文档管理系统', org: '示例单位F（龙游县）', count: 2, note: '整改佐证补传中', when: '剩 12 日' }
];

/* 实时预警（对应 DashboardAlert 列表） */
export const LATEST_ALERTS = [
  { time: '01:12', level: '高', text: '柯城区 · 示例单位A 智慧园区系统 高危漏洞未整改（第3轮）' },
  { time: '00:47', level: '中', text: '衢江区 · 示例单位B 测评报告临期提醒（剩余 5 个工作日）' },
  { time: '23:58', level: '低', text: '市本级 · 示例单位C 备案材料预审通过，待人工复核' },
  { time: '23:21', level: '高', text: '常山县 · 示例单位D 整改规划已逾期 2 个工作日' },
  { time: '22:36', level: '中', text: '龙游县 · 示例单位E 实施报备变更额度已用满' },
  { time: '21:44', level: '低', text: '开化县 · 示例单位F 隐患复测报告已送达，待销项确认' },
  { time: '20:18', level: '低', text: '市本级 · 全域预警规则扫描完成，新增命中 2 条' },
  { time: '19:52', level: '低', text: '衢江区 · 示例单位D 内网系统弱口令已复测通过' }
];

/* 风险待办（对应 duty / counts，全部可点击跳转） */
export const DUTY_ROWS = [
  { icon: '⏱', label: '已逾期隐患', value: 2, hot: true, go: '/hazards?due=overdue' },
  { icon: '🛡', label: '待监管复核隐患', value: 4, go: '/hazards?status=pending_review' },
  { icon: '⚠', label: '待处理预警', value: 11, go: '/alerts?status=pending' },
  { icon: '✎', label: '待审核整改规划', value: 5, go: '/remediations?status=pending_review' }
];

/* 预警处置分布（对应 alertCounts：pending/processing/closed/total） */
export const ALERT_STATUS = {
  pending: 11, processing: 6, closed: 54,
  items: [
    { label: '待处理', value: 11, color: '#ff5d6c' },
    { label: '处理中', value: 6, color: '#ffb84d' },
    { label: '已关闭', value: 54, color: '#3ddc97' }
  ]
};

/* 高风险行业 TOP（对应 dashboard/analytics 的 industries，按未销项计数） */
export const INDUSTRIES = [
  { label: '医疗卫生', high: 4, mid: 3, low: 1 },
  { label: '教育', high: 2, mid: 3, low: 1 },
  { label: '政务服务', high: 1, mid: 2, low: 2 },
  { label: '金融', high: 1, mid: 1, low: 0 },
  { label: '交通', high: 0, mid: 2, low: 1 }
];

/* 高频共性问题（对应 dashboard/analytics 的 commonIssues） */
export const COMMON_ISSUES = [
  { label: '高危漏洞未按期修复', count: 9 },
  { label: '弱口令与默认凭据', count: 7 },
  { label: '日志留存不满足 6 个月', count: 5 },
  { label: '等保测评超期未开展', count: 4 },
  { label: '应急预案缺失或未演练', count: 3 }
];

/* 底部指标条（对应真实 footerFigures 与跳转） */
export const BOTTOM_METRICS = [
  { icon: '▤', label: '在办实施报备', value: '7' },
  { icon: '✓', label: '测评首轮通过率', value: '92%' },
  { icon: '◔', label: '预警关闭率', value: '76%' },
  { icon: '⏱', label: '审核已逾期', value: '2' },
  { icon: '☑', label: '已销项隐患', value: '17' },
  { icon: '▦', label: '资产登记总量', value: '136' }
];
