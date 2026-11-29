/* 演示数据：口径与线上驾驶舱一致，数值为脱敏演示值 */

export const META = {
  province: '浙江省',
  city: '衢州市',
  mode: 'demo'
};

/*
 * 综合风险指数 = 0.4*逾期 + 0.4*高风险 + 0.2*待复测（各分量 0-100），封顶 100。
 * 分级阈值与线上图例一致：高 66-100 / 中 34-65 / 低 1-33 / 无 0。
 */
export const DISTRICTS = [
  { name: '柯城区', overdue: 90, highRisk: 78, retest: 35, hazards: 8, alerts: 6, filingsNew: 3, filings: 120, closed: 5 },
  { name: '衢江区', overdue: 55, highRisk: 48, retest: 36, hazards: 6, alerts: 4, filingsNew: 2, filings: 96, closed: 4 },
  { name: '常山县', overdue: 40, highRisk: 38, retest: 30, hazards: 4, alerts: 3, filingsNew: 3, filings: 68, closed: 3 },
  { name: '龙游县', overdue: 25, highRisk: 15, retest: 10, hazards: 2, alerts: 2, filingsNew: 1, filings: 54, closed: 2 },
  { name: '开化县', overdue: 15, highRisk: 10, retest: 8, hazards: 1, alerts: 1, filingsNew: 0, filings: 42, closed: 2 },
  { name: '江山市', overdue: 10, highRisk: 8, retest: 5, hazards: 0, alerts: 1, filingsNew: 1, filings: 38, closed: 1 }
].map((d) => {
  const index = Math.min(100, Math.round(0.4 * d.overdue + 0.4 * d.highRisk + 0.2 * d.retest));
  const level = index >= 66 ? 'high' : index >= 34 ? 'mid' : index > 0 ? 'low' : 'none';
  const levelText = { high: '高风险', mid: '中风险', low: '低风险', none: '无风险' }[level];
  return { ...d, index, level, levelText };
});

/* 区县下钻内容 */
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
    hazards: [
      { tag: '中', text: '示例单位E 门户系统 · 整改规划审核中', when: '剩 6 日' }
    ],
    alerts: [
      { text: '整改规划逾期提醒（2 个工作日）', when: '昨天 23:21' }
    ]
  },
  '龙游县': {
    hazards: [
      { tag: '低', text: '示例单位F 办公系统 · 佐证补传中', when: '剩 12 日' }
    ],
    alerts: [
      { text: '实施报备变更额度提醒', when: '昨天 22:36' }
    ]
  },
  '开化县': {
    hazards: [
      { tag: '低', text: '示例单位G 监控系统 · 待复测安排', when: '剩 15 日' }
    ],
    alerts: [
      { text: '隐患复测报告送达提醒', when: '昨天 21:44' }
    ]
  },
  '江山市': {
    hazards: [],
    alerts: [
      { text: '备案终审通过通知', when: '昨天 15:30' }
    ]
  }
};

/* 结论条 */
export const CONCLUSION = { total: 14, overdue: 2, alerts: 17, worst: '柯城区' };

/* 核心指标 2×2 */
export const CORE = {
  openHazards: { total: 21, high: 8, mid: 9, low: 4 },
  remediation: { rate: 45, window: 30, done: 17, overdue: 2 },
  activeAlerts: { total: 17, high: 4, mid: 8, low: 5 }
};

/* 业务分类统计 */
export const CLASSIFICATION = [
  { label: '备案记录', value: 418, tone: 'cyan' },
  { label: '在办实施报备', value: 7, tone: 'blue' },
  { label: '已登记隐患', value: 21, tone: 'amber' },
  { label: '活跃预警', value: 17, tone: 'red' }
];

/* 业务趋势：三条序列 × 三个窗口 */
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
export const MAP_STATS = { districts: 6, hazards: 21, closed: 17, alerts: 17 };

/* 高风险系统 / 最新预警（竖向轮播） */
export const HIGH_RISK_SYSTEMS = [
  { name: '示例单位A · 智慧园区系统', org: '演示单位A · 柯城区', district: '柯城区', count: 5, note: '高危漏洞未整改（第3轮）', when: '剩 3 日' },
  { name: '示例单位C · 业务系统', org: '演示单位C · 衢江区', district: '衢江区', count: 4, note: '整改佐证待复核', when: '剩 5 日' },
  { name: '示例单位B · 官网系统', org: '演示单位B · 柯城区', district: '柯城区', count: 3, note: '本轮复测待安排', when: '剩 9 日' },
  { name: '示例单位E · 门户系统', org: '演示单位E · 常山县', district: '常山县', count: 3, note: '整改规划审核中', when: '剩 6 日' },
  { name: '示例单位G · 监控系统', org: '演示单位G · 开化县', district: '开化县', count: 2, note: '待复测安排', when: '剩 15 日' },
  { name: '示例单位F · 办公系统', org: '演示单位F · 龙游县', district: '龙游县', count: 2, note: '整改佐证补传中', when: '剩 12 日' }
];

