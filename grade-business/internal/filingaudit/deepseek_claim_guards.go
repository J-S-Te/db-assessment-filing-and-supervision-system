package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

// subsystemTableEmptinessClaim 匹配“子系统表只有表头、没有数据行”一类断言。
var subsystemTableEmptinessClaim = []string{
	"只有表头", "仅有表头", "只见表头", "仅见表头", "只有标题行", "仅有标题行", "只有标题", "仅有标题",
	"表头外无", "除表头外无", "除表头外没有", "除表头外未", "无数据行", "没有数据行", "未列出子系统",
	"未填写子系统", "没有列出子系统", "未列明子系统", "子系统表为空", "子系统表无内容", "子系统表没有内容",
}

// singleSidedCrossNote 说明跨材料结论只有单侧引文时保留为待核的原因。
const singleSidedCrossNote = "上述结论同时涉及备案表和定级报告，现有引文只来自其中一份原件，需核对双方原文。"

// verifySubsystemTableClaim 用途 用定级报告子系统表的实际数据行纠正“只有表头、没有子系统”的错误缺陷。
// 参数 finding 为模型对业务描述或资产规则的一条发现，index 为本轮实际送审的出处。
// 返回值 被引用报告的子系统表确有数据行时改为已核对事实；其余情况保留原发现并返回假。
func verifySubsystemTableClaim(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if finding.Kind != "defect" && finding.Kind != "cross_defect" ||
		!strings.Contains(comparable(finding.Text), "子系统") ||
		!containsOne(comparable(finding.Text), subsystemTableEmptinessClaim) {
		return finding, false
	}
	reports := slices.DeleteFunc(slices.Clone(citedFilingDocuments(index, finding.Evidence)),
		func(doc Document) bool { return doc.Kind != report })
	if len(reports) != 1 {
		return finding, false
	}
	rows := reportSubsystemRows(reports[0])
	if len(rows) == 0 {
		return finding, false
	}
	finding.Kind, finding.Source = "checked", "local_rules"
	finding.Text = fmt.Sprintf("定级报告子系统表已列出 %d 个子系统（首个为“%s”），并非只有表头。",
		len(rows), rows[0].text)
	finding.Evidence = []Evidence{rows[0].source}
	return finding, true
}

// reportSubsystemRows 用途 读取定级报告子系统表中实填的子系统名称。
// 参数 doc 为保留 Word 表格坐标的报告原件。
// 返回值 表头“子系统名称”正下方各数据行的名称及原文位置；表头未定位或没有坐标时为空。
func reportSubsystemRows(doc Document) []value {
	_, data := subsystemTableRows(doc.Lines)
	rows := make([]value, 0, len(data))
	for _, row := range data {
		if len(row.name) != 0 {
			line := doc.Lines[row.name[0]]
			text := fieldText(line.Text)
			rows = append(rows, value{text: text, source: filingLineEvidence(doc, line, text)})
		}
	}
	return rows
}

// pendingSingleSidedCrossFinding 用途 把只引用了一侧原件的跨材料缺陷降为待核。
// 参数 finding 为模型的一条缺陷发现，index 为本轮实际送审的出处。
// 返回值 结论同时提到备案表和定级报告而引文只来自一份原件时改为待核；其余情况保留原发现并返回假。
func pendingSingleSidedCrossFinding(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if finding.Kind != "defect" || !crossClaimSingleSided(finding.Text, finding.Evidence, index) {
		return finding, false
	}
	finding.Kind, finding.Source = "pending", "local_rules"
	return finding, true
}

// pendingSingleSidedCrossResult 用途 把只引用了一侧原件的跨材料规则缺陷降为待核。
// 参数 result 为已通过证据门禁的规则结论，index 为本轮实际送审的出处。
// 返回值 结论的每条说明都是单侧引文的跨材料断言时改为待核并追加原因，否则原样返回。
func pendingSingleSidedCrossResult(result Result, index map[string]preparedSource) Result {
	if result.Status != "fail" || len(result.Evidence) == 0 {
		return result
	}
	lines := protectionMessageLines(result.Message)
	if len(lines) == 0 || slices.ContainsFunc(lines, func(line string) bool {
		return !crossMaterialClaim(line)
	}) || citedMaterialSingleSided(result.Evidence, index) == "" {
		return result
	}
	result.Status = "manual"
	result.Message = strings.TrimSpace(result.Message + "\n【待核实】" + singleSidedCrossNote)
	return result
}

// crossClaimSingleSided 用途 判断一条跨材料结论是否只引用了一侧原件。
// 参数 text 为结论原文，refs 为已经核验的引文，index 为本轮实际送审的出处。
// 返回值 结论同时提到备案表和定级报告、两份材料都已送审，但引文只来自其中一份时为真。
func crossClaimSingleSided(text string, refs []Evidence, index map[string]preparedSource) bool {
	return crossMaterialClaim(text) && citedMaterialSingleSided(refs, index) != ""
}

// crossMaterialClaim 用途 识别同时针对备案表和定级报告的结论。
// 参数 text 为模型的一条结论原文。
// 返回值 去掉版式差异后同时出现“备案表”和“定级报告”或“报告”时为真。
func crossMaterialClaim(text string) bool {
	claim := comparable(text)
	return strings.Contains(claim, "备案表") && containsOne(claim, []string{"定级报告", "报告"})
}

// citedMaterialSingleSided 用途 找出引文只覆盖了一侧的备案主材料。
// 参数 refs 为已经核验的引文，index 为本轮实际送审的出处。
// 返回值 引文只来自备案表或只来自定级报告、且另一份也已送审时返回被引用的一方，否则为空。
func citedMaterialSingleSided(refs []Evidence, index map[string]preparedSource) string {
	if len(refs) == 0 {
		return ""
	}
	sent, cited := make(map[string]bool), make(map[string]bool)
	for _, source := range index {
		sent[source.Prompt.Category] = true
	}
	for _, ref := range refs {
		for _, source := range index {
			if sameFilingEvidenceDocument(ref, source.Ref) {
				cited[source.Prompt.Category] = true
			}
		}
	}
	if !sent[form] || !sent[report] {
		return ""
	}
	switch {
	case cited[form] && !cited[report]:
		return form
	case cited[report] && !cited[form]:
		return report
	default:
		return ""
	}
}
