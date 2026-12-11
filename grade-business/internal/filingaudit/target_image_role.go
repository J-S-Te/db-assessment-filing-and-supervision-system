package filingaudit

import "strings"

// InferImageRole 用途 依据图片所在文档位置和相邻段落标题推断视觉角色。
// 参数 doc、line 为图片所属材料和真实段落；返回值不含任何单位或地区特例。
func InferImageRole(doc Document, line Line) (rule, technology string) {
	if doc.Kind == report {
		for _, text := range nearbyImageText(doc.Lines, line.Location, 4) {
			if containsOne(text, []string{"拓扑", "网络结构", "架构图", "网络拓扑", "拓扑结构"}) {
				return "assets", ""
			}
		}
	}
	if doc.Kind != form {
		return "", ""
	}
	technology = line.CertificateTechnology
	if technology == "" {
		technology = "cloud"
		for _, text := range nearbyImageText(doc.Lines, line.Location, 4) {
			if strings.Contains(text, "大数据") {
				technology = "bigdata"
			}
		}
	}
	if line.CertificateSlot != "" {
		return "filing_certificate", technology
	}
	// 表四证明栏在部分转档 DOCX 中只剩物理表行号，没有证书槽标签。
	if line.FormRow != nil && line.FormRow.Table == 4 && certificateRowText(line) {
		return "filing_certificate", technology
	}
	for _, text := range nearbyImageText(doc.Lines, line.Location, 4) {
		if containsOne(text, []string{"备案证明", "证明文件", "平台证明", "备案号", "备案编号"}) {
			return "filing_certificate", technology
		}
	}
	return "", ""
}

func certificateRowText(line Line) bool {
	if line.CertificateSlot != "" {
		return true
	}
	if line.FormRow == nil {
		return false
	}
	for _, cell := range line.FormRow.Cells {
		if containsOne(fieldText(cell.Text), []string{"备案证明", "证明文件", "云平台", "大数据平台", "平台名称", "备案编号"}) {
			return true
		}
	}
	return false
}

func nearbyImageText(lines []Line, location string, distance int) []string {
	index := -1
	for i, line := range lines {
		if line.Location == location {
			index = i
			break
		}
	}
	if index < 0 {
		return nil
	}
	var out []string
	for i := max(0, index-distance); i <= min(len(lines)-1, index+distance); i++ {
		if text := strings.TrimSpace(fieldText(lines[i].Text)); text != "" {
			out = append(out, text)
		}
	}
	return out
}
