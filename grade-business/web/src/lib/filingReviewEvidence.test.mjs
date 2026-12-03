import assert from 'node:assert/strict'
import { test } from 'node:test'
import { reviewRows, wordEvidenceTarget, wordLayoutParagraphIndex, wordPreviewParagraph } from './filingReviewEvidence.ts'

test('预览书签优先定位重复的表格勾选项', () => {
  const original = { sections: [{ title: '正文', paragraphs: ['☑1局域网', '☑1局域网'], paragraphNumbers: [3, 8] }] }
  assert.equal(wordLayoutParagraphIndex(original, 8, ['1局域网', '1局域网'], { anchorIndexes: [1] }), 1)
  assert.equal(wordLayoutParagraphIndex(original, 8, ['无可靠内容', '无可靠内容'], { anchorIndexes: [0, 1] }), undefined)
})

test('本地发现的拓扑图可沿备案包成员和原始段号打开 Word 原图', () => {
  const attachment = { id: 'package', kind: 'filing_package', fileName: '备案.zip' }
  const evidence = { attachmentId: 'package', fileName: '备案.zip / 报告/定级报告.docx',
    kind: 'image_location', location: '第 11 段 · 内嵌图像 image1.png', quote: 'R02 的原图位置' }
  assert.deepEqual(wordEvidenceTarget(evidence, [attachment]), {
    attachment, member: '报告/定级报告.docx', paragraph: 11, quote: undefined, pictureName: 'image1.png',
  })
})

test('拓扑图引用保留所指的媒体文件，排除图像区域说明与正文', () => {
  const attachment = { id: 'report', kind: 'classification_report', fileName: '定级报告.docx' }
  const evidence = { attachmentId: 'report', fileName: attachment.fileName, location: '第 11 段 · 内嵌图像 image1.png · assets 图像区域 (0,0 1620×1080)',
    kind: 'image', quote: '可定位的设备观察' }
  assert.equal(wordEvidenceTarget(evidence, [attachment]).pictureName, 'image1.png')
  assert.equal(wordEvidenceTarget({ ...evidence,
    location: '第 11 段 · 内嵌图像 网络 · 拓扑.png · assets 图像区域 (0,0 1620×1080)',
  }, [attachment]).pictureName, '网络 · 拓扑.png')
  assert.equal(wordEvidenceTarget({ ...evidence, location: '第 12 段', kind: undefined }, [attachment]).pictureName, undefined)
})

test('旧版 DOC 的拓扑证据可定位归档批准区域和直传原图的段号', () => {
  const archive = { id: 'archive', fileName: '材料包.zip', kind: 'filing_package' }
  const direct = { id: 'direct', fileName: '合订报告.DOC', kind: 'filing_document' }
  const evidence = { attachmentId: archive.id, fileName: '材料包.zip / 定稿/定级报告.doc',
    kind: 'image', location: '第 4 段 · 旧版内嵌图像 · assets 图像区域 (0,0 96×48)', quote: '设备连线' }
  assert.deepEqual(wordEvidenceTarget(evidence, [archive]), {
    attachment: archive, member: '定稿/定级报告.doc', paragraph: 4, quote: undefined,
  })
  assert.deepEqual(wordEvidenceTarget({ ...evidence, attachmentId: direct.id, fileName: direct.fileName,
    kind: 'image_location', location: '第 6 段 · 旧版内嵌图像' }, [direct]), {
    attachment: direct, member: undefined, paragraph: 6, quote: undefined,
  })
})

test('按附件标识和归档成员完整路径定位同名 Word 的原文段号', () => {
  const first = { id: 'a', fileName: '材料.zip', kind: 'filing_package' }
  const chosen = { ...first, id: 'b' }
  assert.deepEqual(wordEvidenceTarget({ attachmentId: 'b', fileName: '材料.zip / 定稿/备案表.docx',
    location: '第 5 段', quote: '系统名称：平台' }, [first, chosen]),
  { attachment: chosen, member: '定稿/备案表.docx', paragraph: 5, quote: '系统名称：平台' })
})

