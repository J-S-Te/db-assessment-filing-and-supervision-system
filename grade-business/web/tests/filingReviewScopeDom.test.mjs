import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { setImmediate } from 'node:timers/promises'
import test from 'node:test'
import { createRenderer, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 用途 组成 Vue 渲染后的实际节点树，供 Node 测试查询组件输出。
 * 参数 tag、text 为节点标签和值。
 * 返回值 可被 Vue 插入、移除、更新且能查询的模拟 DOM 节点。
 */
function hostNode(tag, text = '') {
  return {
    tag, text, props: {}, children: [], parent: null, style: {}, listeners: {},
    get options() { return this.children },
    get textContent() { return this.text + this.children.map(node => node.textContent).join('') },
    querySelector() { return null },
    querySelectorAll() { return [] },
    getBoundingClientRect() { return { top: 0, bottom: 500 } },
    addEventListener(type, listener) { this.listeners[type] = listener },
    removeEventListener(type) { delete this.listeners[type] },
  }
}

/**
 * 用途 从 Vue 挂载结果查找符合条件的节点。
 * 参数 node、matches 为根节点及匹配规则。
 * 返回值 满足条件的渲染节点，按树内顺序排列。
 */
function hostFind(node, matches) {
  return [...(matches(node) ? [node] : []), ...node.children.flatMap(child => hostFind(child, matches))]
}

/**
 * 用途 加载项目 Vue 组件及模板，直接使用发布时的 SFC 编译。
 * 参数 无。
 * 返回值 可挂载的审阅工作台组件。
 */
async function workbench() {
  const entry = fileURLToPath(new URL('../src/components/FilingMaterialReview.vue', import.meta.url))
  const web = fileURLToPath(new URL('../', import.meta.url))
  const buildResult = await build({
    root: web, configFile: false, plugins: [vue()], logLevel: 'silent',
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: {
        external: ['vue', 'vue-router'],
        output: { paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } },
      },
    },
  })
  const [bundle] = Array.isArray(buildResult) ? buildResult : [buildResult]
  const { code } = bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))).default
}

