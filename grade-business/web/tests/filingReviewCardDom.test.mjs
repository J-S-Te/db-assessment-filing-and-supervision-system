import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { setImmediate } from 'node:timers/promises'
import test from 'node:test'
import { createRenderer, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

const catalog = [{ ruleId: 'responsible_person', title: '主管人员', method: '人工复核' }]
const cases = [
  ['assets', '被测对象资产', '拓扑设备和连线待核'],
  ['unit_information', '单位信息', '表一 01 单位名录待核'],
  ['carried_data', '承载数据准确性', '表六张数待核'],
  ['business_description', '业务描述准确性', '模型返回格式无效，待人工复核'],
]

/**
 * 用途 组成 Vue 渲染后的实际节点树，供 Node 测试查询组件输出。
 * 参数 tag、text 为节点标签和值。
 * 返回值 可被 Vue 插入、移除、更新且能查询的模拟 DOM 节点。
 */
function hostNode(tag, text = '') {
  return {
    tag, text, props: {}, children: [], parent: null, style: {},
    get options() { return this.children },
    get textContent() { return this.text + this.children.map(node => node.textContent).join('') },
    querySelector() { return null },
    querySelectorAll() { return [] },
    getBoundingClientRect() { return { top: 0, bottom: 500 } },
    addEventListener() {}, removeEventListener() {},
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

test('实际工作台组件按 CSV 渲染四类待核和缺陷，隐藏无事项的主管人员卡片', async context => {
  const Review = await workbench()
  const form = { id: 'form', fileName: '辅助原件.txt', kind: 'filing_document' }
  const receipt = { ruleId: 'responsible_person', key: 'core_person', status: 'checked', title: '已核对负责人' }
  const coverage = {
    ruleExecutions: cases.map(([ruleId, title]) => ({ ruleId, title })),
    subchecks: [receipt, {
      ruleId: 'assets', key: 'topology_ocr_labels', status: 'insufficient_evidence', message: cases[0][2],
    }, { ruleId: 'object_number', key: 'filing_table_6_count', status: 'issue_found', message: cases[2][2] }],
    gaps: [{ subcheckRuleId: 'business_description', reason: cases[3][2] }],
  }
  const issues = [{ issueId: 'unit', ruleId: 'unit_information', status: 'confirmed',
    source: 'local_rules', message: cases[1][2] }]
  context.mock.method(globalThis, 'fetch', async url => {
    const path = new URL(url, 'http://fixture.test').pathname
    if (path.endsWith('/prechecks/review')) return Response.json({ items: catalog, materialRevision: 1 })
    if (path.endsWith('/issues')) return Response.json({ items: issues, available: true, materialRevision: 1 })
    if (path.includes('/conclusions')) return Response.json({ items: [], available: false, materialRevision: 1 })
    throw Error('Unexpected fetch ' + url)
  })
  const globals = {
    window: { setTimeout() {}, addEventListener() {}, removeEventListener() {} },
    document: { createElement: () => ({ click() {} }) },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  }
  for (const [key, value] of Object.entries(globals)) globalThis[key] = value
  let csv
  context.mock.method(URL, 'createObjectURL', blob => { csv = blob.text(); return 'blob:audit-csv' })

  const renderer = createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text),
    createComment: () => hostNode('#comment'),
    setText(node, text) { node.text = text },
    setElementText(node, text) { node.children = []; node.text = text },
    patchProp(node, key, _old, value) { node.props[key] = value },
    parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert(node, parent, before) {
      node.parent = parent
      parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node)
    },
    remove(node) { node.parent?.children.splice(node.parent.children.indexOf(node), 1) },
  })
  const topologyComparisons = [
    { subject: '访问网关', field: 'topology_asset_identity', status: 'matched', message: '名称一致', evidence: [
      { attachmentId: form.id, fileName: form.fileName, kind: 'image',
        location: '第 11 段 · 内嵌图像 image1.png', quote: '原图 访问网关' },
      { attachmentId: form.id, fileName: form.fileName, location: '第 10 段', quote: 'R02 安全区部署访问网关' },
    ] },
    { subject: '协议转换器', field: 'topology_asset_identity', status: 'pending', message: '正文待核', evidence: [
      { attachmentId: form.id, fileName: form.fileName, kind: 'image',
        location: '第 11 段 · 内嵌图像 image1.png', quote: '原图 协议转换器' },
    ] },
  ]
  const props = { path: '/filings/synthetic', revision: '1', filingTitle: '合成备案', attachments: [form],
    coverage, checks: [
      { ruleId: 'responsible_person', status: 'manual', message: '' },
      { ruleId: 'assets', status: 'manual', message: '', topologyComparisons },
    ], jobId: 'job' }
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
  const [all] = hostFind(root, node => node.tag === 'button' && node.textContent.startsWith('全部审核项'))
  assert.ok(all)
  await all.props.onClick()
  await setImmediate()

  const cards = hostFind(root, node => node.props['data-audit-rule'])
  for (const [ruleId, title, message] of cases) {
    assert.ok(cards.some(node => node.props['data-audit-rule'] === ruleId && node.textContent.includes(title) &&
      node.textContent.includes(message)), ruleId)
  }
  assert.match(root.textContent, /显示 \d+ 项结论/u)
  assert.match(root.textContent, /已通过 \d+ 项/u)
  const [inventory] = hostFind(root, node => node.tag === 'table' && node.props['aria-label'] === '拓扑资产与报告 R02 对照')
  assert.ok(inventory, '统一结论面板应展示后端已发布的拓扑资产明细')
  const [gateway] = hostFind(inventory, node => node.tag === 'tr' && node.textContent.includes('名称一致'))
  const [adapter] = hostFind(inventory, node => node.tag === 'tr' && node.textContent.includes('协议转换器'))
  assert.match(gateway.textContent, /原图 访问网关.*R02 安全区部署访问网关/u)
  assert.match(adapter.textContent, /原图 协议转换器.*暂无对应引文/u)
  const [download] = hostFind(root, node => node.tag === 'button' && node.props.title === '下载当前范围的批注和已保存的意见')
  assert.equal(download, undefined)
})