test('子项证据以结构锚点定位实际 Word 成员，缺少成员不得猜测', () => {
  const archive = { id: 'archive', fileName: '材料.zip', kind: 'filing_package' }
  const evidence = { attachmentId: archive.id, fileName: '材料.zip / 定稿/备案表.docx',
    location: '表三第 4 行', quote: '2026年10月22日', wordAnchor: { paragraph: 5, table: 3, row: 4, column: 2 } }
  assert.equal(wordEvidenceTarget(evidence, [archive]).paragraph, 5)
  assert.equal(wordEvidenceTarget({ ...evidence, fileName: archive.fileName }, [archive]).paragraph, undefined)
  assert.equal(wordEvidenceTarget({ ...evidence, wordAnchor: { paragraph: 1.2 } }, [archive]).paragraph, undefined)
})

test('表四的内嵌证明可定位合订原件及归档成员的实际段号', () => {
  const direct = { id: 'direct', fileName: '合订件.docx', kind: 'filing_document' }
  const archive = { id: 'archive', fileName: '材料.zip', kind: 'filing_package' }
  const proof = { attachmentId: direct.id, fileName: direct.fileName, scopeId: 'filing_form',
    location: '第 18 段', kind: 'embedded_certificate_image_cloud', quote: '已附内嵌图片。' }
  assert.deepEqual(wordEvidenceTarget(proof, [direct]), {
    attachment: direct, member: undefined, paragraph: 18, quote: undefined,
  })
  assert.deepEqual(wordEvidenceTarget({ ...proof, scopeId: undefined, attachmentId: archive.id,
    fileName: '材料.zip / 定稿/备案表.docx', kind: 'embedded_certificate_image_bigdata' }, [archive]), {
    attachment: archive, member: '定稿/备案表.docx', paragraph: 18, quote: undefined,
  })
})

test('仅使用解析器返回的原始段号，图片、缺失和跳过的段落不产生定位', () => {
  const source = { id: 'word', fileName: '材料.DOC', kind: 'filing_form' }
  const evidence = { attachmentId: source.id, fileName: source.fileName, location: '第 2 段' }
  assert.equal(wordEvidenceTarget({ ...evidence, kind: 'image' }, [source])?.paragraph, undefined)
  assert.equal(wordEvidenceTarget({ ...evidence, attachmentId: 'removed' }, [source]), undefined)
  const document = { sections: [{ title: '一、单位情况', titleParagraph: 2,
    paragraphs: ['系统名称：平台', '系统名称：平台'], paragraphNumbers: [3, 5] }] }
  assert.equal(wordPreviewParagraph(document, 2), '一、单位情况')
  assert.equal(wordPreviewParagraph(document, 4), undefined)
  assert.equal(wordPreviewParagraph(document, 5), '系统名称：平台')
})

test('切换附件只显示当前附件的审核依据，并保留适用的无出处规则', () => {
  const form = { id: 'form', fileName: '材料.docx', kind: 'filing_form' }
  const report = { ...form, id: 'report', kind: 'classification_report' }
  const items = [{ ruleId: 'object_number' }, { ruleId: 'assets' }, { ruleId: 'protection_level' }]
  const formEvidence = { attachmentId: 'form', fileName: form.fileName, location: '第 2 段', quote: '备案表级别' }
  const reportEvidence = { ...formEvidence, attachmentId: 'report', quote: '定级报告级别' }
  const checks = new Map([
    ['assets', { evidence: [reportEvidence] }],
    ['protection_level', { evidence: [reportEvidence, formEvidence] }],
  ])
  const selected = reviewRows(items, checks, form)
  assert.deepEqual(selected.map(row => row.item.ruleId), ['object_number', 'protection_level'])
  assert.deepEqual(selected[1].citations, [{ evidence: formEvidence, index: 1 }])
  assert.deepEqual(reviewRows(items, checks, report).map(row => row.item.ruleId), ['assets', 'protection_level'])
  assert.equal(reviewRows(items, checks).length, 3)
})

test('证据打开归档成员后按完整路径收窄批注', () => {
  const archive = { id: 'archive', fileName: '材料包.zip', kind: 'filing_package' }
  const item = { ruleId: 'seals' }
  const first = { attachmentId: archive.id, fileName: '材料包.zip / 草稿/备案表.docx' }
  const second = { ...first, fileName: '材料包.zip / 定稿/备案表.docx' }
  const checks = new Map([['seals', { evidence: [first, second] }]])
  assert.equal(reviewRows([item], checks, archive)[0].citations.length, 2)
  assert.deepEqual(reviewRows([item], checks, archive, '定稿/备案表.docx')[0].citations,
    [{ evidence: second, index: 1 }])
})

