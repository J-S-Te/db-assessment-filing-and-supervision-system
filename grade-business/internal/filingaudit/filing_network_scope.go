package filingaudit

import (
	"regexp"
	"strings"
)

const filingNetworkScopeField = "filing_network_deploy_scope"

var filingCheckedScope = regexp.MustCompile(`[☑☒✓✔√](?:(?:[0-9０-９]+[.．、]?)?(局域网|单机))?`)
var filingScopeOptionsPrefix = regexp.MustCompile(
	`^(?:(?:[☑☒✓✔√□☐][0-9０-９]*|[0-9０-９]+)[.．、]?(?:局域网|单机(?:部署)?|城域网|广域网|互联网|公网|其他))+`,
)

const filingPublicNetwork = `(?:互联网公网|互联网|公网)`

var filingPublicDeployment = regexp.MustCompile(
	`^(?:(?:实际)?(?:部署范围|部署方式|补充说明)(?:[:：]|为))?` +
		`(?:(?:本|该)?(?:系统(?:服务器)?|应用(?:服务器)?|业务(?:系统|服务器)?|服务(?:器)?))?` +
		`(?:已|实际|直接|采用|分布|全部|均)*` +
		`(?:(?:部署[在于至到]|运行[在于])` + filingPublicNetwork + `(?:节点|环境|平台|服务器)?(?:上|中)?|` +
		`(?:在|于)?` + filingPublicNetwork + `部署(?:模式)?|面向(?:外部)?` + filingPublicNetwork + `用户直接提供[\p{Han}]*服务)$`,
)

// filingNetworkScopeConflict 用途 判断表二 06 同一部署范围值格是否明确自相矛盾。
// 参数 doc、table 为备案原件及其中一张物理表二。
// 返回值 锁定原件格位的确定性缺陷，无法确认同一部署口径时不作裁决。
func filingNetworkScopeConflict(doc Document, table filingSubcheckRows) (AuditSubcheck, bool) {
	field, found := findFilingConditionCell(table, "部署范围")
	cell := field.value
	if !found || cell.Line == field.label.Line || cell.Line < 0 || cell.End > len(doc.Lines) || cell.Line >= cell.End {
		return AuditSubcheck{}, false
	}
	lines := doc.Lines[cell.Line:cell.End]
	selections := filingCheckedScope.FindAllStringSubmatch(compactFilingScopeText(cell.Text), -1)
	if len(selections) != 1 || selections[0][1] == "" {
		return AuditSubcheck{}, false
	}
	choice, statement := filingNetworkConflictEvidence(doc, lines)
	if choice.Location == "" || statement.Location == "" {
		return AuditSubcheck{}, false
	}
	var result evaluation
	result.addEvidence(choice, statement)
	result.Failed = append(result.Failed, "表二 06 部署范围仅勾选“"+selections[0][1]+
		"”，同格说明却写明在互联网（公网）部署或直接对互联网用户提供服务，前后矛盾")
	check := plannedFieldSubcheck(doc, "assets", filingNetworkScopeField, "表二 06 部署范围", result)
	check.ScopeKey, check.target = fieldSubcheckScope(doc, table.first), choice
	return check, true
}

// filingNetworkConflictEvidence 用途 在值格内定位实际勾选段和明确公网部署说明段。
// 参数 doc、lines 为同份原件及当前值格内的全部段落。
// 返回值 同一物理格内的两侧文字证据，缺少独立格位信息时返回空证据。
func filingNetworkConflictEvidence(doc Document, lines []Line) (choice, statement Evidence) {
	cell := originalWordAnchor(lines[0])
	if cell.Table == 0 || cell.Row == 0 || cell.Column == 0 {
		return Evidence{}, Evidence{}
	}
	for _, line := range lines {
		ref := anchoredFilingLine(doc, line)
		anchor := ref.WordAnchor
		if anchor.Table != cell.Table || anchor.Row != cell.Row || anchor.Column != cell.Column {
			return Evidence{}, Evidence{}
		}
		if choice.Location == "" && filingCheckedScope.MatchString(compactFilingScopeText(line.Text)) {
			choice = ref
		}
		if statement.Location == "" && describesFilingPublicDeployment(line.Text) {
			statement = ref
		}
	}
	return choice, statement
}

// describesFilingPublicDeployment 用途 只识别明确陈述的公网部署或面向公网直接服务。
// 参数 text 为同一值格内一个真实段落的原文。
// 返回值 有明确陈述时为真。网关接入、否定说明和模板示例不构成部署冲突。
func describesFilingPublicDeployment(text string) bool {
	clauses := strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("。；;，,！!\n\r", r)
	})
	for _, clause := range clauses {
		value := filingScopeOptionsPrefix.ReplaceAllString(compactFilingScopeText(clause), "")
		if filingPublicDeployment.MatchString(strings.TrimLeft(value, "、：:")) {
			return true
		}
	}
	return false
}

// compactFilingScopeText 用途 统一选项间距及说明中的排版空白。
// 参数 text 为原件中的勾选和说明文本。
// 返回值 删除空白后仍保留原有选项符号及标点的文本。
func compactFilingScopeText(text string) string {
	return strings.Join(strings.Fields(text), "")
}
