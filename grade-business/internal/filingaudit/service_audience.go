package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const filingServiceAudienceField = "filing_service_audience"

var bareServiceOption = regexp.MustCompile(`^[0-9０-９]{1,2}\s*(?:本|省|市|地|跨|全国|单位内部人员|社会公众人员|两者均包括|其他)`)
var legacyServiceHeading = regexp.MustCompile(`^(?:[0０][5５][.．、\s]*)?(地\s*理\s*服\s*务\s*范\s*围|服\s*务\s*(?:范\s*围|对\s*象))(?:\s*[：:]\s*|\s+|$)`)
var legacyServiceBoundary = regexp.MustCompile(`^(?:[0０][1-9１-９]|(?:网\s*络\s*(?:平\s*台|互\s*联)|服\s*务\s*(?:范\s*围|对\s*象)|地\s*理\s*服\s*务\s*范\s*围|投\s*入\s*运\s*行|表[一二三四五六七八九十])(?:[：:\s]|$))`)

// applyFilingServiceChecks 用途 把表二 05 两个框的填写结论加到本地业务审核。
// 参数 out、doc 为待发布结果和已经解析的当前备案表。
// 返回值 无。
func applyFilingServiceChecks(out *evaluation, doc Document) {
	if doc.Kind != form || len(filingSubcheckTables(doc, 2)) == 0 && legacyServiceTable(doc) == nil {
		return
	}
	for _, field := range []string{filingServiceScopeField, filingServiceAudienceField} {
		presence := filingServicePresenceOutcome(doc, nil, field)
		out.Failed = append(out.Failed, presence.Failed...)
		out.Manual = append(out.Manual, presence.Manual...)
		out.Notes = append(out.Notes, presence.Notes...)
		out.addEvidence(presence.Evidence...)
	}
}

// filingServicePresenceOutcome 用途 只核对表二 05 指定值格的填写情况。
// 参数 doc、rows、field 为原件、可选的当前表二物理行及用于定位的字段。
// 返回值 具有各自证据的已填、明确空白或待核实结果。
func filingServicePresenceOutcome(doc Document, rows []*filingFormRow, field string) evaluation {
	var result evaluation
	if doc.Kind != form || field != filingServiceScopeField && field != filingServiceAudienceField {
		return result
	}
	spec := filingDetailLabels[slices.IndexFunc(filingDetailLabels, func(item filingDetailField) bool {
		return item.field == field
	})]
	if rows == nil {
		for _, group := range filingSubcheckTables(doc, 2) {
			rows = append(rows, group.rows...)
		}
	}
	if len(rows) == 0 {
		return legacyFilingServiceOutcome(doc, spec)
	}
	for _, row := range rows {
		for index, label := range row.Cells {
			if index+1 < len(row.Cells) && slices.Contains(spec.labels, comparable(label.Text)) {
				inspectFilingServiceCell(&result, doc, label, row.Cells[index+1], spec.name)
			}
		}
	}
	if len(result.Evidence)+len(result.Manual) == 0 {
		result.Manual = append(result.Manual, spec.name+"未定位到实际填写框")
	}
	return result
}

// legacyServiceTable 用途 限定旧版文字层的表二范围，避免把邻表标题或内容识别为服务框。
// 参数 doc 为已解析备案原件。
// 返回值 从明确表二标题到下一张表以前的原文；表二未定位时为空。
func legacyServiceTable(doc Document) []Line {
	for i, line := range doc.Lines {
		heading := comparable(fieldText(line.Text))
		if !strings.HasPrefix(heading, "表二定级对象情况") {
			continue
		}
		end := len(doc.Lines)
		for j := i + 1; j < end; j++ {
			text := comparable(fieldText(doc.Lines[j].Text))
			if slices.ContainsFunc([]string{"表三", "表四", "表五", "表六", "表七", "表八", "表九", "表十"},
				func(title string) bool { return strings.HasPrefix(text, title) }) {
				end = j
			}
		}
		return doc.Lines[i:end]
	}
	return nil
}

