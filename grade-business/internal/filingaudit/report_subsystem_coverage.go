package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const reportSubsystemRowField = "report_subsystem_row"
const subsystemRowReviewSource = "r03_subsystem_review"

type subsystemTableRow struct {
	table, number  int
	cells          []int
	name, function []int
}

type subsystemTableHeader struct {
	row, name, function int
}

// subsystemTableRows 用途 按物理表格坐标识别子系统表头及续行，保留实填名称和功能的完整段落。
// 参数 lines 为同一报告的原件行。
// 返回值 已识别的表头和按原件顺序登记的数据行。
func subsystemTableRows(lines []Line) (map[int]subsystemTableHeader, []subsystemTableRow) {
	headers := make(map[int]subsystemTableHeader)
	for _, line := range lines {
		if cell := line.Structure; cell != nil && cell.Table > 0 &&
			comparable(fieldText(line.Text)) == "子系统名称" {
			if _, found := headers[cell.Table]; !found {
				headers[cell.Table] = subsystemTableHeader{row: cell.Row, name: cell.Column}
			}
		}
	}
	for _, line := range lines {
		cell := line.Structure
		if cell == nil {
			continue
		}
		h, found := headers[cell.Table]
		if found && cell.Row == h.row &&
			slices.Contains([]string{"业务功能描述", "功能描述", "业务功能"}, comparable(fieldText(line.Text))) {
			h.function = cell.Column
			headers[cell.Table] = h
		}
	}
	var rows []subsystemTableRow
	for index, line := range lines {
		cell := line.Structure
		if cell == nil || !filled(fieldText(line.Text)) {
			continue
		}
		header, found := headers[cell.Table]
		if !found || cell.Row <= header.row {
			continue
		}
		if len(rows) == 0 || rows[len(rows)-1].table != cell.Table || rows[len(rows)-1].number != cell.Row {
			rows = append(rows, subsystemTableRow{table: cell.Table, number: cell.Row})
		}
		row := &rows[len(rows)-1]
		row.cells = append(row.cells, index)
		switch cell.Column {
		case header.name:
			row.name = append(row.name, index)
		case header.function:
			row.function = append(row.function, index)
		}
	}
	rows = slices.DeleteFunc(rows, func(row subsystemTableRow) bool {
		return len(row.name) == 0 && len(row.function) == 0 ||
			slices.ContainsFunc(row.name, func(i int) bool {
				return comparable(fieldText(lines[i].Text)) == "子系统名称"
			})
	})
	return headers, rows
}

// subsystemSourceLines 用途 将实际子系统表头和数据行加入业务组送审范围。
// 参数 doc 为本轮原件，group 为可选的规则组。
// 返回值 应保留的表格行下标，非报告或无业务职责的组返回空。
func subsystemSourceLines(doc Document, group *ruleGroup) map[int]bool {
	if doc.Kind != report || group != nil && !slices.Contains(group.rules, "business_description") {
		return nil
	}
	headers, rows := subsystemTableRows(doc.Lines)
	if len(rows) == 0 {
		return nil
	}
	kept := make(map[int]bool)
	for i, line := range doc.Lines {
		if cell := line.Structure; cell != nil {
			if header, ok := headers[cell.Table]; ok && cell.Row == header.row {
				kept[i] = true
			}
		}
	}
	for _, row := range rows {
		for _, index := range row.cells {
			kept[index] = true
		}
	}
	return kept
}

// subsystemRowAnchor 用途 为子系统行选择名称或功能实填位置，保留原件可复查锚点。
// 参数 doc、row 为当前报告和物理数据行。
// 返回值 在该行实际存在的原文证据。
func subsystemRowAnchor(doc Document, row subsystemTableRow) Evidence {
	index := row.cells[0]
	if len(row.name) != 0 {
		index = row.name[0]
	}
	line := doc.Lines[index]
	return redactEvidence(filingLineEvidence(doc, line, fieldText(line.Text)))
}

