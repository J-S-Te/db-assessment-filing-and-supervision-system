import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { setImmediate } from 'node:timers/promises'
import test from 'node:test'
import { createRenderer, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

const catalog = [
  { ruleId: 'responsible_person', title: '主管人员', method: '人工复核' },
  { ruleId: 'filing_certificate', title: '备案证明', method: '核对采用情况' },
]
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

test('实际工作台优先展示缺陷和待核，折叠不适用规则但保留原件、人工审核和 CSV', async context => {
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
  const props = { path: '/filings/synthetic', revision: '1', filingTitle: '合成备案', attachments: [form],
    coverage, checks: [
      { ruleId: 'responsible_person', status: 'manual', message: '' },
      { ruleId: 'filing_certificate', status: 'not_applicable', message: '备案表明确填写未采用。',
        evidence: [{ attachmentId: form.id, fileName: form.fileName, location: '第 2 段', quote: '云计算：未采用' }] },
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
  const [all] = hostFind(root, node => node.tag === 'button' && node.textContent === '全部审核项')
  assert.ok(all)
  await all.props.onClick()
  await setImmediate()

  const [notApplicable] = hostFind(root, node => node.tag === 'details' &&
    node.children.some(child => child.tag === 'summary' && child.textContent.includes('不适用项')))
  assert.ok(notApplicable)
  assert.ok(!notApplicable.props.open)
  const [certificate] = hostFind(notApplicable, node => node.props['data-review-item'] === 'filing_certificate')
  assert.ok(certificate?.textContent.includes('备案表明确填写未采用'))
  assert.ok(certificate.textContent.includes('云计算：未采用'))
  assert.ok(certificate.textContent.includes('人工审核'))
  const cards = hostFind(root, node => node.props['data-review-item'] && node !== certificate)
  assert.deepEqual(cards.map(node => node.props['data-review-item']), [
    'unit_information', 'carried_data', 'assets', 'business_description',
  ])
  for (const [ruleId, title, message] of cases) {
    const card = cards.find(node => node.props['data-review-item'] === ruleId)
    assert.ok(card?.textContent.includes(title) && card.textContent.includes(message), ruleId)
  }
  assert.ok(root.textContent.includes('显示 4 项'))
  assert.ok(root.textContent.includes('已通过项'))

  notApplicable.props.open = true
  notApplicable.props.onToggle({ currentTarget: notApplicable, target: notApplicable })
  await setImmediate()
  const [citation] = hostFind(certificate, node => node.tag === 'button' && node.textContent.includes('云计算：未采用'))
  citation.props.onClick()
  await setImmediate()
  notApplicable.props.open = false
  notApplicable.props.onToggle({ currentTarget: notApplicable, target: notApplicable })
  await setImmediate()
  const [back] = hostFind(root, node => node.tag === 'button' && node.textContent.trim() === '返回批注')
  assert.ok(back)
  back.props.onClick()
  await setImmediate()
  assert.equal(notApplicable.props.open, true, '从原件返回时展开已选引文所在的区域')

  const [remark] = hostFind(certificate, node => node.tag === 'textarea')
  remark.value = '补录人工意见'
  remark.listeners.input({ target: remark })
  await setImmediate()
  assert.ok(hostFind(notApplicable, node => node === remark).length, '编辑时保留原有输入框')
  notApplicable.props.open = false
  notApplicable.props.onToggle({ currentTarget: notApplicable, target: notApplicable })
  await setImmediate()
  const [draft] = hostFind(root, node => node.props['data-review-item'] === 'filing_certificate')
  assert.ok(draft.textContent.includes('未保存'))
  assert.equal(hostFind(draft, node => node.tag === 'textarea')[0]?.value, '补录人工意见')

  const [download] = hostFind(root, node => node.tag === 'button' && node.props.title === '下载当前范围的批注和已保存的意见')
  assert.ok(download)
  download.props.onClick()
  const text = await csv
  assert.ok(text)
  assert.match(text, /"备案证明","规则结论","不适用"[^\r]+备案表明确填写未采用。/u)
  for (const [, title, message] of cases) {
    assert.ok(text.split('\r\n').some(line => line.includes(title) && line.includes(message)), title)
  }
})
