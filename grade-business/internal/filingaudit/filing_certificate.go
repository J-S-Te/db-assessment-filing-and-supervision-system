package filingaudit

import (
	"regexp"
	"slices"
)

const filingCheckboxRule = "核对备案表的实际选中标记。☑、☒、✓、✔、√表示对应选项被选中，□、☐表示空框。" +
	"按所在栏位和符号后紧邻的选项判断，保留原始引文。普通括号、仅有选项文字或图像不可辨时写明选中状态待核实。"

const filingCertificateRule = "表四相应的备案证明栏内嵌图片、或可对应的独立文件，都可作为已提供证明的依据。" +
	"原件结构已定位到内嵌图片时按已附图处理，附件名称留空无需补填。" +
	"核对可读图像的备案编号、平台名称和等级。已附图但图中关键信息模糊、无法读取或没有可用图像观察时，写明已附图并提示人工复核图中内容。"

const filingUnusedBigDataRule = "表四「是否采用大数据技术」明确勾选否时，跳过大数据专属的系统组成、出境、平台信息和证明审核。跳过项无须输出为问题或待核项，云计算及实际承载数据另按适用规则审核。"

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
	if slices.ContainsFunc(refs, func(ref Evidence) bool {
		return ref.Kind == certificateImageKind+"bigdata"
	}) && hasFilingTechnologyChoice(doc, "bigdata", "no") {
		refs = slices.DeleteFunc(refs, func(ref Evidence) bool { return ref.Kind == certificateImageKind+"bigdata" })
	}
	return refs
}

// hasFilingTechnologyChoice 用途 按实际采用栏确认同份备案表是否选择给定选项。
// 参数 doc、technology、choice 为备案表、技术类别及 yes 或 no。
// 返回值 实际选项唯一且一致时为真。
func hasFilingTechnologyChoice(doc Document, technology, choice string) bool {
	if doc.Kind != form {
		return false
	}
	options, _ := valuesFor(collect([]Document{doc})[form][technology], technologyChoice)
	return slices.Equal(options, []string{choice})
}

// FilingCertificateImageLocation 用途 关联已批准媒体名和表四实际包含该图的备案证明栏。
// 参数 lines、name 为同一原件的解析段落及已批准的媒体文件名。
// 返回值 技术类别和原文段落。无法唯一对应时为空。
func FilingCertificateImageLocation(lines []Line, name string) (string, string) {
	var technology, location string
	for _, line := range lines {
		if !slices.Contains(line.CertificateImages, name) {
			continue
		}
		if location != "" {
			return "", ""
		}
		technology, location = line.CertificateTechnology, line.Location
	}
	return technology, location
}

// certificateImageTechnology 用途 从批准证明栏区域的图像定位恢复观察所属技术。
// 参数 doc、location 为当前原件及图像裁切坐标。
// 返回值 对应的技术标识，无匹配时为空。
func certificateImageTechnology(doc Document, location string) string {
	for _, image := range doc.Images {
		if image.Approved && image.Location == location {
			return image.CertificateTechnology
		}
	}
	return ""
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