test('备案表的表三和表六缺项在当前附件批注中可见', () => {
  const form = { id: 'form', fileName: '备案表.docx', kind: 'filing_form' }
  const items = [{ ruleId: 'responsible_person' }, { ruleId: 'carried_data' }]
  const checks = new Map(items.map(item => [item.ruleId, { status: 'manual', evidence: [] }]))
  assert.deepEqual(reviewRows(items, checks, form).map(row => row.item.ruleId),
    ['responsible_person', 'carried_data'])
})

test('系统信息和单位信息按各自规则显示状态及原文，也保留适用的待审项', () => {
  const form = { id: 'form', fileName: '备案表.docx', kind: 'filing_form' }
  const report = { id: 'report', fileName: '定级报告.docx', kind: 'classification_report' }
  const systemRule = { ruleId: 'system_information', title: '系统信息' }
  const unitRule = { ruleId: 'unit_information', title: '单位信息' }
  const items = [systemRule, unitRule]
  for (const attachment of [form, report]) {
    assert.deepEqual(reviewRows(items, new Map(), attachment).map(row => row.item), items)
  }
  const reportName = { attachmentId: report.id, fileName: report.fileName, location: '第 6 段', quote: '系统名称：合成系统' }
  const formCredit = { attachmentId: form.id, fileName: form.fileName, location: '第 9 段', quote: '社会信用代码：合成代码' }
  const checks = new Map([
    [systemRule.ruleId, { status: 'pass', evidence: [reportName] }],
    [unitRule.ruleId, { status: 'fail', evidence: [formCredit] }],
  ])
  assert.deepEqual(reviewRows(items, checks, report).map(row => [row.item, row.check.status, row.citations[0].evidence]),
    [[systemRule, 'pass', reportName]])
  assert.deepEqual(reviewRows(items, checks, form).map(row => [row.item, row.check.status, row.citations[0].evidence]),
    [[unitRule, 'fail', formCredit]])
})

test('旧版专家意见附件不生成适用规则批注', () => {
  const attachment = { id: 'legacy', fileName: '历史专家意见表.docx', kind: 'expert_opinion' }
  const items = [{ ruleId: 'classification_date' }, { ruleId: 'responsible_person' }]
  assert.deepEqual(reviewRows(items, new Map(), attachment), [])
})

test('版式定位使用正文和表格中的原文，保留原始段号', () => {
  const original = { sections: [{ title: '一、单位情况', titleParagraph: 2,
    paragraphs: ['系统名称： 测试平台', '联系电话'], paragraphNumbers: [4, 7] }] }
  const rendered = ['一、单位情况', '', '系统名称：测试平台', '联系电话']
  assert.equal(wordLayoutParagraphIndex(original, 4, rendered), 2)
  assert.equal(wordLayoutParagraphIndex(original, 3, rendered), undefined)
  assert.equal(wordLayoutParagraphIndex({ ...original, truncated: true }, 7, rendered), undefined)
})

test('版式定位只在正文顺序能消除歧义时选中重复的段落', () => {
  const original = { sections: [{ title: '正文',
    paragraphs: ['甲表', '联系人', '乙表', '联系人'], paragraphNumbers: [1, 2, 3, 4] }] }
  assert.equal(wordLayoutParagraphIndex(original, 4, ['甲表', '联系人', '', '乙表', '联系人']), 4)
  assert.equal(wordLayoutParagraphIndex(original, 4, ['甲表', '联系人', '乙表']), undefined)
  assert.equal(wordLayoutParagraphIndex(original, 4, ['乙表', '联系人', '甲表', '联系人']), undefined)
})

test('跨页拆段不影响按相邻表格文字定位重复的单元格', () => {
  const original = { sections: [{ title: '正文', paragraphs: [
    '备案单位', '信息化中心', '该段在版式预览中跨页', '运营单位', '信息化中心', '联系人电话',
  ], paragraphNumbers: [94, 95, 100, 114, 115, 116] }] }
  const rendered = ['备案单位', '信息化中心', '该段在版式', '预览中跨页',
    '运营单位', '信息化中心', '联系人电话']
  assert.equal(wordLayoutParagraphIndex(original, 95, rendered), 1)
  assert.equal(wordLayoutParagraphIndex(original, 115, rendered), 5)
})

