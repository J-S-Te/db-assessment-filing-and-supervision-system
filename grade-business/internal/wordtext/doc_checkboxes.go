package wordtext

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

const (
	docChpxPageSize = 512
	docSymbolSprm   = 0x6a09
	docASCIISprm    = 0x4a4f
	docHighANSISprm = 0x4a51
)

type characterRun struct {
	start, end          int
	explicit            bool
	symbol              uint16
	asciiFont, ansiFont string
	hasPicture          bool
	pictureOffset       uint32
}

// glyph 用途 识别已知符号字体渲染的方框，保留普通文本的原始字符。
// 参数 code 为原始字符，offset、width 为该字符在正文流中的位置和字节数。
// 返回值 Unicode 方框字形，无法确认时为原始字符。
func (run characterRun) glyph(code uint16, offset, width int) uint16 {
	if run.explicit {
		if run.symbol != 0 && offset == run.start && run.end-run.start == width {
			return run.symbol
		}
		return code
	}
	font := run.ansiFont
	if code <= 0x7f {
		font = run.asciiFont
	}
	if char := checkboxGlyph(font, code); char != 0 {
		return uint16(char)
	}
	return code
}

// legacyCharacterRuns 用途 根据 MS-DOC 的字符属性定位方框和正文图片。
// 参数 document 为正文流，formats 为 PlcBteChpx，fontTable 为 SttbfFfn。
// 参数 includePictures 表示是否保留正文图片地址。
// 返回值 按正文流字节偏移排序的字符属性区间。
func legacyCharacterRuns(document, formats, fontTable []byte, includePictures bool) []characterRun {
	if len(formats) < 12 || (len(formats)-4)%8 != 0 {
		return nil
	}
	count := (len(formats) - 4) / 8
	if count > len(document)/docChpxPageSize {
		return nil
	}
	fonts := checkboxFonts(fontTable)
	if len(fonts) == 0 && !includePictures {
		return nil
	}
	positions := formats[:(count+1)*4]
	pages := formats[len(positions):]
	var runs []characterRun
	lastEnd := 0
	for i := range count {
		start := int(binary.LittleEndian.Uint32(positions[i*4:]))
		end := int(binary.LittleEndian.Uint32(positions[(i+1)*4:]))
		page := int(binary.LittleEndian.Uint32(pages[i*4:]) & 0x003fffff)
		if start < lastEnd || start >= end || end > len(document) || page >= len(document)/docChpxPageSize {
			continue
		}
		offset := page * docChpxPageSize
		runs = collectPageRuns(document[offset:offset+docChpxPageSize], start, end, fonts, includePictures, runs)
		if len(runs) > maxWordText {
			return nil
		}
		lastEnd = end
	}
	return runs
}

// checkboxFonts 用途 从主字体名恢复可识别的 Word 符号字体编号。
// 参数 table 为 Word 字体表中的 FFN 记录及头部。
// 返回值 支持识别方框字形的字体编号和名称。
func checkboxFonts(table []byte) map[uint16]string {
	if len(table) < 4 || binary.LittleEndian.Uint16(table[2:]) != 0 {
		return nil
	}
	count := binary.LittleEndian.Uint16(table)
	fonts := make(map[uint16]string)
	record := table[4:]
	for index := range count {
		if len(record) == 0 || int(record[0])+1 > len(record) {
			return nil
		}
		size := int(record[0]) + 1
		if size < 42 {
			return nil
		}
		var name []uint16
		terminated := false
		for i := 40; i+2 <= size; i += 2 {
			value := binary.LittleEndian.Uint16(record[i:])
			if value == 0 {
				terminated = true
				break
			}
			name = append(name, value)
		}
		if !terminated {
			return nil
		}
		font := strings.ToLower(string(utf16.Decode(name)))
		if font == "wingdings" || font == "wingdings 2" {
			fonts[index] = font
		}
		record = record[size:]
	}
	return fonts
}

