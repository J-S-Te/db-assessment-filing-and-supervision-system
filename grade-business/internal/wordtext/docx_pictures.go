package wordtext

import (
	"archive/zip"
	"encoding/xml"
	"image"
	_ "image/gif"
	"io"
	"path"
	"strings"
)

// Picture 指明正文段落所引用的内嵌媒体成员及本地核验状态。
type Picture struct {
	Paragraph     int
	Name          string
	VerifiedImage bool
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
				pictures = append(pictures, Picture{
					Paragraph: len(state.paragraphs), Name: name, VerifiedImage: pictureInBodyDrawing(state, element.Name),
				})
			}
		}
	})
	verifyDOCXPicturePayloads(archive.File, pictures)
	return paragraphs, tables.tables, pictures, structure, err
}

// pictureInBodyDrawing 用途 核对已引用的媒体是否显示在正文绘图中。
// 参数 state、node 为正文解析位置和图片元素。
// 返回值 可作为正文附图证据候选时为真。
func pictureInBodyDrawing(state *paragraphReader, node xml.Name) bool {
	if state.checkboxes.hidesSavedValue() || insideRemovedDOCXRun(state.stack) {
		return false
	}
	var picture bool
	for i := len(state.stack) - 2; i >= state.body; i-- {
		parent := state.stack[i]
		if !isWordName(parent) {
			continue
		}
		if parent.Local == "object" {
			return false
		}
		if node.Local == "blip" && parent.Local == "drawing" ||
			node.Local == "imagedata" && parent.Local == "pict" {
			picture = true
		}
	}
	return picture
}

// verifyDOCXPicturePayloads 用途 对正文绘图引用做有界的本地图像头校验。
// 参数 entries 为同一归档的成员，pictures 为已定位的正文图像引用。
// 返回值 无，只标记已核实是媒体文件的引用，原有拓扑定位仍使用关系信息。
func verifyDOCXPicturePayloads(entries []*zip.File, pictures []Picture) {
	const maxCheckedImages = 64
	names := make(map[string]*zip.File)
	for _, entry := range entries {
		dir, name := path.Split(entry.Name)
		if dir == "word/media/" && name != "" {
			names[name] = entry
		}
	}
	checked := make(map[string]bool)
	for i := range pictures {
		if !pictures[i].VerifiedImage {
			continue
		}
		name := pictures[i].Name
		verified, seen := checked[name]
		if !seen && len(checked) < maxCheckedImages {
			verified = hasDOCXImageHeader(names[name])
			checked[name] = verified
		}
		pictures[i].VerifiedImage = verified
	}
}

// hasDOCXImageHeader 用途 通过有界媒体头确认成员是可识别的栅格图像。
// 参数 file 为关系指向的同一归档成员。
// 返回值 原件图片尺寸及媒体头有效时为真。
func hasDOCXImageHeader(file *zip.File) bool {
	if file == nil || file.UncompressedSize64 == 0 || file.FileInfo().IsDir() {
		return false
	}
	reader, err := file.Open()
	if err != nil {
		return false
	}
	defer reader.Close()
	config, _, err := image.DecodeConfig(io.LimitReader(reader, 256<<10))
	return err == nil && config.Width > 0 && config.Height > 0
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
