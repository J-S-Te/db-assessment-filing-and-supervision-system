/* DOM 面板渲染：全部文字走 DOM，不进 3D 上下文 */

import {
  META, DISTRICTS, DETAIL, CONCLUSION, CORE, CLASSIFICATION, TREND,
  MAP_STATS, HIGH_RISK_SYSTEMS, LATEST_ALERTS, DUTY_GROUPS,
  FILING_STATUS, COVERAGE, RISK_DIST, BOTTOM_METRICS,
  ALERT_FEED, ALERT_STATUS_COUNTS, ALERT_TYPE_TEXT, ALERT_STATUS_TEXT
} from './data.js';

const $ = (id) => document.getElementById(id);

const levelOf = (v) => (v >= 66 ? 'high' : v >= 34 ? 'mid' : v > 0 ? 'low' : 'none');
const levelTextOf = (v) => ({ high: '高', mid: '中', low: '低', none: '无' }[levelOf(v)]);
const indexColor = (v) => (v >= 66 ? '#ff5d6c' : v >= 34 ? '#ffb84d' : '#35d6ff');

export function initUI() {
  startClock();
  renderConclusion();
  renderCore();
  renderClassification();
  renderTrend(7);
  wireTrendSeg();
  renderHighRiskSystems();
  renderLatestAlerts();
  renderDutyGroups();
  renderFilingStatus();
  renderCoverage();
  renderRiskDist();
  renderBottom();
  renderMapStats(null);
  wireNav();
  wireLinks();
  wireTabs();
  wireAlertFilters();
  wireStatsSeg();
}

function wireStatsSeg() {
  document.querySelectorAll('#stats-trend-seg .chip').forEach((chip) => {
    chip.addEventListener('click', () => {
      statsWindow = Number(chip.dataset.win);
      renderStatsTrend();
      renderStatsSeries();
    });
  });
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
  const avg = Math.round(DISTRICTS.reduce((s, d) => s + d.index, 0) / DISTRICTS.length);
  $('concl-todo').textContent = CONCLUSION.total;
  $('concl-overdue').textContent = CONCLUSION.overdue;
  $('concl-alerts').textContent = CONCLUSION.alerts;
  $('concl-worst').textContent = CONCLUSION.worst;
  $('concl-index-value').textContent = avg;
  const pill = $('concl-index-level');
  pill.textContent = levelTextOf(avg);
  pill.className = 'lv-pill ' + levelOf(avg);
}

/* ---------- 核心指标 ---------- */
function renderCore() {
  const avg = Math.round(DISTRICTS.reduce((s, d) => s + d.index, 0) / DISTRICTS.length);
  const items = [
    {
      label: '综合风险指数', cmp: { text: '环比 -2 ↓', tone: 'down' },
      value: `<span style="color:${indexColor(avg)}">${avg}</span><span class="state">稳定</span>`,
      foot: '逾期 40% / 高风险 40% / 待复测 20%'
    },
    {
      label: '未销项隐患', cmp: { text: '环比 +1 ↑', tone: 'up' },
      value: CORE.openHazards.total,
      foot: `高 <span class="danger">${CORE.openHazards.high}</span> / 中 ${CORE.openHazards.mid} / 低 ${CORE.openHazards.low}`
    },
    {
      label: '整改完成率', cmp: { text: '环比 +3% ↑', tone: 'down' },
      value: `${CORE.remediation.rate}<span class="unit">%</span>`,
      foot: `窗口 上期·${CORE.remediation.window} 日 · 已办结 ${CORE.remediation.done} / <span class="danger">逾期 ${CORE.remediation.overdue}</span>`
    },
    {
      label: '活跃预警', cmp: { text: '环比 -2 ↓', tone: 'down' },
      value: CORE.activeAlerts.total,
      foot: `高 <span class="danger">${CORE.activeAlerts.high}</span> / 中 ${CORE.activeAlerts.mid} / 低 ${CORE.activeAlerts.low}`
    }
  ];
  $('core-grid').innerHTML = items.map((it) => `
    <div class="core-item">
      <div class="core-head"><span>${it.label}</span><span class="cmp ${it.cmp.tone}">${it.cmp.text}</span></div>
      <div class="core-value">${it.value}</div>
      <div class="core-foot">${it.foot}</div>
    </div>`).join('');
}

