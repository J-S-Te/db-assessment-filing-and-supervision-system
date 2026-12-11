import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { build } from 'vite'
import { createRenderer, h, ref } from 'vue'

const output = await build({
  configFile: false,
  logLevel: 'silent',
  plugins: [vue()],
  build: {
    write: false, minify: false,
    lib: {
      entry: fileURLToPath(new URL('../src/components/PrecheckPanel.vue', import.meta.url)),
      formats: ['es'],
    },
    rollupOptions: { external: ['vue'] },
  },
})
const code = output[0].output.find(entry => entry.type === 'chunk').code
  .replace(/from ["']vue["']/g, `from '${import.meta.resolve('vue')}'`)
const { default: PrecheckPanel } = await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))

/**
 * 用途 为实际 Vue 组件保留可查询元素、属性和文本的轻量渲染树。
 * 参数 type 为节点类型，text 为文本节点内容。
 * 返回值 带可更新父节点和子节点记录的渲染节点。
 */
function element(type, text = '') {
  const node = { type, text, props: {}, children: [], parent: null }
  node.focus = () => { node.focused = true }
  return node
}

/**
 * 用途 模拟渲染器移除或移动子项时与原父节点断开关系。
 * 参数 node 为需解绑的渲染节点。
 * 返回值 无。
 */
function detach(node) {
  if (node.parent) node.parent.children.splice(node.parent.children.indexOf(node), 1)
  node.parent = null
}

const renderer = createRenderer({
  createElement: element,
  createText: text => element('#text', text),
  createComment: () => element('#comment'),
  patchProp: (node, key, previous, value) => {
    node.props[key] = value
    if (key === 'id') node.id = value
  },
  setText: (node, text) => { node.text = text },
  setElementText: (node, text) => { node.children = []; node.text = text },
  parentNode: node => node.parent,
  nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
  insert: (node, parent, anchor) => {
    detach(node)
    parent.children.splice(anchor ? parent.children.indexOf(anchor) : parent.children.length, 0, node)
    node.parent = parent
  },
  remove: detach,
})

/**
 * 用途 在实际渲染树中查找满足用户界面条件的元素。
 * 参数 node 为查询根节点，matches 为元素条件。
 * 返回值 第一个符合条件的元素，没有时为空。
 */
function find(node, matches) {
  if (matches(node)) return node
  return node.children.map(child => find(child, matches)).find(Boolean)
}

/**
 * 用途 展平渲染文本，供断言用户可看到的结果。
 * 参数 node 为要展开的渲染节点。
 * 返回值 当前节点及其所有子元素的文本。
 */
function readableText(node) {
  return node.text + node.children.map(readableText).join('')
}

const path = '/filings/filing-test'
const job = {
  id: 'batch/test', status: 'succeeded', stale: false,
  stageDurationsMs: { queued: 500, materials: 1200, deepseek: 4500, deepseek_compare: 2000, deepseek_summary: 900 },
}
const deepseek = {
  stage: 'deepseek', requestCount: 3,
  items: [
    { id: 'code', title: '文档识别', executor: 'code', status: 'checked', requestCount: 0 },
    { id: 'reused', title: '材料对照', action: 'reused_cross_material', executor: 'code', requestCount: 0 },
    { id: 'ai', title: '系统名称', action: 'field', executor: 'ai', status: 'sent', requestCount: 2,
      callIds: ['call-first', 'call-retry'] },
    { id: 'old', title: '旧批次字段', executor: 'unknown', status: 'checked' },
  ],
  publishedResults: [
    { id: 'published', title: '系统名称发布结论', executor: 'unknown', status: 'checked' },
  ],
  requests: [
    { id: 'call-first', stage: 'deepseek', ruleIds: ['system_information'], outcome: 'timeout', durationMs: 800,
      attempt: 1, validation: 'absent' },
    { id: 'call-retry', stage: 'deepseek', ruleIds: ['system_information'], outcome: 'success', durationMs: 1250,
      attempt: 2, retryReason: 'timeout', validation: 'evidence_needs_review', contentAvailable: true,
      returned: [{ ruleId: 'system_information', field: 'system_name', status: 'manual', kind: 'pending',
        findingCount: 1 }] },
    { id: 'call-other', stage: 'deepseek', ruleIds: ['system_information'], outcome: 'success', durationMs: null,
      validation: 'valid', returned: [{ ruleId: 'system_information', status: 'pass', findingCount: 0 }] },
  ],
}

/**
 * 用途 在隔离的渲染树装载实际预审面板。
 * 参数 t 为当前测试上下文，component 为面板或需更新属性的父组件。
 * 返回值 用来查找控件的渲染根节点。
 */
function mountPanel(t, component = PrecheckPanel) {
  const root = element('root')
  const app = renderer.createApp(component, { path, revision: '1' })
  app.component('RouterLink', { render: () => null })
  app.mount(root)
  t.after(() => app.unmount())
  return root
}

/**
 * 用途 查找指定阶段的原生展开按钮。
 * 参数 root 为渲染根节点，stage 为时间线阶段标识。
 * 返回值 阶段按钮，无匹配元素时为空。
 */
function stageButton(root, stage) {
  const row = find(root, node => node.props['data-stage'] === stage)
  return row && find(row, node => node.type === 'button')
}

test('节点明细入口暂时关闭，时间线只保留耗时状态', async t => {
  t.mock.method(globalThis, 'fetch', async url => {
    assert.equal(url, '/api/v1' + path + '/prechecks/latest')
    return Response.json(job)
  })
  const root = mountPanel(t)
  await setImmediate()
  for (const stage of ['queued', 'materials', 'deepseek', 'deepseek_compare', 'deepseek_summary']) {
    const button = stageButton(root, stage)
    assert.ok(button, `${stage} 节点仍应展示耗时状态`)
    assert.equal(button.props.disabled, true)
    assert.equal(button.props['aria-expanded'], false)
  }
  assert.doesNotMatch(readableText(root), /正在读取节点明细/)
})
