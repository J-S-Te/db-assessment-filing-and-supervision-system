package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const dateComparisonPending = "请按同一定级对象核对备案表与定级报告中同口径的实填定级日期或投入运行日期。"

var comparedDateFields = []struct{ id, label string }{
	{"classification_date", "定级时间"},
	{"commission_date", "投入运行日期"},
}

// sameDateComparisonObject 用途 以双方原件的明确名称或编号识别同一个定级对象。
// 参数 formDoc、reportDoc 为需要关联的备案表和定级报告。
// 返回值 至少有一种相同的实填标识，且没有身份冲突或多对象歧义时为真。
func sameDateComparisonObject(formDoc, reportDoc Document) bool {
	return dateComparisonObject(formDoc, reportDoc) != ""
}

// dateComparisonObject 用途 从双边实填材料取得没有歧义的对象名称或编号。
// 参数 formDoc、reportDoc 为本次核对的备案表及报告。
// 返回值 优先返回实际匹配的名称，其次为编号，无匹配或有冲突时为空。
func dateComparisonObject(formDoc, reportDoc Document) string {
	left, right := reportedLevelFields(formDoc), reportedLevelFields(reportDoc)
	if names, known := filingTableTwoNames(formDoc); known {
		left["system"] = names
	}
	right["system"] = append(right["system"], reportConclusionNames(reportDoc)...)
	var matched string
	for _, field := range []struct {
		id        string
		normalize func(string) string
	}{{"system", dateObjectName}, {"object", objectNumberValue}} {
		first, _ := valuesFor(left[field.id], field.normalize)
		second, _ := valuesFor(right[field.id], field.normalize)
		if len(first) > 1 || len(second) > 1 {
			return ""
		}
		if len(first) == 1 && len(second) == 1 {
			if first[0] != second[0] {
				return ""
			}
			if matched == "" {
				matched = first[0]
			}
		}
	}
	sections := 0
	for _, line := range formDoc.Lines {
		if filingDateSection.MatchString(fieldText(line.Text)) {
			sections++
		}
	}
	if sections > 1 {
		return ""
	}
	for _, fields := range []map[string][]value{left, right} {
		counts, _ := valuesFor(fields["current_count"], objectCountValue)
		if len(counts) > 1 || len(counts) == 1 && counts[0] != "1" {
			return ""
		}
	}
	return matched
}

// dateObjectName 用途 排除空栏说明及保留实际名称用于对象关联。
// 参数 text 为原件中名称栏的原始值。
// 返回值 可比较的实际名称，预留或缺失时返回空。
func dateObjectName(text string) string {
	name := comparable(text)
	if !filled(text) || slices.Contains([]string{"未填", "未填写", "未填报", "无", "待填", "不适用", "na"}, name) {
		return ""
	}
	return name
}

// crossMaterialDateFields 用途 读取双边日期核对所需的实填原文、口径和物理位置。
// 参数 doc 为带原始段落及表格结构的单份主材料。
// 返回值 按日期字段分组的完整公历日期及其原件引文。
func crossMaterialDateFields(doc Document) map[string][]value {
	fields := make(map[string][]value)
	actual := actualProtectionLines(doc.Lines)
	labels := auditFieldLabels
	if doc.Kind == report {
		labels = reportDateFieldLabels
	}
	for i, line := range doc.Lines {
		if actual[i].Text == "" {
			continue
		}
		quote := fieldText(line.Text)
		key, raw, parsed := fieldAt(doc.Lines, i, labels)
		day := dateValue(raw)
		if key == "" {
			key, day = comparableReviewField("classification_date", quote)
		}
		if doc.Kind == report && day == "" {
			appendReportDateReadings(fields, doc, line, quote)
			continue
		}
		formFilledDate := doc.Kind == form && key == "form_filled_date"
		if (key != "classification_date" && key != "commission_date" && !formFilledDate) || day == "" {
			continue
		}
		if parsed != "" && quote != parsed {
			// 分栏读值只记录实际值所在位置，避免拼接原件中不存在的引文。
			next := doc.Lines[i+1]
			if actual[i+1].Text == "" || !protectionFieldValueFollows(line.Structure, next.Structure) {
				continue
			}
			line, quote = next, fieldText(next.Text)
		}
		if line.Location != "" {
			fields[key] = append(fields[key], value{day, doc.evidenceAt(line.Location, evidenceQuote(quote))})
		}
	}
	return fields
}

type crossDateResolution struct {
	label     string
	statement string
	finding   reviewFinding
}

const crossDateFieldPrefix = "form_report_"