/* ---------- 业务分类统计 ---------- */
function renderClassification() {
  const max = Math.max(...CLASSIFICATION.map((c) => c.value)) || 1;
  $('class-list').innerHTML = CLASSIFICATION.map((c) => `
    <li>
      <span class="label">${c.label}</span>
      <span class="bar"><i class="tone-${c.tone}" style="width:${Math.max(3, (c.value / max) * 100).toFixed(0)}%"></i></span>
      <span class="val">${c.value}</span>
    </li>`).join('');
}

/* ---------- 业务趋势 ---------- */
export function renderTrend(win, bodyId = 'trend-body') {
  const W = 320, H = 96, PAD = 4;
  const series = [
    { key: 'filings', color: '#35d6ff' },
    { key: 'alerts', color: '#ffb84d' },
    { key: 'closed', color: '#3ddc97' }
  ];
  const data = TREND[win];
  const n = data.filings.length;
  const max = Math.max(...series.flatMap((s) => data[s.key])) || 1;
  const step = (W - PAD * 2) / (n - 1);
  const line = (arr) => arr
    .map((v, i) => `${(PAD + i * step).toFixed(1)},${(H - PAD - (v / max) * (H - PAD * 2)).toFixed(1)}`)
    .join(' ');
  const grid = [0.25, 0.5, 0.75].map((f) =>
    `<line x1="0" x2="${W}" y1="${(H * f).toFixed(1)}" y2="${(H * f).toFixed(1)}" stroke="rgba(72,140,220,0.14)"/>`
  ).join('');
  const lines = series.map((s) => {
    const pts = line(data[s.key]);
    const last = pts.split(' ').pop().split(',');
    return `<polyline points="${pts}" fill="none" stroke="${s.color}" stroke-width="1.8"/>
      <circle cx="${last[0]}" cy="${last[1]}" r="2.2" fill="${s.color}"/>`;
  }).join('');

  const dates = Array.from({ length: n }, (_, i) => {
    const d = new Date();
    d.setDate(d.getDate() - (n - 1 - i));
    return `${d.getMonth() + 1}-${String(d.getDate()).padStart(2, '0')}`;
  });
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => dates[Math.min(n - 1, Math.round(f * (n - 1)))]);
  const seen = new Set();
  const tickLabels = ticks.filter((t) => (seen.has(t) ? false : (seen.add(t), true)));

  $(bodyId).innerHTML = `
    <svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">${grid}${lines}</svg>
    <div class="trend-x">${tickLabels.map((t) => `<span>${t}</span>`).join('')}</div>
    <div class="trend-max">峰值 ${max}</div>`;
}
function wireTrendSeg() {
  const chips = document.querySelectorAll('#trend-seg .chip');
  chips.forEach((chip) => chip.addEventListener('click', () => {
    chips.forEach((c) => c.classList.remove('active'));
    chip.classList.add('active');
    renderTrend(Number(chip.dataset.win));
  }));
}

/* ---------- 高风险系统 / 最新预警（竖向轮播） ---------- */
function renderRoll(ul, oneCopy, emptyText) {
  if (!oneCopy) {
    ul.innerHTML = `<li style="color:var(--text-dim)">${emptyText}</li>`;
    ul.classList.remove('roll-track');
    return;
  }
  ul.classList.add('roll-track');
  ul.innerHTML = oneCopy + oneCopy; /* 复制一份实现无缝循环 */
  requestAnimationFrame(() => {
    const copyH = ul.scrollHeight / 2;
    ul.style.animationDuration = Math.max(8, copyH / 26).toFixed(1) + 's';
  });
}

function renderHighRiskSystems() {
  const one = HIGH_RISK_SYSTEMS.length
    ? HIGH_RISK_SYSTEMS.map((h) => `
      <li><span class="tag tag-high">高</span>${h.name} · ${h.note}<span class="when">${h.when}</span></li>`).join('')
    : '';
  renderRoll($('hrs-list'), one, '当前范围暂无高风险系统。');
}
function renderLatestAlerts() {
  const one = LATEST_ALERTS.length
    ? LATEST_ALERTS.map((a) => `<li><span class="when">${a.time}</span>${a.text}</li>`).join('')
    : '';
  renderRoll($('alerts-list'), one, '当前范围暂无预警。');
}

