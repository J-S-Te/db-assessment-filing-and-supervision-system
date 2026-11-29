/* DOM 渲染：风险分析板块各卡片，全部板块跟随当前范围（全域/区县）联动 */

import {
  DISTRICTS, DETAIL, CONCLUSION, RISK_INDEX, OPEN_RISK, TREND, MAP_STATS, TOTAL_SYSTEMS,
  HIGH_RISK_SYSTEMS, LATEST_ALERTS, DUTY_ROWS, ALERT_STATUS,
  INDUSTRIES, COMMON_ISSUES, BOTTOM_METRICS,
} from './data.js';

const $ = (id) => document.getElementById(id);
const NS = 'http://www.w3.org/2000/svg';

const indexColor = (v) => (v >= 66 ? '#ff5d6c' : v >= 34 ? '#ffb84d' : '#35d6ff');
const LEVEL_TEXT = { high: '高风险', mid: '中风险', low: '低风险', none: '无风险' };

let sceneApi = null;
export function attachScene(api) { sceneApi = api; }

let mapMode = 'map'; // map | rank
let currentScope = null; // null = 全域，其余为区县名
let trendWindow = 7;

/* ---------- 范围数据：把全局演示数据换算成当前范围口径 ---------- */

function districtOf(name) {
  return name ? DISTRICTS.find((d) => d.name === name) : null;
}

function scopeGauge(name) {
  const d = districtOf(name);
  if (!d) return { index: RISK_INDEX.index, level: RISK_INDEX.level, parts: RISK_INDEX.parts, compare: RISK_INDEX.compare };
  const period = +(0.1 * (d.index - RISK_INDEX.index)).toFixed(1);
  return {
    index: d.index,
    level: d.level,
    parts: { overdue: d.overdue, highRisk: d.high, retest: d.retest },
    compare: {
      period: period === 0 ? '30日 持平' : `30日 ${period > 0 ? '+' : ''}${period} ${period > 0 ? '↑' : '↓'}`,
      periodTone: period > 0 ? 'up' : period < 0 ? 'down' : '',
      year: '同比 —', yearTone: '',
    },
  };
}

function scopeOpenRisk(name) {
  const d = districtOf(name);
  if (!d) return OPEN_RISK;
  const t = d.open.high + d.open.mid + d.open.low;
  return { total: t, high: d.open.high, mid: d.open.mid, low: d.open.low, compare: '' };
}

function scopeTrend(name, win) {
  const d = districtOf(name);
  if (!d) return TREND[win];
  const f = d.systems / TOTAL_SYSTEMS;
  const scale = (arr) => arr.map((v) => Math.round(v * f));
  return { filings: scale(TREND[win].filings), alerts: scale(TREND[win].alerts), closed: scale(TREND[win].closed) };
}

function scopeSystems(name) {
  const d = districtOf(name);
  if (!d) return HIGH_RISK_SYSTEMS;
  return HIGH_RISK_SYSTEMS.filter((s) => s.org.includes(d.name));
}

function scopeAlerts(name) {
  const d = districtOf(name);
  if (!d) return LATEST_ALERTS.map((a) => ({ time: a.time, tag: a.level, text: a.text }));
  return (DETAIL[d.name]?.alerts || []).map((a) => ({ time: a.when, tag: null, text: a.text }));
}

function scopeAlertStatus(name) {
  const d = districtOf(name);
  if (!d) return ALERT_STATUS;
  return {
    pending: d.alertStatus.pending,
    processing: d.alertStatus.processing,
    closed: d.alertStatus.closed,
    items: [
      { label: '待处理', value: d.alertStatus.pending, color: '#ff5d6c' },
      { label: '处理中', value: d.alertStatus.processing, color: '#ffb84d' },
      { label: '已关闭', value: d.alertStatus.closed, color: '#3ddc97' },
    ],
  };
}

