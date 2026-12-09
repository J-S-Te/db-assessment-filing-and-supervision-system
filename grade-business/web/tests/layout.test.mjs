import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const css = readFileSync(new URL('../src/v2.css', import.meta.url), 'utf8')

test('材料审阅桌面布局保持工作区和结论区弹性填充', () => {
  assert.match(css, /\.v2-shell\.review-shell \.material-review \{[^}]*display: flex[^}]*flex-direction: column/u)
  assert.match(css, /\.v2-shell\.review-shell \.review-workspace \{[^}]*flex: 1[^}]*min-height: 0/u)
  assert.match(css, /\.v2-shell\.review-shell :is\(\.word-review-scroll, \.review-conclusions\) \{[^}]*flex: 1[^}]*max-height: none/u)
})

test('材料审阅页脚固定在底部且内容独立滚动', () => {
  assert.match(css, /\.v2-shell\.review-shell \{[^}]*height: 100dvh[^}]*overflow: hidden/u)
  assert.match(css, /\.v2-shell\.review-shell \.v2-content \{[^}]*overflow-y: auto/u)
})