test('渲染整案默认范围、四类计数和筛选且保留原文引用', async context => {
  const Review = await workbench()
  const attachments = [
    { id: 'form', fileName: '备案表.txt', kind: 'filing_form' },
    { id: 'report', fileName: '报告.txt', kind: 'classification_report' },
  ]
  const form = { attachmentId: 'form', fileName: '备案表.txt', location: '第 3 段', quote: '单位联系人' }
  const report = { attachmentId: 'report', fileName: '报告.txt', location: '第 9 段', quote: '边界范围' }
  const catalog = [
    { ruleId: 'assets', title: '被测对象资产', method: '拓扑核对' },
    { ruleId: 'unit_information', title: '单位信息', method: '名录核对' },
    { ruleId: 'filing_certificate', title: '备案证明', method: '附件核对' },
  ]
  const issues = [
    { issueId: 'defect', ruleId: 'assets', status: 'confirmed', kind: 'defect',
      source: 'local_rules', message: '监管边界不一致', evidence: [report] },
    { issueId: 'pending', ruleId: 'unit_information', status: 'pending', kind: 'pending',
      source: 'deepseek', message: '核查联系人电话', evidence: [form] },
  ]
  const coverage = { status: 'complete', subchecks: [
    { ruleId: 'assets', key: 'device_number', status: 'checked', title: '设备数量', evidence: [report] },
    { ruleId: 'filing_certificate', key: 'cloud_certificate', status: 'not_applicable', title: '云计算证明',
      message: '本案未采用云服务', evidence: [form] },
  ] }
  context.mock.method(globalThis, 'fetch', async url => {
    const path = new URL(url, 'http://fixture.test').pathname
    if (path.endsWith('/prechecks/review')) return Response.json({ items: catalog, materialRevision: 2 })
    if (path.endsWith('/issues')) return Response.json({ items: issues, available: true, materialRevision: 2 })
    if (path.endsWith('/material-comparison')) return Response.json({ previousRevision: 1,
      fixed: [{ ...issues[0], issueId: 'old', message: '旧报告编号已修复' }], open: [issues[0]], introduced: [] })
    throw Error('Unexpected fetch ' + url)
  })
  const globals = {
    window: { setTimeout() {}, addEventListener() {}, removeEventListener() {} },
    document: { createElement: () => ({ click() {} }) },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  }
  for (const [key, value] of Object.entries(globals)) globalThis[key] = value

  const renderer = createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text),
    createComment: () => hostNode('#comment'),
    setText(node, text) { node.text = text },
    setElementText(node, text) { node.children = []; node.text = text },
    patchProp(node, key, _old, value) {
      node.props[key] = value
      if (key === 'value') node._value = node.value = value
    },
    parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert(node, parent, before) {
      node.parent = parent
      parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node)
    },
    remove(node) { node.parent?.children.splice(node.parent.children.indexOf(node), 1) },
  })
  let prefilled
  let downloaded
  context.mock.method(URL, 'createObjectURL', blob => { downloaded = blob.text(); return 'blob:notice' })
  const props = { path: '/filings/synthetic', revision: '2', filingTitle: '合成备案', attachments, coverage, jobId: 'job',
    currentJob: true, canPrepareCorrection: true, onPrepareCorrection: comment => { prefilled = comment } }
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/', component: { render: () => h(Review, props) } },
  ] })
  const root = hostNode('root')
  const app = renderer.createApp({ render: () => h(RouterView) }).use(router)
  context.after(() => {
    app.unmount()
    for (const key of Object.keys(globals)) delete globalThis[key]
  })
  await router.push('/')
  await router.isReady()
  app.mount(root)
  await setImmediate()
  const [all] = hostFind(root, node => node.tag === 'button' && node.textContent === '全部审核项')
  assert.equal(all?.props['aria-selected'], true)
  const review = hostFind(root, node => node.props['aria-label'] === '逐项审核批注')[0]
  assert.deepEqual(hostFind(review, node => node.props['data-review-group']).map(node => node.props['data-review-group']),
    ['defect', 'pending', 'passed', 'not_applicable'])
  assert.match(review.textContent, /监管边界不一致/u)
  assert.match(review.textContent, /核查联系人电话/u)

  const filters = hostFind(root, node => node.props['data-review-risk'])
  assert.deepEqual(filters.map(node => [node.props['data-review-risk'], node.textContent.trim().slice(-1)]), [
    ['defect', '1'], ['pending', '1'], ['passed', '1'], ['not_applicable', '1'],
  ])
  await filters[1].props.onClick()
  await setImmediate()
  assert.doesNotMatch(review.textContent, /监管边界不一致|本案未采用云服务/u)
  assert.match(root.textContent, /核查联系人电话/u)
  assert.ok(hostFind(root, node => node.tag === 'button' && node.props.title?.includes('第 3 段')).length)

  await filters[3].props.onClick()
  await setImmediate()
  assert.doesNotMatch(review.textContent, /核查联系人电话/u)
  assert.ok(hostFind(root, node => node.tag === 'details' && node.props.open).some(node => node.textContent.includes('本案未采用云服务')))

  const [allRisks] = hostFind(root, node => node.tag === 'button' && node.textContent === '全部结论')
  await allRisks.props.onClick()
  const [reportTab] = hostFind(root, node => node.props['data-attachment-scope'] === 'report')
  assert.equal(reportTab.props['data-count'], 2)
  await reportTab.props.onClick()
  assert.equal(reportTab.props['aria-selected'], true)
  assert.match(review.textContent, /监管边界不一致/u)
  assert.doesNotMatch(review.textContent, /核查联系人电话/u)
  await all.props.onClick()

  const [search] = hostFind(root, node => node.props['aria-label'] === '搜索审核批注')
  search.value = '边界范围'
  search.listeners.input({ target: search })
  await setImmediate()
  assert.match(review.textContent, /监管边界不一致/u)
  assert.doesNotMatch(review.textContent, /核查联系人电话/u)

  assert.match(root.textContent, /已修复 1 \/ 仍未修复 1 \/ 新增事项 0/u)
  const fixed = hostFind(root, node => node.props['data-comparison-group'] === 'fixed')[0]
  assert.match(fixed.textContent, /旧报告编号已修复/u)

  const [box] = hostFind(root, node => node.tag === 'input' && node.props.value === 'issue:pending')
  box.checked = true
  box.listeners.change({ target: box })
  await setImmediate()
  const [generate] = hostFind(root, node => node.tag === 'button' && node.textContent.trim() === '生成补正告知单')
  assert.ok(generate)
  await generate.props.onClick()
  await setImmediate()
  assert.ok(hostFind(root, node => node.props['aria-label'] === '补正告知单预览').length)
  const [download] = hostFind(root, node => node.tag === 'button' && node.textContent.includes('下载 Markdown'))
  await download.props.onClick()
  assert.match(await downloaded, /监管边界不一致[\s\S]*待补充核实[\s\S]*核查联系人电话/u)
  const [prepare] = hostFind(root, node => node.tag === 'button' && node.textContent === '填入退回补正')
  await prepare.props.onClick()
  assert.match(prefilled, /核查联系人电话/u)
})
