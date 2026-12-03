import { test } from 'node:test'
import assert from 'node:assert/strict'
import { markWordCitationPictures, wordCitationPicturePlan } from './filingWordPictures.ts'

const prefix = 'filing_review_a12345678abced12_'
const pictureType = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships/image'
const first = 'data:image/png;base64,YQ=='
const second = 'data:image/png;base64,Yg=='

/** 用途 建立剥离 iframe 序列化前的合成 Word 图片。
 * 参数 src 为用于关系验证的本地 data URL。
 * 返回值 可观察标记后的图片替身。 */
function img(src) {
  return { dataset: {}, getAttribute: name => name === 'src' ? src : null, closest: () => undefined }
}

/** 用途 建立保留 DOCX 书签与同段绘图的合成版式。
 * 参数 entries 含实际段号和每段图片节点。
 * 返回值 供图片定位使用的渲染容器替身。 */
function preview(entries) {
  const markers = entries.map(([paragraph, pictures]) => {
    const block = { querySelectorAll: () => pictures }
    for (const picture of pictures) picture.closest = name => name === 'p' ? block : null
    return { id: prefix + paragraph, closest: name => name === 'p' ? block : null }
  })
  return { querySelectorAll: () => markers }
}

/** 用途 建立受信版本书签与正文中实际绘图关系。
 * 参数 entries 含书签段号和该段引用的 relationship IDs，rels 为关系表，urls 为对应的图像数据。
 * 返回值 与固定版本 docx-preview 接口相同的合成输入。 */
function word(entries, rels, urls) {
  const body = { children: entries.map(([paragraph, ids]) => ({
    type: 'paragraph',
    children: [...ids.map(src => ({ type: 'drawing', children: [{ type: 'image', src }] })),
      { type: 'bookmarkStart', name: prefix + paragraph }],
  })) }
  const documentPart = { path: 'word/document.xml', body, rels }
  return { documentPart, loadDocumentImage: async (id, part) => {
    assert.equal(part, documentPart)
    return urls[id] ?? null
  } }
}

/** 用途 构造正文内图片关系。
 * 参数 id、target 和 targetMode 分别为编号、媒体位置和关系作用域。
 * 返回值 版式解析器形状的关系记录。 */
function imageRel(id, target, targetMode = undefined) {
  return { id, type: pictureType, target, targetMode }
}

test('同段多图按原媒体名绑定且不依赖绘制顺序', async () => {
  const a = img(first), b = img(second)
  const rendered = word([[11, ['r1', 'r2']]], [
    imageRel('r1', 'media/image1.png'),
    imageRel('r2', '/word/media/%E5%9B%BE%202.png'),
  ], { r1: first, r2: second })
  await markWordCitationPictures(preview([[11, [b, a]]]), wordCitationPicturePlan(prefix, rendered))
  assert.deepEqual(a.dataset, { wordPictureParagraph: '11', wordPictureName: 'image1.png' })
  assert.deepEqual(b.dataset, { wordPictureParagraph: '11', wordPictureName: '图 2.png' })
})

test('同尺寸图片、无内部媒体关联或来自其他段落时保留未定位', async () => {
  const a = img(first), b = img(first), c = img(second)
  const rendered = word([[11, ['r1']], [12, ['r2']], [13, ['r3']]], [
    imageRel('r1', 'https://example.invalid/image1.png', 'External'),
    imageRel('r2', 'media/image1.png'),
    imageRel('r3', 'media/image2.png'),
  ], { r1: first, r2: first, r3: second })
  await markWordCitationPictures(preview([[11, [a]], [12, [c]], [13, [b]]]), wordCitationPicturePlan(prefix, rendered))
  assert.deepEqual([a.dataset, b.dataset, c.dataset], [{}, {}, {}])
})

test('两个图片共享同一数据、重复书签或重复关系时不绑定任意一张', async () => {
  const a = img(first), b = img(second), c = img(second), d = img(second)
  const rendered = word([[11, ['r1', 'r2']], [12, ['r3']], [13, ['r4']]], [
    imageRel('r1', 'media/image1.png'), imageRel('r2', 'media/alias.png'),
    imageRel('r3', 'media/image3.png'), imageRel('r4', 'media/image4.png'),
    imageRel('r4', 'media/image5.png'),
  ], { r1: first, r2: first, r3: second, r4: second })
  await markWordCitationPictures(preview([[11, [a]], [12, [b]], [12, [c]], [13, [d]]]), wordCitationPicturePlan(prefix, rendered))
  assert.deepEqual([a.dataset, b.dataset, c.dataset, d.dataset], [{}, {}, {}, {}])
})

/**
 * 用途 构造浮动图脱离段落后的真实相邻节点关系。
 * 参数 paragraph、picture 为段尾书签的原段号及其前面的绘图。
 * 返回值 只包含同一正文区内相邻标记的版式替身。
 */
function detachedPreview(paragraph, picture) {
  const article = {}
  const drawing = { localName: 'div', parentElement: article, querySelectorAll: () => [picture] }
  const marker = { id: prefix + paragraph, parentElement: article, previousElementSibling: drawing,
    closest: name => name === 'article' ? article : null }
  return { querySelectorAll: selector => selector === 'section.docx > article img' ? [picture] : [marker] }
}

test('分页改写正文树后仍按事先登记的原段图片绑定', async () => {
  const diagram = img(first)
  const rendered = word([[11, ['r1']]], [imageRel('r1', 'media/image1.png')], { r1: first })
  const plan = wordCitationPicturePlan(prefix, rendered)
  rendered.documentPart.body.children[0].children.splice(0)
  await markWordCitationPictures(detachedPreview(11, diagram), plan)
  assert.deepEqual(diagram.dataset, { wordPictureParagraph: '11', wordPictureName: 'image1.png' })
})

test('同段书签前绘图仅在像素来源唯一且吻合时定位', async () => {
  const wrong = img(second)
  const shared = img(first)
  const relations = [imageRel('r1', 'media/image1.png'), imageRel('r2', 'media/alias.png')]
  const valid = word([[11, ['r1']]], relations, { r1: first })
  await markWordCitationPictures(detachedPreview(11, wrong), wordCitationPicturePlan(prefix, valid))

  const repeated = word([[10, ['r2']], [11, ['r1']]], relations, { r1: first, r2: first })
  await markWordCitationPictures(detachedPreview(11, shared), wordCitationPicturePlan(prefix, repeated))
  assert.deepEqual([wrong.dataset, shared.dataset], [{}, {}])
})
