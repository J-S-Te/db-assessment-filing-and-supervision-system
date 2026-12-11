import assert from 'node:assert/strict'
import test from 'node:test'
import { createAuditBundleZip } from '../src/lib/auditBundle.ts'

test('审计溯源包生成标准 ZIP 并保留全部文件', async () => {
  const blob = createAuditBundleZip([
    { name: 'manifest.json', content: '{"job":"fixture"}' },
    { name: 'precheck-trace.json', content: '[1,2,3]' },
    { name: 'real-conclusions.json', content: '{"defect":1}' },
  ])
  assert.equal(blob.type, 'application/zip')
  const bytes = new Uint8Array(await blob.arrayBuffer())
  const view = new DataView(bytes.buffer)
  assert.equal(view.getUint32(0, true), 0x04034b50)
  const eocd = bytes.length - 22
  assert.equal(view.getUint32(eocd, true), 0x06054b50)
  assert.equal(view.getUint16(eocd + 4, true), 0)
  assert.equal(view.getUint16(eocd + 6, true), 0)
  assert.equal(view.getUint16(eocd + 8, true), 3)
  assert.equal(view.getUint16(eocd + 10, true), 3)
  const centralOffset = view.getUint32(eocd + 16, true)
  assert.equal(view.getUint32(centralOffset, true), 0x02014b50)
  assert.equal(view.getUint32(eocd + 12, true), bytes.length - 22 - centralOffset)
  const text = new TextDecoder().decode(bytes)
  for (const name of ['manifest.json', 'precheck-trace.json', 'real-conclusions.json']) {
    assert.ok(text.includes(name), name)
  }
})