export const LATEST_ALERTS = [
  { time: '01:12', text: '柯城区 · 示例单位A 智慧园区系统 高危漏洞未整改（第3轮）' },
  { time: '00:47', text: '衢江区 · 示例单位B 测评报告临期提醒（剩余 5 个工作日）' },
  { time: '23:58', text: '市本级 · 示例单位C 备案材料预审通过，待人工复核' },
  { time: '23:21', text: '常山县 · 示例单位D 整改规划已逾期 2 个工作日' },
  { time: '22:36', text: '龙游县 · 示例单位E 实施报备变更额度已用满' },
  { time: '21:44', text: '开化县 · 示例单位F 隐患复测报告已送达，待销项确认' },
  { time: '20:18', text: '市本级 · 全域预警规则扫描完成，新增命中 2 条' },
  { time: '19:52', text: '衢江区 · 示例单位D 内网系统弱口令已复测通过' }
];

/* 监管待办（右栏分组） */
export const DUTY_GROUPS = [
  {
    caption: '风险处置',
    items: [
      { icon: '◈', label: '重点隐患', value: 8 },
      { icon: '⏱', label: '已逾期隐患', value: 2 },
      { icon: '⟳', label: '待监管复测隐患', value: 4 }
    ]
  },
  {
    caption: '审核流程',
    items: [
      { icon: '⚠', label: '待处理预警', value: 17 },
      { icon: '✎', label: '待审核整改规划', value: 5 }
    ]
  }
];

/* 备案状态分布（环形图） */
export const FILING_STATUS = [
  { label: '有效备案', value: 386, color: '#35d6ff' },
  { label: '审核中', value: 9, color: '#6ea8ff' },
  { label: '待补正', value: 6, color: '#ffb84d' },
  { label: '驳回', value: 2, color: '#ff5d6c' },
  { label: '已注销', value: 15, color: '#5b7396' }
];

/* 备案覆盖 */
export const COVERAGE = { covered: 3, total: 8 };

/* 未销项风险分布 */
export const RISK_DIST = { high: 8, mid: 9, low: 4 };

/* 底部指标条 */
export const BOTTOM_METRICS = [
  { icon: '▤', label: '在办实施报备', value: '7' },
  { icon: '✓', label: '测评报告通过率', value: '92%' },
  { icon: '◔', label: '预警关闭率', value: '76%' },
  { icon: '⏱', label: '审核已逾期', value: '2' },
  { icon: '☑', label: '已销项隐患', value: '17' },
  { icon: '▦', label: '资产登记总量', value: '136' }
];

/* ========== 实时预警页签（演示） ========== */

export const ALERT_STATUS_COUNTS = { pending: 12, processing: 5, closed: 8 };

export const ALERT_FEED = [
  { id: 'A-01', system: '示例单位A · 智慧园区系统', org: '演示单位A', district: '柯城区', type: 'high_risk', severity: 'high', status: 'pending', time: '11-29 03:32' },
  { id: 'A-02', system: '示例单位C · 业务系统', org: '演示单位C', district: '衢江区', type: 'high_risk', severity: 'high', status: 'pending', time: '11-29 03:32' },
  { id: 'A-03', system: '示例单位A · 智慧园区系统', org: '演示单位A', district: '柯城区', type: 'overdue', severity: 'high', status: 'pending', time: '11-29 03:28' },
  { id: 'A-04', system: '示例单位B · 官网系统', org: '演示单位B', district: '柯城区', type: 'high_risk', severity: 'high', status: 'processing', time: '11-29 03:15' },
  { id: 'A-05', system: '示例单位C · 业务系统', org: '演示单位C', district: '衢江区', type: 'high_risk', severity: 'high', status: 'processing', time: '11-29 02:47' },
  { id: 'A-06', system: '示例单位E · 门户系统', org: '演示单位E', district: '常山县', type: 'overdue', severity: 'high', status: 'pending', time: '11-29 02:30' },
  { id: 'A-07', system: '示例单位D · 内网系统', org: '演示单位D', district: '衢江区', type: 'high_risk', severity: 'medium', status: 'processing', time: '11-29 01:58' },
  { id: 'A-08', system: '示例单位F · 办公系统', org: '演示单位F', district: '龙游县', type: 'high_risk', severity: 'medium', status: 'pending', time: '11-29 01:22' },
  { id: 'A-09', system: '示例单位G · 监控系统', org: '演示单位G', district: '开化县', type: 'high_risk', severity: 'low', status: 'closed', time: '11-28 23:46' },
  { id: 'A-10', system: '示例单位A · 门禁子系统', org: '演示单位A', district: '柯城区', type: 'overdue', severity: 'medium', status: 'closed', time: '11-28 22:11' },
  { id: 'A-11', system: '示例单位H · 财务系统', org: '演示单位H', district: '江山市', type: 'high_risk', severity: 'low', status: 'closed', time: '11-28 21:05' },
  { id: 'A-12', system: '示例单位C · 业务系统', org: '演示单位C', district: '衢江区', type: 'high_risk', severity: 'high', status: 'closed', time: '11-28 18:40' }
];

export const ALERT_TYPE_TEXT = { high_risk: '高风险隐患待整改', overdue: '隐患整改逾期' };
export const ALERT_STATUS_TEXT = { pending: '待处理', processing: '处理中', closed: '已关闭' };
