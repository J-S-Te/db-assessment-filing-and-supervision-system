package wordtext

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
)

const (
	docPictureLocationSprm = 0x6a03
	docSpecialCharSprm     = 0x0855
	docBinaryDataSprm      = 0x0806
	docOLE2Sprm            = 0x080a
	docEmbeddedObjectSprm  = 0x0856
	docDeletedTextSprm     = 0x0800
	docHiddenTextSprm      = 0x083c

	picfHeaderSize    = 68
	picfShape         = 0x0064
	officeArtShape    = 0xf004
	officeArtShapeDef = 0xf00a
	officeArtBlipBox  = 0xf007
)

type pictureProperties struct {
	offset                               uint32
	hasOffset, special                   bool
	binaryData, ole, object, hidden, cut bool
}

// apply 用途 收集字符属性中用于识别正文图片及排除非图片对象的标记。
// 参数 opcode 为已解析的 Sprm 编号，operand 为格式已校验的操作数。
// 返回值 无。
func (p *pictureProperties) apply(opcode uint16, operand []byte) {
	switch opcode {
	case docPictureLocationSprm:
		p.offset = binary.LittleEndian.Uint32(operand)
		p.hasOffset = true
	case docSpecialCharSprm:
		p.special = operand[0] == 1
	case docBinaryDataSprm:
		p.binaryData = operand[0] != 0
	case docOLE2Sprm:
		p.ole = operand[0] != 0
	case docEmbeddedObjectSprm:
		p.object = operand[0] != 0
	case docDeletedTextSprm:
		p.cut = operand[0] != 0
	case docHiddenTextSprm:
		p.hidden = operand[0] != 0
	}
}

// inline 用途 确定字符属性是否能指向可见的嵌入式图片。
// 参数 无。
// 返回值 是特殊字符且具备正文图片地址并无排除标记时为真。
func (p pictureProperties) inline() bool {
	return p.special && p.hasOffset && !p.binaryData && !p.ole && !p.object && !p.hidden && !p.cut
}

type legacyPictureAnchor struct {
	paragraph int
	offset    uint32
}

type officeArtRecord struct {
	kind, instance uint16
	version        uint16
	payload        []byte
}

// embeddedLegacyPictures 用途 按正文原件段号整理已确认内嵌的图片，按需读取有界字节。
// 参数 data 为附件 Data 流，anchors 为正文图片锚点，includeData 控制是否提取图片数据。
// 返回值 具有可信正文段号及可选图像字节的内嵌图片。
func embeddedLegacyPictures(data []byte, anchors []legacyPictureAnchor, includeData bool) []EmbeddedPicture {
	const pictureBudget = 8 << 20
	cache := make(map[uint32]EmbeddedPicture)
	seen := make(map[legacyPictureAnchor]bool)
	remaining := pictureBudget
	var result []EmbeddedPicture
	for _, anchor := range anchors {
		if seen[anchor] {
			continue
		}
		seen[anchor] = true
		picture, exists := cache[anchor.offset]
		if !exists {
			mime, raw := legacyInlineBlip(data, anchor.offset)
			picture.MIME = mime
			if includeData && len(raw) <= remaining {
				picture.Data = readableLegacyImage(mime, raw)
			}
			cache[anchor.offset] = picture
		}
		if picture.MIME == "" {
			continue
		}
		if len(picture.Data) > remaining {
			picture.Data = nil
		}
		remaining -= len(picture.Data)
		picture.Paragraph = anchor.paragraph
		result = append(result, picture)
	}
	return result
}

// legacyInlineBlip 用途 从合法 PICF 内读取实际嵌入正文图片形状的 OfficeArt 图像。
// 参数 data 为附件 Data 流，offset 为正文锚点给出的 PICF 偏移。
// 返回值 已确认嵌入的图像类型和可用的原始栅格字节，无有效记录时为空。
func legacyInlineBlip(data []byte, offset uint32) (string, []byte) {
	if uint64(offset)+picfHeaderSize > uint64(len(data)) {
		return "", nil
	}
	picf := data[offset:]
	size := int(binary.LittleEndian.Uint32(picf))
	if size <= picfHeaderSize || size > len(picf) ||
		binary.LittleEndian.Uint16(picf[4:]) != picfHeaderSize ||
		binary.LittleEndian.Uint16(picf[6:]) != picfShape {
		return "", nil
	}
	shape, rest, ok := readOfficeArtRecord(picf[picfHeaderSize:size])
	if !ok || shape.kind != officeArtShape || shape.version != 0x0f || !visiblePictureShape(shape.payload) {
		return "", nil
	}
	for len(rest) > 0 {
		record, next, valid := readOfficeArtRecord(rest)
		if !valid {
			return "", nil
		}
		if mime, raw := inlineBlipRecord(record); mime != "" {
			return mime, raw
		}
		rest = next
	}
	return "", nil
}