function scopeDuty(name) {
  const d = districtOf(name);
  if (!d) return DUTY_ROWS.map((r) => ({ ...r }));
  const duty = d.duty;
  return [
    { icon: '⏱', label: '已逾期隐患', value: duty.overdue, hot: duty.overdue > 0, go: '/hazards?due=overdue' },
    { icon: '🛡', label: '待监管复核隐患', value: duty.pendingReview, go: '/hazards?status=pending_review' },
    { icon: '⚠', label: '待处理预警', value: duty.pendingAlerts, go: '/alerts?status=pending' },
    { icon: '✎', label: '待审核整改规划', value: duty.pendingPlanReview, go: '/remediations?status=pending_review' },
  ];
}

function scopeScaled(name, rows, fieldOf) {
  const d = districtOf(name);
  if (!d) return rows;
  const f = d.systems / TOTAL_SYSTEMS;
  return rows
    .map((r) => ({ ...r, count: Math.round(fieldOf(r) * f) }))
    .filter((r) => r.count > 0);
}

/* ---------- 范围切换：联动全部板块 ---------- */

export function setScope(name) {
  currentScope = name || null;
  renderConclusion();
  renderGauge();
  renderOpenRisk();
  renderTrend();
  renderHighRiskSystems();
  renderLatestAlerts();
  renderDutyRows();
  renderAlertDonut();
  renderIndustries();
  renderIssues();
}

export function initUI() {
  startClock();
  renderConclusion();
  renderGauge();
  renderOpenRisk();
  renderTrend();
  wireTrendSeg();
  renderHighRiskSystems();
  renderLatestAlerts();
  renderDutyRows();
  renderAlertDonut();
  renderIndustries();
  renderIssues();
  renderBottom();
  renderMapStats(null);
  wireLinks();
  wireMapTabs();
}

/* 3D 场景选择回调：联动统计盒 / 详情浮层 / 顶栏范围 / 全部数据板块 */
export function onDistrictSelected(name) {
  setScope(name);
  renderMapStats(name);
  if (name) {
    renderDetail(name);
  } else {
    $('detail-panel').hidden = true;
    if (mapMode === 'rank') renderRank();
  }
  $('head-scope').textContent = name || '全域';
}

/* ---------- 时钟 ---------- */
function startClock() {
  const tick = () => {
    const n = new Date();
    const p = (x) => String(x).padStart(2, '0');
    $('stat-time').textContent = `${p(n.getHours())}:${p(n.getMinutes())}:${p(n.getSeconds())}`;
  };
  tick();
  setInterval(tick, 1000);
}

/* ---------- 结论条 ---------- */
function renderConclusion() {
  const d = districtOf(currentScope);
  if (!d) {
    $('concl-todo').textContent = CONCLUSION.total;
    $('concl-overdue').textContent = CONCLUSION.overdue;
    $('concl-alerts').textContent = CONCLUSION.alerts;
    $('concl-worst').textContent = `${CONCLUSION.worst} ${DISTRICTS.find((x) => x.name === CONCLUSION.worst)?.index ?? '-'}`;
  } else {
    const duty = d.duty;
    const total = duty.overdue + duty.pendingReview + duty.pendingAlerts + duty.pendingPlanReview;
    $('concl-todo').textContent = total;
    $('concl-overdue').textContent = duty.overdue;
    $('concl-alerts').textContent = d.alerts;
    $('concl-worst').textContent = `未销项隐患 ${d.hazards} 项（高危 ${d.open.high}）`;
  }
  const g = scopeGauge(currentScope);
  $('concl-index-value').textContent = g.index;
  const pill = $('concl-index-level');
  pill.textContent = { high: '高', mid: '中', low: '低', none: '无' }[g.level];
  pill.className = 'lv-pill ' + g.level;
}