/* ---------- 监管待办 ---------- */
function renderDutyGroups() {
  $('duty-groups').innerHTML = DUTY_GROUPS.map((g) => `
    <div class="duty-group">
      <div class="dg-caption">${g.caption}</div>
      ${g.items.map((it) => `
        <div class="dg-row">
          <span class="ico">${it.icon}</span>
          <span class="label">${it.label}</span>
          <span class="val${it.value >= 10 ? ' hot' : ''}">${it.value}</span>
        </div>`).join('')}
    </div>`).join('');
}

/* ---------- 备案状态分布（环形图） ---------- */
function renderFilingStatus() {
  const total = FILING_STATUS.reduce((s, f) => s + f.value, 0);
  const R = 34, C = 2 * Math.PI * R;
  let acc = 0;
  const segs = FILING_STATUS.map((f) => {
    const frac = f.value / total;
    const seg = `<circle cx="46" cy="46" r="${R}" fill="none" stroke="${f.color}" stroke-width="11"
      stroke-dasharray="${(frac * C).toFixed(2)} ${C.toFixed(2)}" stroke-dashoffset="${(-acc * C).toFixed(2)}"
      transform="rotate(-90 46 46)"/>`;
    acc += frac;
    return seg;
  }).join('');
  $('fs-donut').innerHTML = `
    <svg width="92" height="92" viewBox="0 0 92 92">
      <circle cx="46" cy="46" r="${R}" fill="none" stroke="#12243f" stroke-width="11"/>
      ${segs}
      <text x="46" y="44" text-anchor="middle" fill="#d9e6fb" font-size="16" font-weight="800">${total}</text>
      <text x="46" y="58" text-anchor="middle" fill="#7e93b6" font-size="9">备案记录</text>
    </svg>`;
  $('fs-legend').innerHTML = FILING_STATUS.map((f) => `
    <li><i class="dot" style="background:${f.color}"></i><span class="label">${f.label}</span><span class="val">${f.value}</span></li>`).join('');
}

/* ---------- 备案覆盖 ---------- */
function renderCoverage() {
  const uncovered = COVERAGE.total - COVERAGE.covered;
  const rate = Math.round((COVERAGE.covered / COVERAGE.total) * 100);
  $('cov-rows').innerHTML = `
    <div class="cov-row"><span class="label">已覆盖</span>
      <span class="bar"><i class="tone-cyan" style="width:${(COVERAGE.covered / COVERAGE.total) * 100}%"></i></span>
      <span class="val">${COVERAGE.covered} / ${COVERAGE.total}</span></div>
    <div class="cov-row"><span class="label">未覆盖</span>
      <span class="bar"><i class="tone-gray" style="width:${(uncovered / COVERAGE.total) * 100}%"></i></span>
      <span class="val">${uncovered} / ${COVERAGE.total}</span></div>`;
  $('cov-rate').textContent = rate + '%';
  $('cov-note').textContent = uncovered ? '· 未覆盖单位已发督办' : '';
}

/* ---------- 未销项风险分布 ---------- */
function renderRiskDist() {
  const total = RISK_DIST.high + RISK_DIST.mid + RISK_DIST.low;
  const rows = [
    { label: '高风险', value: RISK_DIST.high, tone: 'tone-red' },
    { label: '中风险', value: RISK_DIST.mid, tone: 'tone-amber' },
    { label: '低风险', value: RISK_DIST.low, tone: 'tone-cyan' }
  ];
  $('rd-rows').innerHTML = rows.map((r) => `
    <div class="rd-row"><span class="label">${r.label}</span>
      <span class="bar"><i class="${r.tone}" style="width:${total ? (r.value / total) * 100 : 0}%"></i></span>
      <span class="val">${r.value}</span></div>`).join('');
  $('rd-total').textContent = `合计 ${total} 项`;
}

/* ---------- 底部指标条 ---------- */
function renderBottom() {
  $('bottom-metrics').innerHTML = BOTTOM_METRICS.map((m) => `
    <div class="strip-item"><span class="ico">${m.icon}</span><span class="label">${m.label}</span><span class="val">${m.value}</span></div>`).join('');
}

