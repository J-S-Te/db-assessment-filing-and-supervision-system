// 正式报告审核入口：复用监管平台会话与只读接口，直接衔接 Vue 智能对照审阅工作台。
const uuid = /^[a-f\d]{8}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{12}$/i;
export const statusNames = Object.freeze({ draft: '草稿', pending_initial: '待初审', pending_final: '待终审', approved: '已通过', returned: '退回补正', withdrawn: '已撤回' });
export const navigation = Object.freeze([
  ['reports', '报告审核', 'file'],
]);
const routeNames = new Set(navigation.map(item => item[0]));
const legacyRedirectRoutes = new Set(['issues', 'execution']);
const reportAuditPermission = 'admin.grade.report.audit';
const caseEditPermission = 'admin.grade.case.edit';
const reviewUploadPath = '/reports/review-upload';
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
function validText(value, maximum) {
  return typeof value === 'string' && [...value].length <= maximum && !value.includes('\0');
}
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
// 用途 按平台权限判断审核入口是否可以打开独立报告上传。
// 参数 actor 为已验证的平台会话。
// 返回值 具备测评管理入口和写权限时为真。
export function canUploadReport(actor) {
  return Boolean(actor?.pages?.includes('/reports') && actor.permissions?.includes(caseEditPermission));
}
// 用途 根据已验证的平台权限在报告审核中提供备案材料审阅入口。
// 参数 actor 为同源会话校验后的用户权限。
// 返回值 可进入的监管备案列表路径，无相应权限时为空。
export function filingWorkbenchPath(actor) {
  if (actor?.pages?.includes('/filings') && actor.permissions?.includes('admin.grade.filing.audit')) return '/filings';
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
// 用途 将报告详情的审阅入口指向对应报告的 Vue 智能对照审阅页面。
// 参数 reportID 为当前已授权报告的 UUID。
// 返回值 带报告上下文的站内链接 HTML。
export function evidenceEntry(reportID) {
  return link('智能对照审阅', casePath(reportID) + '/ai-review', true);
}
// 用途 解析当前 hash 路由，保留旧执行/证据深链兼容并拦截非法报告标识。
// 参数 hash 为浏览器位置片段。
// 返回值 规范化路由名与可选报告 UUID。
export function parseRoute(hash = '') {
  const [name = '', query = ''] = hash.replace(/^#/, '').split('?');
  const reportID = new URLSearchParams(query).get('report') || '';
  if (reportID) casePath(reportID);
  if (reportID && legacyRedirectRoutes.has(name)) return { name, reportID };
  return { name: routeNames.has(name) ? name : 'reports', reportID };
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
// 用途 以平台会话发起同源只读 JSON 请求，仅放行报告审核入口所需的查询路径。
// 参数 path 为 /api/v1 之后的路径，signal 用于取消，options.method 仅接受 GET。
// 返回值 解析后的 JSON；路径未登记、非 GET、响应非 JSON 或失败时抛出带状态码的错误。
export async function request(path, signal, { method = 'GET' } = {}) {
  if (method !== 'GET' || typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//') || /[\r\n#\\]/.test(path)) {
    throw new Error('请求地址无效');
  }
  const resource = path.split('?')[0];
  const parts = resource.split('/');
  const detail = parts.length >= 3 && uuid.test(parts[2]);
  const reportRead = detail && parts[1] === 'reports' &&
    (parts.length === 3 || (parts.length === 4 && ['attachments', 'review-history'].includes(parts[3])));
  if (!['/ai-review/context', '/reports'].includes(resource) && !reportRead) throw new Error('请求地址无效');
  const response = await fetch('/api/v1' + path, {
    credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal, headers: { Accept: 'application/json' },
  });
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
  file: '<path d="M14 3H5v18h14V8zM14 3v6h5M8 13h8m-8 4h6"/>',
  upload: '<path d="M12 16V3m-5 5 5-5 5 5M4 16v5h16v-5"/>',
  history: '<path d="M3 10a9 9 0 1 1 2 8M3 3v7h7m2-4v6l4 2"/>',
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
    el('m8-sidebar').setAttribute('aria-label', next ? '审核导航（已收起，仅图标）' : '审核导航');
    localStorage.setItem(railKey, next ? '1' : '0');
  }
  const compactReports = window.matchMedia('(max-width:1050px)');
  const state = {
    actor: null, reports: null, report: null, files: null, events: null, errors: {}, loading: true,
    cursor: '', previous: [], next: '', filters: { keyword: '', status: '' }, detailTab: 'overview',
    route: { name: 'reports', reportID: '' },
  };
  let generation = 0, controller, timer, checked = '', active = false;
  let reportListScroll = 0, compactListScroll = 0, reportFocus = null;
  const selectedID = () => state.route.reportID;
  const heading = (title, subtitle, actions = '') => `<div class="page-heading"><div><h1>${escapeHTML(title)}</h1><p class="muted">${escapeHTML(subtitle)}</p></div>${actions ? `<div class="button-row">${actions}</div>` : ''}</div>`;
  const errorBox = key => state.errors[key] ? `<div class="m8-section-error" role="alert"><strong>暂时无法读取</strong><p>${escapeHTML(state.errors[key])}</p><button type="button" class="button" data-refresh>重试</button></div>` : '';
  const readySelection = () => Boolean(state.report && !state.errors.report);
  const uploadEntry = () => canUploadReport(state.actor) ? link('上传报告审阅', reviewUploadPath, true) : '';
  // 用途 根据当前报告可用动作提供原平台办理或详情入口。
  // 参数 无，读取已验证的会话和当前报告。
  // 返回值 指向原平台报告详情的入口。
  function platformReportLink() {
    const { edit, audit } = reportOperations(state.actor, state.report);
    const label = edit || audit ? '进入原平台办理' : '查看原平台详情';
    return link(label, casePath(state.report.id), false);
  }
  function selectionPrompt() {
    if (selectedID()) return state.errors.report ? errorBox('report') : empty('正在读取所选报告', '校验当前账号对报告的访问范围…');
    return empty('选择一份报告', '从左侧目录选择报告后，可核对材料并直接进入智能对照审阅。');
  }
  function pager() {
    return `<div class="table-footer"><span>第 ${state.previous.length + 1} 页 · 每页最多 20 条</span><div class="button-row"><button type="button" class="button" data-page="previous" ${!state.previous.length || state.loading ? 'disabled' : ''}>上一页</button><button type="button" class="button" data-page="next" ${!state.next || state.loading ? 'disabled' : ''}>下一页</button></div></div>`;
  }
  // 用途 绘制报告目录，并在深链选中相应报告时标记该行。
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
  function metadata() {
    const report = state.report;
    const fields = [['报告编号', report.number], ['系统名称', report.systemName], ['运营单位', report.organizationName], ['测评机构', report.assessmentOrg], ['保护等级', levelName(report.level)], ['备案编号', report.filingNumber], ['提交时间', formatDate(report.submittedAt)], ['业务版本', report.version]];
    return `<dl class="m8-metadata">${fields.map(([title, text]) => `<div><dt>${title}</dt><dd>${value(text)}</dd></div>`).join('')}</dl>`;
  }
  // 用途 绘制材料列表及既有的材料信息和鉴权下载动作。
  // 参数 无，使用当前报告的材料读取状态。
  // 返回值 材料列表、真实空状态、加载状态或局部错误。
  function attachments() {
    if (state.errors.files) return errorBox('files');
    if (state.files === null) return empty('正在读取报告材料', '核对报告归属及材料访问范围…');
    if (!state.files.length) {
      const canEdit = reportOperations(state.actor, state.report).edit;
      const action = canEdit ? link('前往原平台补充材料', casePath(state.report.id)) : '';
      return empty('尚未登记报告材料', '当前报告的材料目录为空。', action);
    }
    return `<ul class="m8-attachment-rows">${state.files.map(file => `<li>
      <span class="m8-attachment-icon">${icon('file')}</span>
      <span class="m8-attachment-title"><strong>${value(file.fileName)}</strong><small>${value(materialNames[file.kind] || file.kind)} · ${formatSize(file.size)}</small></span>
      <div class="button-row m8-file-actions"><button type="button" class="text-button" data-file="${escapeHTML(file.id)}">材料信息</button><a class="text-button" href="/api/v1${attachmentPath(state.report.id, file.id)}">下载</a></div>
    </li>`).join('')}</ul>`;
  }
  function timeline() {
    if (state.errors.events) return errorBox('events');
    if (state.events === null) return empty('正在读取办理记录', '读取原平台已保存的审核留痕…', '', 'history');
    if (!state.events.length) return empty('暂无办理记录', '此报告尚无平台保存的办理事件。', '', 'history');
    return `<ol class="m8-timeline">${state.events.map(event => `<li><div class="m8-timeline-dot"></div><div class="m8-timeline-top"><strong>${value(actionNames[event.action] || event.action)}</strong><time>${formatDate(event.occurredAt)}</time></div><p>${value(event.operator)} · ${value(statusNames[event.fromStatus] || event.fromStatus)} → ${value(statusNames[event.toStatus] || event.toStatus)}</p>${event.comment ? `<blockquote>${escapeHTML(event.comment)}</blockquote>` : ''}</li>`).join('')}</ol>`;
  }
  // 用途 在宽屏详情栏或窄屏独立视图呈现所选报告。
  // 参数 无，报告和页签来自当前页面状态。
  // 返回值 报告详情、局部错误或等待选择提示。
  function reportDetail() {
    if (!selectedID()) return `<section class="panel m8-detail-placeholder">${selectionPrompt()}</section>`;
    const back = '<a class="m8-report-back" data-back-to-reports href="#reports"><span aria-hidden="true">←</span> 返回报告列表</a>';
    return `<section class="panel" id="report-detail" tabindex="-1">${back}${readySelection() ? loadedReportDetail() : selectionPrompt()}</section>`;
  }
  // 用途 组织报告身份、直达审阅入口、原平台办理入口与三个详情页签。
  // 参数 无，调用前已确认当前报告读取成功。
  // 返回值 详情标题与活动页签 HTML。
  function loadedReportDetail() {
    const report = state.report;
    const tab = state.detailTab;
    const organization = tab === 'overview' ? '' : `
      <dl class="m8-metadata m8-detail-identity">
        <div><dt>运营单位</dt><dd>${value(report.organizationName)}</dd></div>
        <div><dt>测评机构</dt><dd>${value(report.assessmentOrg)}</dd></div>
      </dl>`;
    const body = tab === 'overview' ? metadata() : tab === 'materials' ? attachments() : timeline();
    return `<div class="m8-detail-heading">
        <div class="m8-detail-title">
          <div><h2 id="report-detail-title" tabindex="-1">${value(report.systemName)}</h2>${statusBadge(report.status)}</div>
          <p>${value(report.number)} · ${value(levelName(report.level))} · 版本 ${value(report.version)}</p>
        </div>
        <div class="button-row">${evidenceEntry(report.id)}${platformReportLink()}</div>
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
        role="tabpanel" tabindex="0" aria-labelledby="m8-report-tab-${tab}">${body}</div>`;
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
  // 用途 在报告审核页并列显示目录和详情，窄屏按已选状态切换视图。
  // 参数 无，筛选、当前页和所选报告均使用已加载的页面状态。
  // 返回值 报告审核页的 HTML。
  function reports() {
    const list = errorBox('reports') || (state.reports ? reportRows(state.reports) : empty('正在读取报告', '按平台权限读取当前页…'));
    const subtitle = canUploadReport(state.actor)
      ? '选择测评报告进入智能对照审阅，或直接上传单份 PDF 原件审阅。'
      : '筛选测评报告，核对材料并进入智能对照审阅。';
    return heading('报告审核', subtitle, uploadEntry()) +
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
  // 用途 重新渲染导航和当前页，并在更新 DOM 后恢复目录滚动和筛选控件焦点。
  // 参数 无，当前路由和读取状态来自页面状态。
  // 返回值 无。
  function render() {
    const focus = document.activeElement?.id;
    const selection = document.activeElement?.selectionStart;
    const oldList = el('report-list-scroll');
    if (oldList?.clientHeight) reportListScroll = oldList.scrollTop;
    const navItems = [
      `<a class="nav-item active" href="${routeHref('reports', selectedID())}" title="报告审核" aria-current="page">${icon('file')}<span class="nav-text">报告审核</span></a>`,
    ];
    const filingPath = filingWorkbenchPath(state.actor);
    if (filingPath) {
      navItems.push(`<a class="nav-item" href="${filingPath}" title="备案材料审阅">${icon('file')}<span class="nav-text">备案材料审阅</span></a>`);
    }
    if (canUploadReport(state.actor)) {
      navItems.push(`<a class="nav-item" href="${reviewUploadPath}" title="上传报告审阅">${icon('upload')}<span class="nav-text">上传报告审阅</span></a>`);
    }
    el('main-nav').innerHTML = navItems.join('');
    el('crumb').textContent = '报告审核';
    el('content').setAttribute('aria-busy', String(state.loading));
    if (!state.actor) {
      el('content').innerHTML = empty(state.loading ? '正在进入报告审核' : '暂不可访问报告审核', state.loading ? '校验平台账号与报告范围…' : '请刷新重试，或返回原平台核对账号权限。', state.loading ? '' : '<button type="button" class="button" data-refresh>重新校验</button>', 'shield');
      return;
    }
    el('content').innerHTML = reports();
    restoreReportView();
    if (focus && ['report-keyword', 'report-status'].includes(focus)) {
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
    if (!selectedID() && compactReports.matches) window.scrollTo({ top: 0 });
  }
  function clearData() {
    state.reports = state.report = state.files = state.events = null;
    state.next = '';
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
  // 用途 根据 hash 导航，兼容旧执行/证据深链并保留目录和详情交接位置。
  // 参数 无，读取浏览器 hash 和当前可见视图。
  // 返回值 无。
  function navigate() {
    closeNavigation();
    const previous = state.route;
    try { state.route = parseRoute(location.hash); }
    catch (error) { state.route = { name: 'reports', reportID: '' }; fatal(error); return; }
    if (state.route.reportID && legacyRedirectRoutes.has(state.route.name)) {
      location.replace(casePath(state.route.reportID) + '/ai-review');
      return;
    }
    const fromList = !previous.reportID;
    const fromDetail = Boolean(previous.reportID);
    if (fromList && selectedID() && compactReports.matches) compactListScroll = window.scrollY;
    reportFocus = null;
    if (selectedID()) reportFocus = { detail: true };
    if (!selectedID() && fromDetail) reportFocus = { previousID: previous.reportID };
    state.detailTab = 'overview';
    refresh();
    el('content').focus({ preventScroll: true });
    if (!fromList || compactReports.matches) window.scrollTo({ top: 0, behavior: 'instant' });
  }
  // 用途 切换报告详情页签，并恢复被重新渲染的页签按钮焦点。
  // 参数 tab 为当前详情支持的页签编码。
  // 返回值 无。
  function selectReportTab(tab) {
    state.detailTab = tab;
    render();
    el('m8-report-tab-' + tab)?.focus({ preventScroll: true });
  }
  // 用途 通过左右方向键及首尾键切换报告详情页签。
  // 参数 event 为触发按键的键盘事件。
  // 返回值 无，其他区域的按键沿用浏览器行为。
  function handleTabKey(event) {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    const tab = event.target.closest?.('[data-detail-tab]');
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
    if (event.target.id !== 'platform-filter') return;
    event.preventDefault();
    const form = new FormData(event.target);
    state.filters = { keyword: String(form.get('keyword') || '').trim(), status: String(form.get('status') || '') };
    refresh(true);
  });
  document.addEventListener('input', event => {
    if (event.target.id === 'report-keyword') state.filters.keyword = event.target.value;
  });
  document.addEventListener('change', event => {
    if (event.target.id === 'report-status') state.filters.status = event.target.value;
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
    else if (button.hasAttribute('data-reset-filter')) { state.filters = { keyword: '', status: '' }; refresh(true); }
    else if (button.dataset.detailTab) selectReportTab(button.dataset.detailTab);
    else if (button.dataset.page) {
      if (state.loading) return;
      if (button.dataset.page === 'next' && state.next) { state.previous.push(state.cursor); state.cursor = state.next; }
      else if (button.dataset.page === 'previous' && state.previous.length) state.cursor = state.previous.pop();
      else return;
      resetReportListPosition();
      refresh();
    } else if (button.dataset.file && state.files && state.report) {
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