/* ---------- 综合风险指数仪表 ---------- */
function renderGauge() {
  const g = scopeGauge(currentScope);
  const v = g.index;
  const color = indexColor(v);
  const W = 150, H = 92, CX = W / 2, CY = H - 6, R = 62;
  const arc = (from, to) => {
    const a1 = Math.PI * (1 - from), a2 = Math.PI * (1 - to);
    const x1 = CX + R * Math.cos(a1), y1 = CY - R * Math.sin(a1);
    const x2 = CX + R * Math.cos(a2), y2 = CY - R * Math.sin(a2);
    return `M${x1.toFixed(1)},${y1.toFixed(1)} A${R},${R} 0 0 1 ${x2.toFixed(1)},${y2.toFixed(1)}`;
  };
  const frac = Math.min(100, Math.max(0, v)) / 100;
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('width', W); svg.setAttribute('height', H);
  svg.innerHTML = `
    <path d="${arc(0, 1)}" fill="none" stroke="rgba(72,140,220,0.2)" stroke-width="11" stroke-linecap="round"/>
    <path d="${arc(0, Math.max(0.02, frac))}" fill="none" stroke="${color}" stroke-width="11" stroke-linecap="round"
      style="filter:drop-shadow(0 0 6px ${color}66)"/>
    ${[0.33, 0.66].map((f) => {
      const a = Math.PI * (1 - f);
      return `<line x1="${(CX + (R - 7) * Math.cos(a)).toFixed(1)}" y1="${(CY - (R - 7) * Math.sin(a)).toFixed(1)}"
        x2="${(CX + (R + 7) * Math.cos(a)).toFixed(1)}" y2="${(CY - (R + 7) * Math.sin(a)).toFixed(1)}"
        stroke="rgba(72,140,220,0.4)" stroke-width="1"/>`;
    }).join('')}
    <text x="${CX - R}" y="${CY + 10}" fill="#7e93b6" font-size="9">0</text>
    <text x="${CX + R - 10}" y="${CY + 10}" fill="#7e93b6" font-size="9">100</text>
  `;
  const gauge = $('risk-gauge');
  gauge.replaceChildren(svg);
  const value = document.createElement('div');
  value.className = 'gauge-value';
  value.style.color = color;
  value.textContent = v;
  const cap = document.createElement('div');
  cap.className = 'gauge-cap';
  cap.textContent = '风险指数 / 100';
  gauge.appendChild(value);
  gauge.appendChild(cap);

  $('risk-level-pill').textContent = LEVEL_TEXT[g.level];
  $('risk-level-pill').className = 'lv-pill ' + g.level;
  const cp = $('risk-cmp-period');
  cp.textContent = g.compare.period;
  cp.className = 'cmp ' + g.compare.periodTone;
  const cy2 = $('risk-cmp-year');
  cy2.textContent = g.compare.year;
  cy2.className = 'cmp ' + g.compare.yearTone;

  /* 卡头范围说明 */
  const headCap = $('risk-head-cap');
  if (headCap) headCap.textContent = `${currentScope || '全域'} · 实时`;

  /* 三项分量贡献（权重 × 分量 = 贡献分） */
  const parts = [
    { key: 'overdue', label: '逾期项', w: 40, cls: 'overdue' },
    { key: 'highRisk', label: '高风险项', w: 40, cls: 'highRisk' },
    { key: 'retest', label: '待复测项', w: 20, cls: 'retest' },
  ];
  const maxPart = Math.max(...parts.map((p) => g.parts[p.key]), 1);
  $('risk-contrib').innerHTML = parts.map((p) => {
    const raw = g.parts[p.key];
    const contrib = Math.round(raw * p.w / 100 * 100) / 100;
    return `<div class="row">
      <span class="label">${p.label} <i class="w">×${p.w}%</i></span>
      <span class="bar ${p.cls}"><i style="width:${Math.max(4, (raw / maxPart) * 100).toFixed(0)}%"></i></span>
      <span class="pct">${raw} → ${contrib}</span>
    </div>`;
  }).join('');
}

