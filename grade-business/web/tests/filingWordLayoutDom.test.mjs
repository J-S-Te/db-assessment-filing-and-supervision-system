import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { markWordLayoutAnchors, revealWordLayoutCitation } from '../src/lib/filingWordLayout.ts'

const prefix = 'filing_review_0123456789abcdef_'
const lead = '备案单位：台州市统计局（盖章）'

// 模拟渲染真实 DOM 后，定位逻辑实际会调用的那组节点方法。
const block = (text, cell = null) => ({
  textContent: text, dataset: {}, children: [], style: {}, colSpan: 1, rowSpan: 1, scrolls: [],
  get childElementCount() { return this.children.length },
  querySelector() { return null },
  closest(selector) { return selector === 'td,th' ? cell : selector === 'table' ? this.table : null },
  getClientRects() { return [{}] },
  removeAttribute() { delete this.dataset.wordLayoutCitation },
  scrollIntoView(options) { this.scrolls.push(options) },
})
const documentFixture = (paragraphs, tables) => ({
  querySelector(selector) {
    if (selector === '[data-word-layout-citation]') {
      const cells = tables.flatMap(table => table.rows.flatMap(row => row.cells))
      return [...paragraphs.map(([, p]) => p), ...cells].find(p => p.dataset.wordLayoutCitation !== undefined)
    }
    return this.querySelectorAll(selector)[0]
  },
  querySelectorAll(selector) {
    if (selector.startsWith('[id^=')) {
      return paragraphs.map(([number, paragraph]) => ({
        id: prefix + number, closest() { return paragraph },
      }))
    }
    if (selector === 'section.docx > article > table') return tables
    if (selector === 'section.docx > article p') return paragraphs.map(([, p]) => p)
    if (selector.startsWith('[data-table=')) {
      const [t, r, c] = [...selector.matchAll(/"(\d+)"/g)].map(match => match[1])
      return tables.flatMap(item => item.rows.flatMap(line => line.cells)).filter(cell =>
        cell.dataset.table === t && cell.dataset.row === r && cell.dataset.column === c)
    }
    if (selector === 'section.docx') return []
    return []
  },
})

test('原版式第 13 段和第 258 段直接在 Word DOM 滚动并更新高亮', () => {
  const wrong = block('表六数据摸底调查表')
  const seal = block(lead)
  const grade = block('□ 第 二 级')
  const doc = documentFixture([[13, wrong], [39, seal], [258, grade]], [])
  markWordLayoutAnchors(doc, prefix)
  assert.equal(wrong.dataset.paragraphIndex, '13')
  assert.equal(grade.dataset.paragraphIndex, '258')

  assert.equal(revealWordLayoutCitation(doc, { paragraph: 13, quote: '备 案 单 位:台州市统计局(盖章)' }, true), seal)
  assert.equal(seal.dataset.wordLayoutCitation, '')
  assert.deepEqual(seal.scrolls, [{ behavior: 'smooth', block: 'center', inline: 'nearest' }])
  assert.equal(wrong.scrolls.length, 0)

  assert.equal(revealWordLayoutCitation(doc, { paragraph: 258, quote: '√第二级' }, true), grade)
  assert.equal(seal.dataset.wordLayoutCitation, undefined)
  assert.equal(grade.dataset.wordLayoutCitation, '')
  assert.equal(grade.scrolls.length, 1)
})

test('结构化格位框出整个 Word 单元格，跨列后仍对应原件列号', () => {
  const heading = block('前两列标题')
  heading.colSpan = 2
  const value = block('第二级')
  const text = block('第二级', value)
  heading.children = [{}]
  value.children = [text]
  const doc = documentFixture([[258, text]], [{ rows: [{ cells: [heading, value] }] }])
  markWordLayoutAnchors(doc, prefix)
  assert.deepEqual(value.dataset, { table: '1', row: '1', column: '3' })
  assert.equal(revealWordLayoutCitation(doc, {
    paragraph: 0, wordCell: { table: 1, row: 1, column: 3 }, quote: '√第二级',
  }), value)
  assert.equal(value.dataset.wordLayoutCitation, '')
  assert.equal(text.scrolls.length, 0)
})

test('跨行合并的续格定位到实际可见单元格', () => {
  const owner = block('备案单位名称')
  owner.rowSpan = 2
  const continuation = block('')
  continuation.style.display = 'none'
  owner.children = [{}]
  continuation.children = [{}]
  const table = { rows: [{ cells: [owner] }, { cells: [continuation] }] }
  continuation.table = table
  const doc = documentFixture([], [table])
  markWordLayoutAnchors(doc, prefix)
  assert.equal(revealWordLayoutCitation(doc, {
    paragraph: 0, wordCell: { table: 1, row: 2, column: 1 }, quote: '备案单位名称',
  }), owner)
  assert.equal(owner.dataset.wordLayoutCitation, '')
})

test('版式为默认视图，点击证据的监听器保持视图由用户控制', () => {
  const preview = readFileSync(new URL('../src/components/FilingReviewDocument.vue', import.meta.url), 'utf8')
  assert.match(preview, /const format = ref<'layout' \| 'text'>\('layout'\)/)
  assert.doesNotMatch(preview, /format\.value\s*=(?!=)/)
  assert.doesNotMatch(preview, /原文版式中未能可靠定位此段/)
})
