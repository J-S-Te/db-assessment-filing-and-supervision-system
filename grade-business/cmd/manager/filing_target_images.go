package main

import (
	"io"
	"slices"

	"grade-business/internal/filingaudit"
)

// readTargetVisionImages 用途 在预提取期间将特定的可见整图绑定到其真实 Word 段落。
// 参数 doc、source、size 为唯一材料范围及解析时打开的 DOCX。
// 返回值 同一证明栏中全部可读云证明页，或用于判断拓扑图歧义的最多两张候选图。
func readTargetVisionImages(doc filingaudit.Document, source io.ReaderAt, size int64) []filingaudit.Image {
	var images []filingaudit.Image
	for _, line := range doc.Lines {
		for _, name := range line.WordImages {
			image, ok := readTargetVisionImage(doc, line, name, source, size)
			if ok {
				images = append(images, image)
			}
			if len(images) == 2 && doc.Kind == "classification_report" {
				return images
			}
		}
	}
	return images
}

// readTargetVisionImage 用途 只从报告拓扑段和备案表表四云证明栏读取可唯一确认的媒体。
// 参数 doc、line、name、source、size 为目标材料、真实行、图像关系及同版 Word 字节。
// 返回值 原图及当前真实段落的归属，普通附件和未渲染图像不作为候选。
func readTargetVisionImage(doc filingaudit.Document, line filingaudit.Line, name string,
	source io.ReaderAt, size int64,
) (filingaudit.Image, bool) {
	rule, tech := "", ""
	switch {
	case doc.Kind == "classification_report" && slices.Contains(line.TopologyImages, name) &&
		filingaudit.FilingTopologyImageLocation(doc.Lines, name) == line.Location:
		rule = "assets"
	case doc.Kind == "filing_form" &&
		(line.CertificateTechnology == "cloud" || line.CertificateTechnology == "bigdata") &&
		line.CertificateSlot != "" && slices.Contains(line.CertificateImages, name):
		rule, tech = "filing_certificate", line.CertificateTechnology
	default:
		// 通用角色路由：不依赖静态 vision_regions，按图片相邻标题判断。
		rule, tech = filingaudit.InferImageRole(doc, line)
	}
	if rule == "" || line.Location == "" {
		return filingaudit.Image{}, false
	}
	image, ok := filingaudit.FilingWordImage(source, size, name)
	if ok {
		image.RuleID, image.CertificateTechnology, image.Topology = rule, tech, rule == "assets"
		image.Location = line.Location + " · " + image.Location
	}
	return image, ok
}