/* ---------- 未销项风险构成 ---------- */
function renderOpenRisk() {
  const t = scopeOpenRisk(currentScope);
  const seg = (v) => t.total ? `${((v / t.total) * 100).toFixed(1)}%` : '0%';
  $('risk-stack').innerHTML = `
    <i class="seg-high" style="width:${seg(t.high)}"></i>
    <i class="seg-mid" style="width:${seg(t.mid)}"></i>
    <i class="seg-low" style="width:${seg(t.low)}"></i>`;
  $('risk-total').textContent = t.total;
  const cmp = $('risk-cmp-open');
  if (t.compare) {
    cmp.textContent = t.compare;
    cmp.className = 'cmp up';
    cmp.hidden = false;
  } else {
    cmp.hidden = true;
  }
  const max = Math.max(t.high, t.mid, t.low, 1);
  const rows = [
    { key: 'r-high', label: '高风险', v: t.high, go: '/hazards?risk=high' },
    { key: 'r-mid', label: '中风险', v: t.mid, go: '/hazards?risk=medium' },
    { key: 'r-low', label: '低风险', v: t.low, go: '/hazards?risk=low' },
  ];
  $('risk-rows').innerHTML = rows.map((r) => `
    <li data-go="${r.go}" title="查看${r.label}隐患台账">
      <span class="label">${r.label}</span>
      <span class="bar ${r.key}"><i style="width:${Math.max(4, (r.v / max) * 100).toFixed(0)}%"></i></span>
      <span class="val">${r.v}<small> 项${t.total ? ` · ${((r.v / t.total) * 100).toFixed(0)}%` : ''}</small></span>
    </li>`).join('');
}