// verifiedDateComparison 用途 用模型实际引用的双方原文复算日期一致或矛盾。
// 参数 refs 为已验证可引用的证据，index 为本轮发送的原件索引，conflict 为模型声称存在矛盾。
// 返回值 用实际日期生成的结论与双方原文，尚不能证实时均为空。
func verifiedDateComparison(refs []Evidence, index map[string]preparedSource, conflict bool) (string, []Evidence) {
	message, proof, _ := dateComparisonDetails(verifiedDateResolutions(refs, index, conflict))
	return message, proof
}

// verifiedDateResolutions 用途 为已核实的同对象日期生成可复查的原件和待核认领信息。
// 参数 refs、index、conflict 分别为实际引文、原件范围索引和本轮比较结论。
// 返回值 每个已确认同口径日期的比较说明和精确来源。
func verifiedDateResolutions(refs []Evidence, index map[string]preparedSource, conflict bool) []crossDateResolution {
	formDoc, reportDoc := uniqueFilingReportPair(citedFilingDocuments(index, refs))
	if formDoc == nil || reportDoc == nil {
		return nil
	}
	return verifiedDatePair(*formDoc, *reportDoc, refs, conflict)
}

// verifiedDatePair 用途 按原件和实际日期引用核验单个日期口径是否已经结清。
// 参数 formDoc、reportDoc 为成对主材料，refs 为当前引用，conflict 为需要核验的比较类型。
// 返回值 双边实际日期支持的独立比较结论。
func verifiedDatePair(formDoc, reportDoc Document, refs []Evidence, conflict bool) []crossDateResolution {
	object := dateComparisonObject(formDoc, reportDoc)
	if object == "" {
		return nil
	}
	left, right := crossMaterialDateFields(formDoc), crossMaterialDateFields(reportDoc)
	var resolved []crossDateResolution
	for _, field := range comparedDateFields {
		first, leftRef := citedDateValue(left[field.id], refs)
		second, rightRef := citedDateValue(right[field.id], refs)
		if first == "" || second == "" || (first != second) != conflict ||
			!separateMaterialSources(leftRef, rightRef) {
			continue
		}
		resolved = append(resolved, resolvedDateField(field.id, field.label, object, first, second, leftRef, rightRef))
	}
	return resolved
}

// localDateResolutions 用途 从实际材料复算所有明确配对的日期，无需模型重复引用。
// 参数 formDoc、reportDoc 为本次唯一可配对的主材料。
// 返回值 双边身份、位置、日期口径及实际值都明确的比较结果。
func localDateResolutions(formDoc, reportDoc Document) []crossDateResolution {
	object := dateComparisonObject(formDoc, reportDoc)
	if object == "" || formDoc.AttachmentID == "" || reportDoc.AttachmentID == "" {
		return nil
	}
	left, right := crossMaterialDateFields(formDoc), crossMaterialDateFields(reportDoc)
	var resolved []crossDateResolution
	for _, field := range comparedDateFields {
		first, leftRefs := valuesFor(left[field.id], strings.TrimSpace)
		second, rightRefs := valuesFor(right[field.id], strings.TrimSpace)
		if field.id == "commission_date" && len(second) == 0 {
			if planned, ok := matchingPlannedCommission(formDoc, reportDoc, object); ok {
				resolved = append(resolved, planned)
				continue
			}
		}
		if len(first) != 1 || len(second) != 1 || !separateMaterialSources(leftRefs[0], rightRefs[0]) {
			continue
		}
		resolved = append(resolved, resolvedDateField(field.id, field.label, object, first[0], second[0],
			leftRefs[0], rightRefs[0]))
	}
	return resolved
}

// resolvedDateField 用途 为本地和引文复核共用相同的日期比较身份和结论。
// 参数 id、label、object 为日期口径和定级对象，first、second 为归一化日期，left、right 为双方原件。
// 返回值 从原件值复算得到的独立日期发现。
func resolvedDateField(id, label, object, first, second string, left, right Evidence) crossDateResolution {
	statement := fmt.Sprintf("同一对象的%s一致，双方均为 %s", label, first)
	kind, findingText := "checked", "已读取双方实填"+label+"。"
	if first != second {
		statement = fmt.Sprintf("同一对象的%s不一致，备案表为 %s，定级报告为 %s", label, first, second)
		kind, findingText = "cross_defect", statement
	}
	return crossDateResolution{label: label, statement: statement,
		finding: reviewFinding{Kind: kind, Field: crossDateFieldPrefix + id, Subject: object,
			Text: findingText, Source: "local_rules", Evidence: []Evidence{left, right}}}
}

// dateComparisonDetails 用途 汇总实际比对日期、双边原文及可结清待核的日期身份。
// 参数 resolved 为经对象和日期证据核验的独立比较。
// 返回值 保持原业务说明的结论、双方原文和可随检查点保存的已核对状态。
func dateComparisonDetails(resolved []crossDateResolution) (string, []Evidence, []reviewFinding) {
	var messages []string
	var proof []Evidence
	var findings []reviewFinding
	for _, entry := range resolved {
		messages = append(messages, entry.statement)
		proof = append(proof, entry.finding.Evidence...)
		findings = append(findings, entry.finding)
	}
	return strings.Join(messages, "。"), proof, findings
}

