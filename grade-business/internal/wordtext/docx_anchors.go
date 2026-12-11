package wordtext

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
)

type paragraphAnchor struct {
	offset    int
	paragraph int
	namespace string
	cell      CellPosition
}

// AnchoredDOCX 用途为在临时版式副本中为原文段落生成书签，保持原件不变。
// 参数 source、size 为已限量校验的原件归档和实际大小。
// 返回值 可用于浏览器版式的副本、文档书签前缀或提取错误。
func AnchoredDOCX(source io.ReaderAt, size int64) ([]byte, string, error) {
	return rewriteDOCX(source, size, func(part []byte) (string, []byte, error) {
		return anchorParagraphs(part)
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
// 参数 part 为版式副本的正文 XML。
// 返回值 稳定的版本前缀、带书签的 XML 或原件结构错误。
func anchorParagraphs(part []byte) (string, []byte, error) {
	digest := sha256.Sum256(part)
	prefix := fmt.Sprintf("filing_review_%x_", digest[:8])
	part, err := unwrapWordPreview(part)
	if err != nil {
		return "", nil, err
	}
	var anchors []paragraphAnchor
	used := make(map[string]bool)
	_, err = readParagraphs(part, nil, func(token xml.Token, state *paragraphReader, start, end int) {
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
				anchors = append(anchors, paragraphAnchor{start, len(state.paragraphs) + 1, node.Name.Space, state.cellPosition()})
			}
		}
	})
	if err != nil {
		return "", nil, err
	}
	return prefix, writeParagraphAnchors(part, prefix, anchors, used), nil
}

// writeParagraphAnchors 用途为保留正文与既有书签，只增加预览所需的标记。
// 参数 part、prefix、anchors、used 为原文、版本前缀、插入位置和原有标识。
// 返回值 带新增书签起止标记的正文 XML。
func writeParagraphAnchors(part []byte, prefix string, anchors []paragraphAnchor, used map[string]bool) []byte {
	var output bytes.Buffer
	previous, id := 0, 0
	markedCells := make(map[CellPosition]bool)
	for _, anchor := range anchors {
		output.Write(part[previous:anchor.offset])
		id = writeWordBookmark(&output, used, id, anchor.namespace, fmt.Sprint(prefix, anchor.paragraph))
		if cell := anchor.cell; cell.Table > 0 && !markedCells[cell] {
			name := fmt.Sprintf("%scell_%d_%d_%d", prefix, cell.Table, cell.Row, cell.Column)
			id = writeWordBookmark(&output, used, id, anchor.namespace, name)
			markedCells[cell] = true
		}
		previous = anchor.offset
	}
	output.Write(part[previous:])
	return output.Bytes()
}

// writeWordBookmark 用途 写入唯一标识的版式定位书签。
// 参数 output、used、id 为输出缓冲、已有标识和前一标识，namespace、name 为 Word 命名空间和书签名。
// 返回值 已写入的新书签标识。
func writeWordBookmark(output *bytes.Buffer, used map[string]bool, id int, namespace, name string) int {
	for id++; used[fmt.Sprint(id)]; id++ {
	}
	fmt.Fprintf(output, `<fr:bookmarkStart xmlns:fr="%s" fr:id="%d" fr:name="%s"/><fr:bookmarkEnd xmlns:fr="%s" fr:id="%d"/>`,
		namespace, id, name, namespace, id)
	return id
}