/* ---------- 风险趋势 ---------- */
function renderTrend() {
  const win = trendWindow;
  const W = 320, H = 96, PAD = 4;
  const series = [
    { key: 'alerts', color: '#ffb84d' },
    { key: 'closed', color: '#3ddc97' },
    { key: 'filings', color: '#35d6ff' },
  ];
  const data = scopeTrend(currentScope, win);
  const n = data.filings.length;
  const max = Math.max(...series.flatMap((s) => data[s.key]), 1);
  const step = (W - PAD * 2) / (n - 1);
  const line = (arr) => arr
    .map((v, i) => `${(PAD + i * step).toFixed(1)},${(H - PAD - (v / max) * (H - PAD * 2)).toFixed(1)}`)
    .join(' ');
  const grid = [0.25, 0.5, 0.75].map((f) =>
    `<line x1="0" x2="${W}" y1="${(H * f).toFixed(1)}" y2="${(H * f).toFixed(1)}" stroke="rgba(72,140,220,0.14)"/>`
  ).join('');
  const areaFor = (arr, color) => {
    const pts = line(arr).split(' ');
    return `<polygon points="${PAD},${H - PAD} ${pts.join(' ')} ${(W - PAD)},${H - PAD}" fill="url(#g-${color.slice(1)})" opacity="0.35"/>`;
  };
  const defs = series.map((s) => `
    <linearGradient id="g-${s.color.slice(1)}" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="${s.color}" stop-opacity="0.5"/>
      <stop offset="100%" stop-color="${s.color}" stop-opacity="0"/>
    </linearGradient>`).join('');
  const body = $('trend-body');
  body.innerHTML = `
    <span class="trend-max">峰值 ${max}</span>
    <svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">
      <defs>${defs}</defs>
      ${grid}
      ${areaFor(data[series[0].key], series[0].color)}
      ${series.map((s) => `<polyline points="${line(data[s.key])}" fill="none" stroke="${s.color}" stroke-width="1.8"
        stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke"/>`).join('')}
    </svg>
    <div class="trend-x"><span>${win} 日前</span><span>今天</span></div>`;
}

function wireTrendSeg() {
  $('trend-seg').addEventListener('click', (e) => {
    const btn = e.target.closest('button[data-win]');
    if (!btn) return;
    trendWindow = Number(btn.dataset.win);
    $('trend-seg').querySelectorAll('.chip').forEach((c) => c.classList.toggle('active', c === btn));
    renderTrend();
  });
}

/* ---------- 高风险系统 / 最新预警（轮播） ---------- */
/* 无缝轮播：内容复制一份，时长按内容高度自动算（约 26px/秒，最少 8 秒） */
function renderRoll(ul, oneCopy, emptyText) {
  if (!oneCopy) {
    ul.innerHTML = `<li style="color:var(--text-dim)">${emptyText}</li>`;
    ul.classList.remove('roll-track');
    ul.style.animationDuration = '';
    return;
  }
  ul.classList.add('roll-track');
  ul.innerHTML = oneCopy + oneCopy;
  requestAnimationFrame(() => {
    const copyH = ul.scrollHeight / 2;
    ul.style.animationDuration = Math.max(8, copyH / 26).toFixed(1) + 's';
  });
}

function renderHighRiskSystems() {
  const items = scopeSystems(currentScope);
  const one = items.map((s) => `
    <li class="clickable" title="查看隐患台账">
      <b>${s.name}</b><span class="sys-count">${s.count} 项</span>
      ${s.note ? `${s.note} · ` : ''}${s.when}
      <span class="sys-org">${s.org}</span>
    </li>`).join('');
  renderRoll($('hrs-list'), one, `${currentScope || '当前范围'}暂无高风险系统。`);
  $('hrs-scope').textContent = currentScope
    ? `${currentScope} · 未销项高危`
    : '全域 · 未销项高危 · 前 10';
}

function renderLatestAlerts() {
  const items = scopeAlerts(currentScope);
  const one = items.map((a) => {
    const tag = a.tag
      ? `<span class="tag ${a.tag === '高' ? 'tag-high' : a.tag === '中' ? 'tag-mid' : 'tag-low'}">${a.tag}</span>`
      : '';
    return `<li class="clickable" title="查看预警详情"><span class="alert-time">${a.time}</span>${tag}${a.text}</li>`;
  }).join('');
  renderRoll($('alerts-list'), one, `${currentScope || '当前范围'}暂无预警。`);
}

/* ---------- 风险待办 ---------- */
function renderDutyRows() {
  const rows = scopeDuty(currentScope);
  $('duty-rows').innerHTML = rows.map((d) => `
    <div class="dg-row" data-go="${d.go}" title="进入对应处置列表">
      <span class="ico">${d.icon}</span>
      <span class="label">${d.label}</span>
      <span class="val ${d.hot ? 'hot' : ''}">${d.value}</span>
    </div>`).join('');
  const cap = $('duty-cap');
  if (cap) cap.textContent = currentScope || '全域';
}

/* ---------- 预警处置分布 ---------- */
function renderAlertDonut() {
  const st = scopeAlertStatus(currentScope);
  const total = st.pending + st.processing + st.closed;
  const size = 96, R = 38, C = 2 * Math.PI * R;
  let offset = 0;
  const segs = st.items.map((s) => {
    const frac = total ? s.value / total : 0;
    const len = C * frac;
    const seg = `<circle r="${R}" cx="${size / 2}" cy="${size / 2}" fill="none"
      stroke="${s.color}" stroke-width="12" stroke-dasharray="${len.toFixed(1)} ${(C - len).toFixed(1)}"
      stroke-dashoffset="${(-offset).toFixed(1)}" transform="rotate(-90 ${size / 2} ${size / 2})"/>`;
    offset += len;
    return seg;
  }).join('');
  const el = $('alert-donut');
  el.innerHTML = `<svg viewBox="0 0 ${size} ${size}" width="${size}" height="${size}">
    <circle r="${R}" cx="${size / 2}" cy="${size / 2}" fill="none" stroke="rgba(18,36,70,0.7)" stroke-width="12"/>${segs}</svg>
    <div class="donut-center"><b>${total}</b><span>预警总量</span></div>`;
  $('alert-total-cap').textContent = `活跃 ${st.pending + st.processing} 项`;
  $('alert-legend').innerHTML = st.items.map((s) => `
    <li><i class="dot" style="background:${s.color}"></i><span class="label">${s.label}</span>
    <span class="val">${s.value} · ${total ? ((s.value / total) * 100).toFixed(0) : 0}%</span></li>`).join('');
}

/* ---------- 高风险行业 TOP / 高频共性问题 ---------- */
function renderIndustries() {
  const rows = scopeScaled(currentScope, INDUSTRIES, (r) => r.high + r.mid + r.low);
  if (!rows.length) {
    $('industry-list').innerHTML = '<li style="color:var(--text-dim)">当前范围暂无未销项隐患分类数据。</li>';
    return;
  }
  const max = Math.max(...rows.map((it) => it.high + it.mid + it.low)) || 1;
  $('industry-list').innerHTML = rows.map((it, i) => {
    const total = it.high + it.mid + it.low;
    return `<li>
      <div class="top-head"><span class="no">${i + 1}</span><span class="label">${it.label}</span>
      <span class="val" style="color:${it.high ? 'var(--danger)' : 'var(--text)'}">${total}<small> 项${it.high ? ` · 高危 ${it.high}` : ''}</small></span></div>
      <div class="bar${i === 0 ? ' amber' : ''}"><i style="width:${Math.max(4, (total / max) * 100).toFixed(0)}%"></i></div>
    </li>`;
  }).join('');
}

function renderIssues() {
  const rows = scopeScaled(currentScope, COMMON_ISSUES, (r) => r.count);
  if (!rows.length) {
    $('issue-list').innerHTML = '<li style="color:var(--text-dim)">当前范围暂无共性问题数据。</li>';
    return;
  }
  const max = Math.max(...rows.map((i) => i.count)) || 1;
  $('issue-list').innerHTML = rows.map((it, i) => `
    <li>
      <div class="top-head"><span class="no">${i + 1}</span><span class="label">${it.label}</span>
      <span class="val">${it.count}<small> 起</small></span></div>
      <div class="bar"><i style="width:${Math.max(4, (it.count / max) * 100).toFixed(0)}%"></i></div>
    </li>`).join('');
}

/* ---------- 底部指标条 ---------- */
function renderBottom() {
  $('bottom-metrics').innerHTML = BOTTOM_METRICS.map((m) => `
    <div class="strip-item" title="进入对应统计"><span class="ico">${m.icon}</span>
    <span class="label">${m.label}</span><span class="val">${m.value}</span></div>`).join('');
}

/* ---------- 右上统计盒 ---------- */
function renderMapStats(name) {
  const el = $('map-stats');
  if (!name) {
    el.innerHTML = `
      <div class="stats-head">全域概览</div>
      <div class="stats-row"><span>区县</span><b>${MAP_STATS.districts}</b></div>
      <div class="stats-row"><span>未销项隐患</span><b class="red">${MAP_STATS.hazards}</b></div>
      <div class="stats-row"><span>其中高风险</span><b class="red">${MAP_STATS.high}</b></div>
      <div class="stats-row"><span>活跃预警</span><b>${MAP_STATS.alerts}</b></div>`;
  } else {
    const info = DISTRICTS.find((d) => d.name === name);
    el.innerHTML = `
      <div class="stats-head">${name}</div>
      <div class="stats-row"><span>风险指数</span><b style="color:${indexColor(info.index)}">${info.index}</b></div>
      <div class="stats-row"><span>未销项隐患</span><b class="red">${info.hazards}</b></div>
      <div class="stats-row"><span>活跃预警</span><b>${info.alerts}</b></div>`;
  }
}

/* ---------- 区县详情浮层 ---------- */
function renderDetail(name) {
  const info = DISTRICTS.find((d) => d.name === name);
  const det = DETAIL[name] || { hazards: [], alerts: [] };
  const color = indexColor(info.index);
  const contrib = [
    { label: '逾期项', w: 40, raw: info.overdue, cls: 'overdue' },
    { label: '高风险项', w: 40, raw: info.high, cls: 'highRisk' },
    { label: '待复测项', w: 20, raw: info.retest, cls: 'retest' },
  ];
  const panel = $('detail-panel');
  panel.innerHTML = `
    <div class="detail-head">
      <span class="dname">${name}</span>
      <span class="lv-pill ${info.level}">${info.levelText}</span>
      <button class="close" id="detail-close" title="关闭">✕</button>
    </div>
    <div class="idx-line">
      <span class="big" style="color:${color}">${info.index}</span>
      <span class="cap">综合风险指数<br>在册系统 ${info.systems} 个</span>
    </div>
    <div class="comp">
      ${contrib.map((c) => `
        <div class="row">
          <span class="label">${c.label} <i class="w">×${c.w}%</i></span>
          <span class="bar ${c.cls}"><i style="width:${Math.min(100, c.raw).toFixed(0)}%"></i></span>
          <span class="pct">${c.raw}</span>
        </div>`).join('')}
    </div>
    <div class="sec-title">重点隐患（${det.hazards.length}）</div>
    <ul class="mini-list">${det.hazards.length ? det.hazards.map((h) => `
      <li class="clickable"><span class="tag tag-${h.tag === '高' ? 'high' : h.tag === '中' ? 'mid' : 'low'}">${h.tag}</span>${h.text}<span class="when">${h.when}</span></li>`).join('')
      : '<li style="color:#7e93b6">当前区县暂无未销项重点隐患。</li>'}</ul>
    <div class="sec-title">最新预警（${det.alerts.length}）</div>
    <ul class="mini-list">${det.alerts.map((a) => `<li>${a.text}<span class="when">${a.when}</span></li>`).join('')}</ul>
    <div class="sec-title">处置建议</div>
    <ul class="mini-list">
      <li class="clickable" data-go="/hazards?district=${encodeURIComponent(name)}">进入${name}隐患台账 →</li>
      <li class="clickable" data-go="/alerts?district=${encodeURIComponent(name)}">进入${name}预警列表 →</li>
    </ul>`;
  panel.hidden = false;
  panel.querySelector('#detail-close').addEventListener('click', () => sceneApi?.clearSelection());
}

/* 排名浮层 */
function renderRank() {
  const sorted = [...DISTRICTS].sort((a, b) => b.index - a.index);
  $('rank-list').innerHTML = sorted.map((d, i) => `
    <li class="rank-row" data-district="${d.name}">
      <span class="no">${i + 1}</span>
      <span class="nm">${d.name}<span class="sys"> · ${d.systems} 个系统 · 未销项 ${d.hazards}</span></span>
      <span class="idx" style="color:${indexColor(d.index)}">${d.index}</span>
      <span class="lv-pill ${d.level}">${d.levelText}</span>
    </li>`).join('');
  $('rank-list').querySelectorAll('.rank-row').forEach((row) =>
    row.addEventListener('click', () => sceneApi?.select(row.dataset.district)));
}

/* ---------- 地图页签 / 全域 ---------- */
function wireMapTabs() {
  $('tab-map').addEventListener('click', () => setMapMode('map'));
  $('tab-rank').addEventListener('click', () => setMapMode('rank'));
  $('map-all').addEventListener('click', () => sceneApi?.reset());
}

function setMapMode(mode) {
  mapMode = mode;
  $('tab-map').classList.toggle('active', mode === 'map');
  $('tab-rank').classList.toggle('active', mode === 'rank');
  $('rank-overlay').hidden = mode !== 'rank';
  if (mode === 'rank') renderRank();
}

/* ---------- 通用跳转 ---------- */
function wireLinks() {
  document.body.addEventListener('click', (e) => {
    const go = e.target.closest('[data-go]');
    if (go) {
      /* 设计稿：演示提示代替真实路由 */
      showToast('设计稿演示：实际系统将跳转至 ' + go.dataset.go);
    }
  });
}

let toastTimer;
function showToast(text) {
  let el = $('toast');
  if (!el) {
    el = document.createElement('div');
    el.id = 'toast';
    document.body.appendChild(el);
  }
  el.textContent = text;
  el.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.remove('show'), 1800);
}