// legacyFilingServiceOutcome 用途 从旧版 DOC 或 PDF 的有界表二正文确认一项已填写。
// 参数 doc、spec 为备案原件及需要核验的表二 05 字段。
// 返回值 有真实原文的填写结果，不能定位完整实填时待核。
func legacyFilingServiceOutcome(doc Document, spec filingDetailField) evaluation {
	var result evaluation
	lines := legacyServiceTable(doc)
	for i, line := range lines {
		heading := fieldText(line.Text)
		parts := legacyServiceHeading.FindStringSubmatchIndex(heading)
		if parts == nil || !slices.Contains(spec.labels, comparable(heading[parts[2]:parts[3]])) {
			continue
		}
		value, refLine := strings.TrimSpace(heading[parts[1]:]), line
		if value == "" && i+2 < len(lines) && legacyServiceBoundary.MatchString(fieldText(lines[i+2].Text)) {
			refLine = lines[i+1]
			value = fieldText(refLine.Text)
		}
		if legacyServiceBoundary.MatchString(value) || filingServiceCellStatus(value) != "checked" {
			continue
		}
		result.addEvidence(filingLineEvidence(doc, refLine, value))
		result.Notes = append(result.Notes, spec.name+"已填写")
	}
	if len(result.Evidence) == 0 {
		result.Manual = append(result.Manual, spec.name+"未定位到可确认的实际填写框")
	}
	return result
}

// inspectFilingServiceCell 用途 各自引用实际值格，原格为空时保留标题和可复查的位置。
// 参数 result、doc、label、cell、name 为结果、原件、标题格、实填格和栏名。
// 返回值 无，判断、位置和原文记入 result。
func inspectFilingServiceCell(result *evaluation, doc Document, label, cell filingFormCell, name string) {
	ref := filingCellEvidence(doc, cell)
	heading := strings.TrimPrefix(comparable(cell.Text), "05")
	if ref.Location == "" || slices.Contains([]string{
		"地理服务范围", "服务范围", "服务对象", "06网络平台", "网络平台",
	}, heading) {
		result.Manual = append(result.Manual, name+"未定位到实际填写框")
		return
	}
	location := "（" + ref.Location + "）"
	status, ref := inspectFilingServiceParagraphs(doc, cell, ref)
	if ref.Quote != "" {
		result.addEvidence(ref)
	} else {
		result.addEvidence(filingCellEvidence(doc, label))
	}
	switch status {
	case "checked":
		result.Notes = append(result.Notes, name+"已填写")
	case "issue_found":
		result.Failed = append(result.Failed, name+"未填写"+location)
	default:
		result.Manual = append(result.Manual, name+"填写状态无法辨认"+location)
	}
}

// inspectFilingServiceParagraphs 用途 在同一值格中优先引用实际勾选或实填说明段。
// 参数 doc、cell、ref 为原件、当前核对格及格首证据。
// 返回值 填写状态和最贴近实际填报原文的引文。
func inspectFilingServiceParagraphs(doc Document, cell filingFormCell, ref Evidence) (string, Evidence) {
	status := filingServiceCellStatus(cell.Text)
	if cell.Line < 0 || cell.End > len(doc.Lines) || cell.Line >= cell.End ||
		doc.Lines[cell.Line].Location != ref.Location {
		return status, ref
	}
	for _, line := range doc.Lines[cell.Line:cell.End] {
		if text := fieldText(line.Text); filingServiceCellStatus(text) == "checked" {
			return "checked", filingLineEvidence(doc, line, text)
		}
		if status != "checked" && len(line.WordImages) != 0 {
			status = "insufficient_evidence"
		}
	}
	return status, ref
}

// filingServiceCellStatus 用途 区分明确填写、明确空白及无法辨认的模板标记。
// 参数 text 为同一个实填框中的原件文字。
// 返回值 与覆盖回执一致的三种核验状态。
func filingServiceCellStatus(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "请在") || strings.HasPrefix(text, "请按") || !filled(strings.Trim(text, "()（）＿")) {
		return "issue_found"
	}
	if strings.ContainsAny(text, "☑☒✓✔√") {
		return "checked"
	}
	if _, description, found := strings.Cut(strings.ReplaceAll(text, "：", ":"), "说明:"); found &&
		filled(strings.Trim(description, "()（）＿")) {
		return "checked"
	}
	if strings.ContainsRune(text, '�') || strings.HasPrefix(text, "?") || bareServiceOption.MatchString(text) {
		return "insufficient_evidence"
	}
	if !strings.ContainsAny(text, "□☐○◯") {
		return "checked"
	}
	return "issue_found"
}
