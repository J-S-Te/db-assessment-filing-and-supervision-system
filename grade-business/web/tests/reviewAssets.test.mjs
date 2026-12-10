import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { readFile, readdir } from 'node:fs/promises'
import { sep } from 'node:path'
import test from 'node:test'

const reviewDirectory = new URL('../public/review/', import.meta.url)

test('主仓库随平台构建仅提供精简后的正式审核静态资源', async () => {
  assert.ok(existsSync(reviewDirectory), '缺少随平台构建的审核静态目录')
  const entries = await readdir(reviewDirectory, { recursive: true })
  assert.deepEqual(entries.map(entry => entry.split(sep).join('/')).sort(), [
    'integrated.html',
    'review-platform.mjs',
    'styles.css',
  ])

  const html = await readFile(new URL('integrated.html', reviewDirectory), 'utf8')
  assert.match(html, /data-page="platform-review"/)
  assert.match(html, /href="styles\.css"/)
  assert.match(html, /src="review-platform\.mjs"/)

  const css = await readFile(new URL('styles.css', reviewDirectory), 'utf8')
  assert.doesNotMatch(css, /url\('\/review\/assets\//)
  assert.doesNotMatch(css, /url\('\/assets\//)
})