// subsystemSourceDocument 用途 从已核验的模型引文恢复其报告，避免用另一份报告补齐子项。
// 参数 index 为本轮已供应出处，refs 为本条模型回执所引用的原文。
// 返回值 唯一被引用报告及是否可确认。
func subsystemSourceDocument(index map[string]preparedSource, refs []Evidence) (Document, bool) {
	var doc Document
	found := false
	for _, ref := range refs {
		for _, source := range index {
			if source.Ref.materialKey() != ref.materialKey() || source.Prompt.Category != report ||
				len(source.OriginalText) == 0 {
				continue
			}
			if found && doc.materialKey() != ref.materialKey() {
				return Document{}, false
			}
			doc = Document{AttachmentID: ref.AttachmentID, FileName: ref.FileName, ScopeID: ref.ScopeID,
				Kind: report, Lines: source.OriginalText}
			found = true
			break
		}
	}
	return doc, found
}

// verifiedSubsystemRow 用途 仅接受实际发出了本行完整名称、功能且分别引用两处的模型核对回执。
// 参数 finding 为已校验引文的候选，index 为本轮真正供应的脱敏出处。
// 返回值 带当前原件范围的逐行回执，缺出处、文本被截断或引用错行时拒绝。
func verifiedSubsystemRow(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	doc, ok := subsystemSourceDocument(index, finding.Evidence)
	if !ok || finding.Kind != "checked" || len(finding.Evidence) < 2 {
		return reviewFinding{}, false
	}
	_, rows := subsystemTableRows(doc.Lines)
	sent := make(map[string]string)
	for _, source := range index {
		if source.Ref.materialKey() == doc.materialKey() && source.Prompt.Structure != nil {
			sent[source.Ref.Location] = source.Prompt.Text
		}
	}
	masked := maskedLinesFor(doc)
	numbers := documentPlatformNumbers(doc)
	for _, row := range rows {
		if !subsystemCellCovered(row.name, doc, finding.Evidence, sent, masked, numbers) ||
			!subsystemCellCovered(row.function, doc, finding.Evidence, sent, masked, numbers) {
			continue
		}
		finding.Source = subsystemRowReviewSource
		finding.AuditScope = fieldSubcheckScope(doc, subsystemRowAnchor(doc, row).Location)
		finding.Code = "R03"
		return finding, true
	}
	return reviewFinding{}, false
}

// subsystemCellCovered 用途 核对该栏的每个实填段均完整发出，且至少有一条该栏原文引文。
// 参数 parts、doc、refs、sent、masked、numbers 分别为栏内段落、原件、引文、已发送内容和脱敏依据。
// 返回值 栏位完整且有同位置引文时为真。
func subsystemCellCovered(parts []int, doc Document, refs []Evidence, sent map[string]string,
	masked, numbers []string,
) bool {
	cited := false
	for _, i := range parts {
		location := doc.Lines[i].Location
		full := maskKnownPlatformNumbers(masked[i], numbers)
		if full == "" || full != sent[location] {
			return false
		}
		cited = cited || slices.ContainsFunc(refs, func(ref Evidence) bool {
			return ref.materialKey() == doc.materialKey() && ref.Location == location && ref.Quote != ""
		})
	}
	return cited
}