// preserveFilingDateReadings 用途 保留备案表内已经按原件确认的日期和值，报告侧状态仍独立核验。
// 参数 check 为当期日期结论，doc 为已处理的备案表，table 为原件复算结果。
// 返回值 无。只保留可定位的实填值并在能确认同一表三日期对时写明两项各自值。
func preserveFilingDateReadings(check *Result, doc Document, table evaluation) {
	if doc.AttachmentID == "" || len(table.Evidence) == 0 {
		return
	}
	readings := crossMaterialDateFields(doc)
	classified, left := valuesFor(readings["classification_date"], strings.TrimSpace)
	filled, right := valuesFor(readings["form_filled_date"], strings.TrimSpace)
	checked := Result{RuleID: "classification_date", Evidence: slices.Concat(left, right)}
	if len(table.Manual) == 0 && len(table.Failed) == 0 && len(classified) == 1 &&
		len(filled) == 1 && len(left) == 1 && len(right) == 1 && classified[0] == filled[0] {
		checked.Message = fmt.Sprintf("【已核对】%s表三定级时间为 %s，填表日期为 %s。",
			maskPersonalData(doc.FileName)+" · ", classified[0], filled[0])
	}
	*check = mergeDateResults(*check, checked)
}

// filingDateConflictFinding 用途 保留已有表三填报日期缺陷的独立证据。
// 参数 outcome 为本地核对备案表日期的实际发现。
// 返回值 单条明确表内日期差异及有无独立证据。
func filingDateConflictFinding(outcome evaluation) (reviewFinding, bool) {
	if len(outcome.Failed) != 1 || len(outcome.Evidence) < 2 {
		return reviewFinding{}, false
	}
	return reviewFinding{Kind: "defect", Field: "filing_form_dates", Source: "local_rules",
		Text: outcome.Failed[0] + "。", Evidence: outcome.Evidence}, true
}

// verifiedCrossDateFinding 用途为识别仅由本地日期证据校验生成的比较标记。
// 参数 finding 为留存在规则结论中的一条结构化发现。
// 返回值 有同对象、独立双边原文和明确日期口径时为真。
func verifiedCrossDateFinding(finding reviewFinding) bool {
	return (finding.Kind == "checked" || finding.Kind == "cross_defect") &&
		finding.Source == "local_rules" && finding.Subject != "" &&
		(finding.Field == crossDateFieldPrefix+"classification_date" ||
			finding.Field == crossDateFieldPrefix+"commission_date") &&
		len(finding.Evidence) == 2 && separateMaterialSources(finding.Evidence[0], finding.Evidence[1])
}

// mergeDateResults 用途 合并已经证实的日期和值，并保留不同口径、对象和规则内的独立待核。
// 参数 primary、other 为优先结论与该规则同轮取得的其他结论。
// 返回值 保留真实原件依据并清除已由双边证据结清的旧事项。
func mergeDateResults(primary, other Result) Result {
	if IsIncompleteRuleMessage(other.Message) {
		other.Message = ""
	} else if other.Status == "manual" || other.Status == "pass" {
		lines := protectionMessageLines(other.Message)
		for i, line := range lines {
			if protectionPendingLine(line) || strings.HasPrefix(line, "【已核对】") || skipIssueLine(line) {
				continue
			}
			prefix := "【待核实】"
			if other.Status == "pass" {
				prefix = "【已核对】"
			}
			lines[i] = prefix + line
		}
		other.Message = strings.Join(lines, "\n")
	}
	merged := mergeProvenIssues(primary, other)
	merged.CrossMaterial = primary.CrossMaterial || other.CrossMaterial
	// 日期规则的原始确认值也要保留，即使常规合并已达到其他规则的引文上限。
	for _, ref := range other.Evidence {
		if !slices.Contains(merged.Evidence, ref) {
			merged.Evidence = append(merged.Evidence, ref)
		}
	}
	clearResolvedDatePending(&merged)
	return merged
}

