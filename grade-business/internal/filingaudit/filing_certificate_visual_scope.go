package filingaudit

import "slices"

const certificateVisualScopeVersion = "certificate-visual-form-four-scope-v2"

// filingCertificateVisualTarget 用途 识别已获批准并绑定表四技术类别的备案证明裁切。
// 参数 image 为当前原件的候选图像区域。
// 返回值 仅对明确归属云计算或大数据证明的批准区域返回真。
func filingCertificateVisualTarget(image Image) bool {
	return image.Approved && image.RuleID == "filing_certificate" &&
		(image.CertificateTechnology == "cloud" || image.CertificateTechnology == "bigdata")
}

// filingCertificateVisualNotApplicable 用途 判断已批准的证明图是否可按同张表四的实填采用状态跳过。
// 参数 doc、image 为当前备案表范围和该范围的批准证明图像。
// 返回值 原件唯一定位到实际证明栏，且同张表四对该技术明确选择否时为真。
func filingCertificateVisualNotApplicable(doc Document, image Image) bool {
	if doc.Kind != form || !filingCertificateVisualTarget(image) || image.Location == "" {
		return false
	}
	position := -1
	for i, line := range doc.Lines {
		if line.CertificateTechnology != image.CertificateTechnology || line.CertificateSlot == "" ||
			!visualLocationIncludes(line.Location, image.Location) {
			continue
		}
		if position != -1 {
			return false
		}
		position = i
	}
	if position < 0 {
		return false
	}
	return filingCertificateSlotNotApplicable(doc, proofSectionsFor(doc), position)
}

// filingCertificateSlotNotApplicable 用途 用同一张表四的明确采用栏核对已定位的原件证明栏。
// 参数 doc、sections、position 为当前备案表、原件段落归属及附图所在行。
// 返回值 同一表四的唯一明确答案为否时为真，重复、错位和缺证时保留审核。
func filingCertificateSlotNotApplicable(doc Document, sections []string, position int) bool {
	proof := doc.Lines[position]
	if sections[position] != "form4" || proof.CertificateSlot == "" {
		return false
	}
	start, end := position, position+1
	for start > 0 && sections[start-1] == "form4" {
		start--
	}
	for end < len(sections) && sections[end] == "form4" {
		end++
	}
	slot := slices.IndexFunc(doc.Lines[start:end], func(line Line) bool {
		return line.Location == proof.CertificateSlot
	})
	if slot < 0 {
		return false
	}
	title := doc.Lines[start+slot]
	table := filingCertificateTable(title)
	if other := filingCertificateTable(proof); other != 0 && table != other {
		return false
	}
	var confirmed bool
	for i := start; i < end; i++ {
		if table != 0 && filingCertificateTable(doc.Lines[i]) != table {
			continue
		}
		field, found := filingTechnologyFieldAt(doc, i, proof.CertificateTechnology)
		if !found {
			continue
		}
		if confirmed || technologyChoice(field.text) != "no" {
			return false
		}
		confirmed = true
	}
	return confirmed
}

// filingCertificateTable 用途 读取证明或采用栏的原始 Word 物理表格序号。
// 参数 line 为带原件版式的段落。
// 返回值 物理表格序号，无可用结构时为零。
func filingCertificateTable(line Line) int {
	if line.Structure == nil {
		return 0
	}
	return line.Structure.Table
}