test('局部共有文字顺序不同或重复项数目不同时保留文字定位', () => {
  const original = { sections: [{ title: '正文', paragraphs: [
    '联系人信息', '姓名', '部门', '姓名', '部门', '所属单位',
  ], paragraphNumbers: [1, 2, 3, 4, 5, 6] }] }
  assert.equal(wordLayoutParagraphIndex(original, 4,
    ['联系人信息', '部门', '姓名', '部门', '姓名', '所属单位']), undefined)
  assert.equal(wordLayoutParagraphIndex(original, 4,
    ['联系人信息', '姓名', '部门', '部门', '所属单位']), undefined)
})

test('被引用原段跨页时跳到包含已核实摘录的版式片段', () => {
  const first = '系统运行中断时，线上预约服务将暂停。'
  const quote = '居民无法在服务门户查看最近的预约记录'
  const second = `与此同时，${quote}。`
  const original = { sections: [{ title: '正文', paragraphs: ['业务中断影响', first + second, '下节标题'],
    paragraphNumbers: [86, 87, 88] }] }
  const rendered = ['业务中断影响', first, '', second, '下节标题']
  assert.equal(wordLayoutParagraphIndex(original, 87, rendered, { pages: [0, 0, 0, 1, 1], quote }), 3)
  assert.equal(wordLayoutParagraphIndex(original, 87, rendered, { pages: [0, 0, 0, 1, 1] }), 1)
  assert.equal(wordLayoutParagraphIndex(original, 87, rendered, { pages: [0, 0, 0, 0, 0] }), undefined)
  assert.equal(wordLayoutParagraphIndex(original, 87, ['业务中断影响', first + second, first, second, '下节标题'],
    { pages: [0, 0, 0, 1, 1], quote }), undefined)
})

test('摘录兜底只选原段已核实且落在相邻原文之间的唯一连续文字', () => {
  const quote = '居民无法在服务门户查看最近的预约记录'
  const original = { sections: [{ title: '正文', paragraphs: ['业务中断影响', `系统中断后${quote}。`, '下节标题'],
    paragraphNumbers: [86, 87, 88] }] }
  assert.equal(wordLayoutParagraphIndex(original, 87, ['业务中断影响', `版式只保留${quote}。`, '下节标题'], { quote }), 1)
  assert.equal(wordLayoutParagraphIndex(original, 87, ['业务中断影响', '当前段无法显示', '下节标题', quote], { quote }), undefined)
  assert.equal(wordLayoutParagraphIndex(original, 87, ['业务中断影响', quote, quote, '下节标题'], { quote }), undefined)
  const otherQuote = '当前业务处理功能受服务影响'
  assert.equal(wordLayoutParagraphIndex(original, 87, ['业务中断影响', otherQuote, '下节标题'], { quote: otherQuote }), undefined)
})

test('逐设备图文依据各自成组并保留原文跳转索引', async () => {
  const { groupTopologyCitations } = await import('./filingReviewEvidence.ts')
  const image = { attachmentId: 'report', fileName: '定级报告.docx', kind: 'image',
    location: '第 11 段 · 内嵌图像 image1.png', quote: '核心交换机', visualRegionId: 'region' }
  const text = { attachmentId: 'report', fileName: '定级报告.docx',
    location: '第 12 段', quote: '核心区部署核心交换机' }
  const other = { ...text, location: '第 16 段', quote: '边界描述' }
  const matched = { status: 'matched', subject: '核心交换机', message: '均在核心区', evidence: [image, text] }
  const groups = groupTopologyCitations([
    { evidence: other, index: 0 }, { evidence: text, index: 1 }, { evidence: image, index: 2 },
  ], [matched])
  assert.deepEqual(groups.map(group => group.citations.map(citation => citation.index)), [[2, 1], [0]])
  assert.equal(groups[0].comparison, matched)
  assert.equal(groups[1].comparison, undefined)
  assert.equal(groupTopologyCitations([{ evidence: image, index: 2 }], [matched])[0].comparison, undefined)
})