/* ---------- 地图统计盒 ---------- */
export function renderMapStats(name) {
  const el = $('map-stats');
  if (!name) {
    el.innerHTML = `
      <div class="stats-head">全域</div>
      <div class="stats-row"><span>涉及区县</span><b>${MAP_STATS.districts}</b></div>
      <div class="stats-row"><span>未销项隐患</span><b>${MAP_STATS.hazards}</b></div>
      <div class="stats-row"><span>已办结</span><b class="red">${MAP_STATS.closed}</b></div>
      <div class="stats-row"><span>活跃预警</span><b class="red">${MAP_STATS.alerts}</b></div>`;
    return;
  }
  const d = DISTRICTS.find((x) => x.name === name);
  el.innerHTML = `
    <div class="stats-head">${d.name}</div>
    <div class="stats-row"><span>综合风险指数</span><b>${d.index}</b></div>
    <div class="stats-row"><span>未销项隐患</span><b>${d.hazards}</b></div>
    <div class="stats-row"><span>已办结</span><b class="red">${d.closed}</b></div>
    <div class="stats-row"><span>活跃预警</span><b class="red">${d.alerts}</b></div>`;
}

/* ---------- 排名浮层 ---------- */
export function renderRank() {
  const sorted = [...DISTRICTS].sort((a, b) => b.index - a.index);
  $('rank-list').innerHTML = sorted.map((d, i) => `
    <li class="rank-row" data-name="${d.name}">
      <span class="no">${i + 1}</span>
      <span class="nm">${d.name}</span>
      <span class="lv-pill ${d.level}">${d.levelText.replace('风险', '')}风险</span>
      <span class="idx" style="color:${indexColor(d.index)}">${d.index}</span>
    </li>`).join('');
  $('rank-list').querySelectorAll('.rank-row').forEach((li) => {
    li.addEventListener('click', () => {
      setTab('map');
      window.__scene && window.__scene.select(li.dataset.name);
    });
  });
}

/* ---------- 区县详情浮层 ---------- */
export function renderDetail(name) {
  const panel = $('detail-panel');
  if (!name) { panel.hidden = true; return; }
  const d = DISTRICTS.find((x) => x.name === name);
  const det = DETAIL[name] || { hazards: [], alerts: [] };
  const bar = (v) => Math.max(3, Math.min(100, v));
  panel.innerHTML = `
    <div class="detail-head">
      <span class="dname">${d.name}</span>
      <span class="lv-pill ${d.level}">${d.levelText}</span>
      <button class="chip mini close" id="detail-close">✕</button>
    </div>
    <div class="idx-line">
      <span class="big" style="color:${indexColor(d.index)}">${d.index}</span>
      <span class="cap">综合风险指数<br>逾期 40% / 高风险 40% / 待复测 20%</span>
    </div>
    <div class="comp">
      <div class="row"><span class="label">逾期分量</span>
        <span class="bar overdue"><i style="width:${bar(d.overdue)}%"></i></span>
        <span class="pct">${d.overdue}</span><span class="w">×40%</span></div>
      <div class="row"><span class="label">高风险分量</span>
        <span class="bar highRisk"><i style="width:${bar(d.highRisk)}%"></i></span>
        <span class="pct">${d.highRisk}</span><span class="w">×40%</span></div>
      <div class="row"><span class="label">待复测分量</span>
        <span class="bar retest"><i style="width:${bar(d.retest)}%"></i></span>
        <span class="pct">${d.retest}</span><span class="w">×20%</span></div>
    </div>
    <div class="sec-title">未销项隐患</div>
    <ul class="mini-list">
      ${det.hazards.length ? det.hazards.map((h) => `
        <li><span class="tag tag-${h.tag === '高' ? 'high' : h.tag === '中' ? 'mid' : 'low'}">${h.tag}</span>${h.text}<span class="when">${h.when}</span></li>`).join('')
      : '<li style="color:var(--text-dim)">该区县暂无未销项隐患</li>'}
    </ul>
    <div class="sec-title">最新预警</div>
    <ul class="mini-list">
      ${det.alerts.map((a) => `<li>${a.text}<span class="when">${a.when}</span></li>`).join('')}
    </ul>`;
  panel.hidden = false;
  panel.querySelector('#detail-close').addEventListener('click', () => {
    window.__scene && window.__scene.clearSelection();
  });
}

/* ---------- 顶栏范围 ---------- */
export function setHeadScope(name) {
  $('head-scope').textContent = name || '全域';
}

