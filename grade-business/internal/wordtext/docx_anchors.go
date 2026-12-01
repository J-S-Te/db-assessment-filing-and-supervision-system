package wordtext

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type paragraphAnchor struct {
	offset    int
	paragraph int
	namespace string
}

// AnchoredDOCX 用途为在临时版式副本中为原文段落生成书签，保持原件不变。
// 参数 source、size 为已限量校验的原件归档和实际大小。
// 返回值 可用于浏览器版式的副本、文档书签前缀或提取错误。
func AnchoredDOCX(source io.ReaderAt, size int64) ([]byte, string, error) {
	return rewriteDOCX(source, size, func(part []byte) (string, []byte, error) {
		return anchorParagraphs(part, nil)
	})
}

// LegacyDOCXPreview 用途 规范转换版式中的旧式勾选符号，并写入可确认的原段号。
// 参数 source、size 为已校验的 DOCX 副本，original 为 DOC 按原顺序提取的正文。
// 返回值 转换预览及书签前缀。无法确认段号时只返回版式。
func LegacyDOCXPreview(source io.ReaderAt, size int64, original []string) ([]byte, string, error) {
	return rewriteDOCX(source, size, func(part []byte) (string, []byte, error) {
		part, err := normalizeLegacyCheckboxRuns(part)
		if err != nil {
			return "", nil, err
		}
		if original == nil {
			return "", part, nil
		}
		prefix, anchored, err := anchorParagraphs(part, original)
		if err != nil {
			return "", part, nil
		}
		return prefix, anchored, nil
	})
}

// rewriteDOCX 用途 处理正文 XML 后原样复制其余 ZIP 部件。
// 参数 source、size 为待处理的 DOCX，rewrite 为正文处理函数。
// 返回值 预览副本、可用的定位前缀或解析错误。
func rewriteDOCX(source io.ReaderAt, size int64, rewrite func([]byte) (string, []byte, error)) ([]byte, string, error) {
	archive, err := zip.NewReader(source, size)
	if err != nil || len(archive.File) > 2000 {
		return nil, "", ErrInvalid
	}
	part, err := readMain(archive.File)
	if err != nil {
		return nil, "", err
	}
	prefix, marked, err := rewrite(part)
	if err != nil {
		return nil, "", err
	}
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for _, entry := range archive.File {
		if entry.Name != mainPart {
			if err := writer.Copy(entry); err != nil {
				return nil, "", err
			}
			continue
		}
		dest, err := writer.Create(mainPart)
		if err != nil {
			return nil, "", err
		}
		if _, err := dest.Write(marked); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return output.Bytes(), prefix, nil
}

// anchorParagraphs 用途为按提取器的段序插入不占版面的零长度书签。
// 参数 part 为版式副本的正文 XML，original 为可选的旧版原文段落。
// 返回值 稳定的版本前缀、带书签的 XML 或原件结构错误。
func anchorParagraphs(part []byte, original []string) (string, []byte, error) {
	digest := sha256.Sum256(part)
	prefix := fmt.Sprintf("filing_review_%x_", digest[:8])
	var anchors []paragraphAnchor
	used := make(map[string]bool)
	paragraphs, err := readParagraphs(part, nil, func(token xml.Token, state *paragraphReader, start, end int) {
		switch node := token.(type) {
		case xml.StartElement:
			if isWordName(node.Name) && (node.Name.Local == "bookmarkStart" || node.Name.Local == "bookmarkEnd") {
				for _, attr := range node.Attr {
					if isWordName(attr.Name) && attr.Name.Local == "id" {
						used[attr.Value] = true
					}
				}
			}
		case xml.EndElement:
			if state.paragraph != 0 && len(state.stack) == state.paragraph && end > start {
				anchors = append(anchors, paragraphAnchor{start, len(state.paragraphs) + 1, node.Name.Space})
			}
		}
	})
	if err != nil {
		return "", nil, err
	}
	if original != nil {
		numbers, err := legacyAnchorNumbers(original, paragraphs)
		if err != nil {
			return "", nil, err
		}
		matched := anchors[:0]
		for _, anchor := range anchors {
			anchor.paragraph = numbers[anchor.paragraph-1]
			if anchor.paragraph != 0 {
				matched = append(matched, anchor)
			}
		}
		anchors = matched
	}
	return prefix, writeParagraphAnchors(part, prefix, anchors, used), nil
}

// legacyAnchorNumbers 用途 核对全部非空段落的相同顺序并映射 DOC 原段号。
// 参数 original 和 converted 分别为 DOC 与转换后 DOCX 按原始段号提取的文字。
// 返回值 每个 DOCX 段落对应的 DOC 原段号，遇到文字或顺序变化时返回错误。
func legacyAnchorNumbers(original, converted []string) ([]int, error) {
	numbers := make([]int, len(converted))
	next := 0
	for i, paragraph := range original {
		paragraph = strings.Join(strings.Fields(paragraph), "")
		if paragraph == "" {
			continue
		}
		for next < len(converted) && strings.TrimSpace(converted[next]) == "" {
			next++
		}
		if next == len(converted) {
			return nil, ErrInvalid
		}
		if legacyAnchorTextMatches(paragraph, converted[next]) {
			numbers[next] = i + 1
		} else if strings.Join(strings.Fields(converted[next]), "") != paragraph+paragraph {
			return nil, ErrInvalid
		}
		// 某些转换器同时导出浮动文本框及其备选内容。重复段不生成书签。
		next++
	}
	for _, paragraph := range converted[next:] {
		if strings.TrimSpace(paragraph) != "" {
			return nil, ErrInvalid
		}
	}
	return numbers, nil
}

// legacyAnchorTextMatches 用途 比较版式转换前后的段落文字和已识别的旧版符号占位。
// 参数 original 为去空白的 DOC 原段，converted 为 DOCX 中的对应候选段。
// 返回值 全部字符相符时为真。
func legacyAnchorTextMatches(original, converted string) bool {
	source := []rune(original)
	target := []rune(strings.Join(strings.Fields(converted), ""))
	if len(source) != len(target) {
		return false
	}
	for i, char := range target {
		// 旧 DOC 文字流可留下 ASCII 占位。仅在转换文件明确为勾选框的位置兼容它。
		if source[i] == char ||
			char == '□' && strings.ContainsRune("(0£☐\uf030\uf0a3", source[i]) ||
			char == '☑' && strings.ContainsRune("(R\uf052", source[i]) {
			continue
		}
		return false
	}
	return true
}

// writeParagraphAnchors 用途为保留正文与既有书签，只增加预览所需的标记。
// 参数 part、prefix、anchors、used 为原文、版本前缀、插入位置和原有标识。
// 返回值 带新增书签起止标记的正文 XML。
func writeParagraphAnchors(part []byte, prefix string, anchors []paragraphAnchor, used map[string]bool) []byte {
	var output bytes.Buffer
	previous, id := 0, 0
	for _, anchor := range anchors {
		output.Write(part[previous:anchor.offset])
		for id++; used[fmt.Sprint(id)]; id++ {
		}
		fmt.Fprintf(&output, `<fr:bookmarkStart xmlns:fr="%s" fr:id="%d" fr:name="%s%d"/><fr:bookmarkEnd xmlns:fr="%s" fr:id="%d"/>`,
			anchor.namespace, id, prefix, anchor.paragraph, anchor.namespace, id)
		previous = anchor.offset
	}
	output.Write(part[previous:])
	return output.Bytes()
}