// collectPageRuns 用途 从 CHPX 页提取带有明确符号字体或图片地址的正文区间。
// 参数 page 为字符属性页，start、end 为索引限定的正文区间，fonts 为字体名录，
// includePictures 表示是否跟踪图片，ranges 为当前已识别区间列表。
// 返回值 增补本页内有效区间的结果列表。
func collectPageRuns(page []byte, start, end int, fonts map[uint16]string,
	includePictures bool, ranges []characterRun,
) []characterRun {
	count := int(page[docChpxPageSize-1])
	if count < 1 || count > 101 {
		return ranges
	}
	positions := page[:(count+1)*4]
	if int(binary.LittleEndian.Uint32(positions)) != start ||
		int(binary.LittleEndian.Uint32(positions[count*4:])) != end {
		return ranges
	}
	runs := page[len(positions) : len(positions)+count]
	originalLength := len(ranges)
	for i, entry := range runs {
		from := int(binary.LittleEndian.Uint32(positions[i*4:]))
		to := int(binary.LittleEndian.Uint32(positions[(i+1)*4:]))
		if from < start || to > end || to <= from {
			return ranges[:originalLength]
		}
		offset := int(entry) * 2
		if offset < len(positions)+count || offset >= docChpxPageSize-1 {
			continue
		}
		limit := offset + 1 + int(page[offset])
		if limit > docChpxPageSize-1 {
			continue
		}
		run := characterProperties(page[offset+1:limit], fonts, includePictures)
		if run.symbol != 0 || run.asciiFont != "" || run.ansiFont != "" || run.hasPicture {
			run.start, run.end = from, to
			ranges = append(ranges, run)
		}
	}
	return ranges
}

// characterProperties 用途 按 Sprm 操作数边界读取符号、直接字体和图片地址。
// 参数 properties 为当前字符属性记录，fonts 为用于还原方框的字体名录。
// 参数 includePictures 表示是否检查正文图片属性。
// 返回值 该区间已确认的方框字形、符号字体或正文图片地址。
func characterProperties(properties []byte, fonts map[uint16]string, includePictures bool) characterRun {
	operandSizes := [...]int{1, 1, 2, 4, 2, 2, 0, 3}
	var result characterRun
	var picture pictureProperties
	for len(properties) != 0 {
		if len(properties) < 2 {
			return characterRun{}
		}
		opcode := binary.LittleEndian.Uint16(properties)
		properties = properties[2:]
		width := operandSizes[opcode>>13]
		if width == 0 && len(properties) != 0 {
			width = int(properties[0]) + 1
		}
		if width == 0 || width > len(properties) {
			return characterRun{}
		}
		switch opcode {
		case docSymbolSprm:
			font := fonts[binary.LittleEndian.Uint16(properties)]
			result.explicit = true
			result.symbol = uint16(checkboxGlyph(font, binary.LittleEndian.Uint16(properties[2:])))
		case docASCIISprm:
			result.asciiFont = fonts[binary.LittleEndian.Uint16(properties)]
		case docHighANSISprm:
			result.ansiFont = fonts[binary.LittleEndian.Uint16(properties)]
		default:
			if includePictures {
				picture.apply(opcode, properties[:width])
			}
		}
		properties = properties[width:]
	}
	result.pictureOffset = picture.offset
	result.hasPicture = picture.inline()
	return result
}

// checkboxGlyph 用途 把 Word 常用的旧式选择符号还原成普通文本字形。
// 参数 font 为符号字体名，code 为在该字体中保存的字符码。
// 返回值 对应的空框或勾选字形，无法确认时为零。
func checkboxGlyph(font string, code uint16) rune {
	font = strings.ToLower(font)
	// 2025 版备案表和既有转换预览中的这两种字形表示空选项。
	if font == "wingdings 2" && (code == 0x0030 || code == 0xf030) {
		return '□'
	}
	if code >= 0xf020 && code <= 0xf0ff {
		code -= 0xf000
	}
	switch {
	case font == "wingdings 2" && code == 0xa3, font == "wingdings" && code == 0x6f:
		return '□'
	case font == "wingdings 2" && code == 0x52, font == "wingdings" && code == 0xfe:
		return '☑'
	case font == "wingdings 2" && code == 0x50, font == "wingdings" && code == 0xfc:
		return '✓'
	default:
		return 0
	}
}
