export interface AuditBundleFile {
  name: string
  content: string
}

const crcTable = (() => {
  const table = new Uint32Array(256)
  for (let index = 0; index < 256; index++) {
    let value = index
    for (let bit = 0; bit < 8; bit++) value = value & 1 ? 0xedb88320 ^ (value >>> 1) : value >>> 1
    table[index] = value >>> 0
  }
  return table
})()

function crc32(data: Uint8Array) {
  let value = 0xffffffff
  for (const byte of data) value = crcTable[(value ^ byte) & 0xff]! ^ (value >>> 8)
  return (value ^ 0xffffffff) >>> 0
}

function u16(value: number) {
  return Uint8Array.of(value & 0xff, value >>> 8 & 0xff)
}

function u32(value: number) {
  return Uint8Array.of(value & 0xff, value >>> 8 & 0xff, value >>> 16 & 0xff, value >>> 24 & 0xff)
}

/**
 * 用途 将多个文本文件打包成浏览器可下载的标准 ZIP（store 方式，无外部依赖）。
 * 参数 files 为文件名和 UTF-8 文本内容。
 * 返回值 ZIP Blob；文件名按 UTF-8 标记写入。
 */
export function createAuditBundleZip(files: AuditBundleFile[]): Blob {
  const encoder = new TextEncoder()
  const localParts: Uint8Array[] = []
  const centralParts: Uint8Array[] = []
  let offset = 0

  for (const file of files) {
    const name = encoder.encode(file.name)
    const data = encoder.encode(file.content)
    const crc = crc32(data)
    const local = new Uint8Array(30 + name.length + data.length)
    let cursor = 0
    for (const chunk of [u32(0x04034b50), u16(20), u16(0x0800), u16(0), u16(0), u16(0),
      u32(crc), u32(data.length), u32(data.length), u16(name.length), u16(0)]) {
      local.set(chunk, cursor)
      cursor += chunk.length
    }
    local.set(name, cursor)
    local.set(data, cursor + name.length)
    localParts.push(local)

    const central = new Uint8Array(46 + name.length)
    cursor = 0
    for (const chunk of [u32(0x02014b50), u16(20), u16(20), u16(0x0800), u16(0), u16(0), u16(0),
      u32(crc), u32(data.length), u32(data.length), u16(name.length), u16(0), u16(0), u16(0), u16(0),
      u32(0), u32(offset)]) {
      central.set(chunk, cursor)
      cursor += chunk.length
    }
    central.set(name, cursor)
    centralParts.push(central)
    offset += local.length
  }

  const centralSize = centralParts.reduce((total, part) => total + part.length, 0)
  const end = new Uint8Array(22)
  end.set(u32(0x06054b50), 0)
  end.set(u16(0), 4)
  end.set(u16(0), 6)
  end.set(u16(files.length), 8)
  end.set(u16(files.length), 10)
  end.set(u32(centralSize), 12)
  end.set(u32(offset), 16)
  end.set(u16(0), 20)
  return new Blob([...localParts, ...centralParts, end] as BlobPart[], { type: 'application/zip' })
}
