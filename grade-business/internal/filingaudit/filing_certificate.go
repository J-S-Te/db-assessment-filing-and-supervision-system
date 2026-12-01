package filingaudit

import "regexp"

const filingCheckboxRule = "核对备案表的实际选中标记。☑、☒、✓、✔、√表示对应选项被选中，□、☐表示空框。" +
	"按所在栏位和符号后紧邻的选项判断，保留原始引文。普通括号、仅有选项文字或图像不可辨时写明选中状态待核实。"

const filingCertificateRule = "表四相应的备案证明栏内嵌图片、或可对应的独立文件，都可作为已提供证明的依据。" +
	"原件结构已定位到内嵌图片时按已附图处理，附件名称留空无需补填。" +
	"图像内容、清晰度及与所用平台的归属单独核对。摘录未显示图片时按原件结构和可用图像核验，文字占位本身不足以判缺件。"

const certificateImageKind = "embedded_certificate_image_"

var checkedTechnologyOption = regexp.MustCompile(`[☑☒✓✔√]\s*([是否])`)
var filingTechnologyLabel = regexp.MustCompile(
	`^(?:0?1\s*)?(是否采用云计算技术|是否采用云计算场景|是否采用云计算|是否采用大数据技术|是否采用大数据场景|是否采用大数据)(?:[：:\s　]+|$)`)

// technologyChoice 用途 读取表四两选一的实际勾选以及明确填写的文字答复。
// 参数 text 为对应技术采用栏原文。
// 返回值 yes、no 或无法确认时的空值。
func technologyChoice(text string) string {
	matches := checkedTechnologyOption.FindAllStringSubmatch(text, 2)
	if len(matches) == 0 {
		return yesNo(text)
	}
	if len(matches) != 1 {
		return ""
	}
	return yesNo(matches[0][1])
}

// certificateImageEvidence 用途 找出表四指定技术栏中原件已确认内嵌的图片。
// 参数 doc 为保留结构证据的原件，technology 为 cloud、bigdata 或两类皆取的空值。
// 返回值 带图片段落位置的证据，图像内容和平台对应需另行核对。
func certificateImageEvidence(doc Document, technology string) []Evidence {
	if doc.Kind != form {
		return nil
	}
	var refs []Evidence
	for _, line := range doc.Lines {
		tech := line.CertificateTechnology
		if (tech != "cloud" && tech != "bigdata") || (technology != "" && tech != technology) ||
			line.Location == "" || line.CertificateSlot == "" {
			continue
		}
		label := "云平台的备案证明"
		if tech == "bigdata" {
			label = "大数据平台的备案证明"
		}
		refs = append(refs, Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			Location: line.Location, Quote: label + "栏已附内嵌图片。", Kind: certificateImageKind + tech})
	}
	return refs
}

// certificateSlotLocation 用途 查找图片所在证明栏的原件标题位置。
// 参数 doc、imageLocation、technology 为原件、图片位置及证明类别。
// 返回值 实际证明栏标题位置，找不到时为空。
func certificateSlotLocation(doc Document, imageLocation, technology string) string {
	for _, line := range doc.Lines {
		if line.Location == imageLocation && line.CertificateTechnology == technology {
			return line.CertificateSlot
		}
	}
	return ""
}
