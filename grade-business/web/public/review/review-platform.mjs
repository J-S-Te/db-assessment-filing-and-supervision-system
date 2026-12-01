// 正式 M8 页面复用监管平台的会话和真实只读接口，批注示例独立显示。
import { mountEvidenceWorkspace, readRun as parseRun, reportPDFs } from './review-evidence.mjs';

const uuid = /^[a-f\d]{8}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{12}$/i;
const isRecord = value => typeof value === 'object' && value !== null && !Array.isArray(value);
export const statusNames = Object.freeze({ draft: '草稿', pending_initial: '待初审', pending_final: '待终审', approved: '已通过', returned: '退回补正', withdrawn: '已撤回' });
export const categories = Object.freeze({ regulation: '法律法规', standard: '标准规范', vulnerability: '漏洞知识', case: '案例参考', template: '材料模板' });
export const navigation = Object.freeze([
  ['dashboard', '工作台', 'grid'], ['reports', '报告管理', 'file'], ['upload', '报告接入', 'upload'],
  ['execution', '审核执行', 'scan'], ['results', '结果总览', 'chart'], ['issues', '问题与证据', 'alert'],
  ['review', '人工复核', 'user'], ['rules', '规则与依据', 'book'], ['history', '操作记录', 'history'], ['permissions', '用户与权限', 'shield'],
]);
const routeNames = new Set(navigation.map(item => item[0]));
const navigationGroups = [
  ['main-nav', ['dashboard', 'reports', 'upload', 'review']],
  ['ai-nav', ['execution', 'results', 'issues']],
  ['manage-nav', ['rules', 'history', 'permissions']],
];
const reportAuditPermission = 'admin.grade.report.audit';
const caseEditPermission = 'admin.grade.case.edit';
const roleLabels = { ROLE_SYS_ADMIN: '系统管理员', ROLE_REGULATOR: '监管员' };
const reportTabs = [['overview', '报告信息'], ['materials', '报告材料'], ['events', '办理记录']];
const actionNames = { create: '创建报告', edit: '编辑报告', submit: '提交审核', approve: '审核通过', return_for_correction: '退回补正', withdraw: '撤回', initial_approve: '初审通过', final_approve: '终审通过' };
const materialNames = { report_file: '测评报告', supporting: '配套材料', remediation_plan: '整改规划', assessment_conclusion: '等级测评结论', issues_recommendations: '主要安全问题及整改建议', cover_basic_statement: '报告封面、基本信息表和声明', cloud_extension: '测评结论扩展表（云计算）', big_data_extension: '测评结论扩展表（大数据）', major_risk_recommendations: '重大风险隐患整改建议', report: '测评报告' };

// escapeHTML 用于所有服务端文字，正文和来源始终按纯文本展示。
export const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
export function casePath(id) {
  if (typeof id !== 'string' || !uuid.test(id)) throw new Error('报告标识无效');
  return '/reports/' + encodeURIComponent(id);
}
export function attachmentPath(report, id) {
  if (typeof id !== 'string' || !uuid.test(id)) throw new Error('材料标识无效');
  return casePath(report) + '/attachments/' + encodeURIComponent(id);
}
export function knowledgePath(id) {
  if (typeof id !== 'string' || !uuid.test(id)) throw new Error('知识条目标识无效');
  return '/knowledge/' + encodeURIComponent(id);
}
function validText(value, maximum) {
  return typeof value === 'string' && [...value].length <= maximum && !value.includes('\0');
}
// 审核批次标识由后端生成，允许 UUID 或短横线、下划线连接的编码。
const runID = /^[A-Za-z0-9_-]{1,64}$/;
// 用途 构造主系统测评报告列表的筛选参数。
// 参数 keyword、status 和 cursor 为关键词、办理状态和分页位置。
// 返回值 平台报告查询路径，参数无效时抛出错误。
export function reportQuery({ keyword = '', status = '', cursor = '' } = {}) {
  const validStatus = status === '' || (status !== 'withdrawn' && Object.hasOwn(statusNames, status));
  if (!validText(keyword, 120) || !validText(cursor, 2048) ||
      typeof status !== 'string' || !validStatus) throw new Error('查询条件无效');
  const query = new URLSearchParams({ limit: '20' });
  for (const [key, value] of Object.entries({ q: keyword, status, cursor })) if (value) query.set(key, value);
  return '/reports?' + query;
}
export function knowledgeQuery({ keyword = '', category = '', cursor = '' } = {}) {
  if (!validText(keyword, 120) || !validText(cursor, 2048) || typeof category !== 'string' || (category && !Object.hasOwn(categories, category))) throw new Error('知识库查询条件无效');
  const query = new URLSearchParams({ limit: '20', status: 'active' });
  for (const [key, value] of Object.entries({ q: keyword, category, cursor })) if (value) query.set(key, value);
  return '/knowledge?' + query;
}
export function readPage(value) {
  if (!value || !Array.isArray(value.items) || (value.nextCursor !== undefined && typeof value.nextCursor !== 'string')) throw new Error('平台返回了无效分页数据');
  return value;
}
// 用途 按平台会话的页面和报告审核权限校验当前身份。
// 参数 value 为同源会话接口返回的数据。
// 返回值 已验证的会话，或表示权限、改密、范围不完整的错误。
export function readActor(value) {
  if (value?.mustChangePassword === true) {
    const error = new Error('请先完成首次密码修改');
    error.code = 'password_change_required';
    throw error;
  }
  for (const key of ['pages', 'permissions']) {
    if (!Array.isArray(value?.[key]) || value[key].some(item => typeof item !== 'string')) {
      throw new Error('平台返回了无效会话权限');
    }
  }
  if (!value.pages.includes('/review') || !value.permissions.includes(reportAuditPermission)) {
    const error = new Error('当前账号无权进入 AI 智能审核');
    error.status = 403;
    throw error;
  }
  const scoped = value.dataScope === 'AREA';
  if ((value.dataScope !== 'ALL' && !scoped) || typeof value.name !== 'string' ||
      typeof value.roleCode !== 'string' || typeof value.mustChangePassword !== 'boolean' ||
      (scoped && (typeof value.areaCode !== 'string' || !value.areaCode.trim()))) {
    throw new Error('平台未返回有效的账号或数据范围，请重新校验');
  }
  return value;
}
export function readReport(value, expectedID) {
  casePath(value?.id);
  if ((expectedID && value.id !== expectedID) || typeof value.systemName !== 'string' || typeof value.status !== 'string') throw new Error('平台返回了无效报告数据');
  return value;
}
// 用途 根据主系统会话权限及报告当前动作判定材料维护和报告审核入口。
// 参数 actor 为已验证的平台身份，report 为已授权读取的报告详情。
// 返回值 当前报告是否可编辑及可审核。
export function reportOperations(actor, report) {
  const permissions = actor?.permissions ?? [];
  const actions = Array.isArray(report?.allowedActions) ? report.allowedActions : [];
  return {
    edit: permissions.includes(caseEditPermission) && actions.includes('edit'),
    audit: permissions.includes(reportAuditPermission) &&
      actions.some(action => action === 'approve' || action === 'return_for_correction'),
  };
}
export function readAttachments(value) {
  const page = readPage(value);
  for (const item of page.items) {
    if (!item || typeof item.id !== 'string' || !uuid.test(item.id) || typeof item.fileName !== 'string' || typeof item.kind !== 'string' || !Number.isSafeInteger(item.size) || item.size < 0) throw new Error('平台返回了无效材料数据');
  }
  return page.items;
}
export function readHistory(value) {
  const page = readPage(value);
  for (const event of page.items) {
    if (!event || ['action', 'operator', 'occurredAt', 'fromStatus', 'toStatus'].some(key => typeof event[key] !== 'string') || (event.comment !== undefined && typeof event.comment !== 'string') || !Number.isFinite(Date.parse(event.occurredAt))) throw new Error('平台返回了无效办理记录');
  }
  return page.items;
}
export function routeHref(name, reportID = '') {
  if (!routeNames.has(name)) throw new Error('页面不存在');
  if (reportID) casePath(reportID);
  return '#' + name + (reportID ? '?report=' + encodeURIComponent(reportID) : '');
}
// 用途 将报告详情的审阅入口指向同一报告的「问题与证据」。
// 参数 reportID 为当前已授权报告的 UUID。
// 返回值 带报告上下文的站内链接 HTML。
export function evidenceEntry(reportID) {
  return link('智能对照审阅', routeHref('issues', reportID), true);
}