// clearResolvedDatePending 用途为结清与现有双边日期证据同对象、同口径的早期待核。
// 参数 check 为保存了独立日期证据和早期发现的当期日期规则结果。
// 返回值 无。所用旧说明存在其他未核对象或口径时保留。
func clearResolvedDatePending(check *Result) {
	if check.RuleID != "classification_date" || !slices.ContainsFunc(check.findings, verifiedCrossDateFinding) {
		return
	}
	resolved, remaining := make(map[string]bool), make(map[string]bool)
	findings := slices.Clone(check.findings)
	check.findings = slices.DeleteFunc(findings, func(finding reviewFinding) bool {
		if finding.Kind != "pending" && finding.Kind != "compare" {
			return false
		}
		key := auditIssueTextKey(finding.Text)
		if slices.ContainsFunc(check.findings, func(proof reviewFinding) bool {
			return verifiedCrossDateFinding(proof) && pendingDateCovered(finding, proof)
		}) {
			resolved[key] = true
			return true
		}
		remaining[key] = true
		return false
	})
	if len(resolved) == 0 {
		return
	}
	lines := protectionMessageLines(check.Message)
	lines = slices.DeleteFunc(lines, func(line string) bool {
		key := auditIssueTextKey(line)
		return resolved[key] && !remaining[key]
	})
	check.Message = strings.Join(lines, "\n")
	if check.Status == "manual" && len(lines) != 0 && len(remaining) == 0 &&
		!slices.ContainsFunc(lines, func(line string) bool { return !strings.HasPrefix(line, "【已核对】") }) {
		check.Status = "pass"
	}
}

// pendingDateCovered 用途为排除其他对象、时点、来源或仅有模糊说明的待核。
// 参数 pending 为待核事项，proof 为已通过真实日期证据门禁的双边核验。
// 返回值 待核事项明确属于该对象的相同日期口径和可信原件范围时为真。
func pendingDateCovered(pending, proof reviewFinding) bool {
	if pending.Field != proof.Field && pending.Field != strings.TrimPrefix(proof.Field, crossDateFieldPrefix) {
		return false
	}
	if pending.Subject != "" && dateObjectName(pending.Subject) != proof.Subject {
		return false
	}
	return len(pending.Evidence) != 0 && !slices.ContainsFunc(pending.Evidence, func(ref Evidence) bool {
		return ref.AttachmentID == "" || !slices.ContainsFunc(proof.Evidence, func(source Evidence) bool {
			return source.materialKey() == ref.materialKey()
		})
	})
}

// citedDateValue 用途 核实引文确实来自唯一、完整日期的实际原件位置。
// 参数 candidates 为同一材料同一字段的实际日期，refs 为模型引用的原文。
// 返回值 已引用的日期及原件位置，字段多义或未引时返回空。
func citedDateValue(candidates []value, refs []Evidence) (string, Evidence) {
	days, original := valuesFor(candidates, strings.TrimSpace)
	if len(days) != 1 {
		return "", Evidence{}
	}
	for _, ref := range original {
		if slices.ContainsFunc(refs, func(citation Evidence) bool {
			return citation == ref || (citation.Kind == "" && ref.Kind == "" &&
				citation.materialKey() == ref.materialKey() && citation.Location == ref.Location &&
				dateValue(citation.Quote) == days[0] && strings.Contains(ref.Quote, citation.Quote))
		}) {
			return days[0], ref
		}
	}
	return "", Evidence{}
}

// hasUnsentDateEvidence 用途 判断单项补查能否取得本轮未送出的同口径原件证据。
// 参数 index 为当前请求允许核验的原文及各原件索引。
// 返回值 同对象有可补的实际日期出处且当前请求尚无完整双边出处时为真。
func hasUnsentDateEvidence(index map[string]preparedSource) bool {
	var refs []Evidence
	var docs []Document
	seen := make(map[materialKey]bool)
	for _, source := range index {
		if source.Ref.Kind != "" || source.Prompt.Text == "" {
			continue
		}
		ref := source.Ref
		if source.Prompt.RuleID == "" || source.Prompt.RuleID == "classification_date" {
			ref.Quote = evidenceQuote(source.Prompt.Text)
			refs = append(refs, ref)
		}
		if key := ref.materialKey(); len(source.OriginalText) != 0 && !seen[key] {
			seen[key] = true
			docs = append(docs, Document{Kind: source.Prompt.Category, AttachmentID: ref.AttachmentID,
				FileName: ref.FileName, ScopeID: ref.ScopeID, Lines: source.OriginalText})
		}
	}
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if formDoc == nil || reportDoc == nil || !sameDateComparisonObject(*formDoc, *reportDoc) {
		return false
	}
	left, right := crossMaterialDateFields(*formDoc), crossMaterialDateFields(*reportDoc)
	for _, field := range comparedDateFields {
		a, _ := valuesFor(left[field.id], strings.TrimSpace)
		b, _ := valuesFor(right[field.id], strings.TrimSpace)
		if len(a) != 1 || len(b) != 1 {
			continue
		}
		first, _ := citedDateValue(left[field.id], refs)
		second, _ := citedDateValue(right[field.id], refs)
		if first == "" || second == "" {
			return true
		}
	}
	return false
}