/* ---------- 导航 / 链接 / 页签 ---------- */
/* ---------- 导航视图切换 ---------- */
function switchView(name) {
  document.querySelectorAll('.view').forEach((view) => {
    view.classList.toggle('active', view.id === 'view-' + name);
  });
  document.querySelectorAll('.nav-chip').forEach((chip) => {
    const isActive = chip.dataset.view === name;
    chip.classList.toggle('active', isActive);
    chip.setAttribute('aria-current', isActive ? 'page' : 'false');
  });
  if (name === 'risk') renderRiskView();
  if (name === 'alerts') renderAlertsView();
  if (name === 'statistics') renderStatsView();
}
function wireNav() {
  document.querySelectorAll('.nav-chip').forEach((chip) => {
    chip.addEventListener('click', () => switchView(chip.dataset.view));
  });
}
function wireLinks() {
  document.querySelectorAll('.link').forEach((el) => {
    el.addEventListener('click', () => toast('演示环境：明细页未接入'));
  });
}
function wireTabs() {
  $('tab-rank').addEventListener('click', () => setTab('rank'));
  $('tab-map').addEventListener('click', () => setTab('map'));
  $('map-all').addEventListener('click', () => {
    setTab('map');
    window.__scene && window.__scene.reset();
  });
}
export function setTab(which) {
  const isRank = which === 'rank';
  $('tab-rank').classList.toggle('active', isRank);
  $('tab-map').classList.toggle('active', !isRank);
  const overlay = $('rank-overlay');
  if (isRank) {
    renderRank();
    overlay.hidden = false;
  } else {
    overlay.hidden = true;
  }
}

/* ---------- toast ---------- */
export function toast(msg) {
  let t = $('toast');
  if (!t) {
    t = document.createElement('div');
    t.id = 'toast';
    document.body.appendChild(t);
  }
  t.textContent = msg;
  t.classList.add('show');
  clearTimeout(t.__timer);
  t.__timer = setTimeout(() => t.classList.remove('show'), 2200);
}

/* ---------- 风险分析页签 ---------- */
function renderRiskView() {
  $('risk-systems').innerHTML = HIGH_RISK_SYSTEMS.map((h) => `
    <li data-district="${h.district}">
      <span class="tag tag-high">高</span>
      <span class="feed-main">
        <span class="feed-title">${h.name}</span>
        <span class="meta">${h.org} · ${h.note} · ${h.when}</span>
      </span>
      <b class="count">${h.count}<small>项隐患</small></b>
    </li>`).join('');
  $('risk-systems').querySelectorAll('li').forEach((li) => {
    li.addEventListener('click', () => {
      switchView('alerts');
      setAlertSeverity('high');
      toast('演示环境：已联动切换至实时预警（高风险）');
    });
  });

  const sorted = [...DISTRICTS].sort((a, b) => b.index - a.index);
  $('risk-districts').innerHTML = sorted.map((d, i) => `
    <li data-district="${d.name}">
      <span class="no">${i + 1}</span>
      <span class="nm">${d.name}</span>
      <span class="lv-pill ${d.level}">${d.levelText.replace('风险', '')}风险</span>
      <b class="idx" style="color:${d.index >= 66 ? '#ff5d6c' : d.index >= 34 ? '#ffb84d' : '#35d6ff'}">${d.index}</b>
    </li>`).join('');
  $('risk-districts').querySelectorAll('li').forEach((li) => {
    li.addEventListener('click', () => {
      switchView('overview');
      window.__scene && window.__scene.select(li.dataset.district);
    });
  });

  const total = RISK_DIST.high + RISK_DIST.mid + RISK_DIST.low;
  $('risk-comp').innerHTML = [
    { label: '高风险', value: RISK_DIST.high, tone: 'overdue' },
    { label: '中风险', value: RISK_DIST.mid, tone: 'highRisk' },
    { label: '低风险', value: RISK_DIST.low, tone: 'retest' }
  ].map((r) => `
    <div class="row"><span class="label">${r.label}</span>
      <span class="bar ${r.tone}"><i style="width:${total ? Math.max(3, (r.value / total) * 100) : 3}%"></i></span>
      <span class="pct">${r.value}</span></div>`).join('');

  const worst = sorted[0];
  const second = sorted[1];
  const third = sorted[2];
  const avg = Math.round(DISTRICTS.reduce((s, d) => s + d.index, 0) / DISTRICTS.length);
  $('risk-advice').innerHTML =
    `当前范围综合风险指数 ${avg}，${worst.name} 以 <b>${worst.index}</b> 分居首（${worst.levelText}）。` +
    `建议优先督办 ${worst.name} 的 ${worst.hazards} 项未销项隐患（含 2 项已逾期），` +
    `并对 ${second.name}、${third.name} 等区县保持跟踪；隐患销项与整改复核完成后，风险指数将自动回落。`;
}