export function parseRoute(hash = '') {
  const [name = '', query = ''] = hash.replace(/^#/, '').split('?');
  const reportID = new URLSearchParams(query).get('report') || '';
  if (reportID) casePath(reportID);
  return { name: routeNames.has(name) ? name : 'dashboard', reportID };
}
// pageMetrics 仅汇总当前已返回页面，不能冒充全辖区统计或 AI 结果。
export function pageMetrics(items) {
  return { total: items.length, initial: items.filter(item => item.status === 'pending_initial').length, final: items.filter(item => item.status === 'pending_final').length, approved: items.filter(item => item.status === 'approved').length };
}
export function levelName(value) {
  const names = { '1': '第一级', '2': '第二级', '3': '第三级', '4': '第四级', '5': '第五级' };
  return typeof value === 'string' && Object.hasOwn(names, value) ? names[value] : value;
}
export function formatDate(value) {
  const date = new Date(value);
  return value && Number.isFinite(date.valueOf()) ? date.toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' }) : '未提供';
}
export function formatSize(value) {
  if (!Number.isSafeInteger(value) || value < 0) return '未提供';
  return value >= 1048576 ? (value / 1048576).toFixed(1) + ' MiB' : value >= 1024 ? (value / 1024).toFixed(1) + ' KiB' : value + ' B';
}
// 用途 以平台会话发起同源 JSON 请求，只放行审核工作台登记过的读取路径与判定写入路径。
// 参数 path 为 /api/v1 之后的路径，signal 用于取消，options.method 为 GET 或 POST，options.body 为写入的 JSON 对象。
// 返回值 解析后的 JSON；路径未登记、响应非 JSON 或失败时抛出带状态码的错误。
export async function request(path, signal, { method = 'GET', body } = {}) {
  if (typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//') || /[\r\n#\\]/.test(path)) throw new Error('请求地址无效');
  const resource = path.split('?')[0];
  const parts = resource.split('/');
  const detail = parts.length >= 3 && uuid.test(parts[2]);
  const reportRead = detail && parts[1] === 'reports' && (parts.length === 3 || (parts.length === 4 && ['attachments', 'review-history'].includes(parts[3])) ||
    (parts.length === 6 && parts[3] === 'ai-review' && parts[4] === 'runs' && parts[5] === 'latest'));
  const knowledgeRead = detail && parts[1] === 'knowledge' && parts.length === 3;
  // 人工判定是工作台唯一的写请求，且只能写到某一批次之下。
  const decisionWrite = detail && parts[1] === 'reports' && parts.length === 7 && parts[3] === 'ai-review' &&
    parts[4] === 'runs' && runID.test(parts[5]) && parts[6] === 'decisions';
  if (method === 'POST' ? !decisionWrite || !isRecord(body) : (!['/ai-review/context', '/reports', '/knowledge'].includes(resource) && !reportRead && !knowledgeRead)) throw new Error('请求地址无效');
  const headers = method === 'POST' ? { Accept: 'application/json', 'Content-Type': 'application/json' } : { Accept: 'application/json' };
  const response = await fetch('/api/v1' + path, { credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal, headers,
    ...(method === 'POST' ? { method, body: JSON.stringify(body) } : {}) });
  const value = await response.json().catch(() => null);
  if (!response.ok) {
    const error = new Error(typeof value?.message === 'string' ? value.message : '平台服务暂时不可用，请稍后重试');
    error.status = response.status;
    error.code = value?.code;
    throw error;
  }
  if (!value || typeof value !== 'object') throw new Error('平台响应格式无效，请刷新重试');
  return value;
}

const icons = {
  grid: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
  file: '<path d="M14 3H5v18h14V8zM14 3v6h5M8 13h8m-8 4h6"/>', upload: '<path d="M12 16V3m-5 5 5-5 5 5M4 16v5h16v-5"/>',
  scan: '<path d="M8 3H3v5m13-5h5v5M3 16v5h5m13-5v5h-5M7 8h10M7 12h10m-10 4h6"/>', chart: '<path d="M4 3v17h17M8 15v-4m5 4V7m5 8V4"/>',
  alert: '<path d="m12 3 10 18H2zM12 9v5m0 3v.2"/>', user: '<circle cx="12" cy="7" r="4"/><path d="M4 21v-3a8 8 0 0 1 16 0v3"/>',
  book: '<path d="M12 5v16M12 5C9 2 5 3 2 4v16c3-1 7-2 10 1 3-3 7-2 10-1V4c-3-1-7-2-10 1z"/>', history: '<path d="M3 10a9 9 0 1 1 2 8M3 3v7h7m2-4v6l4 2"/>',
  shield: '<path d="m12 3 8 3v6c0 5-5 8-8 10-3-2-8-5-8-10V6z"/><path d="m8 12 3 3 5-6"/>',
};
const icon = name => `<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">${icons[name] || icons.file}</svg>`;
const badge = (text, tone = '') => `<span class="badge ${tone}">${escapeHTML(text)}</span>`;
const statusTones = { pending_initial: 'blue', pending_final: 'm8-purple', approved: 'green', returned: 'orange' };
// 用途 为平台办理状态渲染带文字的色标。
// 参数 status 为平台返回的状态编码。
// 返回值 已转义的状态标记，未知编码显示未知状态。
const statusBadge = status => badge(statusNames[status] || '未知状态', statusTones[status] || '');
const link = (text, href, primary = false) => `<a class="button ${primary ? 'primary' : ''}" href="${escapeHTML(href)}">${escapeHTML(text)}</a>`;
const empty = (title, text, actions = '', name = 'file') => `<div class="m8-empty">${icon(name)}<h3>${escapeHTML(title)}</h3><p>${escapeHTML(text)}</p>${actions ? `<div class="button-row">${actions}</div>` : ''}</div>`;
const panel = (title, content, extra = '') => `<section class="panel"><div class="panel-heading"><h2>${escapeHTML(title)}</h2>${extra}</div><div class="panel-body">${content}</div></section>`;
const note = text => `<div class="notice">${icon('shield')}<p>${escapeHTML(text)}</p></div>`;
const value = text => escapeHTML(text === undefined || text === null || text === '' ? '未提供' : text);

if (typeof document !== 'undefined' && document.body.dataset.page === 'platform-review') {
  const el = id => document.getElementById(id);
  const compactNavigation = window.matchMedia('(max-width:680px)');
  const shell = document.querySelector('.m8-shell');
  const railKey = 'review.navigation=rail';
  /**
   * 用途 在桌面宽度下把侧栏收起为仅图标的导航条，并记住用户选择。
   * 参数 collapsed 为真表示收起；未传时读取上次保存的状态。
   * 返回值 无，窄屏沿用抽屉式导航，不受此状态影响。
   */
  function applyRail(collapsed) {
    const next = typeof collapsed === 'boolean' ? collapsed : localStorage.getItem(railKey) === '1';
    shell.classList.toggle('rail', next);
    const toggle = el('menu-toggle');
    toggle.setAttribute('aria-label', next ? '展开导航' : '收起导航');
    toggle.setAttribute('aria-expanded', String(!next));
    document.getElementById('m8-sidebar').setAttribute('aria-label', next ? '审核导航（已收起，仅图标）' : '审核导航');
    localStorage.setItem(railKey, next ? '1' : '0');
  }
  const compactReports = window.matchMedia('(max-width:1050px)');
  const state = { actor: null, reports: null, report: null, files: null, events: null, knowledge: null, entry: null, run: null, runNotice: '', errors: {}, loading: true, cursor: '', previous: [], next: '', filters: { keyword: '', status: '' }, kbCursor: '', kbPrevious: [], kbNext: '', kbFilters: { keyword: '', category: '' }, entryID: '', detailTab: 'overview', resultTab: 'ai', route: { name: 'dashboard', reportID: '' } };
  let generation = 0, controller, timer, checked = '', active = false;
  let reportListScroll = 0, compactListScroll = 0, reportFocus = null;
  let evidenceView;
  const selectedID = () => state.route.reportID;
  const href = name => routeHref(name, selectedID());
  // 用途 绘制各业务页面的统一标题和现有操作区。
  // 参数 title、subtitle 为标题及用途，actions 为已组装的操作标记。
  // 返回值 标题区域的 HTML。
  const heading = (title, subtitle, actions = '') => `<div class="page-heading"><div><h1>${escapeHTML(title)}</h1><p class="muted">${escapeHTML(subtitle)}</p></div>${actions ? `<div class="button-row">${actions}</div>` : ''}</div>`;
  const errorBox = key => state.errors[key] ? `<div class="m8-section-error" role="alert"><strong>暂时无法读取</strong><p>${escapeHTML(state.errors[key])}</p><button type="button" class="button" data-refresh>重试</button></div>` : '';
  const readySelection = () => Boolean(state.report && !state.errors.report);
  // 用途 根据当前报告可用动作提供原平台办理或详情入口。
  // 参数 无，读取已验证的会话和当前报告。
  // 返回值 指向原平台报告详情的入口。
  function platformReportLink() {
    const { edit, audit } = reportOperations(state.actor, state.report);
    const label = edit || audit ? '进入原平台办理' : '查看原平台详情';
    return link(label, casePath(state.report.id), true);
  }
  function selectionPrompt() {
    if (selectedID()) return state.errors.report ? errorBox('report') : empty('正在读取所选报告', '校验当前账号对报告的访问范围…');
    return empty('先选择一份报告', '报告选择会在任务、结果、问题和复核页面之间保留。', link('选择报告', '#reports', true));
  }
  // 用途 展示当前报告及常用入口。
  // 参数 materialsPage 为报告材料入口的路由名称。
  // 返回值 当前报告信息条，尚未读取报告时为空。
  function selectedCard(materialsPage = 'reports') {
    if (!readySelection()) return '';
    const report = state.report;
    return `<section class="m8-selected"><div class="m8-selected-icon">${icon('file')}</div><div class="m8-selected-title"><small>当前报告</small><h2>${value(report.systemName)}</h2><p>${value(report.number)} · ${value(levelName(report.level))}</p></div>${statusBadge(report.status)}<div class="button-row">${link('报告材料', href(materialsPage))}<button type="button" class="text-button" data-clear-selection>切换报告</button></div></section>`;
  }
  function metric(title, count, text, name) {
    return `<div class="stat-card"><div class="stat-title">${icon(name)}<span>${escapeHTML(title)}</span></div><div class="stat-value">${count}</div><div class="stat-foot">${escapeHTML(text)}</div></div>`;
  }
  function pager(knowledge = false) {
    const previous = knowledge ? state.kbPrevious : state.previous;
    const next = knowledge ? state.kbNext : state.next;
    return `<div class="table-footer"><span>第 ${previous.length + 1} 页 · 每页最多 20 条</span><div class="button-row"><button type="button" class="button" data-page="previous" data-collection="${knowledge ? 'knowledge' : 'reports'}" ${!previous.length || state.loading ? 'disabled' : ''}>上一页</button><button type="button" class="button" data-page="next" data-collection="${knowledge ? 'knowledge' : 'reports'}" ${!next || state.loading ? 'disabled' : ''}>下一页</button></div></div>`;
  }
  // 用途 在工作台预览当前查询页的报告。
  // 参数 items 为已验证的报告摘要，compact 控制是否省略等级列。
  // 返回值 目录表格或无匹配记录提示。
  function reportTable(items, compact = false) {
    if (!items.length) return empty('暂无符合条件的报告', '可调整查询条件，或前往原平台查看报告登记情况。', `<button type="button" class="button" data-reset-filter>清空筛选</button>`);
    return `<div class="table-scroll"><table class="m8-report-table"><thead><tr><th>报告 / 系统</th><th>运营单位 / 测评机构</th>${compact ? '' : '<th>等级</th>'}<th>平台办理状态</th><th>操作</th></tr></thead><tbody>${items.map(report => `<tr${report.id === selectedID() ? ' class="m8-current-row"' : ''}><td><strong>${value(report.systemName)}</strong><small>${value(report.number)}</small></td><td>${value(report.organizationName)}<small>${value(report.assessmentOrg)}</small></td>${compact ? '' : `<td>${value(levelName(report.level))}</td>`}<td>${statusBadge(report.status)}</td><td>${link('查看报告', routeHref('reports', report.id))}</td></tr>`).join('')}</tbody></table></div>`;
  }
  // 用途 绘制报告管理的紧凑目录，并在深链选中相应报告时标记该行。
  // 参数 items 为当前页业务报告。
  // 返回值 可通过键盘或鼠标打开详情的报告目录。
  function reportRows(items) {
    if (!items.length) return empty('暂无符合条件的报告', '可调整关键词或办理状态后重试。', '<button type="button" class="button" data-reset-filter>清空筛选</button>');
    return `<ul class="m8-report-rows" id="report-list-scroll">${items.map(report => {
      const selected = report.id === selectedID();
      return `<li><a class="m8-report-row${selected ? ' is-selected' : ''}" id="m8-report-link-${report.id}"
        href="${routeHref('reports', report.id)}"${selected ? ' aria-current="true"' : ''}>
        <span class="m8-report-row-summary"><strong>${value(report.systemName)}</strong><small>${value(report.number)} · ${value(levelName(report.level))}</small><small>${value(report.organizationName)}</small></span>
        ${statusBadge(report.status)}
      </a></li>`;
    }).join('')}</ul>`;
  }
  function dashboard() {
    const stats = state.reports ? pageMetrics(state.reports) : null;
    const cards = [ ['当前页报告', stats?.total, '当前查询返回条数', 'file'], ['待初审', stats?.initial, '当前页 · 平台办理', 'scan'], ['待终审', stats?.final, '当前页 · 平台办理', 'user'], ['已通过', stats?.approved, '当前页 · 平台办理', 'shield'] ];
    return heading('报告审核工作台', '从报告材料到问题证据，在同一工作空间查看与追溯。', link('查看报告材料', href('upload'), true)) +
      `<section class="hero m8-hero"><div class="hero-main"><div class="hero-icon">${icon('scan')}</div><div><span class="eyebrow">报告质量审核</span><h2>${readySelection() ? value(state.report.systemName) : '每一条审核意见，都从证据出发'}</h2><p>原平台会话 · 辖区范围读取 · 原文与结果分别留痕</p></div></div>${link(readySelection() ? '进入当前报告' : '选择审核报告', readySelection() ? href('execution') : '#reports')}</section>` +
      `<div class="stats-grid">${cards.map(([title, count, text, name]) => metric(title, count ?? '—', text, name)).join('')}</div>` +
      `<div class="content-grid"><section class="panel"><div class="panel-heading"><h2>报告目录</h2>${link('全部报告', '#reports')}</div><p class="m8-panel-note">仅展示当前查询页，不代表全辖区报告总数。</p>${errorBox('reports') || (state.reports ? reportTable(state.reports.slice(0, 5), true) : empty('正在读取报告', '按平台账号范围加载报告目录…'))}</section><div class="side-stack">${panel('审核服务', `<dl class="m8-definition"><div><dt>AI 任务</dt><dd>${badge('未启用')}</dd></div><div><dt>机器发现</dt><dd>—</dd></div><div><dt>覆盖情况</dt><dd>待获取</dd></div></dl><p class="muted">未获取结果不代表未发现问题，也不代表审核通过。</p>${link('查看任务工作区', href('execution'))}`)}${panel('工作入口', `<div class="m8-shortcuts">${link('问题与证据', href('issues'))}${link('人工复核', href('review'))}${link('规则与依据', href('rules'))}${link('用户与权限', href('permissions'))}</div>`)}</div></div>`;
  }
  function metadata() {
    const report = state.report;
    const fields = [['报告编号', report.number], ['系统名称', report.systemName], ['运营单位', report.organizationName], ['测评机构', report.assessmentOrg], ['保护等级', levelName(report.level)], ['备案编号', report.filingNumber], ['提交时间', formatDate(report.submittedAt)], ['业务版本', report.version]];
    return `<dl class="m8-metadata">${fields.map(([title, text]) => `<div><dt>${title}</dt><dd>${value(text)}</dd></div>`).join('')}</dl>`;
  }
  // 用途 绘制材料列表及既有的材料信息和鉴权下载动作。
  // 参数 compact 指示列表放在报告详情栏内，采用可换行的行式布局。
  // 返回值 材料列表、真实空状态、加载状态或局部错误。
  function attachments(compact = false) {
    if (state.errors.files) return errorBox('files');
    if (state.files === null) return empty('正在读取报告材料', '核对报告归属及材料访问范围…');
    if (!state.files.length) {
      const canEdit = reportOperations(state.actor, state.report).edit;
      const action = canEdit ? link('前往原平台补充材料', casePath(state.report.id)) : '';
      return empty('尚未登记报告材料', '当前报告的材料目录为空。', action);
    }
    if (compact) return `<ul class="m8-attachment-rows">${state.files.map(file => `<li>
      <span class="m8-attachment-icon">${icon('file')}</span>
      <span class="m8-attachment-title"><strong>${value(file.fileName)}</strong><small>${value(materialNames[file.kind] || file.kind)} · ${formatSize(file.size)}</small></span>
      ${attachmentActions(file)}
    </li>`).join('')}</ul>`;
    return `<div class="table-scroll"><table><thead><tr><th>材料名称</th><th>类别</th><th>大小</th><th>上传时间</th><th>操作</th></tr></thead><tbody>${state.files.map(file => `<tr><td>${icon('file')} ${value(file.fileName)}</td><td>${value(materialNames[file.kind] || file.kind)}</td><td>${formatSize(file.size)}</td><td>${formatDate(file.uploadedAt)}</td><td>${attachmentActions(file)}</td></tr>`).join('')}</tbody></table></div>`;
  }
  // 用途 在不同材料布局中复用同一信息弹窗和下载入口。
  // 参数 file 为已验证、归属当前报告的材料。
  // 返回值 材料操作区的 HTML。
  function attachmentActions(file) {
    return `<div class="button-row m8-file-actions"><button type="button" class="text-button" data-file="${escapeHTML(file.id)}">材料信息</button><a class="text-button" href="/api/v1${attachmentPath(state.report.id, file.id)}">下载</a></div>`;
  }
  function timeline() {
    if (state.errors.events) return errorBox('events');
    if (state.events === null) return empty('正在读取办理记录', '读取原平台已保存的审核留痕…', '', 'history');
    if (!state.events.length) return empty('暂无办理记录', '此报告尚无平台保存的办理事件；AI 调用记录仍待获取。', '', 'history');
    return `<ol class="m8-timeline">${state.events.map(event => `<li><div class="m8-timeline-dot"></div><div class="m8-timeline-top"><strong>${value(actionNames[event.action] || event.action)}</strong><time>${formatDate(event.occurredAt)}</time></div><p>${value(event.operator)} · ${value(statusNames[event.fromStatus] || event.fromStatus)} → ${value(statusNames[event.toStatus] || event.toStatus)}</p>${event.comment ? `<blockquote>${escapeHTML(event.comment)}</blockquote>` : ''}</li>`).join('')}</ol>`;
  }
  // 用途 在宽屏详情栏或窄屏独立视图呈现所选报告。
  // 参数 无，报告和页签来自当前页面状态。
  // 返回值 报告详情、局部错误或等待选择提示。
  function reportDetail() {
    if (!selectedID()) return `<section class="panel m8-detail-placeholder">${empty('选择一份报告', '从左侧目录选择报告后，可在此核对材料和办理记录。')}</section>`;
    const back = `<a class="m8-report-back" data-back-to-reports href="#reports"><span aria-hidden="true">←</span> 返回报告列表</a>`;
    return `<section class="panel" id="report-detail" tabindex="-1">${back}${readySelection() ? loadedReportDetail() : selectionPrompt()}</section>`;
  }
  // 用途 组织报告身份、三个已接通的页签和原平台办理入口。
  // 参数 无，调用前已确认当前报告读取成功。
  // 返回值 详情标题、活动页签及关联工作入口。
  function loadedReportDetail() {
    const report = state.report;
    const tab = state.detailTab;
    const organization = tab === 'overview' ? '' : `
      <dl class="m8-metadata m8-detail-identity">
        <div><dt>运营单位</dt><dd>${value(report.organizationName)}</dd></div>
        <div><dt>测评机构</dt><dd>${value(report.assessmentOrg)}</dd></div>
      </dl>`;
    const body = tab === 'overview' ? metadata() : tab === 'materials' ? attachments(true) : timeline();
    return `<div class="m8-detail-heading">
        <div class="m8-detail-title">
          <div><h2 id="report-detail-title" tabindex="-1">${value(report.systemName)}</h2>${statusBadge(report.status)}</div>
          <p>${value(report.number)} · ${value(levelName(report.level))} · 版本 ${value(report.version)}</p>
        </div>
        ${platformReportLink()}
      </div>
      ${organization}
      <div class="tabs" role="tablist" aria-label="报告详情">${reportTabs.map(([id, title]) => {
        const active = tab === id;
        const count = id === 'materials' && state.files ? ` <small>${state.files.length}</small>` : '';
        return `<button type="button" class="tab${active ? ' active' : ''}" id="m8-report-tab-${id}" role="tab"
          aria-selected="${active}" aria-controls="m8-report-tab-panel" tabindex="${active ? 0 : -1}"
          data-detail-tab="${id}">${title}${count}</button>`;
      }).join('')}</div>
      <div class="panel-body m8-tab-content${tab === 'materials' ? ' m8-material-tab' : ''}" id="m8-report-tab-panel"
        role="tabpanel" tabindex="0" aria-labelledby="m8-report-tab-${tab}">${body}</div>
      <div class="m8-report-service">
        <div><strong>AI 审核服务未启用</strong><p>审核任务与机器结果待获取</p></div>
        <a class="text-button" href="${href('execution')}">查看审核执行 <span aria-hidden="true">→</span></a>
      </div>
      <div class="m8-detail-actions">
        ${evidenceEntry(report.id)}
        <a class="text-button" href="${href('results')}">结果总览</a><a class="text-button" href="${href('review')}">人工复核</a>
      </div>`;
  }
  // 用途 在报告管理中并列显示目录和详情，窄屏按已选状态切换视图。
  // 参数 无，筛选、当前页和所选报告均使用已加载的页面状态。
  // 返回值 报告管理页的 HTML。
  function reports() {
    const list = errorBox('reports') || (state.reports ? reportRows(state.reports) : empty('正在读取报告', '按平台权限读取当前页…'));
    return heading('报告管理', '筛选测评报告，核对材料及办理记录') +
      `<div class="m8-report-grid${selectedID() ? ' has-selection' : ''}">
        <section class="panel" id="report-list" aria-labelledby="report-list-title">
          <div class="panel-heading">
            <h2 id="report-list-title" tabindex="-1">测评报告</h2>
            <span class="muted">${state.reports ? '本页 ' + state.reports.length + ' 份' : ''}</span>
          </div>
          ${reportFilters()}${list}${pager()}
        </section>
        ${reportDetail()}
      </div>`;
  }
  // 用途 绘制报告目录已有的关键词和办理状态筛选。
  // 参数 无，输入值取自当前页面筛选状态。
  // 返回值 按当前账号能访问的报告状态生成筛选表单 HTML。
  function reportFilters() {
    const statuses = Object.entries(statusNames)
      .filter(([status]) => status !== 'withdrawn' && (status !== 'draft' || state.actor?.dataScope === 'ALL'));
    const options = statuses.map(([key, title]) => `<option value="${key}" ${key === state.filters.status ? 'selected' : ''}>${title}</option>`).join('');
    return `<form id="platform-filter" class="m8-report-filter">
      <input id="report-keyword" name="keyword" type="search" maxlength="120" placeholder="系统、编号或机构" aria-label="报告关键词" value="${escapeHTML(state.filters.keyword)}">
      <select id="report-status" name="status" aria-label="办理状态"><option value="">全部状态</option>${options}</select>
      <button type="submit" class="button primary">查询</button><button type="button" class="button" data-reset-filter>重置</button>
    </form>`;
  }
  // 用途 按平台会话和报告当前状态展示材料与维护入口。
  // 参数 无，材料和报告均来自原平台接口。
  // 返回值 当前报告接入页的 HTML。
  function upload() {
    const canEdit = reportOperations(state.actor, state.report).edit;
    const maintain = canEdit ? link('补充或维护材料', casePath(state.report.id)) : '';
    return heading('报告接入', '使用平台已登记的报告和材料，保持报告归属与版本可追溯。') +
      `<div class="m8-process"><div class="m8-process-step"><b>01</b><span>选择报告<small>平台授权范围</small></span></div><div class="m8-process-step"><b>02</b><span>核对材料<small>沿用原件归属</small></span></div><div class="m8-process-step"><b>03</b><span>进入审核<small>服务启用后执行</small></span></div></div>` +
      (readySelection() ? selectedCard() + panel('已登记的报告材料', attachments(), maintain) + `<div class="section-gap">${panel('接入信息', metadata())}</div>` : panel('选择已登记报告', selectionPrompt())) +
      `<div class="section-gap">${note('材料上传、替换和报告登记继续在原平台完成。M8 读取已登记材料，不额外复制报告或生成审核结果。')}</div>`;
  }
  // 用途 统一四个审核页面的标题、报告信息和未选择状态。
  // 参数 title 和 subtitle 为页标题和说明，body 为工作区渲染函数，actions 为标题操作区。
  // 返回值 当前页面的完整 HTML。
  function workflowPage(title, subtitle, body, actions = '') {
    const content = readySelection()
      ? selectedCard('upload') + body()
      : panel('所选报告', selectionPrompt());
    return `<div class="m8-workflow">${heading(title, subtitle, actions)}${content}</div>`;
  }
  // 用途 在审核任务和复核页展示已登记材料的读取状态。
  // 参数 无，读取当前报告的材料和请求错误。
  // 返回值 材料计数或对应的加载及失败提示。
  function workflowMaterialCount() {
    if (state.errors.files) return '读取失败';
    if (state.files === null) return '正在读取';
    return state.files.length + ' 份';
  }
  // 用途 将一组办理或审核字段渲染成紧凑摘要。
  // 参数 facts 为标签和已安全生成的字段值数组。
  // 返回值 可换行的定义列表 HTML。
  function workflowFacts(facts) {
    return `<dl class="m8-workflow-facts">${facts.map(([label, content]) =>
      `<div><dt>${escapeHTML(label)}</dt><dd>${content}</dd></div>`
    ).join('')}</dl>`;
  }
  // 用途 渲染结果或问题分类页签，并关联当前内容面板。
  // 参数 type 为页签组，label 为可访问名称，tabs 为分类，content 为当前页签内容。
  // 返回值 可使用键盘切换的页签和内容 HTML。
  function workflowTabs(type, label, tabs, content) {
    const current = state[type + 'Tab'];
    const panelID = 'm8-' + type + '-panel';
    const buttons = tabs.map(([id, title]) => {
      const active = current === id;
      return `<button type="button" class="tab${active ? ' active' : ''}"
        id="m8-${type}-tab-${id}" data-${type}-tab="${id}" role="tab"
        aria-selected="${active}" aria-controls="${panelID}"
        tabindex="${active ? 0 : -1}">${title}</button>`;
    }).join('');
    return `<div class="tabs" role="tablist" aria-label="${label}">${buttons}</div>
      <div class="panel-body m8-tab-content" role="tabpanel" id="${panelID}"
        aria-labelledby="m8-${type}-tab-${current}" tabindex="0">${content}</div>`;
  }
  // 用途 展示审核执行的报告输入、任务状态和执行记录。
  // 参数 无，读取当前报告及材料状态。
  // 返回值 审核执行工作区 HTML。
  function execution() {
    return workflowPage('审核执行', '核对报告材料，查看审核任务与执行记录。', () => {
      const inputs = workflowFacts([
        ['报告归属', '已读取'], ['已登记材料', workflowMaterialCount()],
        ['解析与审核', '服务未启用'], ['审核结果', '待获取'],
      ]);
      const task = `<div class="m8-workflow-notice">
          ${icon('shield')}<p id="task-unavailable">AI 审核服务尚未启用。启用后可创建审核任务。</p>
        </div>
        ${workflowFacts([['运行标识', '待生成'], ['审核范围', '待任务确认']])}
        <div class="button-row">
          ${link('核对材料', href('upload'), true)}
          <button type="button" class="button" disabled
            aria-describedby="task-unavailable">开始审核</button>
        </div>`;
      const coverage = workflowFacts([
        ['已执行实例', '待获取'], ['未执行实例', '待获取'],
        ['模型调用', '待获取'], ['执行覆盖', '待获取'],
      ]);
      const log = empty('尚无可读取的任务日志', '任务启动后可查看运行回执。', '', 'history');
      return `<div class="m8-workflow-stack">
        ${panel('审核准备', inputs + errorBox('files'))}
        <div class="m8-workflow-grid">
          ${panel('审核任务', task, badge('未启用'))}
          ${panel('执行与覆盖', coverage)}
        </div>
        ${panel('任务日志', log)}
      </div>`;
    });
  }
  // 用途 分别展示机器审核结果和平台办理结果。
  // 参数 无，读取当前报告、页签和办理记录。
  // 返回值 结果总览工作区 HTML。
  function results() {
    return workflowPage('结果总览', '查看 AI 审核结果与平台办理记录。', () => {
      const ai = workflowFacts([
        ['机器发现', '待获取'], ['解析缺口', '待获取'],
        ['未执行实例', '待获取'], ['运行标识', '待获取'],
      ]) + empty('尚无可读取的 AI 审核结果', '审核结果可用后可查看逐项结论与来源证据。',
        link('查看审核任务', href('execution')), 'chart');
      const platform = workflowFacts([
        ['平台办理状态', statusBadge(state.report.status)],
        ['报告版本', value(state.report.version)],
      ]) + `<h3 class="m8-workflow-subheading">办理记录</h3>${timeline()}`;
      const tabs = workflowTabs('result', '结果类型', [
        ['ai', 'AI 审核结果'], ['platform', '平台办理结果'],
      ], state.resultTab === 'ai' ? ai : platform);
      return `<section class="panel">${tabs}</section>`;
    });
  }
  // 用途 在现有「问题与证据」内提供报告原件和批注工作台。
  // 参数 无，报告和附件读取状态来自当前授权页面。
  // 返回值 工作台挂载点或明确的材料加载及失败状态。
  function issues() {
    const back = readySelection() ? link('返回报告详情', href('reports')) : '';
    return workflowPage('问题与证据', '对照报告原件、审核批注和证据页。', () => {
      if (state.errors.files) return errorBox('files');
      if (state.files === null) return empty('正在读取报告材料', '正在核对当前报告的正文附件…');
      return '<div id="m8-evidence-workspace"></div>';
    }, back);
  }
  // 用途 展示报告的人工办理入口、已保存意见和机器发现状态。
  // 参数 无，读取当前报告、材料和办理记录。
  // 返回值 人工复核工作区 HTML。
  function review() {
    return workflowPage('人工复核', '核对已有意见，从等保平台进入正式办理。', () => {
      const report = state.report;
      const handling = workflowFacts([
        ['当前办理状态', statusBadge(report.status)], ['业务版本', value(report.version)],
        ['已登记材料', workflowMaterialCount()],
      ]) + errorBox('files') + platformReportLink();
      const findings = empty('待正式审核结果', '机器发现可用后可逐项核对。',
        link('查看问题与证据', href('issues')), 'user');
      return `<div class="m8-workflow-grid">
        <div class="m8-workflow-stack">
          ${panel('平台办理信息', handling)}
          ${panel('已保存的办理记录', timeline())}
        </div>
        ${panel('机器发现复核', findings, badge('待获取'))}
      </div>`;
    });
  }
  function history() {
    const audit = state.actor?.pages?.includes('/audit') ? link('平台系统审计', '/audit') : '';
    return heading('操作记录', '查看当前报告在原平台保存的办理留痕；不将页面点击当作持久化审计。', audit) + selectedCard() + panel('报告办理记录', readySelection() ? timeline() : selectionPrompt()) + `<div class="section-gap">${panel('AI 运行与调用记录', empty('尚无可读取的运行记录', '运行、调用回执及重审版本将在审核服务启用后展示。', link('查看任务状态', href('execution')), 'history'))}</div>`;
  }
  // 用途 展示按平台会话授权读取的知识条目。
  // 参数 无，数据来自主系统知识库接口。
  // 返回值 当前账号可访问的知识内容或权限提示。
  function rules() {
    if (!state.actor.pages.includes('/knowledge')) {
      return heading('规则与依据', '当前平台账号没有知识库访问权限。');
    }
    const items = state.knowledge;
    const entry = state.entry;
    return heading('规则与依据', '检索平台现有知识库，核对条目来源；知识条目不自动成为执行规则。', state.actor?.pages?.includes('/knowledge') ? link('原平台知识库', '/knowledge') : '') +
      note('机器规则包及其版本尚未获取。下方仅展示平台已启用知识条目，不推断标准正文授权或规则绑定状态。') +
      `<section class="panel"><div class="panel-heading"><h2>平台知识库</h2><span class="muted">${items ? '本页 ' + items.length + ' 条' : '正在读取'}</span></div><form id="knowledge-filter" class="toolbar m8-filter"><label>关键词<input id="knowledge-keyword" name="keyword" type="search" maxlength="120" value="${escapeHTML(state.kbFilters.keyword)}" placeholder="标题或正文关键词"></label><label>分类<select id="knowledge-category" name="category"><option value="">全部分类</option>${Object.entries(categories).map(([key, title]) => `<option value="${key}" ${state.kbFilters.category === key ? 'selected' : ''}>${title}</option>`).join('')}</select></label><button class="button primary" type="submit">检索</button><button type="button" class="button" data-reset-knowledge>重置</button></form>${errorBox('knowledge') || (items === null ? empty('正在读取知识条目', '按平台现有权限检索知识库…', '', 'book') : items.length ? `<div class="table-scroll"><table><thead><tr><th>条目标题</th><th>分类</th><th>来源</th><th>更新时间</th><th>操作</th></tr></thead><tbody>${items.map(item => `<tr><td><strong>${value(item.title)}</strong><small>${(item.tags || []).map(escapeHTML).join(' · ')}</small></td><td>${value(categories[item.category] || item.category)}</td><td>${value(item.source)}</td><td>${formatDate(item.updatedAt)}</td><td><button type="button" class="text-button" data-knowledge="${escapeHTML(item.id)}">查看正文</button></td></tr>`).join('')}</tbody></table></div>` : empty('暂无符合条件的知识条目', '可调整关键词与分类后重试。', '', 'book'))}${pager(true)}</section>` +
      (state.entryID ? `<div class="section-gap">${panel(entry ? entry.title : '知识条目', errorBox('entry') || (entry ? `<dl class="m8-metadata"><div><dt>来源</dt><dd>${value(entry.source)}</dd></div><div><dt>版本</dt><dd>${value(entry.version)}</dd></div></dl><pre class="m8-plain-text">${escapeHTML(entry.body)}</pre>${link('在原平台查看', knowledgePath(entry.id))}` : empty('正在读取条目正文', '核对条目身份与当前访问权限…', '', 'book')), '<button class="text-button" type="button" data-close-entry>收起</button>')}</div>` : '');
  }
  function permissions() {
    const actor = state.actor;
    const permissions = actor.permissions;
    const area = actor.dataScope === 'AREA' ? '监管辖区 ' + actor.areaCode + ' · 已提交报告' : '全域报告与草稿';
    return heading('用户与权限', '直接展示当前平台会话，M8 不另建账号，也不提供身份切换沙盒。') +
      `<div class="two-column">${panel('当前登录身份', `<dl class="m8-definition"><div><dt>用户</dt><dd>${value(actor.name)}</dd></div><div><dt>平台角色</dt><dd>${value(roleLabels[actor.roleCode] || '平台账号')}</dd></div><div><dt>数据范围</dt><dd>${escapeHTML(area)}</dd></div><div><dt>登录来源</dt><dd>监管平台原会话</dd></div></dl>${link('返回原平台', actor.home === '/filings' ? '/filings' : '/')}`)}${panel('访问边界', `<ul class="m8-boundaries"><li>报告、材料与办理记录由服务端按现有范围校验。</li><li>当前报告可见范围：${escapeHTML(area)}。</li><li>首次改密、会话过期及账号停用沿用原平台规则。</li></ul>`)}</div><div class="section-gap">${panel('会话已授予的功能标识', permissions.length ? `<div class="m8-permission-tags">${permissions.map(item => `<code>${escapeHTML(item)}</code>`).join('')}</div><p class="muted section-gap">功能标识用于解释当前平台会话，实际操作仍由服务端及具体报告状态决定。</p>` : empty('未返回功能标识', '请刷新重新验证当前平台会话。', '', 'shield'))}</div>`;
  }
  const screens = { dashboard, reports, upload, execution, results, issues, review, rules, history, permissions };
  // 用途 在同一授权报告重新渲染时保留预览，切换报告或失去授权时释放资源。
  // 参数 无，使用当前会话、报告、附件和已更新的挂载点。
  // 返回值 无。
  function syncEvidenceView() {
    const reportID = selectedID();
    const actor = state.actor;
    const actorKey = actor ? JSON.stringify([actor.id, actor.roleCode, actor.name, actor.areaCode]) : null;
    const unavailable = state.errors.report || state.errors.files || (!state.loading && !readySelection());
    if (evidenceView && (state.route.name !== 'issues' || reportID !== evidenceView.reportID ||
      unavailable || (actor && actorKey !== evidenceView.actorKey))) {
      evidenceView.dispose();
      evidenceView = undefined;
    }
    const target = el('m8-evidence-workspace');
    if (!target || !actor || !readySelection() || state.files === null) return;

    // 首次进入先等审核批次与材料一起读完，避免先挂空态再重建导致原件加载两次。
    if (!evidenceView && state.loading) return;
    const files = reportPDFs(state.files);
    const attachmentKey = JSON.stringify(files.map(({ id, fileName }) => [id, fileName]));
    // 刷新期间沿用已挂载视图的批次标识；批次或判定变化后整体重建，以服务端结果为准。
    const runKey = state.loading && evidenceView ? evidenceView.runKey
      : JSON.stringify([state.run?.runId ?? '', state.run?.items.map(item => item.decision?.decidedAt ?? '') ?? [], state.errors.run || state.runNotice]);
    if (evidenceView?.attachmentKey === attachmentKey && evidenceView.runKey === runKey) {
      target.replaceWith(evidenceView.root);
      return;
    }
    evidenceView?.dispose();
    const dispose = mountEvidenceWorkspace(target, {
      files,
      run: state.run,
      runNotice: state.errors.run || state.runNotice,
      reportTitle: state.report.systemName,
      urlFor: id => '/api/v1' + attachmentPath(reportID, id),
      onAuthError: status => fatal(Object.assign(new Error('当前会话无权读取报告原件。'), { status })),
      decide: (runID, itemID, decision) => saveDecision(reportID, runID, itemID, decision),
    });
    evidenceView = { root: target, reportID, actorKey, attachmentKey, runKey, dispose };
  }

  // 用途 保存一条人工判定；网关对未登记路径统一回 403，与权限不足无法区分，由工作台按"未接入"提示。
  // 参数 reportID、runID、itemID 为当前报告、批次与条目，decision 为判定编码。
  // 返回值 与服务端一致的判定记录。
  async function saveDecision(reportID, runID, itemID, decision) {
    await request(casePath(reportID) + '/ai-review/runs/' + encodeURIComponent(runID) + '/decisions', undefined,
      { method: 'POST', body: { item_id: itemID, decision, comment: '' } });
    return { decision, comment: '', decidedBy: '', decidedAt: new Date().toISOString() };
  }
  // 用途 读取所选报告最近一次审核批次；接口未接入或尚未运行时给出说明而不是报错。
  // 参数 signal 为本轮请求的取消信号，own 为本轮代次。
  // 返回值 读取任务。
  async function readLatestRun(signal, own) {
    try {
      const result = await request(casePath(selectedID()) + '/ai-review/runs/latest', signal);
      if (own !== generation) return;
      state.run = parseRun(result);
      state.runNotice = '';
    } catch (error) {
      if (own !== generation || error.name === 'AbortError') return;
      if (error.status === 401) { fatal(error); return; }
      if (error.status === 403 || error.status === 404) {
        state.run = null;
        state.runNotice = '该报告尚未运行智能审核，或审核接口尚未接入本环境。';
      } else state.errors.run = error.message;
    }
    if (own === generation) render();
  }
  // 用途 重新渲染当前页，并在更新 DOM 后恢复目录滚动和可用控件的焦点。
  // 参数 无，当前路由和读取状态来自页面状态。
  // 返回值 无。
  function render() {
    const route = state.route;
    const focus = document.activeElement?.id;
    const selection = document.activeElement?.selectionStart;
    const oldList = el('report-list-scroll');
    if (oldList?.clientHeight) reportListScroll = oldList.scrollTop;
    for (const [id, names] of navigationGroups) {
      const items = names.map(name => navigation.find(item => item[0] === name));
      el(id).innerHTML = items.map(([name, title, symbol]) => `<a class="nav-item ${route.name === name ? 'active' : ''}" href="${href(name)}" title="${title}" ${route.name === name ? 'aria-current="page"' : ''}>${icon(symbol)}<span class="nav-text">${title}</span></a>`).join('');
    }
    el('crumb').textContent = navigation.find(item => item[0] === route.name)?.[1] || '工作台';
    el('content').setAttribute('aria-busy', String(state.loading));
    if (!state.actor) {
      el('content').innerHTML = empty(state.loading ? '正在进入审核工作空间' : '暂不可访问审核工作空间', state.loading ? '校验平台账号与报告范围…' : '请刷新重试，或返回原平台核对账号权限。', state.loading ? '' : '<button type="button" class="button" data-refresh>重新校验</button>', 'shield');
      syncEvidenceView();
      return;
    }
    el('content').innerHTML = screens[route.name]();
    syncEvidenceView();
    if (route.name === 'reports') restoreReportView();
    if (focus && ['report-keyword', 'report-status', 'knowledge-keyword', 'knowledge-category'].includes(focus)) {
      const field = el(focus);
      field?.focus({ preventScroll: true });
      if (selection !== null && field?.type === 'search') field.setSelectionRange(selection, selection);
    }
  }
  // 用途 保持桌面目录滚动，并在窄屏返回时恢复可见位置。
  // 参数 无，使用进入详情前记录的目录位置和待聚焦视图。
  // 返回值 无。
  function restoreReportView() {
    const list = el('report-list-scroll');
    if (list?.clientHeight) list.scrollTop = reportListScroll;
    if (state.loading || !reportFocus) return;
    if (reportFocus.detail) {
      (el('report-detail-title') || el('report-detail'))?.focus({ preventScroll: true });
    } else {
      const previousRow = el('m8-report-link-' + reportFocus.previousID);
      (previousRow || el('report-list-title'))?.focus({ preventScroll: true });
      if (compactReports.matches) window.scrollTo({ top: compactListScroll, behavior: 'instant' });
    }
    reportFocus = null;
  }
  // 用途 在查询条件或目录页变更后回到新列表起点。
  // 参数 无，已有详情和筛选状态由对应操作维护。
  // 返回值 无。
  function resetReportListPosition() {
    reportListScroll = compactListScroll = 0;
    const list = el('report-list-scroll');
    if (list) list.scrollTop = 0;
    if (state.route.name === 'reports' && !selectedID() && compactReports.matches) window.scrollTo({ top: 0 });
  }
  function clearData() {
    state.reports = state.report = state.files = state.events = state.knowledge = state.entry = null;
    state.run = null;
    state.runNotice = '';
    state.next = state.kbNext = '';
    if (el('m8-dialog').open) el('m8-dialog').close();
    el('m8-dialog-content').replaceChildren();
    el('m8-dialog-title').textContent = '材料信息';
  }
  function fatal(error) {
    generation++;
    controller?.abort();
    clearData();
    state.actor = null;
    state.loading = false;
    el('session-name').textContent = '平台身份未验证';
    el('session-avatar').textContent = '·';
    el('workspace-scope').textContent = '暂不可访问报告';
    el('session-state').textContent = '未验证';
    el('platform-error').textContent = error.message;
    el('platform-error').hidden = false;
    render();
    const returnTo = '?redirect=' + encodeURIComponent('/review/' + location.hash);
    if (error.status === 401) location.replace('/login' + returnTo);
    else if (error.code === 'password_change_required') location.replace('/account/password' + returnTo);
  }
  // 用途 校验会话后读取当前页面所需的既有业务数据。
  // 参数 reset 指示新报告查询需回到第一页。
  // 返回值 所有本轮页面读取完成或取消的 Promise。
  async function refresh(reset = false) {
    if (reset) { state.cursor = ''; state.previous = []; resetReportListPosition(); }
    const own = ++generation;
    controller?.abort();
    controller = new AbortController();
    const signal = controller.signal;
    clearData();
    state.actor = null;
    state.errors = {};
    state.loading = true;
    el('platform-error').hidden = true;
    el('session-state').textContent = '校验中';
    render();
    try {
      const actor = readActor(await request('/ai-review/context', signal));
      if (own !== generation) return;
      state.actor = actor;
      if (actor.dataScope === 'AREA' && state.filters.status === 'draft') {
        state.filters.status = '';
        state.cursor = '';
        state.previous = [];
      }
      const home = actor.home === '/filings' ? '/filings' : '/';
      el('session-name').textContent = actor.name || '平台用户';
      el('session-avatar').textContent = [...(actor.name || '审')][0];
      el('workspace-scope').textContent = actor.dataScope === 'AREA' ? '辖区 ' + (actor.areaCode || '未指定') : '平台授权全域';
      el('platform-home').href = el('return-platform').href = home;
      el('session-state').textContent = roleLabels[actor.roleCode] || '平台账号';
      checked = new Date().toLocaleTimeString('zh-CN', { hour12: false });
      el('checked-at').textContent = '会话校验 ' + checked;
      render();
      // 各接口独立保留失败状态；鉴权失败清空整个工作空间，旧请求不能回填。
      const read = async (key, path, apply) => {
        try {
          const result = await request(path, signal);
          if (own !== generation) return;
          apply(result);
        } catch (error) {
          if (own !== generation || error.name === 'AbortError') return;
          if (error.status === 401 || error.status === 403) { fatal(error); return; }
          state.errors[key] = error.status === 404 ? '所选资源不存在或当前账号无权读取，请重新选择。' : error.message;
        }
        if (own === generation) render();
      };
      const tasks = [read('reports', reportQuery({ ...state.filters, cursor: state.cursor }), result => { const page = readPage(result); state.reports = page.items.map(item => readReport(item)); state.next = page.nextCursor || ''; })];
      if (selectedID()) {
        const id = selectedID();
        tasks.push(read('report', casePath(id), result => { state.report = readReport(result, id); }));
        tasks.push(read('files', casePath(id) + '/attachments', result => { state.files = readAttachments(result); }));
        tasks.push(read('events', casePath(id) + '/review-history', result => { state.events = readHistory(result); }));
      }
      if (selectedID() && state.route.name === 'issues') tasks.push(readLatestRun(signal, own));
      if (state.route.name === 'rules' && actor.pages.includes('/knowledge')) {
        tasks.push(read('knowledge', knowledgeQuery({ ...state.kbFilters, cursor: state.kbCursor }), result => {
          const page = readPage(result);
          for (const item of page.items) { knowledgePath(item?.id); if (typeof item.title !== 'string' || (item.tags !== undefined && (!Array.isArray(item.tags) || item.tags.some(tag => typeof tag !== 'string')))) throw new Error('平台返回了无效知识条目'); }
          state.knowledge = page.items;
          state.kbNext = page.nextCursor || '';
        }));
        if (state.entryID) tasks.push(read('entry', knowledgePath(state.entryID), result => { if (result.id !== state.entryID || typeof result.body !== 'string') throw new Error('平台返回了无效知识正文'); state.entry = result; }));
      }
      await Promise.all(tasks);
      if (own !== generation) return;
      state.loading = false;
      render();
    } catch (error) { if (own === generation && error.name !== 'AbortError') fatal(error); }
  }
  function closeNavigation() {
    el('m8-sidebar').classList.remove('open');
    el('menu-toggle').setAttribute('aria-expanded', 'false');
    el('nav-scrim').hidden = true;
    const sidebar = el('m8-sidebar');
    const inside = sidebar.contains(document.activeElement);
    el('content').closest('.main-shell').inert = false;
    sidebar.inert = compactNavigation.matches;
    if (inside && compactNavigation.matches) el('menu-toggle').focus();
  }
  compactNavigation.addEventListener('change', closeNavigation);
  // 用途 根据已有 hash 导航，并为报告目录和详情保留交接位置。
  // 参数 无，读取浏览器 hash 和当前可见视图。
  // 返回值 无。
  function navigate() {
    closeNavigation();
    const previous = state.route;
    try { state.route = parseRoute(location.hash); }
    catch (error) { state.route = { name: 'reports', reportID: '' }; fatal(error); return; }
    const fromList = previous.name === 'reports' && !previous.reportID;
    const fromDetail = previous.name === 'reports' && Boolean(previous.reportID);
    const inReports = state.route.name === 'reports';
    if (fromList && inReports && selectedID() && compactReports.matches) compactListScroll = window.scrollY;
    reportFocus = null;
    if (inReports && selectedID()) reportFocus = { detail: true };
    if (inReports && !selectedID() && fromDetail) reportFocus = { previousID: previous.reportID };
    state.detailTab = 'overview';
    state.entryID = '';
    refresh();
    el('content').focus({ preventScroll: true });
    if (!inReports || !fromList || compactReports.matches) window.scrollTo({ top: 0, behavior: 'instant' });
  }
  // 用途 切换报告详情页签，并恢复被重新渲染的页签按钮焦点。
  // 参数 tab 为当前详情支持的页签编码。
  // 返回值 无。
  function selectReportTab(tab) {
    state.detailTab = tab;
    render();
    el('m8-report-tab-' + tab)?.focus({ preventScroll: true });
  }
  // 用途 切换审核工作区的页签，并将焦点交给重新渲染的按钮。
  // 参数 type 为页签组，tab 为该组中的分类编码。
  // 返回值 无。
  function selectWorkflowTab(type, tab) {
    state[type + 'Tab'] = tab;
    render();
    el('m8-' + type + '-tab-' + tab)?.focus({ preventScroll: true });
  }
  // 用途 通过左右方向键及首尾键切换工作台页签。
  // 参数 event 为触发按键的键盘事件。
  // 返回值 无，其他区域的按键沿用浏览器行为。
  function handleTabKey(event) {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    const tab = event.target.closest?.('[data-detail-tab], [data-result-tab]');
    if (!tab) return;
    const tabs = Array.from(tab.closest('[role="tablist"]').querySelectorAll('[role="tab"]'));
    const current = tabs.indexOf(tab);
    const next = {
      ArrowLeft: (current + tabs.length - 1) % tabs.length,
      ArrowRight: (current + 1) % tabs.length,
      Home: 0,
      End: tabs.length - 1,
    };
    event.preventDefault();
    tabs[next[event.key]].click();
  }
  document.addEventListener('submit', event => {
    if (event.target.id !== 'platform-filter' && event.target.id !== 'knowledge-filter') return;
    event.preventDefault();
    const form = new FormData(event.target);
    if (event.target.id === 'platform-filter') { state.filters = { keyword: String(form.get('keyword') || '').trim(), status: String(form.get('status') || '') }; refresh(true); }
    else { state.kbFilters = { keyword: String(form.get('keyword') || '').trim(), category: String(form.get('category') || '') }; state.kbCursor = ''; state.kbPrevious = []; state.entryID = ''; refresh(); }
  });
  document.addEventListener('input', event => {
    const field = event.target;
    if (field.id === 'report-keyword') state.filters.keyword = field.value;
    if (field.id === 'knowledge-keyword') state.kbFilters.keyword = field.value;
  });
  document.addEventListener('change', event => {
    if (event.target.id === 'report-status') state.filters.status = event.target.value;
    if (event.target.id === 'knowledge-category') state.kbFilters.category = event.target.value;
  });
  document.addEventListener('click', event => {
    if (event.target.closest('.m8-skip')) { event.preventDefault(); el('content').focus(); return; }
    const button = event.target.closest('button');
    if (event.target.closest('.sidebar a')) closeNavigation();
    if (!button) return;
    if (button.hasAttribute('data-refresh') || button.id === 'refresh-platform') refresh();
    else if (button.id === 'menu-toggle') {
      if (!compactNavigation.matches) { applyRail(!shell.classList.contains('rail')); return; }
      const open = el('m8-sidebar').classList.toggle('open');
      el('menu-toggle').setAttribute('aria-expanded', String(open));
      el('nav-scrim').hidden = !open;
      el('m8-sidebar').inert = compactNavigation.matches && !open;
      el('content').closest('.main-shell').inert = compactNavigation.matches && open;
      if (open) el('m8-sidebar').querySelector('[aria-current="page"]')?.focus();
    } else if (button.id === 'nav-scrim') closeNavigation();
    else if (button.hasAttribute('data-clear-selection')) location.hash = routeHref('reports');
    else if (button.hasAttribute('data-reset-filter')) { state.filters = { keyword: '', status: '' }; refresh(true); }
    else if (button.hasAttribute('data-reset-knowledge')) { state.kbFilters = { keyword: '', category: '' }; state.kbCursor = ''; state.kbPrevious = []; state.entryID = ''; refresh(); }
    else if (button.dataset.detailTab) selectReportTab(button.dataset.detailTab);
    else if (button.dataset.resultTab) selectWorkflowTab('result', button.dataset.resultTab);
    else if (button.dataset.page) {
      const kb = button.dataset.collection === 'knowledge';
      const previous = kb ? state.kbPrevious : state.previous;
      const cursor = kb ? 'kbCursor' : 'cursor';
      const next = kb ? state.kbNext : state.next;
      if (state.loading) return;
      if (button.dataset.page === 'next' && next) { previous.push(state[cursor]); state[cursor] = next; }
      else if (button.dataset.page === 'previous' && previous.length) state[cursor] = previous.pop();
      else return;
      if (!kb) resetReportListPosition();
      refresh();
    } else if (button.dataset.knowledge) { state.entryID = button.dataset.knowledge; refresh(); }
    else if (button.hasAttribute('data-close-entry')) { state.entryID = ''; state.entry = null; render(); }
    else if (button.dataset.file && state.files && state.report) {
      const file = state.files.find(item => item.id === button.dataset.file);
      if (!file) return;
      el('m8-dialog-title').textContent = file.fileName;
      el('m8-dialog-content').innerHTML = `<dl class="m8-definition"><div><dt>材料类别</dt><dd>${value(materialNames[file.kind] || file.kind)}</dd></div><div><dt>文件大小</dt><dd>${formatSize(file.size)}</dd></div><div><dt>上传时间</dt><dd>${formatDate(file.uploadedAt)}</dd></div></dl><div class="section-gap">${link('鉴权下载材料', '/api/v1' + attachmentPath(state.report.id, file.id), true)}</div>`;
      el('m8-dialog').showModal();
    } else if (button.id === 'close-dialog') el('m8-dialog').close();
  });
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape') closeNavigation();
    handleTabKey(event);
  });
  window.addEventListener('hashchange', navigate);
  window.addEventListener('focus', () => { if (active) refresh(); });
  window.addEventListener('storage', event => { if (event.key === 'grade-business.auth-change') refresh(); });
  document.addEventListener('visibilitychange', () => { if (!document.hidden && active) refresh(); });
  const start = () => { active = true; clearInterval(timer); timer = setInterval(() => { if (!document.hidden) refresh(); }, 60000); };
  window.addEventListener('pagehide', () => { active = false; generation++; controller?.abort(); clearInterval(timer); clearData(); state.actor = null; state.loading = false; render(); });
  window.addEventListener('pageshow', event => { if (event.persisted) { start(); navigate(); } });
  applyRail();
  start();
  navigate();
}