// visiblePictureShape 用途 核对内嵌形状的直接记录，排除已删除图形和 OLE 对象。
// 参数 records 为 OfficeArtSpContainer 中有界的子记录。
// 返回值 存在可见非 OLE 形状时为真。
func visiblePictureShape(records []byte) bool {
	for len(records) > 0 {
		record, rest, ok := readOfficeArtRecord(records)
		if !ok {
			return false
		}
		if record.kind == officeArtShapeDef {
			const deletedOrOLE = 1<<3 | 1<<4
			return record.version == 2 && len(record.payload) == 8 &&
				binary.LittleEndian.Uint32(record.payload[4:])&deletedOrOLE == 0
		}
		records = rest
	}
	return false
}

// inlineBlipRecord 用途 解析直接嵌入或随文件图像条目一起嵌入的 OfficeArt 图像。
// 参数 record 为通过记录边界校验的 OfficeArt 记录。
// 返回值 图像媒体类型和匹配的栅格字节，外部或无效记录为空。
func inlineBlipRecord(record officeArtRecord) (string, []byte) {
	if record.kind == officeArtBlipBox {
		const storeHeader = 36
		if record.version != 2 || len(record.payload) < storeHeader {
			return "", nil
		}
		nameSize := int(record.payload[33])
		size := int(binary.LittleEndian.Uint32(record.payload[20:]))
		start := storeHeader + nameSize
		if nameSize%2 != 0 || start > len(record.payload) || size < 8 || size > len(record.payload)-start {
			return "", nil
		}
		var ok bool
		var unused []byte
		record, unused, ok = readOfficeArtRecord(record.payload[start : start+size])
		if !ok || len(unused) != 0 {
			return "", nil
		}
	}
	return blipImage(record)
}

// readOfficeArtRecord 用途 按 OfficeArt 记录格式拆分有界记录及其后续字节。
// 参数 data 为当前记录开始的原始区间。
// 返回值 记录、剩余区间及长度有效标记。
func readOfficeArtRecord(data []byte) (officeArtRecord, []byte, bool) {
	if len(data) < 8 {
		return officeArtRecord{}, nil, false
	}
	size := int(binary.LittleEndian.Uint32(data[4:]))
	if size < 0 || size > len(data)-8 {
		return officeArtRecord{}, nil, false
	}
	flags := binary.LittleEndian.Uint16(data)
	return officeArtRecord{binary.LittleEndian.Uint16(data[2:]), flags >> 4, flags & 0x0f, data[8 : 8+size]},
		data[8+size:], true
}

// blipImage 用途 识别有效图像种类并定位 JPEG、PNG 的原始图像字节。
// 参数 record 为已完成边界检验的图像记录。
// 返回值 能确认的媒体类型及 JPEG、PNG 的原始字节。
func blipImage(record officeArtRecord) (string, []byte) {
	if record.version != 0 {
		return "", nil
	}
	mime, start := blipLayout(record.kind, record.instance)
	if mime == "" || start >= len(record.payload) {
		return "", nil
	}
	raw := record.payload[start:]
	switch mime {
	case "image/png":
		if bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
			return mime, raw
		}
	case "image/jpeg":
		if bytes.HasPrefix(raw, []byte{0xff, 0xd8, 0xff}) {
			return mime, raw
		}
	default:
		return mime, nil
	}
	return "", nil
}

// blipLayout 用途 根据 MS-ODRAW 图像类型和 UID 变体取得实际媒体区间的起点。
// 参数 kind 为 OfficeArt record type，instance 为图像变体。
// 返回值 图像媒体类型及跳过图像头的字节数，未知变体为空。
func blipLayout(kind, instance uint16) (string, int) {
	var mime string
	var first uint16
	start := 17
	switch kind {
	case 0xf01a:
		mime, first, start = "image/emf", 0x3d4, 50
	case 0xf01b:
		mime, first, start = "image/wmf", 0x216, 50
	case 0xf01c:
		mime, first, start = "image/x-pict", 0x542, 50
	case 0xf01d, 0xf02a:
		mime, first = "image/jpeg", 0x46a
		if instance == 0x6e2 || instance == 0x6e3 {
			first = 0x6e2
		}
	case 0xf01e:
		mime, first = "image/png", 0x6e0
	case 0xf01f:
		mime, first = "image/bmp", 0x7a8
	case 0xf029:
		mime, first = "image/tiff", 0x6e4
	}
	if instance == first+1 {
		return mime, start + 16
	}
	if instance == first {
		return mime, start
	}
	return "", 0
}

// readableLegacyImage 用途 校验准备送审的原始栅格类型、大小及尺寸。
// 参数 mime 为图像记录声明类型，raw 为对应的原始字节。
// 返回值 可独立读取的有界 JPEG 或 PNG，不能送审时为空。
func readableLegacyImage(mime string, raw []byte) []byte {
	const limit = 2 << 20
	if len(raw) == 0 || len(raw) > limit || (mime != "image/png" && mime != "image/jpeg") {
		return nil
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || "image/"+format != mime || config.Width < 1 || config.Height < 1 ||
		config.Width > 5000 || config.Height > 5000 {
		return nil
	}
	return bytes.Clone(raw)
}
