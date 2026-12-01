package wordtext

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"path"
	"strings"
)

// Picture 指明正文段落所引用的实际内嵌媒体成员。
type Picture struct {
	Paragraph int
	Name      string
}

type pictureRelationship struct {
	ID         string `xml:"Id,attr"`
	Target     string `xml:"Target,attr"`
	Type       string `xml:"Type,attr"`
	TargetMode string `xml:"TargetMode,attr"`
}

// DOCXWithTablesAndPictures 用途为读取正文、表格和可定位的内嵌图像引用。
// 参数 source、size 为已授权的原件和真实字节大小。
// 返回值 原件段落、表格、图片引用、段落结构和解析错误。图片引用不含像素内容。
func DOCXWithTablesAndPictures(source io.ReaderAt, size int64) ([]string, []Table, []Picture, map[int]ParagraphStructure, error) {
	archive, err := zip.NewReader(source, size)
	if err != nil || len(archive.File) > 2000 {
		return nil, nil, nil, nil, ErrInvalid
	}
	part, err := readMain(archive.File)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	relations := pictureRelationships(archive)
	var tables tableReader
	var pictures []Picture
	structure := make(map[int]ParagraphStructure)
	paragraphs, err := readParagraphs(part, &tables, func(token xml.Token, state *paragraphReader, _, _ int) {
		if element, ok := token.(xml.StartElement); ok && state.paragraph > 0 && len(pictures) < maxParagraphs {
			recordParagraphStructure(structure, element, state)
			if name := relations[pictureRelationshipID(element)]; name != "" {
				pictures = append(pictures, Picture{len(state.paragraphs), name})
			}
		}
	})
	return paragraphs, tables.tables, pictures, structure, err
}

// pictureRelationshipID 用途为识别原件中的内嵌绘图和旧式 VML 图像。
// 参数 element 为正文中的单个 XML 元素。
// 返回值 对应的内部关系标识，外链或非图片元素为空。
func pictureRelationshipID(element xml.StartElement) string {
	var attribute string
	switch {
	case element.Name.Local == "blip" && (element.Name.Space == "http://schemas.openxmlformats.org/drawingml/2006/main" ||
		element.Name.Space == "http://purl.oclc.org/ooxml/drawingml/main"):
		attribute = "embed"
	case element.Name.Local == "imagedata" && element.Name.Space == "urn:schemas-microsoft-com:vml":
		attribute = "id"
	default:
		return ""
	}
	for _, attr := range element.Attr {
		if attr.Name.Local == attribute && (attr.Name.Space == "http://schemas.openxmlformats.org/officeDocument/2006/relationships" ||
			attr.Name.Space == "http://purl.oclc.org/ooxml/officeDocument/relationships") {
			return attr.Value
		}
	}
	return ""
}

// pictureRelationships 用途为把正文关系标识解析为同一归档内的实际媒体成员。
// 参数 archive 为已限量的 Word 归档目录。
// 返回值 仅指向唯一已存在内嵌媒体成员的关系表。
func pictureRelationships(archive *zip.Reader) map[string]string {
	const relPart = "word/_rels/document.xml.rels"
	const maxRelationships = 256 << 10
	members := make(map[string]int, len(archive.File))
	for _, entry := range archive.File {
		members[entry.Name]++
	}
	if members[relPart] != 1 {
		return nil
	}
	file, err := archive.Open(relPart)
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRelationships+1))
	if err != nil || len(data) > maxRelationships {
		return nil
	}
	var list struct {
		XMLName xml.Name              `xml:"http://schemas.openxmlformats.org/package/2006/relationships Relationships"`
		Items   []pictureRelationship `xml:"Relationship"`
	}
	if xml.Unmarshal(data, &list) != nil {
		return nil
	}
	return embeddedPictureRelationships(list.Items, members)
}

// embeddedPictureRelationships 用途为排除外部目标、重复标识及无实际媒体成员的引用。
// 参数 relations 和 members 为受限关系数据和归档成员计数。
// 返回值 图像关系标识到文件名的映射。
func embeddedPictureRelationships(relations []pictureRelationship, members map[string]int) map[string]string {
	seen := make(map[string]bool, len(relations))
	result := make(map[string]string)
	for _, item := range relations {
		if seen[item.ID] {
			delete(result, item.ID)
			continue
		}
		seen[item.ID] = true
		if item.ID == "" || item.TargetMode != "" && item.TargetMode != "Internal" || !strings.HasSuffix(item.Type, "/image") {
			continue
		}
		name := path.Base(item.Target)
		member := "word/media/" + name
		if members[member] == 1 && (item.Target == "media/"+name || item.Target == "/"+member) {
			result[item.ID] = name
		}
	}
	return result
}