/* ---------- 实时预警页签 ---------- */
let alertFilter = { status: 'all', severity: 'all' };

function avgIndex() {
  return Math.round(DISTRICTS.reduce((s, d) => s + d.index, 0) / DISTRICTS.length);
}

function renderAlertsView() {
  renderAlertStatusRows();
  renderAlertSeverityRows();
  renderAlertFeed();
}

function setAlertSeverity(severity) {
  alertFilter.severity = severity;
  document.querySelectorAll('#alert-severity-filter .chip').forEach((chip) => {
    chip.classList.toggle('active', chip.dataset.severity === severity);
  });
  renderAlertFeed();
}

function renderAlertStatusRows() {
  const total = ALERT_STATUS_COUNTS.pending + ALERT_STATUS_COUNTS.processing + ALERT_STATUS_COUNTS.closed;
  $('alert-status-rows').innerHTML = [
    { label: '待处理', value: ALERT_STATUS_COUNTS.pending, tone: 'overdue' },
    { label: '处理中', value: ALERT_STATUS_COUNTS.processing, tone: 'highRisk' },
    { label: '已关闭', value: ALERT_STATUS_COUNTS.closed, tone: 'retest' }
  ].map((r) => `
    <div class="row"><span class="label">${r.label}</span>
      <span class="bar ${r.tone}"><i style="width:${total ? Math.max(3, (r.value / total) * 100) : 3}%"></i></span>
      <span class="pct">${r.value}</span></div>`).join('');
}

function renderAlertSeverityRows() {
  const active = ALERT_FEED.filter((a) => a.status !== 'closed');
  const count = (severity) => active.filter((a) => a.severity === severity).length;
  const total = active.length;
  $('alert-severity-rows').innerHTML = [
    { label: '高风险', value: count('high'), tone: 'overdue' },
    { label: '中风险', value: count('medium'), tone: 'highRisk' },
    { label: '低风险', value: count('low'), tone: 'retest' }
  ].map((r) => `
    <div class="row"><span class="label">${r.label}</span>
      <span class="bar ${r.tone}"><i style="width:${total ? Math.max(3, (r.value / total) * 100) : 3}%"></i></span>
      <span class="pct">${r.value}</span></div>`).join('');
}

function renderAlertFeed() {
  const rows = ALERT_FEED.filter((a) =>
    (alertFilter.status === 'all' || a.status === alertFilter.status) &&
    (alertFilter.severity === 'all' || a.severity === alertFilter.severity));
  const feed = $('alert-feed');
  feed.innerHTML = rows.length ? rows.map((a) => `
    <li data-id="${a.id}">
      <span class="chip ${a.severity === 'high' ? 'high' : a.severity === 'medium' ? 'mid' : 'low'}">${a.severity === 'high' ? '高风险' : a.severity === 'medium' ? '中风险' : '低风险'}</span>
      <span class="feed-main">
        <span class="feed-title">${a.system}</span>
        <span class="feed-meta">${ALERT_TYPE_TEXT[a.type]} · ${ALERT_STATUS_TEXT[a.status]} · ${a.district} · ${a.org}</span>
      </span>
      <time>${a.time}</time>
    </li>`).join('')
    : '<li style="color:var(--text-dim)">当前筛选条件下暂无预警。</li>';
  feed.querySelectorAll('li').forEach((li) => {
    li.addEventListener('click', () => toast('演示环境：预警详情与处置未接入'));
  });
}

