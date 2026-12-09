import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import {
  casePath, attachmentPath, knowledgePath, reportQuery, knowledgeQuery, readPage,
  readActor, readReport, reportOperations, canUploadReport, readAttachments, readHistory, routeHref, parseRoute, pageMetrics,
  escapeHTML, levelName, formatSize, formatDate, navigation, request,
} from '../public/review/review-platform.mjs';
const id = '00000000-0000-0000-0000-000000000001';
const other = '00000000-0000-0000-0000-000000000002';
test('资源路径仅接受 UUID，拒绝外部地址、路径穿越和不完整标识', () => {
  assert.equal(casePath(id), '/reports/' + id);
  assert.equal(attachmentPath(id, other), '/reports/' + id + '/attachments/' + other);
  assert.equal(knowledgePath(id), '/knowledge/' + id);
  for (const bad of ['../secret', '//evil.example', 'https://evil.example', null, '', {}, id + '/..']) {
    for (const build of [casePath, knowledgePath, value => attachmentPath(id, value)]) assert.throws(() => build(bad));
  }
});
test('报告查询沿用 q、status、cursor，不发送客户端身份或辖区', () => {
  const path = reportQuery({ keyword: '甲&areaCode=其他区', status: 'approved', cursor: 'a+b/==', areaCode: '其他区', role: 'admin' });
  const query = new URL('https://test' + path).searchParams;
  assert.equal(query.get('q'), '甲&areaCode=其他区');
  assert.equal(query.get('cursor'), 'a+b/==');
  assert.equal(query.get('limit'), '20');
  assert.deepEqual([...query.keys()].sort(), ['cursor', 'limit', 'q', 'status']);
  assert.throws(() => reportQuery({ status: 'withdrawn' }), /查询条件无效/);
  for (const input of [{ status: 'admin' }, { keyword: '字'.repeat(121) }, { cursor: 'x'.repeat(2049) }, { keyword: null }, { status: {} }, { keyword: '\0' }]) assert.throws(() => reportQuery(input));
  assert.doesNotThrow(() => reportQuery({ keyword: '𠀀'.repeat(120) }));
});
test('知识库查询只使用正式分类和启用条目，不冒充机器规则接口', () => {
  const query = new URL('https://test' + knowledgeQuery({ keyword: '来源&scope=ALL', category: 'standard', cursor: 'abc' })).searchParams;
  assert.equal(query.get('q'), '来源&scope=ALL');
  assert.equal(query.get('category'), 'standard');
  assert.equal(query.get('status'), 'active');
  assert.equal(query.get('scope'), null);
  assert.throws(() => knowledgeQuery({ category: 'rulepack' }));
  assert.throws(() => knowledgeQuery({ keyword: 'x'.repeat(121) }));
});
test('空页是合法空态，故障数据不能当作无报告', () => {
  assert.deepEqual(readPage({ items: [] }), { items: [] });
  for (const bad of [null, {}, { items: null }, { items: [], nextCursor: 1 }]) assert.throws(() => readPage(bad));
});
test('报告详情必须属于请求的报告，拒绝混入其他报告或无效字段', () => {
  const report = { id, systemName: '甲系统', status: 'pending_initial', level: '三级' };
  assert.equal(readReport(report, id), report);
  assert.throws(() => readReport(report, other));
  for (const bad of [null, { ...report, id: '../b' }, { ...report, systemName: null }, { ...report, status: null }]) assert.throws(() => readReport(bad));
});
test('材料真实空集合与未知分开，标识、大小及名称必须有效', () => {
  assert.deepEqual(readAttachments({ items: [] }), []);
  const file = { id, fileName: '<img src=x>', kind: 'report', size: 0 };
  assert.deepEqual(readAttachments({ items: [file] }), [file]);
  for (const patch of [{ id: '../secret' }, { id: [id] }, { fileName: null }, { size: -1 }, { size: 1.5 }, { size: null }, { kind: {} }]) assert.throws(() => readAttachments({ items: [{ ...file, ...patch }] }));
});
test('原平台办理仅显示会话许可且当前报告可执行的动作', () => {
  const regulator = { permissions: ['admin.grade.report.audit'] };
  const admin = { permissions: ['admin.grade.report.audit', 'admin.grade.case.edit'] };
  const returned = { allowedActions: ['edit', 'submit'] };
  const pending = { allowedActions: ['approve', 'return_for_correction'] };
  assert.deepEqual(reportOperations(regulator, returned), { edit: false, audit: false });
  assert.deepEqual(reportOperations(regulator, pending), { edit: false, audit: true });
  assert.deepEqual(reportOperations(admin, returned), { edit: true, audit: false });
  assert.deepEqual(reportOperations(admin, { allowedActions: [] }), { edit: false, audit: false });
  assert.deepEqual(reportOperations(null, pending), { edit: false, audit: false });
});
test('工作台沿用测评管理的上传权限，审核权限单独不授予上传权限', () => {
  const pages = ['/review', '/reports'];
  const permissions = ['admin.grade.report.audit', 'admin.grade.case.edit'];
  assert.equal(canUploadReport({ pages, permissions }), true);
  assert.equal(canUploadReport({ pages, permissions: ['admin.grade.report.audit'] }), false);
  assert.equal(canUploadReport({ pages: ['/review'], permissions }), false);
  assert.equal(canUploadReport(null), false);
});
test('审核页面不再显示预设的服务停用提示', async () => {
  for (const path of ['../public/review/review-platform.mjs', '../src/views/ReportAiReview.vue']) {
    const source = await readFile(new URL(path, import.meta.url), 'utf8');
    assert.doesNotMatch(source, /未启用|尚未配置|审核服务启用后/u, path);
  }
});
test('审核工作台的上传按钮进入独立 PDF 入口', async () => {
  const workbench = await readFile(new URL('../public/review/review-platform.mjs', import.meta.url), 'utf8');
  const upload = await readFile(new URL('../src/views/ReviewUpload.vue', import.meta.url), 'utf8');
  assert.match(workbench, /reviewUploadPath = '\/reports\/review-upload'/);
  assert.doesNotMatch(workbench, /reports\/new\?entry=ai-review/);
  assert.match(upload, /type="file" accept="\.pdf,application\/pdf"/);
  assert.match(upload, /api<Attachment>\('\/ai-review\/uploads'/);
  assert.doesNotMatch(upload, /import-matches|import-drafts|filingId/);
});
test('办理记录沿用平台字段，拒绝错误时间和错误正文类型', () => {
  assert.deepEqual(readHistory({ items: [] }), []);
  const event = { action: 'approve', operator: '合成审核员', occurredAt: '2026-11-27T10:00:00Z', fromStatus: 'pending_initial', toStatus: 'pending_final', comment: '<script>内容</script>' };
  assert.equal(readHistory({ items: [event] })[0], event);
  for (const patch of [{ occurredAt: '错误时间' }, { operator: null }, { comment: {} }]) assert.throws(() => readHistory({ items: [{ ...event, ...patch }] }));
});
test('全部十个页面支持报告上下文深链，非法 UUID 不能驱动读取', () => {
  assert.equal(navigation.length, 10);
  for (const [name] of navigation) assert.deepEqual(parseRoute(routeHref(name, id)), { name, reportID: id });
  assert.deepEqual(parseRoute(''), { name: 'dashboard', reportID: '' });
  assert.deepEqual(parseRoute('#unknown'), { name: 'dashboard', reportID: '' });
  assert.throws(() => parseRoute('#issues?report=https://evil.example'));
  assert.throws(() => routeHref('https://evil.example', id));
});
test('看板指标仅统计传入页面的办理状态，不生成 AI 发现或全域总数', () => {
  assert.deepEqual(pageMetrics([{ status: 'approved' }, { status: 'pending_initial' }, { status: 'pending_initial' }, { status: 'pending_final' }, { status: 'unknown' }]), { total: 5, initial: 2, final: 1, approved: 1 });
  assert.deepEqual(pageMetrics([]), { total: 0, initial: 0, final: 0, approved: 0 });
});
test('报告及知识正文转义为纯文本，未知日期和大小不默认赋零', () => {
  const text = '<img src=x onerror="alert(1)"> & \'正文\'';
  const escaped = escapeHTML(text);
  assert(!escaped.includes('<'));
  assert.match(escaped, /&lt;img/);
  assert.match(escaped, /&quot;/);
  assert.match(escaped, /&#39;/);
  assert.equal(formatSize(null), '未提供');
  assert.equal(formatSize(0), '0 B');
  assert.equal(formatSize(1048576), '1.0 MiB');
  assert.equal(formatDate(null), '未提供');
  assert.equal(formatDate('错误'), '未提供');
});
test('真实请求只用同源 Cookie、禁缓存及禁重定向，不发送身份头或写请求', async t => {
  const prior = globalThis.fetch;
  t.after(() => { globalThis.fetch = prior; });
  const controller = new AbortController();
  let seen;
  globalThis.fetch = async (url, options) => { seen = { url, options }; return new Response(JSON.stringify({ items: [] }), { status: 200 }); };
  await request(reportQuery(), controller.signal);
  assert.equal(seen.url, '/api/v1/reports?limit=20');
  assert.equal(seen.options.credentials, 'same-origin');
  assert.equal(seen.options.cache, 'no-store');
  assert.equal(seen.options.redirect, 'error');
  assert.equal(seen.options.signal, controller.signal);
  assert.equal(seen.options.method, undefined);
  assert.deepEqual(seen.options.headers, { Accept: 'application/json' });
  for (const path of ['//evil.example', 'relative/reports/' + id, '/ai-review/context/private', '/reports/export', '/reports/' + id + '/review-actions', '/reports/../secret', '/knowledge/../secret', '/reports#fragment']) await assert.rejects(request(path), /请求地址无效/);
});

test('审核批次只读最新一次，人工判定只能以 JSON POST 写入某一批次之下', async t => {
  const prior = globalThis.fetch;
  t.after(() => { globalThis.fetch = prior; });
  const seen = [];
  globalThis.fetch = async (url, options) => { seen.push({ url, options }); return new Response(JSON.stringify({ ok: true }), { status: 200 }); };
  const latest = '/reports/' + id + '/ai-review/runs/latest';
  const decisions = '/reports/' + id + '/ai-review/runs/run-2409/decisions';
  await request(latest);
  assert.equal(seen.at(-1).url, '/api/v1' + latest);
  await request(decisions, undefined, { method: 'POST', body: { item_id: 'i1', decision: 'CONFIRMED', comment: '' } });
  assert.equal(seen.at(-1).options.method, 'POST');
  assert.equal(seen.at(-1).options.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(seen.at(-1).options.body), { item_id: 'i1', decision: 'CONFIRMED', comment: '' });
  assert.equal(seen.at(-1).options.credentials, 'same-origin');
  for (const [path, options] of [
    [latest, { method: 'POST', body: {} }],
    [decisions, undefined],
    [decisions, { method: 'POST' }],
    ['/reports/' + id + '/ai-review/runs', undefined],
    ['/reports/' + id + '/ai-review/runs/run-2409/decisions/extra', { method: 'POST', body: {} }],
    ['/reports/' + id + '/ai-review/runs/bad id/decisions', { method: 'POST', body: {} }],
    ['/reports/' + id + '/ai-review/runs/run-2409/decisions', { method: 'PUT', body: {} }],
  ]) await assert.rejects(request(path, undefined, options), /请求地址无效/);
});
test('请求保留 401/403 和服务失败，非 JSON 成功响应拒收', async t => {
  const prior = globalThis.fetch;
  t.after(() => { globalThis.fetch = prior; });
  for (const status of [401, 403, 404, 503]) {
    globalThis.fetch = async () => new Response(JSON.stringify({ code: 'test_error', message: '服务错误' }), { status });
    await assert.rejects(request('/ai-review/context'), error => error.status === status && error.code === 'test_error');
  }
  globalThis.fetch = async () => new Response('<html>网关页</html>', { status: 200 });
  await assert.rejects(request('/reports'), /响应格式无效/);
});

test('审核入口使用平台报告审核权限和页面声明', () => {
  const actor = { name: '合成管理员', roleCode: 'ROLE_SYS_ADMIN', dataScope: 'ALL', mustChangePassword: false, menu: ['ai-review'], pages: ['/review'], permissions: ['admin.grade.report.audit'] };
  assert.equal(readActor(actor), actor);
  assert.doesNotThrow(() => readActor({ ...actor, menu: [] }));
  assert.doesNotThrow(() => readActor({ ...actor, roleCode: 'ROLE_REGULATOR', dataScope: 'AREA', areaCode: '330802' }));
  for (const patch of [{ pages: ['/reports'] }, { permissions: ['admin.ai-review.view'] }]) {
    assert.throws(() => readActor({ ...actor, ...patch }), error => error.status === 403);
  }
  for (const patch of [{ dataScope: undefined }, { dataScope: 'AREA' }, { permissions: null }, { pages: ['/review', {}] }]) {
    assert.throws(() => readActor({ ...actor, ...patch }));
  }
  assert.throws(() => readActor({ ...actor, mustChangePassword: true }), error => error.code === 'password_change_required');
});

test('保护等级沿用平台编码，未知值不会被推断成三级', () => {
  assert.equal(levelName('3'), '第三级');
  assert.equal(levelName('二级'), '二级');
  assert.equal(levelName(undefined), undefined);
  assert.equal(levelName('UNKNOWN'), 'UNKNOWN');
});