// subsystemRowCoverage 用途 将报告里实际应审的续行与已通过核验的逐行回执对账。
// 参数 docs、checks 为同版报告和最终保留的模型核验记录。
// 返回值 已核实或技术未完成的独立行回执。
func subsystemRowCoverage(docs []Document, checks []Result) []AuditSubcheck {
	verified := make(map[string]reviewFinding)
	for _, check := range checks {
		if check.RuleID != "business_description" {
			continue
		}
		for _, finding := range check.findings {
			if finding.Source == subsystemRowReviewSource && finding.Kind == "checked" {
				verified[finding.AuditScope] = finding
			}
		}
	}
	var receipts []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		_, rows := subsystemTableRows(doc.Lines)
		for _, row := range rows {
			anchor := subsystemRowAnchor(doc, row)
			item := AuditSubcheck{RuleID: "business_description", Key: reportSubsystemRowField,
				Title: fmt.Sprintf("R03 子系统表物理第 %d 行", row.number), Status: "execution_failed",
				Message: "本行尚无同时核验子系统名称及功能描述的回执", Evidence: []Evidence{anchor}}
			setFieldOccurrence(&item, doc, anchor.Location)
			if finding, ok := verified[item.ScopeKey]; ok {
				item.Status, item.Message = "checked", "本行实填名称和功能描述均进入审核并有原文回执"
				item.Evidence = slices.Clone(finding.Evidence)
				if finding.Text == compactLocalSubsystemMessage {
					item.Message = finding.Text
				}
			}
			receipts = append(receipts, item)
		}
	}
	return receipts
}

// subsystemEmptyClaim 用途 识别把未看见的续表行当作原件空白的否定性断言。
// 参数 text 为规则摘要的一句说明或一条问题。
// 返回值 该句声称子系统表只有表头、没有实填行时为真。
func subsystemEmptyClaim(text string) bool {
	text = comparable(text)
	if !strings.Contains(text, "子系统") || containsOne(text, []string{"并非只有表头", "不只是表头", "并非空表"}) {
		return false
	}
	return containsOne(text, subsystemTableEmptinessClaim) ||
		strings.Contains(text, "表头") && containsOne(text, []string{"仅见", "仅有", "只见", "只有", "未见", "未提供"}) ||
		containsOne(text, []string{"子系统行未提供", "子系统行未见", "补充子系统表各行", "子系统表空白"})
}

// populatedSubsystemReport 用途 验证对空表的断言指向了确有实填行的报告。
// 参数 docs、refs 为本批原件及该断言所附出处。
// 返回值 可归属到一份有实填数据的报告时为真，无出处时只接受唯一报告。
func populatedSubsystemReport(docs []Document, refs []Evidence) bool {
	var matched []Document
	var reports []Document
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		reports = append(reports, doc)
		if slices.ContainsFunc(refs, func(ref Evidence) bool { return ref.materialKey() == doc.materialKey() }) {
			matched = append(matched, doc)
		}
	}
	if len(matched) == 0 && len(reports) == 1 {
		matched = reports
	}
	if len(matched) != 1 {
		return false
	}
	_, rows := subsystemTableRows(matched[0].Lines)
	return len(rows) != 0
}

// removeFalseSubsystemClaims 用途 删除被原件实填数据否定的空表说法，保留其他业务缺陷。
// 参数 check 为发布前的业务描述结论，docs 为当前批次同版本原件。
// 返回值 无。已核续行的业务结论仍使用其独立回执。
func removeFalseSubsystemClaims(check *Result, docs []Document) {
	if check.RuleID != "business_description" {
		return
	}
	removed := false
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		hasRows := subsystemEmptyClaim(finding.Text) && populatedSubsystemReport(docs, finding.Evidence)
		removed = removed || hasRows
		return hasRows
	})
	if populatedSubsystemReport(docs, check.Evidence) && subsystemEmptyClaim(check.Message) {
		lines := strings.Split(strings.NewReplacer("。", "。\n", "；", "；\n").Replace(check.Message), "\n")
		keep := slices.DeleteFunc(lines, func(line string) bool { return subsystemEmptyClaim(line) })
		removed = removed || len(keep) != len(lines)
		if len(keep) != len(lines) {
			check.Message = strings.TrimSpace(strings.Join(keep, "\n"))
		}
	}
	if !removed {
		return
	}
	if check.Status == "fail" && check.Message == "" && !slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	}) {
		check.Status = "manual"
	}
	if check.Message == "" {
		check.Message = "R03 子系统表存在实填记录，逐行核验结果见子项回执。"
	}
}
