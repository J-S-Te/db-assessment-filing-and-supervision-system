package filingaudit

import (
	"slices"
	"strings"
)

// semanticObjectSummary 是不作为证据的跨包全局基础档案锚点。
// 它只帮助模型识别当前对象、等级、单位和业务背景，所有引文仍须来自本包 sources。
type semanticObjectSummary struct {
	Name            string   `json:"objectName,omitempty"`
	ObjectNumber    string   `json:"objectNumber,omitempty"`
	Level           string   `json:"protectionLevel,omitempty"`
	UnitName        string   `json:"unitName,omitempty"`
	BusinessSummary string   `json:"businessSummary,omitempty"`
	Subsystems      []string `json:"subsystems,omitempty"`
	ExternalLinks   []string `json:"externalLinks,omitempty"`
}

// buildSemanticObjectSummary 用途 从同一已分配对象的报告和备案表提取跨包基础信息。
// 参数 docs 为只属于当前对象的材料集合。
// 返回值 经本机掩码、不含其他对象且不从文案猜测的基础摘要；多份报告无法唯一归属时为空。
func buildSemanticObjectSummary(docs []Document) *semanticObjectSummary {
	var reportDoc, formDoc *Document
	for index := range docs {
		doc := &docs[index]
		switch doc.Kind {
		case report:
			if reportDoc != nil {
				return nil // 一个请求的多份报告归属不明确，不加入跨包摘要。
			}
			reportDoc = doc
		case form:
			if formDoc == nil {
				formDoc = doc
			}
		}
	}
	if reportDoc == nil && formDoc == nil {
		return nil
	}
	summary := &semanticObjectSummary{}
	if reportDoc != nil {
		names := reportConclusionNames(*reportDoc)
		if len(names) == 0 {
			names = collect([]Document{*reportDoc})[report]["system"]
		}
		summary.Name, _ = uniqueSemanticCoreValue(*reportDoc, names, dateObjectName)
		summary.Name = maskPersonalData(summary.Name)
		summary.Level, _ = filingCurrentReportGrade(*reportDoc)
		summary.ObjectNumber = semanticSummaryObjectNumber(*reportDoc)
		summary.UnitName = semanticSummaryUnitName(*reportDoc)
		summary.BusinessSummary = semanticSummaryBusiness(*reportDoc)
		for _, row := range reportSubsystemRows(*reportDoc) {
			value := maskPersonalData(strings.TrimSpace(row.text))
			if value != "" && !slices.Contains(summary.Subsystems, value) {
				summary.Subsystems = append(summary.Subsystems, value)
			}
		}
		claims := reportInterconnectionClaims(*reportDoc)
		for _, ref := range append(slices.Clone(claims.present), claims.exchange...) {
			if text := evidenceQuote(maskPersonalData(ref.Quote)); text != "" && !slices.Contains(summary.ExternalLinks, text) {
				summary.ExternalLinks = append(summary.ExternalLinks, text)
			}
			if len(summary.ExternalLinks) >= 16 {
				break
			}
		}
	} else {
		formFields := collect([]Document{*formDoc})[form]
		if values := formFields["system"]; len(values) != 0 {
			summary.Name = maskPersonalData(values[0].text)
		}
		summary.ObjectNumber = semanticSummaryObjectNumber(*formDoc)
		summary.UnitName = semanticSummaryUnitName(*formDoc)
	}
	if summary.Name == "" && summary.ObjectNumber == "" && summary.Level == "" &&
		summary.UnitName == "" && summary.BusinessSummary == "" {
		return nil
	}
	return summary
}

func semanticSummaryObjectNumber(doc Document) string {
	values, _ := valuesFor(reportedLevelFields(doc)["object"], codeValue)
	if len(values) == 1 {
		return maskPersonalData(values[0])
	}
	values, _ = valuesFor(collect([]Document{doc})[doc.Kind]["object"], codeValue)
	if len(values) == 1 {
		return maskPersonalData(values[0])
	}
	return ""
}

func semanticSummaryUnitName(doc Document) string {
	values, _ := valuesFor(unitComparisonReadings(doc), unitComparisonNameKey)
	if len(values) == 1 {
		return maskPersonalData(values[0])
	}
	values, _ = valuesFor(collect([]Document{doc})[doc.Kind]["unit"], unitComparisonNameKey)
	if len(values) == 1 {
		return maskPersonalData(values[0])
	}
	// 报告常用“责任单位：……”而不是表一字段标签，兜底读取唯一一段。
	var found []string
	for _, line := range doc.Lines {
		text := fieldText(line.Text)
		for _, label := range []string{"责任单位", "单位名称"} {
			if !strings.HasPrefix(text, label) {
				continue
			}
			rest := strings.TrimPrefix(text, label)
			rest = strings.TrimLeft(rest, "：: \t")
			if value := unitComparisonNameKey(rest); value != "" && !slices.Contains(found, value) {
				found = append(found, value)
			}
		}
	}
	if len(found) == 1 {
		return maskPersonalData(found[0])
	}
	return ""
}

// semanticSummaryBusiness 用途 提取报告业务章节的简短背景，不把它当作任何结论证据。
// 参数 doc 为当前对象的报告；返回值最长 240 个字符的脱敏业务摘要。
func semanticSummaryBusiness(doc Document) string {
	sections := semanticSectionCodes(doc)
	var clauses []string
	for index, line := range doc.Lines {
		if index >= len(sections) || (sections[index] != "R03" && sections[index] != "R06") {
			continue
		}
		raw := fieldText(line.Text)
		if raw == "" || semanticReportHeading(raw) != "" {
			continue
		}
		for _, clause := range strings.FieldsFunc(raw, func(char rune) bool {
			return strings.ContainsRune("。；;！？!?\n", char)
		}) {
			clause = strings.TrimSpace(clause)
			if clause != "" && semanticReportHeading(clause) == "" {
				clauses = append(clauses, clause)
			}
			if len([]rune(strings.Join(clauses, "。"))) >= 240 {
				break
			}
		}
		if len([]rune(strings.Join(clauses, "。"))) >= 240 {
			break
		}
	}
	text := maskPersonalData(strings.Join(clauses, "。"))
	runes := []rune(text)
	if len(runes) > 240 {
		text = string(runes[:240])
	}
	return text
}
