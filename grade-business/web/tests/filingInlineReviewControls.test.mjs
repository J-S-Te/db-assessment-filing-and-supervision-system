import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { createRenderer, h, nextTick } from 'vue'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 用途 编译并挂载实际的备案复核控件。
 * 参数 name、props 为组件名及由复核工作台传入的属性。
 * 返回值 可验证事件和文字的宿主节点。
 */
async function mount(name, props) {
  const root = fileURLToPath(new URL('../', import.meta.url))
  const entry = fileURLToPath(new URL(`../src/components/${name}.vue`, import.meta.url))
  const result = await build({ root, configFile: false, plugins: [vue()], logLevel: 'silent', build: {
    write: false, lib: { entry, formats: ['es'] }, rollupOptions: {
      external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } },
    },
  } })
  const [bundle] = Array.isArray(result) ? result : [result]
  const { code } = bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
  const component = (await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)).default
  const renderer = createRenderer({
    createElement: host, createText: text => host('#text', text), createComment: () => host('#comment'),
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
  const node = host('root')
  renderer.createApp({ render: () => h(component, props) }).mount(node)
  return node
}

/**
 * 用途 为 Vue 表单指令和模板提供本地测试节点。
 * 参数 tag、text 为标签和内容。
 * 返回值 具备基本事件和文字属性的节点。
 */
function host(tag, text = '') {
  return { tag, text: typeof text === 'string' ? text : '', children: [], props: {}, parent: null,
    get textContent() { return this.text + this.children.map(node => node.textContent).join('') },
    addEventListener() {}, removeEventListener() {},
  }
}

/**
 * 用途 查询挂载后的模板树。
 * 参数 node、select 为根节点和匹配条件。
 * 返回值 所有匹配节点。
 */
function find(node, select) {
  return [...(select(node) ? [node] : []), ...node.children.flatMap(child => find(child, select))]
}

test('复核动作直接显示，回车用既有结论保存说明并忽略输入法提交', async () => {
  const saved = []
  const issue = { issueId: 'issue', kind: 'defect', status: 'confirmed', source: 'local_rules', message: '合成问题',
    review: { decision: 'dismissed', remark: '', reviewer: '', version: 1, reviewedAt: '' } }
  const root = await mount('FilingIssueCard', { issue, remark: '经原件复核',
    review: async (...record) => { saved.push(record) }, 'onUpdate:remark': () => {} })
  assert.equal(find(root, node => node.tag === 'details').length, 0)
  assert.ok(find(root, node => node.tag === 'button' && node.textContent === '确认缺陷').length)
  const [input] = find(root, node => node.tag === 'input')
  input.props.onKeydown({ key: 'Enter', isComposing: true, preventDefault() {} })
  assert.equal(saved.length, 0)
  input.props.onKeydown({ key: 'Enter', isComposing: false, preventDefault() {} })
  await nextTick()
  assert.deepEqual(saved, [[issue, 'dismissed', '经原件复核']])
})

test('定位引文展示附件名和段落位置，完整原文在提示内，保留选中及权限', async () => {
  const evidence = { attachmentId: 'report', fileName: '定级报告.docx', location: '第 18 段', quote: '本处完整原始引文。' }
  let selected = 0
  const root = await mount('FilingReviewCitation', { evidence, paragraph: 'p18', onSelect: () => { selected++ } })
  const [chip] = find(root, node => node.tag === 'button')
  assert.equal(find(chip, node => node.props.class === 'citation-label')[0]?.textContent.trim(), '定级报告.docx · 第18段')
  assert.equal(find(chip, node => node.props.class === 'citation-quote')[0]?.textContent, evidence.quote)
  assert.match(chip.props.title, /本处完整原始引文。/u)
  assert.equal(chip.props['data-review-citation'], 'p18')
  chip.props.onClick()
  assert.equal(selected, 1)
  const unavailable = await mount('FilingReviewCitation', { evidence, accessible: false })
  const [disabled] = find(unavailable, node => node.tag === 'button')
  assert.equal(disabled.props.disabled, true)
})