function wireAlertFilters() {
  document.querySelectorAll('#alert-status-filter .chip').forEach((chip) => {
    chip.addEventListener('click', () => {
      document.querySelectorAll('#alert-status-filter .chip').forEach((c) => c.classList.remove('active'));
      chip.classList.add('active');
      alertFilter.status = chip.dataset.status;
      renderAlertFeed();
    });
  });
  document.querySelectorAll('#alert-severity-filter .chip').forEach((chip) => {
    chip.addEventListener('click', () => setAlertSeverity(chip.dataset.severity));
  });
  document.getElementById('alert-sync').addEventListener('click', () => {
    const button = document.getElementById('alert-sync');
    button.disabled = true;
    document.getElementById('alert-sync-state').textContent = '同步中…';
    setTimeout(() => {
      button.disabled = false;
      document.getElementById('alert-sync-state').textContent = '上次同步：刚刚';
      toast('演示环境：已同步（模拟）');
    }, 900);
  });
}

/* ---------- 统计分析页签 ---------- */
let statsWindow = 7;
const STATS_PREV = {
  7: { filings: 41, alerts: 18, closed: 15 },
  14: { filings: 70, alerts: 40, closed: 33 },
  30: { filings: 96, alerts: 66, closed: 52 }
};
const SERIES_META = [
  { key: 'filings', label: '新增备案', dot: '#35d6ff' },
  { key: 'alerts', label: '触发预警', dot: '#ffb84d' },
  { key: 'closed', label: '隐患销项', dot: '#3ddc97' }
];

function seriesSum(win, key) {
  return TREND[win][key].reduce((a, b) => a + b, 0);
}

function renderStatsTrend() {
  renderTrend(statsWindow, 'stats-trend-body');
  document.querySelectorAll('#stats-trend-seg .chip').forEach((chip) => {
    chip.classList.toggle('active', Number(chip.dataset.win) === statsWindow);
  });
}

function renderStatsMetrics() {
  const rows = [
    { label: '综合风险指数', value: avgIndex(), delta: '较上期 -2 ↓', year: '同比 暂无' },
    { label: '未销项隐患', value: CORE.openHazards.total, delta: '较上期 +1 ↑', year: '同比 暂无' },
    { label: '整改完成率', value: CORE.remediation.rate + '%', delta: '较上期 +3% ↑', year: '同比 暂无' },
    { label: '活跃预警', value: CORE.activeAlerts.total, delta: '较上期 -2 ↓', year: '同比 暂无' }
  ];
  document.getElementById('stats-metrics').innerHTML = rows.map((r) => `
    <li style="display:flex;align-items:center;gap:8px">
      <span style="flex:1">${r.label}</span>
      <b style="font-variant-numeric:tabular-nums">${r.value}</b>
      <span class="chip state">${r.delta}</span>
      <span class="chip state">${r.year}</span>
    </li>`).join('');
}

function renderStatsSeries() {
  document.getElementById('stats-series').innerHTML = SERIES_META.map((s) => {
    const sum = seriesSum(statsWindow, s.key);
    const delta = sum - STATS_PREV[statsWindow][s.key];
    const arrow = delta > 0 ? '▲' : delta < 0 ? '▼' : '—';
    return `
      <li style="display:flex;align-items:center;gap:8px">
        <i class="dot" style="background:${s.dot}"></i>
        <span style="flex:1">${s.label} · ${statsWindow} 日</span>
        <b style="font-variant-numeric:tabular-nums">${sum}</b>
        <span class="chip state">较上期 ${delta >= 0 ? '+' : ''}${delta} ${arrow}</span>
      </li>`;
  }).join('');
}

function renderStatsCoverage() {
  const uncovered = COVERAGE.total - COVERAGE.covered;
  document.getElementById('stats-coverage').innerHTML = `
    <div class="cov-row"><span class="label">已覆盖</span>
      <span class="bar"><i class="tone-cyan" style="width:${(COVERAGE.covered / COVERAGE.total) * 100}%"></i></span>
      <span class="val">${COVERAGE.covered} / ${COVERAGE.total}</span></div>
    <div class="cov-row"><span class="label">未覆盖</span>
      <span class="bar"><i class="tone-gray" style="width:${(uncovered / COVERAGE.total) * 100}%"></i></span>
      <span class="val">${uncovered} / ${COVERAGE.total}</span></div>
    <p class="bench-note">覆盖率 ${Math.round((COVERAGE.covered / COVERAGE.total) * 100)}% · 未覆盖单位已发督办</p>`;
}

function renderStatsView() {
  renderStatsTrend();
  renderStatsMetrics();
  renderStatsSeries();
  renderStatsCoverage();
}
